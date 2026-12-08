package recordings

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRemoteVaultUploadCompletionRequiresDurableIdempotencyKey(t *testing.T) {
	metadataService, pool, owner, other, _, authService := newMetadataIntegration(t)
	store := newFakeStore()
	uploadService, err := NewService(pool, store, Limits{
		MaxBytes: 1024, PartBytes: 16, MaxParts: 64, SessionTTL: time.Hour,
		Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, uploadService, authService)

	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "metadata-complete-key-001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	body := `{"expected_size_bytes":60,"expected_sha256":"` + strings.Repeat("a", 64) + `"}`
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, body, "upload-complete-key-001")
	if created.Code != http.StatusCreated {
		t.Fatalf("upload create status=%d body=%s", created.Code, created.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

	first := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/uploads/"+session.UploadID+"/complete", owner, "", "complete-idempotency-key-001")
	if first.Code != http.StatusConflict || !strings.Contains(first.Body.String(), `"code":"STATE_CONFLICT"`) {
		t.Fatalf("incomplete upload completion status=%d body=%s, want 409 STATE_CONFLICT", first.Code, first.Body.String())
	}
	replay := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/uploads/"+session.UploadID+"/complete", owner, "", "complete-idempotency-key-001")
	if replay.Code != http.StatusConflict || !strings.Contains(replay.Body.String(), `"code":"STATE_CONFLICT"`) {
		t.Fatalf("same-key completion retry status=%d body=%s, want stable 409 STATE_CONFLICT", replay.Code, replay.Body.String())
	}
	conflict := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/uploads/"+session.UploadID+"/complete", owner, "", "different-completion-key-001")
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), `"code":"IDEMPOTENCY_CONFLICT"`) {
		t.Fatalf("different-key completion status=%d body=%s, want 409 IDEMPOTENCY_CONFLICT", conflict.Code, conflict.Body.String())
	}
	crossUser := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/uploads/"+session.UploadID+"/complete", other, "", "complete-idempotency-key-001")
	if crossUser.Code != http.StatusNotFound {
		t.Fatalf("cross-user completion status=%d body=%s, want 404", crossUser.Code, crossUser.Body.String())
	}
}
