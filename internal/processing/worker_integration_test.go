package processing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"
	"time"
)

type fakeProvider struct {
	uploaded []byte
	status   Status
}

func (p *fakeProvider) Create(_ context.Context, request CreateRequest, _ string) (Session, error) {
	return Session{
		ID: "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01", State: "created", UploadURL: "mock://upload",
		ExpectedSizeBytes: request.ExpectedSizeBytes, ExpectedSHA256: request.ExpectedSHA256,
	}, nil
}

func (p *fakeProvider) Upload(_ context.Context, _ Session, body io.Reader, size int64) error {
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
	return AcceptedJob{SessionID: session.ID, JobID: "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10", State: "pending"}, nil
}

func (p *fakeProvider) Status(context.Context, string) (Status, error) {
	return p.status, nil
}

func (p *fakeProvider) Cancel(context.Context, string) error {
	return nil
}

type fakeMediaSource struct {
	data []byte
}

func (s fakeMediaSource) OpenVerified(context.Context, string, string, string) (VerifiedMedia, error) {
	sum := sha256.Sum256(s.data)
	return VerifiedMedia{
		Body: io.NopCloser(bytes.NewReader(s.data)), Size: int64(len(s.data)),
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
}
