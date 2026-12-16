package processing

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const testErasureID = "9a7f9d55-7d7a-4c8f-a01b-8c3d0a6d7f44"

type fakeErasureProvider struct {
	fakeProvider
	requestFailures  int
	requestForbidden int
	requestKeys      []string
	requestCalls     int
	createRequests   []CreateRequest
	getCalls        int
}

func (p *fakeErasureProvider) Create(ctx context.Context, request CreateRequest, idempotencyKey string) (Session, error) {
	p.createRequests = append(p.createRequests, request)
	return p.fakeProvider.Create(ctx, request, idempotencyKey)
}

func (p *fakeErasureProvider) RequestErasure(_ context.Context, sessionID, idempotencyKey string) (ErasureStatus, error) {
	p.requestCalls++
	p.requestKeys = append(p.requestKeys, idempotencyKey)
	if p.requestForbidden > 0 {
		p.requestForbidden--
		return ErasureStatus{}, &ProviderError{StatusCode: http.StatusForbidden, Retryable: false, Code: "insufficient_scope"}
	}
	if p.requestFailures > 0 {
		p.requestFailures--
		return ErasureStatus{}, &ProviderError{Retryable: true, Code: "temporary_erasure"}
	}
	return acceptedErasureStatus(sessionID), nil
}

func (p *fakeErasureProvider) GetErasure(_ context.Context, erasureID string) (ErasureStatus, error) {
	p.getCalls++
	if erasureID != testErasureID {
		return ErasureStatus{}, ErrInvalidProviderResponse
	}
	return completedErasureStatus(testSessionID), nil
}

func acceptedErasureStatus(sessionID string) ErasureStatus {
	return ErasureStatus{
		ErasureID: testErasureID, SessionID: sessionID, State: "accepted", LocalState: "accepted",
		EndToEndState: "pending", ProviderState: "pending", ProviderRetention: []ProviderRetentionEvent{},
		BackupRetention: BackupRetentionStatus{State: "unknown", ReasonCode: "NOT_VERIFIED", EvidenceSource: "operator_evidence_unavailable"},
		LegalHold: LegalHoldStatus{
			State: "unknown", ReasonCode: "NOT_VERIFIED", EvidenceSource: "registry_unavailable",
			ProviderState: "unknown", ProviderReasonCode: "NOT_VERIFIED", ProviderEvidenceSource: "registry_unavailable",
		},
		Attempts: 1,
	}
}

func completedErasureStatus(sessionID string) ErasureStatus {
	status := acceptedErasureStatus(sessionID)
	status.State = "completed"
	status.LocalState = "completed"
	completedAt := time.Now().UTC()
	status.CompletedAt = &completedAt
	return status
}


func insertProviderErasureJob(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, recordingID, processingJobID string) string {
	t.Helper()
	id, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO recording_provider_erasure_jobs(
		id,recording_id,processing_job_id,erasure_idempotency_key
	) VALUES($1,$2,$3,$4)`, id, recordingID, processingJobID, "ghif-erasure:"+processingJobID)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestErasureWorkerRetriesIdempotentlyAndRecoversAfterRestart(t *testing.T) {
	ctx, pool := processingTestDB(t)
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	job, err := repository.Enqueue(ctx, recording.ID, recording.UserID, recording.DeviceID, DefaultWorkflowVersion, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET state='cancelled',attempts=1 WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	erasureJobID := insertProviderErasureJob(t, ctx, pool, recording.ID, job.ID)
	provider := &fakeErasureProvider{requestFailures: 1}
	config := ErasureWorkerConfig{
		LeaseDuration: time.Minute, PollInterval: time.Millisecond,
		Retry: RetryPolicy{BaseDelay: time.Millisecond, MaxDelay: time.Second},
	}
	worker, err := NewErasureWorker(repository, provider, config)
	if err != nil {
		t.Fatal(err)
	}

	if err = worker.RunOnce(ctx); err != nil {
		t.Fatalf("first erasure attempt: %v", err)
	}
	var sessionID, erasureID, state string
	if err = pool.QueryRow(ctx, `SELECT COALESCE(provider_session_id::text,''),COALESCE(provider_erasure_id::text,''),state
		FROM recording_provider_erasure_jobs WHERE id=$1`, erasureJobID).Scan(&sessionID, &erasureID, &state); err != nil {
		t.Fatal(err)
	}
	if sessionID != testSessionID || erasureID != "" || state != "pending" {
		t.Fatalf("ambiguous create/retry state session=%q erasure=%q state=%q", sessionID, erasureID, state)
	}
	if len(provider.createKeys) != 1 || provider.createKeys[0] != job.IdempotencyKey ||
		provider.acceptedCreateCount != 1 || provider.finalizeCalls != 0 || len(provider.uploaded) != 0 ||
		len(provider.createRequests) != 1 || provider.createRequests[0].ContentTypeHint != "audio/wav" ||
		provider.createRequests[0].SourceKind != "file_upload" {
		t.Fatalf("erasure recovery did not replay the exact original create without uploading: %+v", provider.fakeProvider)
	}

	if _, err = pool.Exec(ctx, "UPDATE recording_provider_erasure_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1", erasureJobID); err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatalf("retry erasure request: %v", err)
	}
	if len(provider.requestKeys) != 2 || provider.requestKeys[0] != "ghif-erasure:"+job.ID ||
		provider.requestKeys[1] != provider.requestKeys[0] {
		t.Fatalf("erasure retries did not reuse one idempotency key: %v", provider.requestKeys)
	}
	if _, err = pool.Exec(ctx, "UPDATE recording_provider_erasure_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1", erasureJobID); err != nil {
		t.Fatal(err)
	}

	// A new worker instance represents a process restart after acceptance.
	restarted, err := NewErasureWorker(repository, provider, config)
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.RunOnce(ctx); err != nil {
		t.Fatalf("poll erasure after restart: %v", err)
	}
	var localState, endToEndState, providerState string
	if err = pool.QueryRow(ctx, `SELECT state,provider_local_state,provider_end_to_end_state,provider_state
		FROM recording_provider_erasure_jobs WHERE id=$1`, erasureJobID).
		Scan(&state, &localState, &endToEndState, &providerState); err != nil {
		t.Fatal(err)
	}
	if state != "completed" || localState != "completed" || endToEndState != "pending" || providerState != "pending" {
		t.Fatalf("local completion was conflated with provider completion: state=%s local=%s e2e=%s provider=%s",
			state, localState, endToEndState, providerState)
	}
	if provider.getCalls != 1 {
		t.Fatalf("restart should poll the saved erasure id once, got %d calls", provider.getCalls)
	}
}

func TestErasureLeaseRecoveryFencesPreviousWorker(t *testing.T) {
	ctx, pool := processingTestDB(t)
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	job, err := repository.Enqueue(ctx, recording.ID, recording.UserID, recording.DeviceID, DefaultWorkflowVersion, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET state='cancelled',attempts=1 WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	erasureJobID := insertProviderErasureJob(t, ctx, pool, recording.ID, job.ID)
	first, err := repository.ClaimNextErasure(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != erasureJobID {
		t.Fatalf("claimed erasure job %s, want %s", first.ID, erasureJobID)
	}
	if _, err = pool.Exec(ctx, "UPDATE recording_provider_erasure_jobs SET lease_until=now()-interval '1 second' WHERE id=$1", erasureJobID); err != nil {
		t.Fatal(err)
	}
	second, err := repository.ClaimNextErasure(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if second.LeaseToken == first.LeaseToken || second.Attempts != first.Attempts+1 {
		t.Fatalf("expired lease was not fenced: first=%+v second=%+v", first, second)
	}
	if err = repository.SaveErasureSession(ctx, erasureJobID, first.LeaseToken, testSessionID); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale worker update=%v, want lease lost", err)
	}
	if err = repository.SaveErasureSession(ctx, erasureJobID, second.LeaseToken, testSessionID); err != nil {
		t.Fatalf("current lease update failed: %v", err)
	}
}

func TestErasureWorkerKeepsMissingScopePendingAndRecoversAfterOperatorFix(t *testing.T) {
	ctx, pool := processingTestDB(t)
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	job, err := repository.Enqueue(ctx, recording.ID, recording.UserID, recording.DeviceID, DefaultWorkflowVersion, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET state='cancelled',attempts=1 WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	erasureJobID := insertProviderErasureJob(t, ctx, pool, recording.ID, job.ID)
	if _, err = pool.Exec(ctx, "UPDATE recording_provider_erasure_jobs SET provider_session_id=$2 WHERE id=$1", erasureJobID, testSessionID); err != nil {
		t.Fatal(err)
	}
	provider := &fakeErasureProvider{requestForbidden: 1}
	worker, err := NewErasureWorker(repository, provider, ErasureWorkerConfig{
		LeaseDuration: time.Minute, PollInterval: time.Millisecond,
		Retry: RetryPolicy{BaseDelay: time.Millisecond, MaxDelay: time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatalf("missing operator scope should be durably scheduled for retry: %v", err)
	}
	var state, errorCode string
	if err = pool.QueryRow(ctx, "SELECT state,COALESCE(last_error_code,'') FROM recording_provider_erasure_jobs WHERE id=$1", erasureJobID).
		Scan(&state, &errorCode); err != nil {
		t.Fatal(err)
	}
	if state != "pending" || errorCode == "" {
		t.Fatalf("missing scope was not retained as a pending deletion: state=%s error=%q", state, errorCode)
	}
	if _, err = pool.Exec(ctx, "UPDATE recording_provider_erasure_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1", erasureJobID); err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatalf("erasure did not recover after the operator scope was corrected: %v", err)
	}
	if provider.requestCalls != 2 || provider.requestKeys[0] != provider.requestKeys[1] {
		t.Fatalf("operator retry did not reuse the original idempotency key: %v", provider.requestKeys)
	}
	if err = pool.QueryRow(ctx, "SELECT state,COALESCE(last_error_code,'') FROM recording_provider_erasure_jobs WHERE id=$1", erasureJobID).
		Scan(&state, &errorCode); err != nil {
		t.Fatal(err)
	}
	if state != "pending" || errorCode != "" {
		t.Fatalf("successful provider acceptance did not clear the scope failure: state=%s error=%q", state, errorCode)
	}
}
