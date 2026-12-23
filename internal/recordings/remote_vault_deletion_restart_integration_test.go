package recordings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

func TestComposeRemoteVaultDeletionProjectionSurvivesServiceRestart(t *testing.T) {
	suffix, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET") + "-" + strings.ReplaceAll(suffix, "-", "")[:8]
	recordingService, _, store, pool, owner, other, ctx, authService :=
		newRecordingIntegrationWithAuthForBucket(t, bucket, true)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)

	audio := syntheticWAV()
	audioHash := sha256.Sum256(audio)
	metadataKey, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`,
		"deletion-restart-metadata-"+strings.ReplaceAll(metadataKey, "-", ""))
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}

	durationMS := int64(1)
	sessionBody, err := json.Marshal(remoteVaultUploadCreateRequest{
		ExpectedSizeBytes: int64(len(audio)),
		ExpectedSHA256:    hex.EncodeToString(audioHash[:]),
		ContentTypeHint:   "audio/wav",
		DurationMS:        &durationMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	sessionKey, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, string(sessionBody),
		"deletion-restart-session-"+strings.ReplaceAll(sessionKey, "-", ""))
	if created.Code != http.StatusCreated {
		t.Fatalf("upload session create status=%d body=%s", created.Code, created.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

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
			t.Fatalf("upload part %d status=%d body=%s", partNumber, response.Code, response.Body.String())
		}
	}

	if _, err = recordingService.Finalize(ctx, owner.userID, owner.deviceID, session.UploadID); err != nil {
		t.Fatalf("finalize recording before deletion: %v", err)
	}
	// Finalization queues staging-part cleanup. Drain it first so the crash
	// below targets the recording's source object deletion, not a part object.
	if err = recordingService.ProcessCleanupForRecording(ctx, recording.RecordingID); err != nil {
		t.Fatalf("cleanup finalized upload parts: %v", err)
	}
	var objectKey string
	if err = pool.QueryRow(ctx, "SELECT object_key FROM recordings WHERE id=$1", recording.RecordingID).Scan(&objectKey); err != nil {
		t.Fatal(err)
	}
	if objectKey == "" {
		t.Fatal("finalized recording has no durable object key")
	}

	deleted := remoteVaultRecordingRequest(t, handler, http.MethodDelete,
		"/v1/recordings/"+recording.RecordingID, owner, "", "")
	if deleted.Code != http.StatusAccepted {
		t.Fatalf("recording delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	// Crash the cleanup worker after MinIO has deleted the object but before
	// PostgreSQL records the cleanup job as succeeded.
	runCrashChildOperation(t, "cleanup_recording", bucket, owner.userID, owner.deviceID, recording.RecordingID, "",
		"after_cleanup_object_delete")
	if _, err = store.Head(ctx, objectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
		t.Fatalf("source object after interrupted cleanup: %v", err)
	}
	var cleanupJobID, cleanupState string
	if err = pool.QueryRow(ctx, "SELECT id::text,state FROM recording_cleanup_jobs WHERE recording_id=$1 AND state<>'succeeded' ORDER BY created_at DESC LIMIT 1",
		recording.RecordingID).Scan(&cleanupJobID, &cleanupState); err != nil {
		t.Fatal(err)
	}
	if cleanupState != "running" {
		t.Fatalf("cleanup state after worker crash=%q, want running", cleanupState)
	}
	pendingAfterCrash := remoteVaultRecordingRequest(t, handler, http.MethodGet,
		"/v1/recording-deletions/"+recording.RecordingID, owner, "", "")
	if pendingAfterCrash.Code != http.StatusOK {
		t.Fatalf("deletion status after worker crash=%d body=%s", pendingAfterCrash.Code, pendingAfterCrash.Body.String())
	}
	var pendingProjection remoteVaultDeletionStatusResponse
	if err = json.Unmarshal(pendingAfterCrash.Body.Bytes(), &pendingProjection); err != nil {
		t.Fatal(err)
	}
	if pendingProjection.State != "pending" || pendingProjection.LocalCleanupRemaining != 1 ||
		pendingProjection.CompletedAt != nil {
		t.Fatalf("interrupted cleanup must remain pending: %+v", pendingProjection)
	}

	// A new service instance and PostgreSQL pool model an API/worker restart.
	// The deletion projection must be reconstructed from durable PostgreSQL
	// state; it must not depend on in-memory state from the original process.
	restartedPool, err := database.Open(ctx, os.Getenv("GHIF_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("open PostgreSQL after service restart: %v", err)
	}
	t.Cleanup(restartedPool.Close)
	restartedStore, err := objectstore.NewMinIOExistingBucket(ctx, objectstore.MinIOConfig{
		Endpoint:  os.Getenv("GHIF_TEST_S3_ENDPOINT"),
		AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"),
		Bucket:    bucket,
		Region:    "us-east-1",
	})
	if err != nil {
		t.Fatalf("reconnect to MinIO after service restart: %v", err)
	}
	restartedService, err := NewService(restartedPool, restartedStore, Limits{
		MaxBytes: 128, PartBytes: 16, MaxParts: 8, SessionTTL: time.Hour,
		Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatalf("recreate recording service after restart: %v", err)
	}
	restartedMetadataService := newTestMetadataService(t, restartedPool, time.Hour)
	restartedHandler := NewRemoteVaultRecordingHandlerWithUploads(restartedMetadataService, restartedService, authService)
	if _, err = restartedPool.Exec(ctx,
		"UPDATE recording_cleanup_jobs SET lease_until=now()-interval '1 second' WHERE id=$1", cleanupJobID); err != nil {
		t.Fatalf("expire interrupted cleanup lease after restart: %v", err)
	}
	if err = restartedService.ProcessCleanupForRecording(ctx, recording.RecordingID); err != nil {
		t.Fatalf("resume local cleanup after process restart: %v", err)
	}
	status := remoteVaultRecordingRequest(t, restartedHandler, http.MethodGet,
		"/v1/recording-deletions/"+recording.RecordingID, owner, "", "")
	if status.Code != http.StatusOK {
		t.Fatalf("deletion status after restart=%d body=%s", status.Code, status.Body.String())
	}
	var projected remoteVaultDeletionStatusResponse
	if err = json.Unmarshal(status.Body.Bytes(), &projected); err != nil {
		t.Fatal(err)
	}
	if projected.DeletionID != recording.RecordingID || projected.State != "completed" ||
		projected.CompletedAt == nil || projected.LocalCleanupRemaining != 0 ||
		projected.ProviderErasurePending != 0 {
		t.Fatalf("deletion projection was not reconstructed after restart: %+v", projected)
	}

	crossOwner := remoteVaultRecordingRequest(t, restartedHandler, http.MethodGet,
		"/v1/recording-deletions/"+recording.RecordingID, other, "", "")
	if crossOwner.Code != http.StatusNotFound {
		t.Fatalf("cross-owner deletion status after restart=%d body=%s, want 404",
			crossOwner.Code, crossOwner.Body.String())
	}
}
