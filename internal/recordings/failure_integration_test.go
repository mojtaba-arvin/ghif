package recordings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

func createSyntheticSession(t *testing.T, service *Service, owner testPrincipal, key string, audio []byte) (Session, string) {
	t.Helper()
	sum := sha256.Sum256(audio)
	fullHash := hex.EncodeToString(sum[:])
	session, err := service.CreateSession(context.Background(), owner.userID, owner.deviceID, key,
		CreateRequest{ContentType: "audio/wav", ExpectedSize: int64(len(audio)), ExpectedSHA256: fullHash, DurationMS: 1})
	if err != nil {
		t.Fatal(err)
	}
	return session, fullHash
}

func TestStorageUnavailableAndPartialWritesNeverFinalize(t *testing.T) {
	service, _, _, _, owner, _, ctx := newRecordingIntegration(t)
	fake := newFakeStore()
	service.store = fake
	audio := syntheticWAV()
	session, _ := createSyntheticSession(t, service, owner, "fake-store-failure-key-01", audio)
	part := audio[:16]
	partSum := sha256.Sum256(part)
	partHash := hex.EncodeToString(partSum[:])

	fake.failPut = true
	if _, err := service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, 1, bytes.NewReader(part), int64(len(part)), partHash); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("injected MinIO/storage outage = %v, want storage unavailable", err)
	}
	if _, err := service.Finalize(ctx, owner.userID, owner.deviceID, session.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("finalize after storage outage = %v, want conflict", err)
	}
	fake.failPut = false
	fake.partialPut = true
	if _, err := service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, 1, bytes.NewReader(part), int64(len(part)), partHash); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("injected partial object write = %v, want storage unavailable", err)
	}
	fake.partialPut = false
	if _, err := service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, 1, bytes.NewReader(part), int64(len(part)), partHash); err != nil {
		t.Fatalf("retry after storage recovery: %v", err)
	}
	for partNumber, start := range []int{16, 32, 48} {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		part = audio[start:end]
		partSum = sha256.Sum256(part)
		if _, err := service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, partNumber+2, bytes.NewReader(part), int64(len(part)), hex.EncodeToString(partSum[:])); err != nil {
			t.Fatal(err)
		}
	}
	recording, err := service.Finalize(ctx, owner.userID, owner.deviceID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if recording.Status != "uploaded" {
		t.Fatalf("recording status=%s after recovery, want uploaded", recording.Status)
	}
	for i := 0; i < 10; i++ {
		_ = service.ProcessCleanup(ctx)
	}
	fake.mu.Lock()
	objectCount := len(fake.objects)
	fake.mu.Unlock()
	if objectCount != 1 {
		t.Fatalf("partial/staging objects were not cleaned; fake object count=%d, want final object only", objectCount)
	}
}

func TestTruncatedPartCannotBeFinalized(t *testing.T) {
	service, _, _, _, owner, _, ctx := newRecordingIntegration(t)
	service.store = newFakeStore()
	audio := syntheticWAV()
	session, _ := createSyntheticSession(t, service, owner, "truncated-upload-key-0001", audio)
	part := audio[:8]
	sum := sha256.Sum256(audio[:16])
	if _, err := service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, 1, bytes.NewReader(part), 16, hex.EncodeToString(sum[:])); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("truncated first part = %v, want invalid input", err)
	}
	if _, err := service.Finalize(ctx, owner.userID, owner.deviceID, session.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("finalize truncated upload = %v, want conflict", err)
	}
	got, err := service.GetRecording(ctx, session.RecordingID, owner.userID, owner.deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status == "uploaded" {
		t.Fatal("truncated upload was marked uploaded")
	}
}

func TestConcurrentIdempotencyAndDuplicateFinalize(t *testing.T) {
	service, _, _, pool, owner, _, ctx := newRecordingIntegration(t)
	service.store = newFakeStore()
	audio := syntheticWAV()
	sum := sha256.Sum256(audio)
	request := CreateRequest{ContentType: "audio/wav", ExpectedSize: int64(len(audio)), ExpectedSHA256: hex.EncodeToString(sum[:]), DurationMS: 1}
	const key = "concurrent-idempotency-key-01"
	var wait sync.WaitGroup
	sessions := make([]Session, 2)
	errs := make([]error, 2)
	for i := range sessions {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			sessions[index], errs[index] = service.CreateSession(ctx, owner.userID, owner.deviceID, key, request)
		}(i)
	}
	wait.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent idempotent create: %v", err)
		}
	}
	if sessions[0].ID != sessions[1].ID {
		t.Fatalf("concurrent idempotency created two sessions: %s != %s", sessions[0].ID, sessions[1].ID)
	}

	part := audio[:16]
	partSum := sha256.Sum256(part)
	partHash := hex.EncodeToString(partSum[:])
	partResults := make([]PartReceipt, 2)
	partErrors := make([]error, 2)
	for i := range partErrors {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			partResults[index], partErrors[index] = service.UploadPart(ctx, owner.userID, owner.deviceID, sessions[0].ID, 1,
				bytes.NewReader(part), int64(len(part)), partHash)
		}(i)
	}
	wait.Wait()
	for _, err := range partErrors {
		if err != nil {
			t.Fatalf("concurrent identical part upload: %v", err)
		}
	}
	if partResults[0].PartNumber != partResults[1].PartNumber ||
		partResults[0].Size != partResults[1].Size ||
		partResults[0].SHA256 != partResults[1].SHA256 ||
		partResults[0].Status != partResults[1].Status {
		t.Fatalf("concurrent identical part results differ: first=%+v second=%+v", partResults[0], partResults[1])
	}
	for partNumber, start := range []int{16, 32, 48} {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		chunk := audio[start:end]
		chunkSum := sha256.Sum256(chunk)
		if _, err := service.UploadPart(ctx, owner.userID, owner.deviceID, sessions[0].ID, partNumber+2,
			bytes.NewReader(chunk), int64(len(chunk)), hex.EncodeToString(chunkSum[:])); err != nil {
			t.Fatal(err)
		}
	}
	finalResults := make([]Recording, 2)
	finalErrors := make([]error, 2)
	for i := range finalResults {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			finalResults[index], finalErrors[index] = service.Finalize(ctx, owner.userID, owner.deviceID, sessions[0].ID)
		}(i)
	}
	wait.Wait()
	for _, err := range finalErrors {
		if err != nil {
			t.Fatalf("concurrent finalize retry: %v", err)
		}
	}
	if finalResults[0].ID != finalResults[1].ID ||
		(finalResults[0].Status != "finalizing" && finalResults[0].Status != "uploaded") ||
		(finalResults[1].Status != "finalizing" && finalResults[1].Status != "uploaded") {
		t.Fatalf("concurrent finalize changed resource state: first=%+v second=%+v", finalResults[0], finalResults[1])
	}
	first, err := service.Finalize(ctx, owner.userID, owner.deviceID, sessions[0].ID)
	if err != nil || first.Status != "uploaded" {
		t.Fatalf("finalize retry did not converge to uploaded: recording=%+v err=%v", first, err)
	}
	var recordingCount, objectCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recordings WHERE id=$1", first.ID).Scan(&recordingCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM storage_objects WHERE object_key=(SELECT object_key FROM recordings WHERE id=$1)", first.ID).Scan(&objectCount); err != nil {
		t.Fatal(err)
	}
	if recordingCount != 1 || objectCount != 1 {
		t.Fatalf("duplicate finalize metadata counts: recordings=%d storage_objects=%d", recordingCount, objectCount)
	}
}

type injectedReadTimeout struct{}

func (injectedReadTimeout) Error() string   { return "injected request body read timeout" }
func (injectedReadTimeout) Timeout() bool   { return true }
func (injectedReadTimeout) Temporary() bool { return true }

type timeoutAfterPrefixReader struct {
	prefix []byte
	sent   bool
}

func (r *timeoutAfterPrefixReader) Read(buffer []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(buffer, r.prefix), nil
	}
	return 0, injectedReadTimeout{}
}

func TestComposeUploadPartSlowBodyTimeoutAndCleanup(t *testing.T) {
	suffix, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET") + "-" + strings.ReplaceAll(suffix, "-", "")[:8]
	service, _, store, pool, owner, _, ctx, _ := newRecordingIntegrationWithAuthForBucket(t, bucket, true)
	service.limits.PartBytes = 32
	audio := syntheticWAV()
	session, _ := createSyntheticSession(t, service, owner, "slow-upload-timeout-key-0001", audio)
	part := audio[:32]
	partDigest := sha256.Sum256(part)
	reader := &timeoutAfterPrefixReader{prefix: part[:16]}
	if _, err := service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, 1, reader,
		int64(len(part)), hex.EncodeToString(partDigest[:])); !errors.Is(err, ErrRequestTimeout) {
		t.Fatalf("slow upload body error=%v, want ErrRequestTimeout", err)
	}
	var partStatus, objectKey string
	if err := pool.QueryRow(ctx, "SELECT status,object_key FROM upload_parts WHERE session_id=$1 AND part_number=1", session.ID).
		Scan(&partStatus, &objectKey); err != nil {
		t.Fatal(err)
	}
	if partStatus != "failed" {
		t.Fatalf("timed-out part status=%q, want failed", partStatus)
	}
	var cleanupCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE part_id=(SELECT id FROM upload_parts WHERE session_id=$1 AND part_number=1)", session.ID).Scan(&cleanupCount); err != nil {
		t.Fatal(err)
	}
	if cleanupCount != 1 {
		t.Fatalf("timed-out upload cleanup jobs=%d, want one durable cleanup job", cleanupCount)
	}
	if err := service.ProcessCleanup(ctx); err != nil {
		t.Fatalf("process cleanup after timed-out upload: %v", err)
	}
	if _, err := store.Head(ctx, objectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
		t.Fatalf("timed-out staging object remains after cleanup: %v", err)
	}
}
