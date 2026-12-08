package recordings

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	audio := syntheticWAV()
	body := fmt.Sprintf(`{"expected_size_bytes":%d,"expected_sha256":"%s"}`, len(audio), digest(audio))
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

	// Complete the same reserved operation after all parts arrive. A retry must
	// continue the existing completion operation rather than require a new key.
	if len(audio) != 60 {
		t.Fatalf("synthetic WAV fixture size=%d, want 60", len(audio))
	}
	for partNumber, start := 1, 0; start < len(audio); partNumber, start = partNumber+1, start+16 {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		part := audio[start:end]
		sum := sha256.Sum256(part)
		request := httptest.NewRequest(http.MethodPut,
			"/v1/uploads/"+session.UploadID+"/parts/"+strconv.Itoa(partNumber), bytes.NewReader(part))
		request.Header.Set("Authorization", "Bearer "+owner.token)
		request.Header.Set("Content-Type", "application/octet-stream")
		request.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end-1, len(audio)))
		request.Header.Set("Content-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("upload part %d status=%d body=%s", partNumber, response.Code, response.Body.String())
		}
		if partNumber == 1 {
			conflicting := append([]byte(nil), part...)
			conflicting[len(conflicting)-1] ^= 0xff
			conflictHash := sha256.Sum256(conflicting)
			conflictRequest := httptest.NewRequest(http.MethodPut,
				"/v1/uploads/"+session.UploadID+"/parts/1", bytes.NewReader(conflicting))
			conflictRequest.Header.Set("Authorization", "Bearer "+owner.token)
			conflictRequest.Header.Set("Content-Type", "application/octet-stream")
			conflictRequest.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(conflicting)-1, len(audio)))
			conflictRequest.Header.Set("Content-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(conflictHash[:])+":")
			conflictResponse := httptest.NewRecorder()
			handler.ServeHTTP(conflictResponse, conflictRequest)
			if conflictResponse.Code != http.StatusConflict || !strings.Contains(conflictResponse.Body.String(), `"code":"PART_CONFLICT"`) {
				t.Fatalf("conflicting part status=%d body=%s, want 409 PART_CONFLICT", conflictResponse.Code, conflictResponse.Body.String())
			}
		}
	}
	completed := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/uploads/"+session.UploadID+"/complete", owner, "", "complete-idempotency-key-001")
	if completed.Code != http.StatusOK || !strings.Contains(completed.Body.String(), `"state":"available"`) {
		t.Fatalf("completed upload status=%d body=%s, want 200 available", completed.Code, completed.Body.String())
	}
	completedReplay := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/uploads/"+session.UploadID+"/complete", owner, "", "complete-idempotency-key-001")
	if completedReplay.Code != http.StatusOK || !strings.Contains(completedReplay.Body.String(), `"state":"available"`) {
		t.Fatalf("completed upload replay status=%d body=%s, want stable 200 available", completedReplay.Code, completedReplay.Body.String())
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
