package processing

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
)

type processingRecording struct {
	ID       string
	UserID   string
	DeviceID string
}

func processingTestDB(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("GHIF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PostgreSQL integration service is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	pool, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = database.MigrateUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	// This is a disposable integration database. CASCADE also clears result and provider-reference rows that now reference processing_jobs.
	if _, err = pool.Exec(ctx, "TRUNCATE TABLE recording_cleanup_jobs,recording_retention_exceptions,processing_outbox,processing_jobs CASCADE"); err != nil {
		t.Fatalf("isolate processing queue for integration test: %v", err)
	}
	return ctx, pool
}

func insertProcessingRecording(t *testing.T, ctx context.Context, pool *pgxpool.Pool, validationState string) processingRecording {
	t.Helper()
	userID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	phone := "+1999" + strings.ReplaceAll(userID, "-", "")[:10]
	if _, err = pool.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, phone); err != nil {
		t.Fatal(err)
	}
	clientDeviceID := "processing-" + strings.ReplaceAll(deviceID, "-", "")[:12]
	if _, err = pool.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Processing test','other')",
		deviceID, userID, clientDeviceID); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO recordings(id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at)
		VALUES($1,$2,$3,'uploaded','audio/wav',60,60,$4,$4,$5,1,now())`, recordingID, userID, deviceID,
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "recordings/final/"+recordingID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM processing_result_access_events WHERE recording_id=$1 OR user_id=$2", recordingID, userID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM account_deletion_provider_refs WHERE processing_job_id IN (SELECT id FROM processing_jobs WHERE recording_id=$1)", recordingID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM processing_results WHERE recording_id=$1", recordingID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM recording_cleanup_jobs WHERE recording_id=$1", recordingID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM processing_outbox WHERE job_id IN (SELECT id FROM processing_jobs WHERE recording_id=$1)", recordingID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM recording_provider_erasure_jobs WHERE recording_id=$1", recordingID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM processing_jobs WHERE recording_id=$1", recordingID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM account_deletion_requests WHERE user_id=$1", userID)
		_, _ = pool.Exec(cleanupCtx, "TRUNCATE TABLE recording_retention_exceptions")
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM recordings WHERE id=$1", recordingID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM users WHERE id=$1", userID)
	})
	if validationState != "" {
		if validationState == "accepted" {
			_, err = pool.Exec(ctx, `INSERT INTO recording_media_validations(recording_id,state,declared_content_type,declared_duration_ms,
				verified_content_type,container_format,codec,sample_rate,channels,bits_per_sample,verified_duration_ms,data_bytes,metadata_bytes)
				VALUES($1,'accepted','audio/wav',1,'audio/wav','riff-wav','pcm_s16le',8000,1,16,1,16,16)`, recordingID)
		} else {
			_, err = pool.Exec(ctx, `INSERT INTO recording_media_validations(recording_id,state,declared_content_type,declared_duration_ms,error_code)
				VALUES($1,'rejected','audio/wav',1,'unsupported_media')`, recordingID)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return processingRecording{ID: recordingID, UserID: userID, DeviceID: deviceID}
}

func (r processingRecording) enqueue(repository *Repository, ctx context.Context, workflow string, maxAttempts int) (Job, error) {
	return repository.Enqueue(ctx, r.ID, r.UserID, r.DeviceID, workflow, maxAttempts)
}

func TestProcessingRepositoryRequiresAcceptedValidationAndEnqueuesIdempotently(t *testing.T) {
	ctx, pool := processingTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	missing := insertProcessingRecording(t, ctx, pool, "")
	if _, err = missing.enqueue(repository, ctx, "speech-v1", 5); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("missing validation: %v", err)
	}
	rejected := insertProcessingRecording(t, ctx, pool, "rejected")
	if _, err = rejected.enqueue(repository, ctx, "speech-v1", 5); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("rejected validation: %v", err)
	}
	accepted := insertProcessingRecording(t, ctx, pool, "accepted")
	first, err := accepted.enqueue(repository, ctx, "speech-v1", 5)
	if err != nil {
		t.Fatal(err)
	}
	second, err := accepted.enqueue(repository, ctx, "speech-v1", 5)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || first.IdempotencyKey != second.IdempotencyKey || first.State != "queued" ||
		first.UserID != accepted.UserID || first.DeviceID != accepted.DeviceID {
		t.Fatalf("enqueue was not idempotent or owner-scoped: first=%+v second=%+v", first, second)
	}
	if _, err = accepted.enqueue(repository, ctx, "speech-v2", 5); err != nil {
		t.Fatalf("workflow version should allow a separate logical job: %v", err)
	}
	if _, err = repository.Enqueue(ctx, accepted.ID, rejected.UserID, rejected.DeviceID, "speech-v3", 5); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("cross-user/device enqueue: %v", err)
	}
	revoked := insertProcessingRecording(t, ctx, pool, "accepted")
	if _, err = pool.Exec(ctx, "UPDATE devices SET revoked_at=now() WHERE id=$1", revoked.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, err = revoked.enqueue(repository, ctx, "speech-v1", 5); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("revoked-device enqueue: %v", err)
	}
	var outboxCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_outbox WHERE job_id=$1", first.ID).Scan(&outboxCount); err != nil {
		t.Fatal(err)
	}
	if outboxCount != 1 {
		t.Fatalf("outbox rows=%d, want 1", outboxCount)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET state='terminal_failure' WHERE recording_id=$1", accepted.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_outbox SET state='completed' WHERE job_id IN (SELECT id FROM processing_jobs WHERE recording_id=$1)", accepted.ID); err != nil {
		t.Fatal(err)
	}
}

func TestProcessingRepositoryLeasesPollAndCompletion(t *testing.T) {
	ctx, pool := processingTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	job, err := recording.enqueue(repository, ctx, "speech-v1", 3)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := repository.ClaimNext(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.ID != job.ID || claimed.Attempts != 1 || claimed.State != "dispatching" ||
		claimed.LeaseToken == "" || claimed.UserID != recording.UserID || claimed.DeviceID != recording.DeviceID {
		t.Fatalf("unexpected claim: %+v", claimed)
	}
	sessionID, _ := newUUID()
	providerJobID, _ := newUUID()
	if err = repository.SaveProviderSession(ctx, claimed.ID, claimed.LeaseToken, sessionID); err != nil {
		t.Fatal(err)
	}
	if err = repository.MarkProcessing(ctx, claimed.ID, claimed.LeaseToken, sessionID, providerJobID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	poll, err := repository.ClaimPollable(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if poll.ID != job.ID || poll.State != "processing" || poll.LeaseToken == "" || poll.Attempts != 1 {
		t.Fatalf("unexpected poll claim: %+v", poll)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET lease_until=now()-interval '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	recovered, err := repository.ClaimPollable(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.ID != job.ID || recovered.Attempts != 2 || recovered.LeaseToken == poll.LeaseToken {
		t.Fatalf("stale poll lease was not fenced and counted: %+v", recovered)
	}
	if err = repository.MarkSucceeded(ctx, recovered.ID, recovered.LeaseToken); err != nil {
		t.Fatal(err)
	}
	var state, outboxState string
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", job.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_outbox WHERE job_id=$1", job.ID).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if state != "succeeded" || outboxState != "completed" {
		t.Fatalf("job=%s outbox=%s", state, outboxState)
	}
}

func TestProcessingRepositoryFencesStaleLeaseAndBoundsRetries(t *testing.T) {
	ctx, pool := processingTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	staleRecording := insertProcessingRecording(t, ctx, pool, "accepted")
	staleJob, err := staleRecording.enqueue(repository, ctx, "speech-v1", 2)
	if err != nil {
		t.Fatal(err)
	}
	first, err := repository.ClaimNext(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_outbox SET lease_until=now()-interval '1 second' WHERE job_id=$1", staleJob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET lease_until=now()-interval '1 second' WHERE id=$1", staleJob.ID); err != nil {
		t.Fatal(err)
	}
	second, err := repository.ClaimNext(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if first.LeaseToken == second.LeaseToken || second.Attempts != 2 {
		t.Fatalf("stale worker lease was not fenced and counted: first=%+v second=%+v", first, second)
	}
	sessionID, _ := newUUID()
	if err = repository.SaveProviderSession(ctx, staleJob.ID, first.LeaseToken, sessionID); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale worker update: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_outbox SET lease_until=now()-interval '1 second' WHERE job_id=$1", staleJob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET lease_until=now()-interval '1 second' WHERE id=$1", staleJob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.ClaimNext(ctx, time.Minute); !errors.Is(err, ErrNoJob) {
		t.Fatalf("exhausted stale dispatch lease was reclaimed: %v", err)
	}
	var exhaustedState, exhaustedOutbox string
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", staleJob.ID).Scan(&exhaustedState); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_outbox WHERE job_id=$1", staleJob.ID).Scan(&exhaustedOutbox); err != nil {
		t.Fatal(err)
	}
	if exhaustedState != "terminal_failure" || exhaustedOutbox != "completed" {
		t.Fatalf("exhausted stale dispatch state=%s outbox=%s", exhaustedState, exhaustedOutbox)
	}

	var state string
	retryRecording := insertProcessingRecording(t, ctx, pool, "accepted")
	retryJob, err := retryRecording.enqueue(repository, ctx, "speech-v1", 2)
	if err != nil {
		t.Fatal(err)
	}
	one, err := repository.ClaimNext(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if one.ID != retryJob.ID {
		t.Fatalf("claimed %s, expected %s", one.ID, retryJob.ID)
	}
	state, err = repository.MarkFailure(ctx, one.ID, one.LeaseToken, "temporary_error", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if state != "retryable_failure" {
		t.Fatalf("first failure state=%s", state)
	}
	two, err := repository.ClaimNext(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	state, err = repository.MarkFailure(ctx, two.ID, two.LeaseToken, "temporary_error", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if state != "terminal_failure" {
		t.Fatalf("retry budget did not terminate job: %s", state)
	}
}

func TestListRecordingStatusesIsOwnerAndDeviceScoped(t *testing.T) {
	ctx, pool := processingTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	other := insertProcessingRecording(t, ctx, pool, "accepted")

	statuses, err := repository.ListRecordingStatuses(ctx, recording.ID, recording.UserID, recording.DeviceID)
	if err != nil || len(statuses) != 0 {
		t.Fatalf("new recording status=%+v err=%v, want empty status", statuses, err)
	}
	if _, err = repository.ListRecordingStatuses(ctx, recording.ID, other.UserID, other.DeviceID); !errors.Is(err, ErrRecordingNotFound) {
		t.Fatalf("cross-user status lookup=%v, want hidden not-found", err)
	}

	job, err := recording.enqueue(repository, ctx, "speech-v1", 4)
	if err != nil {
		t.Fatal(err)
	}
	statuses, err = repository.ListRecordingStatuses(ctx, recording.ID, recording.UserID, recording.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || statuses[0].WorkflowVersion != "speech-v1" ||
		statuses[0].Provider != "voxpipe" || statuses[0].State != "queued" ||
		statuses[0].Attempts != 0 || statuses[0].MaxAttempts != 4 ||
		statuses[0].LastErrorCode != "" || statuses[0].CreatedAt.IsZero() {
		t.Fatalf("unexpected owner-safe status projection: %+v", statuses)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET last_error_code='provider_timeout' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE devices SET revoked_at=now() WHERE id=$1", recording.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.ListRecordingStatuses(ctx, recording.ID, recording.UserID, recording.DeviceID); !errors.Is(err, ErrRecordingNotFound) {
		t.Fatalf("revoked-device status lookup=%v, want hidden not-found", err)
	}
}
