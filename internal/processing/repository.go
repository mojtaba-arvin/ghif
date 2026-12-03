package processing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotEligible       = errors.New("recording is not eligible for processing")
	ErrLeaseLost         = errors.New("processing lease lost")
	ErrRecordingNotFound = errors.New("recording not found")
)

type Job struct {
	ID                string
	RecordingID       string
	UserID            string
	DeviceID          string
	WorkflowVersion   string
	Provider          string
	State             string
	Attempts          int
	MaxAttempts       int
	IdempotencyKey    string
	ProviderSessionID string
	ProviderJobID     string
	LastErrorCode     string
	LeaseToken        string
}

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) (*Repository, error) {
	if pool == nil {
		return nil, errors.New("processing database pool is required")
	}
	return &Repository{pool: pool}, nil
}

// Enqueue is intentionally separate from recording finalization. Callers must
// provide the owning user/device and invoke it only after #35 validation commits.
func (r *Repository) Enqueue(ctx context.Context, recordingID, userID, deviceID, workflowVersion string, maxAttempts int) (Job, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)
	job, err := r.EnqueueTx(ctx, tx, recordingID, userID, deviceID, workflowVersion, maxAttempts)
	if err != nil {
		return Job{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Job{}, err
	}
	return job, nil
}

// EnqueueTx inserts the job and outbox row in the caller's transaction. It is
// used by recording finalization so uploaded state and enqueue are atomic.
func (r *Repository) EnqueueTx(ctx context.Context, tx pgx.Tx, recordingID, userID, deviceID, workflowVersion string, maxAttempts int) (Job, error) {
	if tx == nil || !validUUID(recordingID) || !validUUID(userID) || !validUUID(deviceID) ||
		len(workflowVersion) < 1 || len(workflowVersion) > 64 || maxAttempts < 1 || maxAttempts > 20 {
		return Job{}, ErrNotEligible
	}

	var eligible bool
	err := tx.QueryRow(ctx, `SELECT true
		FROM recordings rec
		JOIN devices d ON d.id=rec.device_id
		JOIN recording_media_validations v ON v.recording_id=rec.id
		WHERE rec.id=$1 AND rec.user_id=$2 AND rec.device_id=$3 AND d.revoked_at IS NULL
			AND rec.status='uploaded' AND rec.deleted_at IS NULL AND v.state='accepted'
			AND v.verified_content_type='audio/wav'
		FOR SHARE OF rec,d,v`, recordingID, userID, deviceID).Scan(&eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotEligible
	}
	if err != nil {
		return Job{}, err
	}

	jobID, err := newUUID()
	if err != nil {
		return Job{}, err
	}
	idempotencyKey, err := newUUID()
	if err != nil {
		return Job{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO processing_jobs(id,recording_id,workflow_version,provider,state,max_attempts,idempotency_key)
		VALUES($1,$2,$3,'voxpipe','queued',$4,$5)
		ON CONFLICT(recording_id,workflow_version) DO NOTHING`, jobID, recordingID, workflowVersion, maxAttempts, idempotencyKey)
	if err != nil {
		return Job{}, err
	}

	var job Job
	err = tx.QueryRow(ctx, `SELECT j.id::text,j.recording_id::text,r.user_id::text,r.device_id::text,
		j.workflow_version,j.provider,j.state,j.attempts,j.max_attempts,j.idempotency_key,
		COALESCE(j.provider_session_id::text,''),COALESCE(j.provider_job_id::text,''),COALESCE(j.last_error_code,'')
		FROM processing_jobs j JOIN recordings r ON r.id=j.recording_id
		WHERE j.recording_id=$1 AND j.workflow_version=$2 FOR UPDATE OF j`, recordingID, workflowVersion).
		Scan(&job.ID, &job.RecordingID, &job.UserID, &job.DeviceID, &job.WorkflowVersion, &job.Provider,
			&job.State, &job.Attempts, &job.MaxAttempts, &job.IdempotencyKey,
			&job.ProviderSessionID, &job.ProviderJobID, &job.LastErrorCode)
	if err != nil {
		return Job{}, err
	}
	outboxID, err := newUUID()
	if err != nil {
		return Job{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO processing_outbox(id,job_id,state) VALUES($1,$2,'pending')
		ON CONFLICT(job_id) DO NOTHING`, outboxID, job.ID)
	if err != nil {
		return Job{}, err
	}
	return job, nil
}

func (r *Repository) ClaimNext(ctx context.Context, lease time.Duration) (Job, error) {
	if lease <= 0 {
		return Job{}, errors.New("processing lease must be positive")
	}
	token, err := newUUID()
	if err != nil {
		return Job{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `WITH exhausted AS (
		UPDATE processing_jobs j SET state='terminal_failure',last_error_code='lease_recovery_exhausted',
			lease_token=NULL,lease_until=NULL,completed_at=now(),updated_at=now()
		WHERE j.state='dispatching' AND j.lease_until<=now() AND j.attempts>=j.max_attempts
		RETURNING j.id
	)
	UPDATE processing_outbox o SET state='completed',lease_token=NULL,lease_until=NULL,updated_at=now()
	WHERE o.job_id IN (SELECT id FROM exhausted)`)
	if err != nil {
		return Job{}, err
	}

	var job Job
	err = tx.QueryRow(ctx, `SELECT j.id::text,j.recording_id::text,r.user_id::text,r.device_id::text,
		j.workflow_version,j.provider,j.state,j.attempts,j.max_attempts,j.idempotency_key,
		COALESCE(j.provider_session_id::text,''),COALESCE(j.provider_job_id::text,''),COALESCE(j.last_error_code,'')
		FROM processing_jobs j
		JOIN processing_outbox o ON o.job_id=j.id
		JOIN recordings r ON r.id=j.recording_id
		WHERE ((o.state='pending' AND o.available_at<=now()) OR (o.state='leased' AND o.lease_until<=now()))
			AND j.attempts<j.max_attempts
			AND j.state IN ('queued','retryable_failure','dispatching')
		ORDER BY o.available_at,j.created_at
		LIMIT 1 FOR UPDATE OF j,o SKIP LOCKED`).Scan(
		&job.ID, &job.RecordingID, &job.UserID, &job.DeviceID, &job.WorkflowVersion, &job.Provider,
		&job.State, &job.Attempts, &job.MaxAttempts, &job.IdempotencyKey,
		&job.ProviderSessionID, &job.ProviderJobID, &job.LastErrorCode)
	if errors.Is(err, pgx.ErrNoRows) {
		// Commit stale-lease exhaustion updates even when no claimable job remains.
		// Returning before Commit would roll back the terminal transition below.
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return Job{}, commitErr
		}
		return Job{}, ErrNoJob
	}
	if err != nil {
		return Job{}, err
	}

	countAttempt := job.State == "queued" || job.State == "retryable_failure" || job.State == "dispatching"
	leaseUntil := time.Now().UTC().Add(lease)
	_, err = tx.Exec(ctx, `UPDATE processing_jobs
		SET state='dispatching',
			attempts=attempts+CASE WHEN state IN ('queued','retryable_failure','dispatching') THEN 1 ELSE 0 END,
			lease_token=$2,lease_until=$3,updated_at=now()
		WHERE id=$1`, job.ID, token, leaseUntil)
	if err != nil {
		return Job{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE processing_outbox
		SET state='leased',lease_token=$2,lease_until=$3,attempts=attempts+1,updated_at=now()
		WHERE job_id=$1`, job.ID, token, leaseUntil)
	if err != nil {
		return Job{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Job{}, err
	}
	job.State = "dispatching"
	if countAttempt {
		job.Attempts++
	}
	job.LeaseToken = token
	return job, nil
}

func (r *Repository) ClaimPollable(ctx context.Context, lease time.Duration) (Job, error) {
	if lease <= 0 {
		return Job{}, errors.New("processing lease must be positive")
	}
	token, err := newUUID()
	if err != nil {
		return Job{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `WITH exhausted AS (
		UPDATE processing_jobs j SET state='terminal_failure',last_error_code='poll_lease_recovery_exhausted',
			lease_token=NULL,lease_until=NULL,completed_at=now(),updated_at=now()
		WHERE j.state='processing' AND j.lease_until<=now() AND j.attempts>=j.max_attempts
		RETURNING j.id
	)
	UPDATE processing_outbox o SET state='completed',lease_token=NULL,lease_until=NULL,updated_at=now()
	WHERE o.job_id IN (SELECT id FROM exhausted)`)
	if err != nil {
		return Job{}, err
	}

	var job Job
	var staleLease bool
	err = tx.QueryRow(ctx, `SELECT j.id::text,j.recording_id::text,r.user_id::text,r.device_id::text,
		j.workflow_version,j.provider,j.state,j.attempts,j.max_attempts,j.idempotency_key,
		COALESCE(j.provider_session_id::text,''),COALESCE(j.provider_job_id::text,''),COALESCE(j.last_error_code,''),
		j.lease_until IS NOT NULL
		FROM processing_jobs j JOIN recordings r ON r.id=j.recording_id
		WHERE j.state='processing' AND j.next_attempt_at<=now()
			AND (j.lease_until IS NULL OR j.lease_until<=now())
		ORDER BY j.next_attempt_at,j.created_at
		LIMIT 1 FOR UPDATE OF j SKIP LOCKED`).Scan(
		&job.ID, &job.RecordingID, &job.UserID, &job.DeviceID, &job.WorkflowVersion, &job.Provider,
		&job.State, &job.Attempts, &job.MaxAttempts, &job.IdempotencyKey,
		&job.ProviderSessionID, &job.ProviderJobID, &job.LastErrorCode, &staleLease)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNoJob
	}
	if err != nil {
		return Job{}, err
	}
	_, err = tx.Exec(ctx, "UPDATE processing_jobs SET attempts=attempts+CASE WHEN lease_until IS NOT NULL THEN 1 ELSE 0 END,lease_token=$2,lease_until=$3,updated_at=now() WHERE id=$1",
		job.ID, token, time.Now().UTC().Add(lease))
	if err != nil {
		return Job{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Job{}, err
	}
	if staleLease {
		job.Attempts++
	}
	job.LeaseToken = token
	return job, nil
}

func (r *Repository) SaveProviderSession(ctx context.Context, jobID, leaseToken, sessionID string) error {
	if !validUUID(sessionID) {
		return ErrInvalidProviderResponse
	}
	tag, err := r.pool.Exec(ctx, `UPDATE processing_jobs SET provider_session_id=$3,updated_at=now()
		WHERE id=$1 AND state='dispatching' AND lease_token=$2`, jobID, leaseToken, sessionID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}

	// Deletion may have fenced the worker while the provider create request was
	// in flight. Attach the returned session to the pre-created deletion
	// reference so the provider-side erasure remains pending and recoverable.
	var referenceState string
	err = r.pool.QueryRow(ctx, `UPDATE account_deletion_provider_refs p
		SET provider_session_id=$2,
			state=CASE WHEN EXISTS (
				SELECT 1 FROM processing_jobs j JOIN recordings rec ON rec.id=j.recording_id
				JOIN recording_retention_exceptions e ON e.recording_id=rec.id
				WHERE j.id=p.processing_job_id AND e.released_at IS NULL
					AND (e.expires_at IS NULL OR e.expires_at>now())
			) THEN 'retention_exception' ELSE 'pending' END,
			updated_at=now()
		WHERE p.processing_job_id=$1 AND p.state IN ('pending','retention_exception')
			AND (p.provider_session_id IS NULL OR p.provider_session_id=$2)
		RETURNING state`, jobID, sessionID).Scan(&referenceState)
	if err == nil {
		if referenceState == "retention_exception" {
			return ErrJobRetentionException
		}
		return ErrJobDeletionRequested
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	// Individual recording deletion and retention use the recording tombstone
	// as their durable provider-erasure marker when no account receipt exists.
	var retentionException bool
	err = r.pool.QueryRow(ctx, `UPDATE processing_jobs j SET provider_session_id=$2,updated_at=now()
		FROM recordings rec
		WHERE j.id=$1 AND rec.id=j.recording_id AND j.state='cancelled'
			AND rec.status IN ('deletion_pending','deleted')
			AND (j.provider_session_id IS NULL OR j.provider_session_id=$2)
		RETURNING EXISTS (
			SELECT 1 FROM recording_retention_exceptions e
			WHERE e.recording_id=rec.id AND e.released_at IS NULL
				AND (e.expires_at IS NULL OR e.expires_at>now())
		)`, jobID, sessionID).Scan(&retentionException)
	if err == nil {
		if retentionException {
			return ErrJobRetentionException
		}
		return ErrJobDeletionRequested
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return ErrLeaseLost
}

func (r *Repository) CheckDispatchLease(ctx context.Context, jobID, leaseToken string) error {
	var active, deletionRequested, retentionException bool
	err := r.pool.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM processing_jobs WHERE id=$1 AND state IN ('dispatching','processing') AND lease_token=$2),
		EXISTS(SELECT 1 FROM processing_jobs j JOIN recordings rec ON rec.id=j.recording_id
			WHERE j.id=$1 AND j.state='cancelled' AND rec.status IN ('deletion_pending','deleted')),
		EXISTS(SELECT 1 FROM processing_jobs j JOIN recordings rec ON rec.id=j.recording_id
			JOIN recording_retention_exceptions e ON e.recording_id=rec.id
			WHERE j.id=$1 AND j.state='cancelled' AND rec.status IN ('deletion_pending','deleted')
				AND e.released_at IS NULL AND (e.expires_at IS NULL OR e.expires_at>now()))`,
		jobID, leaseToken).Scan(&active, &deletionRequested, &retentionException)
	if err != nil {
		return err
	}
	if active {
		return nil
	}
	if retentionException {
		return ErrJobRetentionException
	}
	if deletionRequested {
		return ErrJobDeletionRequested
	}
	return ErrLeaseLost
}

func (r *Repository) MarkProcessing(ctx context.Context, jobID, leaseToken, sessionID, providerJobID string, pollAfter time.Duration) error {
	if !validUUID(sessionID) || !validUUID(providerJobID) || pollAfter < 0 {
		return ErrInvalidProviderResponse
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE processing_jobs SET state='processing',provider_session_id=$3,provider_job_id=$4,
		lease_token=NULL,lease_until=NULL,next_attempt_at=$5,started_at=COALESCE(started_at,now()),updated_at=now()
		WHERE id=$1 AND state='dispatching' AND lease_token=$2`,
		jobID, leaseToken, sessionID, providerJobID, time.Now().Add(pollAfter))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	tag, err = tx.Exec(ctx, `UPDATE processing_outbox SET state='dispatched',lease_token=NULL,lease_until=NULL,updated_at=now()
		WHERE job_id=$1 AND lease_token=$2`, jobID, leaseToken)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return tx.Commit(ctx)
}

func (r *Repository) SchedulePoll(ctx context.Context, jobID, leaseToken string, after time.Duration) error {
	if after < 0 {
		return errors.New("poll delay cannot be negative")
	}
	tag, err := r.pool.Exec(ctx, `UPDATE processing_jobs SET lease_token=NULL,lease_until=NULL,next_attempt_at=$3,updated_at=now()
		WHERE id=$1 AND state='processing' AND lease_token=$2`, jobID, leaseToken, time.Now().Add(after))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (r *Repository) MarkSucceeded(ctx context.Context, jobID, leaseToken string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE processing_jobs SET state='succeeded',lease_token=NULL,lease_until=NULL,
		completed_at=now(),updated_at=now(),last_error_code=NULL
		WHERE id=$1 AND state IN ('dispatching','processing') AND lease_token=$2`, jobID, leaseToken)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	tag, err = tx.Exec(ctx, `UPDATE processing_outbox SET state='completed',lease_token=NULL,lease_until=NULL,updated_at=now()
		WHERE job_id=$1`, jobID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return tx.Commit(ctx)
}

func (r *Repository) MarkFailure(ctx context.Context, jobID, leaseToken, errorCode string, retryable bool, delay time.Duration) (string, error) {
	if delay < 0 {
		return "", errors.New("retry delay cannot be negative")
	}
	code := sanitizeCode(errorCode)
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var attempts, maxAttempts int
	err = tx.QueryRow(ctx, "SELECT attempts,max_attempts FROM processing_jobs WHERE id=$1 AND lease_token=$2 FOR UPDATE",
		jobID, leaseToken).Scan(&attempts, &maxAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrLeaseLost
	}
	if err != nil {
		return "", err
	}
	state := "terminal_failure"
	if retryable && attempts < maxAttempts {
		state = "retryable_failure"
	}
	next := time.Now().Add(delay)
	_, err = tx.Exec(ctx, `UPDATE processing_jobs SET state=$3,last_error_code=$4,next_attempt_at=$5,
		lease_token=NULL,lease_until=NULL,
		completed_at=CASE WHEN $3='terminal_failure' THEN now() ELSE completed_at END,updated_at=now()
		WHERE id=$1 AND lease_token=$2`, jobID, leaseToken, state, code, next)
	if err != nil {
		return "", err
	}
	outboxState := "completed"
	if state == "retryable_failure" {
		outboxState = "pending"
	}
	_, err = tx.Exec(ctx, `UPDATE processing_outbox SET state=$2,available_at=$3,lease_token=NULL,lease_until=NULL,updated_at=now()
		WHERE job_id=$1`, jobID, outboxState, next)
	if err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return state, nil
}

func (r *Repository) MarkCancelled(ctx context.Context, jobID, leaseToken string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE processing_jobs SET state='cancelled',lease_token=NULL,lease_until=NULL,
		completed_at=now(),updated_at=now()
		WHERE id=$1 AND state NOT IN ('succeeded','terminal_failure','cancelled') AND lease_token=$2`, jobID, leaseToken)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	_, err = tx.Exec(ctx, `UPDATE processing_outbox SET state='completed',lease_token=NULL,lease_until=NULL,updated_at=now()
		WHERE job_id=$1`, jobID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func newUUID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	value := hex.EncodeToString(raw[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", value[:8], value[8:12], value[12:16], value[16:20], value[20:]), nil
}

func validUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	decoded, err := hex.DecodeString(strings.ReplaceAll(value, "-", ""))
	return err == nil && len(decoded) == 16
}

// ProcessingJobStatus is the user-safe projection of one local processing job.
// Provider session IDs, idempotency keys and storage references are never exposed.
type ProcessingJobStatus struct {
	WorkflowVersion string     `json:"workflow_version"`
	Provider        string     `json:"provider"`
	State           string     `json:"state"`
	Attempts        int        `json:"attempts"`
	MaxAttempts     int        `json:"max_attempts"`
	LastErrorCode   string     `json:"last_error_code,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
}

// ListRecordingStatuses returns processing history only when the authenticated
// user and active device own the recording. A missing job is an empty result.
func (r *Repository) ListRecordingStatuses(ctx context.Context, recordingID, userID, deviceID string) ([]ProcessingJobStatus, error) {
	if !validUUID(recordingID) || !validUUID(userID) || !validUUID(deviceID) {
		return nil, ErrRecordingNotFound
	}
	var owned bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM recordings rec
		JOIN devices d ON d.id=rec.device_id
		WHERE rec.id=$1 AND rec.user_id=$2 AND rec.device_id=$3
			AND rec.deleted_at IS NULL AND d.revoked_at IS NULL
	)`, recordingID, userID, deviceID).Scan(&owned)
	if err != nil {
		return nil, fmt.Errorf("check processing recording ownership: %w", err)
	}
	if !owned {
		return nil, ErrRecordingNotFound
	}
	rows, err := r.pool.Query(ctx, `SELECT workflow_version,provider,state,attempts,max_attempts,
		COALESCE(last_error_code,''),created_at,updated_at,started_at,completed_at
		FROM processing_jobs WHERE recording_id=$1 ORDER BY created_at DESC,id DESC`, recordingID)
	if err != nil {
		return nil, fmt.Errorf("list recording processing status: %w", err)
	}
	defer rows.Close()
	statuses := make([]ProcessingJobStatus, 0)
	for rows.Next() {
		var status ProcessingJobStatus
		if err = rows.Scan(&status.WorkflowVersion, &status.Provider, &status.State,
			&status.Attempts, &status.MaxAttempts, &status.LastErrorCode,
			&status.CreatedAt, &status.UpdatedAt, &status.StartedAt, &status.CompletedAt); err != nil {
			return nil, fmt.Errorf("scan recording processing status: %w", err)
		}
		if status.LastErrorCode != "" {
			status.LastErrorCode = sanitizeCode(status.LastErrorCode)
		}
		statuses = append(statuses, status)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recording processing status: %w", err)
	}
	return statuses, nil
}
