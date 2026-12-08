package recordings

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestRemoteVaultRecordingDeletionStatusAndReplay(t *testing.T) {
	metadataService, pool, owner, other, ctx, authService := newMetadataIntegration(t)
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
	_, err = pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',$4,$4,$5,$5,$6,now())`,
		recordingID, owner.userID, owner.deviceID, len(data), digest(data), objectKey)
	if err != nil {
		t.Fatal(err)
	}

	deleted := remoteVaultRecordingRequest(t, handler, http.MethodDelete, "/v1/recordings/"+recordingID, owner, "", "")
	if deleted.Code != http.StatusAccepted {
		t.Fatalf("recording delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	var pending remoteVaultDeletionStatusResponse
	if err = json.Unmarshal(deleted.Body.Bytes(), &pending); err != nil {
		t.Fatal(err)
	}
	if pending.DeletionID != recordingID || pending.State != "pending" || pending.RequestedAt.IsZero() {
		t.Fatalf("unexpected pending deletion projection: %+v", pending)
	}

	crossUser := remoteVaultRecordingRequest(t, handler, http.MethodGet,
		"/v1/recording-deletions/"+recordingID, other, "", "")
	if crossUser.Code != http.StatusNotFound {
		t.Fatalf("cross-user deletion status=%d body=%s, want 404", crossUser.Code, crossUser.Body.String())
	}
	if err = uploadService.ProcessCleanup(ctx); err != nil {
		t.Fatalf("process local deletion cleanup: %v", err)
	}
	completed := remoteVaultRecordingRequest(t, handler, http.MethodGet,
		"/v1/recording-deletions/"+recordingID, owner, "", "")
	if completed.Code != http.StatusOK {
		t.Fatalf("completed deletion status=%d body=%s", completed.Code, completed.Body.String())
	}
	var final remoteVaultDeletionStatusResponse
	if err = json.Unmarshal(completed.Body.Bytes(), &final); err != nil {
		t.Fatal(err)
	}
	if final.State != "completed" || final.CompletedAt == nil {
		t.Fatalf("unexpected completed deletion projection: %+v", final)
	}
	replay := remoteVaultRecordingRequest(t, handler, http.MethodDelete, "/v1/recordings/"+recordingID, owner, "", "")
	if replay.Code != http.StatusAccepted {
		t.Fatalf("completed deletion replay status=%d body=%s, want 202", replay.Code, replay.Body.String())
	}
}
