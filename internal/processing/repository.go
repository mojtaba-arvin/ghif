package processing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func EnqueueTx(ctx context.Context, tx pgx.Tx, recordingID string) error {
	jobID, err := newUUID()
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO processing_jobs(
		id,recording_id,workflow_version,provider,state,max_attempts,next_attempt_at
	) VALUES($1,$2,$3,'voxpipe','queued',5,now())
	ON CONFLICT(recording_id,workflow_version) DO NOTHING`, jobID, recordingID, workflowVersion)
	if err != nil {
		return fmt.Errorf("insert processing job: %w", err)
	}
	if tag.RowsAffected() == 0 {
		if err = tx.QueryRow(ctx, "SELECT id::text FROM processing_jobs WHERE recording_id=$1 AND workflow_version=$2",
			recordingID, workflowVersion).Scan(&jobID); err != nil {
			return fmt.Errorf("read existing processing job: %w", err)
		}
	}
	outboxID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO processing_outbox(id,job_id,attempt_no,event_type,state)
		VALUES($1,$2,1,'process_recording','pending') ON CONFLICT(job_id,attempt_no) DO NOTHING`, outboxID, jobID)
	if err != nil {
		return fmt.Errorf("insert processing outbox event: %w", err)
	}
	return nil
}

func RequestCancellationTx(ctx context.Context, tx pgx.Tx, recordingID string) error {
	_, err := tx.Exec(ctx, `UPDATE processing_jobs SET
		cancel_requested=TRUE,
		state=CASE WHEN state IN ('queued','retryable_failure') THEN 'cancelled' ELSE 'cancel_requested' END,
		lease_until=CASE WHEN state IN ('dispatching','processing','cancel_requested') THEN now() ELSE lease_until END,
		next_attempt_at=now(),
		completed_at=CASE WHEN state IN ('queued','retryable_failure') THEN now() ELSE completed_at END,
		updated_at=now()
		WHERE recording_id=$1 AND state NOT IN ('succeeded','terminal_failure','cancelled')`, recordingID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE processing_outbox SET state='cancelled'
		WHERE job_id IN (SELECT id FROM processing_jobs WHERE recording_id=$1)
		AND state='pending'`, recordingID)
	return err
}

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Claim(ctx context.Context, options Options) (Job, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)

	var job Job
	var deadline pgtype.Timestamptz
	err = tx.QueryRow(ctx, `SELECT j.id::text,j.recording_id::text,COALESCE(rec.object_key,''),
		rec.content_type,COALESCE(rec.actual_size,0),COALESCE(trim(rec.sha256_hex),''),
		j.state,j.attempts,j.max_attempts,COALESCE(j.provider_idempotency_key,''),
		COALESCE(j.provider_session_id::text,''),COALESCE(j.provider_job_id::text,''),
		j.cancel_requested,j.deadline_at
		FROM processing_jobs j
		JOIN recordings rec ON rec.id=j.recording_id
		WHERE (
			(j.state IN ('queued','retryable_failure') AND j.next_attempt_at<=now() AND rec.status='uploaded'
			 AND EXISTS (SELECT 1 FROM processing_outbox o WHERE o.job_id=j.id
				AND o.attempt_no=j.attempts+1 AND o.state='pending' AND o.available_at<=now()))
			OR
			(j.state IN ('dispatching','processing','cancel_requested')
			 AND COALESCE(j.lease_until,'-infinity'::timestamptz)<=now() AND j.next_attempt_at<=now())
		)
		ORDER BY j.next_attempt_at,j.created_at
		LIMIT 1 FOR UPDATE OF j SKIP LOCKED`).Scan(
		&job.ID,&job.RecordingID,&job.ObjectKey,&job.ContentType,&job.Size,&job.SHA256,
		&job.State,&job.Attempts,&job.MaxAttempts,&job.IdempotencyKey,
		&job.ProviderSessionID,&job.ProviderJobID,&job.CancelRequested,&deadline,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	leaseToken, err := newUUID()
	if err != nil {
		return Job{}, err
	}
	if job.State == "queued" || job.State == "retryable_failure" {
		_, err = tx.Exec(ctx, `UPDATE processing_jobs SET state='dispatching',attempts=attempts+1,
			provider_idempotency_key=COALESCE(NULLIF(provider_idempotency_key,''),'ghif-'||id::text||'-attempt-'||(attempts+1)::text),
			started_at=COALESCE(started_at,now()),deadline_at=COALESCE(deadline_at,now()+$3::interval),
			lease_token=$2,lease_until=now()+$4::interval,updated_at=now()
			WHERE id=$1`, job.ID, leaseToken, options.JobTimeout.String(), options.Lease.String())
		if err != nil {
			return Job{}, err
		}
		_, err = tx.Exec(ctx, `UPDATE processing_outbox SET state='delivered',delivered_at=now()
			WHERE job_id=$1 AND attempt_no=$2 AND state='pending'`, job.ID, job.Attempts+1)
		if err != nil {
			return Job{}, err
		}
		job.Attempts++
		job.State = "dispatching"
		if job.IdempotencyKey == "" {
			job.IdempotencyKey = fmt.Sprintf("ghif-%s-attempt-%d", job.ID, job.Attempts)
		}
	} else {
		_, err = tx.Exec(ctx, `UPDATE processing_jobs SET lease_token=$2,lease_until=now()+$3::interval,updated_at=now()
			WHERE id=$1`, job.ID, leaseToken, options.Lease.String())
		if err != nil {
			return Job{}, err
		}
	}
	job.LeaseToken = leaseToken
	if err = tx.QueryRow(ctx, "SELECT deadline_at FROM processing_jobs WHERE id=$1", job.ID).Scan(&deadline); err != nil {
		return Job{}, err
	}
	if deadline.Valid {
		job.DeadlineAt = &deadline.Time
	}
	if err = tx.Commit(ctx); err != nil {
		return Job{}, err
	}
	return job, nil
}

func (r *Repository) SaveProviderSession(ctx context.Context, job Job, sessionID string) error {
	return r.updateOne(ctx, `UPDATE processing_jobs SET provider_session_id=$3,updated_at=now()
		WHERE id=$1 AND lease_token=$2 AND state='dispatching'`, job.ID, job.LeaseToken, sessionID)
}

func (r *Repository) SaveProcessing(ctx context.Context, job Job, sessionID, providerJobID string, poll time.Duration) error {
	return r.updateOne(ctx, `UPDATE processing_jobs SET state='processing',provider_session_id=$3,
		provider_job_id=$4,next_attempt_at=now()+$5::interval,lease_until=NULL,lease_token=NULL,updated_at=now()
		WHERE id=$1 AND lease_token=$2 AND state IN ('dispatching','processing')`,
		job.ID, job.LeaseToken, sessionID, providerJobID, poll.String())
}

func (r *Repository) ReschedulePoll(ctx context.Context, job Job, poll time.Duration) error {
	return r.updateOne(ctx, `UPDATE processing_jobs SET state='processing',next_attempt_at=now()+$3::interval,
		lease_until=NULL,lease_token=NULL,updated_at=now()
		WHERE id=$1 AND lease_token=$2 AND state IN ('dispatching','processing')`, job.ID, job.LeaseToken, poll.String())
}

func (r *Repository) Retry(ctx context.Context, job Job, code string, delay time.Duration, resetProvider bool) error {
	if job.Attempts >= job.MaxAttempts {
		return r.Terminal(ctx, job, "max_attempts_exhausted")
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var tag pgconn.CommandTag
	if resetProvider {
		tag, err = tx.Exec(ctx, `UPDATE processing_jobs SET state='retryable_failure',next_attempt_at=now()+$3::interval,
			provider_session_id=NULL,provider_job_id=NULL,provider_idempotency_key=NULL,last_error_code=$4,
			lease_until=NULL,lease_token=NULL,updated_at=now()
			WHERE id=$1 AND lease_token=$2`, job.ID, job.LeaseToken, delay.String(), safeProviderCode(code))
	} else {
		tag, err = tx.Exec(ctx, `UPDATE processing_jobs SET state='retryable_failure',next_attempt_at=now()+$3::interval,
			last_error_code=$4,lease_until=NULL,lease_token=NULL,updated_at=now()
			WHERE id=$1 AND lease_token=$2`, job.ID, job.LeaseToken, delay.String(), safeProviderCode(code))
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	outboxID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO processing_outbox(id,job_id,attempt_no,event_type,state,available_at)
		VALUES($1,$2,$3,'process_recording','pending',now()+$4::interval)
		ON CONFLICT(job_id,attempt_no) DO NOTHING`, outboxID, job.ID, job.Attempts+1, delay.String())
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *Repository) Terminal(ctx context.Context, job Job, code string) error {
	return r.updateOne(ctx, `UPDATE processing_jobs SET state='terminal_failure',last_error_code=$3,
		completed_at=now(),lease_until=NULL,lease_token=NULL,updated_at=now()
		WHERE id=$1 AND lease_token=$2`, job.ID, job.LeaseToken, safeProviderCode(code))
}

func (r *Repository) Succeed(ctx context.Context, job Job) error {
	return r.updateOne(ctx, `UPDATE processing_jobs SET state='succeeded',last_error_code=NULL,
		completed_at=now(),lease_until=NULL,lease_token=NULL,updated_at=now()
		WHERE id=$1 AND lease_token=$2`, job.ID, job.LeaseToken)
}

func (r *Repository) Cancelled(ctx context.Context, job Job) error {
	return r.updateOne(ctx, `UPDATE processing_jobs SET state='cancelled',last_error_code=NULL,
		completed_at=now(),lease_until=NULL,lease_token=NULL,updated_at=now()
		WHERE id=$1 AND lease_token=$2`, job.ID, job.LeaseToken)
}

func (r *Repository) GetForRecording(ctx context.Context, recordingID, userID, deviceID string) (JobStatus, error) {
	if !validUUID(recordingID) {
		return JobStatus{}, ErrNotFound
	}
	var status JobStatus
	err := r.pool.QueryRow(ctx, `SELECT j.id::text,j.recording_id::text,j.state,j.attempts,j.max_attempts,
		COALESCE(j.last_error_code,''),j.created_at,j.updated_at,j.completed_at
		FROM processing_jobs j JOIN recordings r ON r.id=j.recording_id
		WHERE j.recording_id=$1 AND r.user_id=$2 AND r.device_id=$3`, recordingID, userID, deviceID).Scan(
		&status.ID,&status.RecordingID,&status.State,&status.Attempts,&status.MaxAttempts,
		&status.LastErrorCode,&status.CreatedAt,&status.UpdatedAt,&status.CompletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return JobStatus{}, ErrNotFound
	}
	return status, err
}

func (r *Repository) updateOne(ctx context.Context, query string, args ...any) error {
	tag, err := r.pool.Exec(ctx, query, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func (r *Repository) RetryCancellation(ctx context.Context, job Job, code string, delay time.Duration) error {
	if job.Attempts >= job.MaxAttempts {
		return r.Terminal(ctx, job, "provider_cancel_failed")
	}
	return r.updateOne(ctx, `UPDATE processing_jobs SET state='cancel_requested',last_error_code=$3,
		next_attempt_at=now()+$4::interval,lease_until=NULL,lease_token=NULL,updated_at=now()
		WHERE id=$1 AND lease_token=$2 AND cancel_requested=TRUE`,
		job.ID, job.LeaseToken, safeProviderCode(code), delay.String())
}
