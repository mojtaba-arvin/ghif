package processing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

type fakeProvider struct {
	uploaded                []byte
	status                  Status
	createKeys              []string
	acceptedSessions        map[string]Session
	acceptedCreateCount     int
	ambiguousCreateFailures int
	uploadFailures          int
	resultCalls             int
	cancelCalls             int
	finalizeCalls           int
	beforeUpload            func() error
	resultPages             map[int]TranscriptResult
}

func (p *fakeProvider) Create(_ context.Context, request CreateRequest, idempotencyKey string) (Session, error) {
	p.createKeys = append(p.createKeys, idempotencyKey)
	if p.acceptedSessions == nil {
		p.acceptedSessions = make(map[string]Session)
	}
	session, ok := p.acceptedSessions[idempotencyKey]
	if !ok {
		session = Session{
			ID: "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01", State: "created", UploadURL: "mock://upload",
			ExpectedSizeBytes: request.ExpectedSizeBytes, ExpectedSHA256: request.ExpectedSHA256,
		}
		p.acceptedSessions[idempotencyKey] = session
		p.acceptedCreateCount++
	}
	if p.ambiguousCreateFailures > 0 {
		p.ambiguousCreateFailures--
		return Session{}, &ProviderError{Retryable: true, Code: "provider_network_error"}
	}
	return session, nil
}

func (p *fakeProvider) Upload(_ context.Context, _ Session, body io.Reader, size int64) error {
	if p.uploadFailures > 0 {
		p.uploadFailures--
		return &ProviderError{Retryable: true, Code: "temporary_upload"}
	}
	if p.beforeUpload != nil {
		if err := p.beforeUpload(); err != nil {
			return err
		}
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return io.ErrUnexpectedEOF
	}
	p.uploaded = data
	return nil
}

func (p *fakeProvider) Finalize(_ context.Context, session Session) (AcceptedJob, error) {
	p.finalizeCalls++
	return AcceptedJob{SessionID: session.ID, JobID: "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10", State: "pending"}, nil
}

func (p *fakeProvider) Status(context.Context, string) (Status, error) {
	return p.status, nil
}

func (p *fakeProvider) Cancel(context.Context, string) error {
	p.cancelCalls++
	return nil
}

func (p *fakeProvider) GetResult(_ context.Context, sessionID, transcriptID string, revision, limit, offset int) (IngestionResult, error) {
	p.resultCalls++
	if transcriptID != "" && (transcriptID != "cccccccc-cccc-4ccc-8ccc-cccccccccccc" || revision != 1) {
		return IngestionResult{}, ErrInvalidProviderResponse
	}
	if page, ok := p.resultPages[offset]; ok {
		return IngestionResult{SessionID: sessionID, State: "completed", Result: &page}, nil
	}
	sum := sha256.Sum256(p.uploaded)
	return IngestionResult{
		SessionID: sessionID,
		State:     "completed",
		Result: &TranscriptResult{
			SchemaVersion: "1.0.0", TranscriptID: "cccccccc-cccc-4ccc-8ccc-cccccccccccc",
			Revision: 1, AssetID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
			Language: "fa-IR", Text: "", Provider: "fixture-provider", Model: "fixture-model",
			AudioSHA256: hex.EncodeToString(sum[:]), GeneratedAt: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC),
			Speakers: []TranscriptSpeaker{}, Segments: []TranscriptSegment{},
			TotalSegments: 0, Offset: offset, Limit: limit,
		},
	}, nil
}

type fakeMediaSource struct {
	data []byte
}

type fakeVerifiedReader struct {
	reader   *bytes.Reader
	verified bool
}

func (r *fakeVerifiedReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	if err == io.EOF {
		r.verified = true
	}
	return n, err
}
func (r *fakeVerifiedReader) Close() error   { return nil }
func (r *fakeVerifiedReader) Verified() bool { return r.verified }

func (s fakeMediaSource) OpenVerified(context.Context, string, string, string) (VerifiedMedia, error) {
	sum := sha256.Sum256(s.data)
	return VerifiedMedia{
		Body: &fakeVerifiedReader{reader: bytes.NewReader(s.data)}, Size: int64(len(s.data)),
		SHA256: hex.EncodeToString(sum[:]), ContentType: "audio/wav",
	}, nil
}

func TestWorkerDispatchesOnlyVerifiedBytesAndPollsProviderCompletion(t *testing.T) {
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
	audio := []byte("only-verified-audio")
	provider := &fakeProvider{}
	worker, err := NewWorker(repository, provider, fakeMediaSource{data: audio}, WorkerConfig{
		LeaseDuration: time.Minute,
		PollInterval:  time.Second,
		Retry:         RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(provider.uploaded, audio) {
		t.Fatal("worker did not stream the verified media bytes")
	}
	var state, providerSession string
	if err = pool.QueryRow(ctx, "SELECT state,provider_session_id::text FROM processing_jobs WHERE id=$1", job.ID).Scan(&state, &providerSession); err != nil {
		t.Fatal(err)
	}
	if state != "processing" || providerSession == "" {
		t.Fatalf("dispatch did not enter processing: state=%s session=%s", state, providerSession)
	}
	provider.status = Status{SessionID: providerSession, State: "completed"}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", job.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "succeeded" {
		t.Fatalf("provider completion mapped to %s", state)
	}
	result, err := repository.GetRecordingResult(ctx, recording.ID, recording.UserID, recording.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != "completed" || result.SHA256 == "" || result.Result == nil ||
		result.Result.Language != "fa-IR" || result.Result.Text != "" || len(result.Result.Segments) != 0 {
		t.Fatalf("completed public transcript projection was not persisted: %+v", result)
	}
	other := insertProcessingRecording(t, ctx, pool, "accepted")
	if _, err = repository.GetRecordingResult(ctx, recording.ID, other.UserID, other.DeviceID); !errors.Is(err, ErrRecordingNotFound) {
		t.Fatalf("cross-user result access=%v, want not found", err)
	}
	var accessEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_result_access_events WHERE recording_id=$1", recording.ID).Scan(&accessEvents); err != nil {
		t.Fatal(err)
	}
	if accessEvents != 1 {
		t.Fatalf("result access audit rows=%d, want 1", accessEvents)
	}

	if _, err = pool.Exec(ctx, `UPDATE processing_results
		SET result_json=jsonb_set(result_json, '{text}', '"tampered"'::jsonb)
		WHERE recording_id=$1`, recording.ID); err == nil {
		t.Fatal("persisted result revision was mutable")
	}
	if _, err = repository.GetRecordingResult(ctx, recording.ID, recording.UserID, recording.DeviceID); err != nil {
		t.Fatalf("result integrity failed after rejected mutation: %v", err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_result_access_events WHERE recording_id=$1", recording.ID).Scan(&accessEvents); err != nil {
		t.Fatal(err)
	}
	if accessEvents != 2 {
		t.Fatalf("result access audit rows=%d, want 2 successful reads", accessEvents)
	}
}

func TestWorkerRetryReusesProviderIdempotencyKeyAfterRestart(t *testing.T) {
	ctx, pool := processingTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	job, err := recording.enqueue(repository, ctx, "speech-v1", 2)
	if err != nil {
		t.Fatal(err)
	}
	audio := []byte("verified-audio-after-restart")
	provider := &fakeProvider{
		uploadFailures: 1,
		status:         Status{SessionID: "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01", State: "receiving"},
	}
	worker, err := NewWorker(repository, provider, fakeMediaSource{data: audio}, WorkerConfig{
		LeaseDuration: time.Minute,
		PollInterval:  time.Second,
		Retry:         RetryPolicy{BaseDelay: time.Millisecond, MaxDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", job.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "retryable_failure" {
		t.Fatalf("first dispatch state=%s", state)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_outbox SET available_at=now()-interval '1 second' WHERE job_id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(provider.createKeys) != 2 || provider.createKeys[0] != job.IdempotencyKey ||
		provider.createKeys[1] != job.IdempotencyKey {
		t.Fatalf("provider idempotency key changed across retry: %v", provider.createKeys)
	}
	if !bytes.Equal(provider.uploaded, audio) {
		t.Fatal("retry did not upload verified media bytes")
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", job.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "processing" {
		t.Fatalf("recovered dispatch state=%s", state)
	}
}


func TestWorkerReconcilesAmbiguousProviderCreateAfterRestart(t *testing.T) {
	ctx, pool := processingTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	job, err := recording.enqueue(repository, ctx, "speech-v1", 2)
	if err != nil {
		t.Fatal(err)
	}
	audio := []byte("verified-audio-after-ambiguous-create")
	provider := &fakeProvider{
		ambiguousCreateFailures: 1,
		status:                  Status{SessionID: "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01", State: "receiving"},
	}
	workerConfig := WorkerConfig{
		LeaseDuration: time.Minute,
		PollInterval:  time.Second,
		Retry:         RetryPolicy{BaseDelay: time.Millisecond, MaxDelay: time.Minute},
	}
	firstWorker, err := NewWorker(repository, provider, fakeMediaSource{data: audio}, workerConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = firstWorker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", job.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "retryable_failure" {
		t.Fatalf("ambiguous create state=%s, want retryable_failure", state)
	}
	if provider.acceptedCreateCount != 1 || len(provider.acceptedSessions) != 1 {
		t.Fatalf("provider accepted creates=%d sessions=%d, want exactly one", provider.acceptedCreateCount, len(provider.acceptedSessions))
	}
	if len(provider.createKeys) != 1 || provider.createKeys[0] != job.IdempotencyKey {
		t.Fatalf("first create key=%v, want stable job key %q", provider.createKeys, job.IdempotencyKey)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_outbox SET available_at=now()-interval '1 second' WHERE job_id=$1", job.ID); err != nil {
		t.Fatal(err)
	}

	// A new worker instance models a process restart after the provider accepted
	// the create request but the response was lost before GHif could persist it.
	restartedWorker, err := NewWorker(repository, provider, fakeMediaSource{data: audio}, workerConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = restartedWorker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(provider.createKeys) != 2 || provider.createKeys[0] != job.IdempotencyKey ||
		provider.createKeys[1] != job.IdempotencyKey {
		t.Fatalf("provider idempotency key changed across ambiguous-create retry: %v", provider.createKeys)
	}
	if provider.acceptedCreateCount != 1 || len(provider.acceptedSessions) != 1 {
		t.Fatalf("ambiguous retry created duplicates: accepted=%d sessions=%d", provider.acceptedCreateCount, len(provider.acceptedSessions))
	}
	if !bytes.Equal(provider.uploaded, audio) {
		t.Fatal("recovered worker did not upload verified media bytes")
	}
	if provider.finalizeCalls != 1 {
		t.Fatalf("finalize calls=%d, want 1", provider.finalizeCalls)
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", job.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "processing" {
		t.Fatalf("recovered ambiguous-create state=%s, want processing", state)
	}
	var providerSession string
	if err = pool.QueryRow(ctx, "SELECT provider_session_id::text FROM processing_jobs WHERE id=$1", job.ID).Scan(&providerSession); err != nil {
		t.Fatal(err)
	}
	if providerSession != "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01" {
		t.Fatalf("reconciled provider session=%s", providerSession)
	}
}

func TestWorkerFetchesAndPersistsEveryTranscriptPage(t *testing.T) {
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
	audio := []byte("verified-audio-for-paged-transcript")
	sum := sha256.Sum256(audio)
	audioSHA := hex.EncodeToString(sum[:])
	transcriptID := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	assetID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	generated := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	all := make([]TranscriptSegment, 101)
	for i := range all {
		all[i] = TranscriptSegment{
			SegmentID: fmt.Sprintf("00000000-0000-4000-8000-%012x", i+1),
			StartMS:   int64(i * 1000), EndMS: int64(i*1000 + 500),
			Text: fmt.Sprintf("segment-%03d", i), Words: []TranscriptWord{},
		}
	}
	firstNext := 100
	base := TranscriptResult{
		SchemaVersion: "1.0.0", TranscriptID: transcriptID, Revision: 1, AssetID: assetID,
		Language: "fa-IR", Text: "all 101 segments", Provider: "fixture-provider",
		Model: "fixture-model", AudioSHA256: audioSHA, GeneratedAt: generated,
		Speakers: []TranscriptSpeaker{}, TotalSegments: len(all), Limit: 100,
	}
	first := base
	first.Offset = 0
	first.Segments = append([]TranscriptSegment{}, all[:100]...)
	first.NextOffset = &firstNext
	second := base
	second.Offset = 100
	second.Segments = append([]TranscriptSegment{}, all[100:]...)
	provider := &fakeProvider{resultPages: map[int]TranscriptResult{0: first, 100: second}}
	worker, err := NewWorker(repository, provider, fakeMediaSource{data: audio}, WorkerConfig{
		LeaseDuration: time.Minute, PollInterval: time.Second,
		Retry: RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	provider.status = Status{SessionID: "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01", State: "completed"}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", job.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "succeeded" || provider.resultCalls != 2 {
		t.Fatalf("paged result was not fully persisted: state=%s calls=%d", state, provider.resultCalls)
	}
	stored, err := repository.GetRecordingResult(ctx, recording.ID, recording.UserID, recording.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Result == nil || len(stored.Result.Segments) != 101 {
		segments := 0
		if stored.Result != nil {
			segments = len(stored.Result.Segments)
		}
		t.Fatalf("persisted transcript lost pages in the public projection: segments=%d", segments)
	}
	var originalHash string
	if err = pool.QueryRow(ctx, "SELECT result_sha256 FROM processing_results WHERE job_id=$1", job.ID).Scan(&originalHash); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_results SET result_sha256=repeat('0',64) WHERE job_id=$1", job.ID); err == nil {
		t.Fatal("persisted result revision was mutable")
	}
	var unchangedHash string
	if err = pool.QueryRow(ctx, "SELECT result_sha256 FROM processing_results WHERE job_id=$1", job.ID).Scan(&unchangedHash); err != nil {
		t.Fatal(err)
	}
	if unchangedHash != originalHash {
		t.Fatalf("immutable result hash changed: before=%s after=%s", originalHash, unchangedHash)
	}
	if _, err = repository.GetRecordingResult(ctx, recording.ID, recording.UserID, recording.DeviceID); err != nil {
		t.Fatalf("result integrity failed after rejected update: %v", err)
	}
}

func TestWorkerDeletionRacePersistsLateProviderSessionAndStopsUpload(t *testing.T) {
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

	requestID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	refID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO account_deletion_requests(id,user_id,receipt_hash,state)
		VALUES($1,$2,$3,'provider_pending')`, requestID, recording.UserID, bytes.Repeat([]byte{0x71}, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO account_deletion_provider_refs(id,request_id,processing_job_id)
		VALUES($1,$2,$3)`, refID, requestID, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE processing_jobs SET state='cancelled',lease_token=NULL,lease_until=NULL,
		completed_at=now() WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE processing_outbox SET state='completed',lease_token=NULL,lease_until=NULL
		WHERE job_id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}

	provider := &fakeProvider{}
	worker, err := NewWorker(repository, provider, fakeMediaSource{data: []byte("verified-audio")}, WorkerConfig{
		LeaseDuration: time.Minute,
		PollInterval:  time.Second,
		Retry:         RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.dispatch(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	if len(provider.uploaded) != 0 {
		t.Fatal("worker uploaded audio after account deletion fenced the job")
	}
	if provider.cancelCalls != 1 {
		t.Fatalf("provider cancellation calls=%d, want 1", provider.cancelCalls)
	}
	var providerSession *string
	var refState string
	if err = pool.QueryRow(ctx, `SELECT provider_session_id::text,state
		FROM account_deletion_provider_refs WHERE id=$1`, refID).Scan(&providerSession, &refState); err != nil {
		t.Fatal(err)
	}
	if providerSession == nil || *providerSession != "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01" || refState != "pending" {
		t.Fatalf("late provider reference was not retained: session=%v state=%s", providerSession, refState)
	}
}

func TestWorkerStopsStreamingWhenRecordingDeletionWinsDuringUpload(t *testing.T) {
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

	provider := &fakeProvider{}
	provider.beforeUpload = func() error {
		requestID, idErr := newUUID()
		if idErr != nil {
			return idErr
		}
		refID, idErr := newUUID()
		if idErr != nil {
			return idErr
		}
		if _, idErr = pool.Exec(ctx, `INSERT INTO account_deletion_requests(id,user_id,receipt_hash,state)
			VALUES($1,$2,$3,'local_cleanup_pending')`, requestID, recording.UserID, bytes.Repeat([]byte{0x73}, 32)); idErr != nil {
			return idErr
		}
		if _, idErr = pool.Exec(ctx, `INSERT INTO account_deletion_provider_refs(
			id,request_id,provider_session_id,processing_job_id
		) VALUES($1,$2,$3,$4)`, refID, requestID, "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01", job.ID); idErr != nil {
			return idErr
		}
		if _, idErr = pool.Exec(ctx, "UPDATE recordings SET status='deletion_pending' WHERE id=$1", recording.ID); idErr != nil {
			return idErr
		}
		if _, idErr = pool.Exec(ctx, `UPDATE processing_jobs SET state='cancelled',lease_token=NULL,lease_until=NULL
			WHERE id=$1`, job.ID); idErr != nil {
			return idErr
		}
		_, idErr = pool.Exec(ctx, `UPDATE processing_outbox SET state='completed',lease_token=NULL,lease_until=NULL
			WHERE job_id=$1`, job.ID)
		return idErr
	}
	worker, err := NewWorker(repository, provider, fakeMediaSource{data: []byte("verified-audio")}, WorkerConfig{
		LeaseDuration: time.Minute,
		PollInterval:  time.Second,
		Retry:         RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.dispatch(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	if len(provider.uploaded) != 0 || provider.finalizeCalls != 0 || provider.cancelCalls != 1 {
		t.Fatalf("deletion did not stop provider work: uploaded=%d finalized=%d cancelled=%d",
			len(provider.uploaded), provider.finalizeCalls, provider.cancelCalls)
	}
	var refState string
	if err = pool.QueryRow(ctx, "SELECT state FROM account_deletion_provider_refs WHERE processing_job_id=$1", job.ID).Scan(&refState); err != nil {
		t.Fatal(err)
	}
	if refState != "pending" {
		t.Fatalf("provider erasure reference state=%s, want pending", refState)
	}
}

func TestWorkerPausesProviderSessionWithoutCancellationUnderLegalHold(t *testing.T) {
	ctx, pool := processingTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	holdID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO recording_retention_exceptions(
		id,recording_id,reason_code,reference_hash,created_by,expires_at
	) VALUES($1,$2,'legal_hold',$3,'operator-test',now()+interval '24 hours')`,
		holdID, recording.ID, hex.EncodeToString(bytes.Repeat([]byte{0x75}, 32))); err != nil {
		t.Fatal(err)
	}
	job, err := recording.enqueue(repository, ctx, "speech-v1", 3)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := repository.ClaimNext(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	provider := &fakeProvider{}
	provider.beforeUpload = func() error {
		requestID, idErr := newUUID()
		if idErr != nil {
			return idErr
		}
		refID, idErr := newUUID()
		if idErr != nil {
			return idErr
		}
		if _, idErr = pool.Exec(ctx, `INSERT INTO account_deletion_requests(id,user_id,receipt_hash,state)
			VALUES($1,$2,$3,'retention_exception')`, requestID, recording.UserID, bytes.Repeat([]byte{0x76}, 32)); idErr != nil {
			return idErr
		}
		if _, idErr = pool.Exec(ctx, `INSERT INTO account_deletion_provider_refs(
			id,request_id,provider_session_id,processing_job_id,state
		) VALUES($1,$2,'9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01',$3,'retention_exception')`, refID, requestID, job.ID); idErr != nil {
			return idErr
		}
		if _, idErr = pool.Exec(ctx, "UPDATE recordings SET status='deletion_pending' WHERE id=$1", recording.ID); idErr != nil {
			return idErr
		}
		if _, idErr = pool.Exec(ctx, `UPDATE processing_jobs SET state='cancelled',lease_token=NULL,lease_until=NULL
			WHERE id=$1`, job.ID); idErr != nil {
			return idErr
		}
		_, idErr = pool.Exec(ctx, `UPDATE processing_outbox SET state='completed',lease_token=NULL,lease_until=NULL
			WHERE job_id=$1`, job.ID)
		return idErr
	}
	worker, err := NewWorker(repository, provider, fakeMediaSource{data: []byte("verified-audio")}, WorkerConfig{
		LeaseDuration: time.Minute,
		PollInterval:  time.Second,
		Retry:         RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.dispatch(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	if len(provider.uploaded) != 0 || provider.finalizeCalls != 0 || provider.cancelCalls != 0 {
		t.Fatalf("legal hold must pause, not erase, provider data: uploaded=%d finalized=%d cancelled=%d",
			len(provider.uploaded), provider.finalizeCalls, provider.cancelCalls)
	}
	var refState string
	if err = pool.QueryRow(ctx, "SELECT state FROM account_deletion_provider_refs WHERE processing_job_id=$1", job.ID).Scan(&refState); err != nil {
		t.Fatal(err)
	}
	if refState != "retention_exception" {
		t.Fatalf("provider reference state=%s, want retention_exception", refState)
	}
}
