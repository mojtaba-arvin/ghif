package recordings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/processing"
)

type composeFakeProvider struct {
	uploaded []byte
}

func (p *composeFakeProvider) Create(_ context.Context, request processing.CreateRequest, _ string) (processing.Session, error) {
	return processing.Session{
		ID: "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01", State: "created", UploadURL: "mock://upload",
		ExpectedSizeBytes: request.ExpectedSizeBytes, ExpectedSHA256: request.ExpectedSHA256,
	}, nil
}

func (p *composeFakeProvider) Upload(_ context.Context, _ processing.Session, body io.Reader, size int64) error {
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

func (p *composeFakeProvider) Finalize(_ context.Context, session processing.Session) (processing.AcceptedJob, error) {
	return processing.AcceptedJob{
		SessionID: session.ID, JobID: "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10", State: "pending",
	}, nil
}

func (p *composeFakeProvider) Status(_ context.Context, sessionID string) (processing.Status, error) {
	return processing.Status{SessionID: sessionID, State: "completed"}, nil
}

func (p *composeFakeProvider) Cancel(context.Context, string) error { return nil }

func (p *composeFakeProvider) GetResult(_ context.Context, sessionID, _ string, _, limit, offset int) (processing.IngestionResult, error) {
	sum := sha256.Sum256(p.uploaded)
	return processing.IngestionResult{
		SessionID: sessionID,
		State:     "completed",
		Result: &processing.TranscriptResult{
			SchemaVersion: "1.0.0",
			TranscriptID:  "cccccccc-cccc-4ccc-8ccc-cccccccccccc",
			Revision:      1,
			AssetID:       "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
			Language:      "en-US",
			Text:          "compose e2e transcript",
			Provider:      "fixture-provider",
			Model:         "fixture-model",
			AudioSHA256:   hex.EncodeToString(sum[:]),
			GeneratedAt:   time.Now().UTC(),
			Speakers:      []processing.TranscriptSpeaker{},
			Segments:      []processing.TranscriptSegment{},
			TotalSegments: 0,
			Offset:        offset,
			Limit:         limit,
		},
	}, nil
}

// TestComposeProcessingEndToEnd runs against the disposable PostgreSQL and
// MinIO services started by compose.e2e.yaml. The HTTP handlers and worker
// use their production constructors; only the external VoxPipe provider is fake.
func TestComposeProcessingEndToEnd(t *testing.T) {
	_, recordingsAPI, store, pool, owner, other, ctx, authService := newRecordingIntegrationWithAuth(t)
	audio := syntheticWAV()
	audioHash := sha256.Sum256(audio)
	hash := hex.EncodeToString(audioHash[:])

	createBody, err := json.Marshal(CreateRequest{
		ContentType: "audio/wav", ExpectedSize: int64(len(audio)),
		ExpectedSHA256: hash, DurationMS: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	created := performRecordingRequest(recordingsAPI, http.MethodPost, "/v1/recordings/uploads",
		owner.token, createBody, map[string]string{"Idempotency-Key": "compose-e2e-upload-0001"})
	if created.Code != http.StatusCreated {
		t.Fatalf("create upload status=%d body=%s", created.Code, created.Body.String())
	}
	var session Session
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	for partNumber, start := range []int{0, 16, 32, 48} {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		part := audio[start:end]
		partHash := sha256.Sum256(part)
		response := performRecordingRequest(recordingsAPI, http.MethodPut,
			"/v1/recordings/uploads/"+session.ID+"/parts/"+strconv.Itoa(partNumber+1),
			owner.token, part, map[string]string{"X-Part-SHA256": hex.EncodeToString(partHash[:])})
		if response.Code != http.StatusOK {
			t.Fatalf("upload part %d status=%d body=%s", partNumber+1, response.Code, response.Body.String())
		}
	}
	finalized := performRecordingRequest(recordingsAPI, http.MethodPost,
		"/v1/recordings/uploads/"+session.ID+"/finalize", owner.token, nil, nil)
	if finalized.Code != http.StatusOK {
		t.Fatalf("finalize status=%d body=%s", finalized.Code, finalized.Body.String())
	}
	var recording Recording
	if err = json.Unmarshal(finalized.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	if recording.Status != "uploaded" || recording.SHA256 != hash {
		t.Fatalf("unexpected finalized recording: %+v", recording)
	}
	var jobs, outbox int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_jobs WHERE recording_id=$1", recording.ID).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_outbox o JOIN processing_jobs j ON j.id=o.job_id WHERE j.recording_id=$1", recording.ID).Scan(&outbox); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 || outbox != 1 {
		t.Fatalf("finalization created jobs=%d outbox=%d, want one each", jobs, outbox)
	}

	repository, err := processing.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	source, err := processing.NewVerifiedMediaSource(pool, store, 128)
	if err != nil {
		t.Fatal(err)
	}
	provider := &composeFakeProvider{}
	worker, err := processing.NewWorker(repository, provider, source, processing.WorkerConfig{
		LeaseDuration: time.Minute,
		PollInterval:  time.Second,
		Retry:         processing.RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(provider.uploaded, audio) {
		t.Fatal("fake provider did not receive the exact verified MinIO object bytes")
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET next_attempt_at=now()-interval '1 second' WHERE recording_id=$1", recording.ID); err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE recording_id=$1", recording.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "succeeded" {
		t.Fatalf("worker result state=%s, want succeeded", state)
	}

	resultsAPI := processing.NewHTTPHandler(repository, authService)
	result := performRecordingRequest(resultsAPI, http.MethodGet,
		"/v1/recordings/"+recording.ID+"/processing/result", owner.token, nil, nil)
	if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "compose e2e transcript") {
		t.Fatalf("authenticated result status=%d body=%s", result.Code, result.Body.String())
	}
	crossUser := performRecordingRequest(resultsAPI, http.MethodGet,
		"/v1/recordings/"+recording.ID+"/processing/result", other.token, nil, nil)
	if crossUser.Code != http.StatusNotFound {
		t.Fatalf("cross-user result status=%d, want 404", crossUser.Code)
	}
}

func TestComposeRemoteVaultPartTransferUsesMinIO(t *testing.T) {
	recordingService, _, _, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuth(t)
	metadataService, err := NewMetadataService(pool, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	audio := syntheticWAV()
	audioHash := sha256.Sum256(audio)
	durationMS := int64(1)

	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "remote-vault-compose-metadata-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var createdRecording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &createdRecording); err != nil {
		t.Fatal(err)
	}
	sessionBody, err := json.Marshal(remoteVaultUploadCreateRequest{
		ExpectedSizeBytes: int64(len(audio)),
		ExpectedSHA256:    hex.EncodeToString(audioHash[:]),
		ContentTypeHint:   "audio/wav",
		DurationMS:        &durationMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	createdSession := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+createdRecording.RecordingID+"/uploads", owner, string(sessionBody),
		"remote-vault-compose-session-0001")
	if createdSession.Code != http.StatusCreated {
		t.Fatalf("upload session create status=%d body=%s", createdSession.Code, createdSession.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(createdSession.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

	expectedParts := (len(audio) + 15) / 16
	for partNumber, start := 1, 0; start < len(audio); partNumber, start = partNumber+1, start+16 {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		part := audio[start:end]
		contentRange := "bytes " + strconv.Itoa(start) + "-" + strconv.Itoa(end-1) + "/" + strconv.Itoa(len(audio))
		response := remoteVaultPartRequest(t, handler, owner, session.UploadID, partNumber, part,
			contentRange, remoteVaultContentDigest(part), nil)
		if response.Code != http.StatusOK {
			t.Fatalf("Remote Vault part %d status=%d body=%s", partNumber, response.Code, response.Body.String())
		}
	}

	_, parts, err := recordingService.GetSession(ctx, owner.userID, owner.deviceID, session.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != expectedParts {
		t.Fatalf("stored part count=%d, want %d", len(parts), expectedParts)
	}
	for _, part := range parts {
		if part.Status != "stored" || part.ReceivedAt.IsZero() {
			t.Fatalf("part was not durably stored in MinIO: %+v", part)
		}
	}

	get := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/uploads/"+session.UploadID, owner, "", "")
	if get.Code != http.StatusOK {
		t.Fatalf("Remote Vault upload GET status=%d body=%s", get.Code, get.Body.String())
	}
	var projected remoteVaultUploadSessionResponse
	if err = json.Unmarshal(get.Body.Bytes(), &projected); err != nil {
		t.Fatal(err)
	}
	if len(projected.ReceivedParts) != expectedParts {
		t.Fatalf("Remote Vault received_parts=%d, want %d", len(projected.ReceivedParts), expectedParts)
	}

	// Reconstruct the service over the same durable PostgreSQL and MinIO dependencies.
	// A process restart must not lose the upload session or its staged part receipts.
	restartedService, err := NewService(pool, store, Limits{
		MaxBytes: 1024, PartBytes: 16, MaxParts: 64, SessionTTL: time.Hour,
		Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	recoveredSession, recoveredParts, err := restartedService.GetSession(ctx, owner.userID, owner.deviceID, session.UploadID)
	if err != nil {
		t.Fatalf("recover upload session after service restart: %v", err)
	}
	if recoveredSession.Status != "open" || len(recoveredParts) != expectedParts {
		t.Fatalf("recovered upload session state=%q parts=%d, want open/%d", recoveredSession.Status, len(recoveredParts), expectedParts)
	}
	for _, part := range recoveredParts {
		if part.Status != "stored" || part.ReceivedAt.IsZero() {
			t.Fatalf("recovered part receipt is not durable: %+v", part)
		}
	}
	finalizedAfterRestart, err := restartedService.Finalize(ctx, owner.userID, owner.deviceID, session.UploadID)
	if err != nil {
		t.Fatalf("finalize recovered upload after service restart: %v", err)
	}
	if finalizedAfterRestart.Status != "uploaded" || finalizedAfterRestart.SHA256 == nil || *finalizedAfterRestart.SHA256 != hex.EncodeToString(audioHash[:]) {
		t.Fatalf("recovered finalization did not verify the complete object: %+v", finalizedAfterRestart)
	}
}
