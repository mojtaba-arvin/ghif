package processing

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrNoErasureJob = errors.New("no provider erasure job available")

type ErasureJob struct {
	ID                      string
	RecordingID             string
	ProcessingJobID         string
	UserID                  string
	DeviceID                string
	ExpectedSizeBytes       int64
	ExpectedSHA256          string
	ContentTypeHint         string
	IngestionIdempotencyKey string
	ErasureIdempotencyKey   string
	ProviderSessionID       string
	ProviderErasureID       string
	Attempts                int
	LeaseToken              string
}

// ClaimNextErasure leases one due provider-erasure operation. Expired leases
// are reclaimed with a new fencing token; provider requests remain idempotent.
func (r *Repository) ClaimNextErasure(ctx context.Context, lease time.Duration) (ErasureJob, error) {
	if lease <= 0 {
		return ErasureJob{}, errors.New("provider erasure lease must be positive")
	}
	token, err := newUUID()
	if err != nil {
		return ErasureJob{}, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ErasureJob{}, err
	}
	defer tx.Rollback(ctx)

	var job ErasureJob
	err = tx.QueryRow(ctx, `SELECT e.id::text,e.recording_id::text,e.processing_job_id::text,
		r.user_id::text,r.device_id::text,COALESCE(r.actual_size,0),COALESCE(r.sha256_hex,''),COALESCE(v.verified_content_type,''),j.idempotency_key,
		e.erasure_idempotency_key,COALESCE(e.provider_session_id::text,j.provider_session_id::text,''),
		COALESCE(e.provider_erasure_id::text,''),e.attempts
		FROM recording_provider_erasure_jobs e
		JOIN processing_jobs j ON j.id=e.processing_job_id
		JOIN recordings r ON r.id=e.recording_id
		LEFT JOIN recording_media_validations v ON v.recording_id=r.id AND v.state='accepted'
		WHERE (
				(e.state='pending' AND e.next_attempt_at<=now())
				OR (e.state='running' AND e.lease_until<=now())
			)
			AND NOT EXISTS (
				SELECT 1 FROM recording_retention_exceptions h
				WHERE h.recording_id=e.recording_id AND h.released_at IS NULL
					AND (h.expires_at IS NULL OR h.expires_at>now())
			)
		ORDER BY e.next_attempt_at,e.created_at
		LIMIT 1 FOR UPDATE OF e SKIP LOCKED`).Scan(
		&job.ID, &job.RecordingID, &job.ProcessingJobID, &job.UserID, &job.DeviceID,
		&job.ExpectedSizeBytes, &job.ExpectedSHA256, &job.ContentTypeHint, &job.IngestionIdempotencyKey,
		&job.ErasureIdempotencyKey, &job.ProviderSessionID, &job.ProviderErasureID, &job.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ErasureJob{}, commitErr
		}
		return ErasureJob{}, ErrNoErasureJob
	}
	if err != nil {
		return ErasureJob{}, err
	}
	tokenExpiry := time.Now().UTC().Add(lease)
	_, err = tx.Exec(ctx, `UPDATE recording_provider_erasure_jobs
		SET state='running',attempts=attempts+1,lease_token=$2,lease_until=$3,updated_at=now()
		WHERE id=$1`, job.ID, token, tokenExpiry)
	if err != nil {
		return ErasureJob{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ErasureJob{}, err
	}
	job.Attempts++
	job.LeaseToken = token
	return job, nil
}

func (r *Repository) SaveErasureSession(ctx context.Context, jobID, leaseToken, sessionID string) error {
	if !validUUID(jobID) || !validUUID(sessionID) {
		return ErrInvalidProviderResponse
	}
	tag, err := r.pool.Exec(ctx, `UPDATE recording_provider_erasure_jobs
		SET provider_session_id=$3,updated_at=now()
		WHERE id=$1 AND state='running' AND lease_token=$2
			AND (provider_session_id IS NULL OR provider_session_id=$3)`,
		jobID, leaseToken, sessionID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (r *Repository) ApplyErasureStatus(ctx context.Context, job ErasureJob, status ErasureStatus, pollAfter time.Duration) error {
	if !validErasureStatus(status) || status.SessionID != job.ProviderSessionID ||
		(job.ProviderErasureID != "" && status.ErasureID != job.ProviderErasureID) {
		return ErrInvalidProviderResponse
	}
	state := "pending"
	nextAttempt := time.Now().UTC().Add(pollAfter)
	switch status.LocalState {
	case "completed":
		state = "completed"
		nextAttempt = time.Now().UTC()
	case "failed":
		state = "failed"
		nextAttempt = time.Now().UTC()
	}
	errorCode := ""
	if status.ErrorCode != "" {
		errorCode = sanitizeCode(status.ErrorCode)
	}
	if status.LocalState == "failed" && errorCode == "" {
		errorCode = "provider_erasure_failed"
	}
	tag, err := r.pool.Exec(ctx, `UPDATE recording_provider_erasure_jobs
		SET provider_session_id=$3,provider_erasure_id=COALESCE(provider_erasure_id,$4),
			state=$5,provider_local_state=$6,provider_end_to_end_state=$7,
			provider_state=$8,backup_retention_state=$9,legal_hold_state=$10,
			last_error_code=NULLIF($11,''),
			next_attempt_at=$12,lease_token=NULL,lease_until=NULL,
			completed_at=CASE WHEN $5='completed' THEN COALESCE($13,now()) ELSE completed_at END,
			updated_at=now()
		WHERE id=$1 AND state='running' AND lease_token=$2
			AND (provider_erasure_id IS NULL OR provider_erasure_id=$4)`,
		job.ID, job.LeaseToken, job.ProviderSessionID, status.ErasureID, state, status.LocalState,
		status.EndToEndState, status.ProviderState, status.BackupRetention.State, status.LegalHold.State,
		errorCode, nextAttempt, status.CompletedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (r *Repository) RetryErasure(ctx context.Context, jobID, leaseToken, code string, delay time.Duration) error {
	if delay < 0 {
		delay = 0
	}
	nextAttempt := time.Now().UTC().Add(delay)
	tag, err := r.pool.Exec(ctx, `UPDATE recording_provider_erasure_jobs
		SET state='pending',last_error_code=$3,next_attempt_at=$4,
			lease_token=NULL,lease_until=NULL,updated_at=now()
		WHERE id=$1 AND state='running' AND lease_token=$2`,
		jobID, leaseToken, code, nextAttempt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (r *Repository) FailErasure(ctx context.Context, jobID, leaseToken, code string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE recording_provider_erasure_jobs
		SET state='failed',last_error_code=$3,lease_token=NULL,lease_until=NULL,updated_at=now()
		WHERE id=$1 AND state='running' AND lease_token=$2`,
		jobID, leaseToken, code)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (r *Repository) HasActiveRetentionHold(ctx context.Context, recordingID string) (bool, error) {
	if !validUUID(recordingID) {
		return false, ErrNotEligible
	}
	var active bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM recording_retention_exceptions
		WHERE recording_id=$1 AND released_at IS NULL
			AND (expires_at IS NULL OR expires_at>now())
	)`, recordingID).Scan(&active)
	return active, err
}
