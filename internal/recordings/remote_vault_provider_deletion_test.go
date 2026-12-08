package recordings

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestRemoteVaultDeletionRemainsPendingForProviderCopy(t *testing.T) {
	metadataService, pool, owner, _, ctx, authService := newMetadataIntegration(t)
	store := newFakeStore()
	uploadService, err := NewService(pool, store, Limits{
		MaxBytes: 1024, PartBytes: 16, MaxParts: 64, SessionTTL: time.Hour,
		Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, uploadService, authService)

	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	data := syntheticWAV()
	objectKey := "recordings/final/" + recordingID
	if _, err = store.Put(ctx, objectKey, bytes.NewReader(data), int64(len(data)), "audio/wav",
		map[string]string{"sha256": digest(data)}); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',$4,$4,$5,$5,$6,now())`,
		recordingID, owner.userID, owner.deviceID, len(data), digest(data), objectKey); err != nil {
		t.Fatal(err)
	}
	jobID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	providerSessionID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO processing_jobs(
		id,recording_id,workflow_version,provider,state,attempts,max_attempts,next_attempt_at,idempotency_key,provider_session_id
	) VALUES($1,$2,'speech-v1','voxpipe','cancelled',1,3,now(),$3,$4)`,
		jobID, recordingID, "provider-delete-pending-"+jobID, providerSessionID); err != nil {
		t.Fatal(err)
	}

	deleted := remoteVaultRecordingRequest(t, handler, http.MethodDelete, "/v1/recordings/"+recordingID, owner, "", "")
	if deleted.Code != http.StatusAccepted {
		t.Fatalf("recording delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	if err = uploadService.ProcessCleanup(ctx); err != nil {
		t.Fatalf("process local cleanup: %v", err)
	}
	statusResponse := remoteVaultRecordingRequest(t, handler, http.MethodGet,
		"/v1/recording-deletions/"+recordingID, owner, "", "")
	if statusResponse.Code != http.StatusOK {
		t.Fatalf("provider-pending deletion status=%d body=%s", statusResponse.Code, statusResponse.Body.String())
	}
	var status remoteVaultDeletionStatusResponse
	if err = json.Unmarshal(statusResponse.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.State != "pending" || status.ProviderErasurePending != 1 ||
		status.LocalCleanupRemaining != 0 || status.CompletedAt != nil {
		t.Fatalf("provider copy must keep deletion pending after local cleanup: %+v", status)
	}
	var recordingState string
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&recordingState); err != nil {
		t.Fatal(err)
	}
	if recordingState != "deletion_pending" {
		t.Fatalf("recording state=%q, want deletion_pending while provider erasure is unverified", recordingState)
	}
}
