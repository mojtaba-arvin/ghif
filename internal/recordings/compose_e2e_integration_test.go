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
