package recordings

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func remoteVaultContentDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":"
}

func remoteVaultPartSHA256(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func remoteVaultPartRequest(
	t *testing.T,
	handler http.Handler,
	principal testPrincipal,
	uploadID string,
	partNumber int,
	body []byte,
	contentRange string,
	contentDigest string,
	extra map[string]string,
) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(
		http.MethodPut,
		fmt.Sprintf("/v1/uploads/%s/parts/%d", uploadID, partNumber),
		bytes.NewReader(body),
	)
	request.Header.Set("Authorization", "Bearer "+principal.token)
	request.Header.Set("Content-Type", "application/octet-stream")
	if contentRange != "" {
		request.Header.Set("Content-Range", contentRange)
	}
	if contentDigest != "" {
		request.Header.Set("Content-Digest", contentDigest)
	}
	for key, value := range extra {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestParseRemoteVaultContentDigest(t *testing.T) {
	body := []byte("sixteen byte part")
	sum := sha256.Sum256(body)
	got, err := parseRemoteVaultContentDigest(remoteVaultContentDigest(body))
	if err != nil {
		t.Fatal(err)
	}
	if got != hex.EncodeToString(sum[:]) {
		t.Fatalf("digest=%s, want %s", got, hex.EncodeToString(sum[:]))
	}

	for _, invalid := range []string{
		"",
		"sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]),
		"sha-256=:not-base64:",
		"sha-256=:" + base64.StdEncoding.EncodeToString([]byte("short")) + ":",
		"sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":, sha-512=:AA==:",
		"sha-512=:AA==:",
	} {
		if _, err = parseRemoteVaultContentDigest(invalid); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("parseRemoteVaultContentDigest(%q) error=%v, want ErrInvalidInput", invalid, err)
		}
	}
}

func TestParseRemoteVaultContentRange(t *testing.T) {
	start, end, total, err := parseRemoteVaultContentRange("bytes 16-31/60")
	if err != nil {
		t.Fatal(err)
	}
	if start != 16 || end != 31 || total != 60 {
		t.Fatalf("range=(%d,%d,%d), want (16,31,60)", start, end, total)
	}

	for _, invalid := range []string{
		"",
		"0-15/60",
		"bytes 15-0/60",
		"bytes 0-16/16",
		"bytes +0-15/60",
		"bytes 0-15/60/1",
		"bytes 0-15/*",
		"bytes 0-15/0",
	} {
		if _, _, _, err = parseRemoteVaultContentRange(invalid); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("parseRemoteVaultContentRange(%q) error=%v, want ErrInvalidInput", invalid, err)
		}
	}
}

func TestRemoteVaultUploadPartProjectionReplayAndCancellation(t *testing.T) {
	metadataService, pool, owner, other, _, authService := newMetadataIntegration(t)
	uploadService, err := NewService(pool, newFakeStore(), Limits{
		MaxBytes: 1024, PartBytes: 16, MaxParts: 64, SessionTTL: time.Hour,
		Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, uploadService, authService)

	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "metadata-upload-key-0002")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	sessionBody := `{"expected_size_bytes":60,"expected_sha256":"` + strings.Repeat("a", 64) + `"}`
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, sessionBody, "upload-session-key-0002")
	if created.Code != http.StatusCreated {
		t.Fatalf("upload session create status=%d body=%s", created.Code, created.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

	before := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/uploads/"+session.UploadID, owner, "", "")
	if before.Code != http.StatusOK {
		t.Fatalf("upload GET before parts status=%d body=%s", before.Code, before.Body.String())
	}
	var beforeProjection remoteVaultUploadSessionResponse
	if err = json.Unmarshal(before.Body.Bytes(), &beforeProjection); err != nil {
		t.Fatal(err)
	}
	if len(beforeProjection.ReceivedParts) != 0 {
		t.Fatalf("new upload session has received parts: %+v", beforeProjection.ReceivedParts)
	}

	part := []byte("RIFF\x04\x00\x00\x00WAVEfmt ")
	if len(part) != 16 {
		t.Fatalf("test WAV header length=%d, want 16", len(part))
	}
	contentRange, digest, partSHA := "bytes 0-15/60", remoteVaultContentDigest(part), remoteVaultPartSHA256(part)
	partHashBytes := sha256.Sum256(part)
	legacyOnly := remoteVaultPartRequest(t, handler, owner, session.UploadID, 1, part, contentRange, "", map[string]string{
		"Digest":        "sha-256=" + base64.StdEncoding.EncodeToString(partHashBytes[:]),
		"X-Part-SHA256": partSHA,
	})
	if legacyOnly.Code != http.StatusBadRequest {
		t.Fatalf("legacy digest headers status=%d body=%s, want 400", legacyOnly.Code, legacyOnly.Body.String())
	}
	wrongRange := remoteVaultPartRequest(t, handler, owner, session.UploadID, 1, part, "bytes 1-16/60", digest, nil)
	if wrongRange.Code != http.StatusBadRequest {
		t.Fatalf("wrong Content-Range status=%d body=%s, want 400", wrongRange.Code, wrongRange.Body.String())
	}

	stored := remoteVaultPartRequest(t, handler, owner, session.UploadID, 1, part, contentRange, digest, nil)
	if stored.Code != http.StatusOK {
		t.Fatalf("part upload status=%d body=%s", stored.Code, stored.Body.String())
	}
	var receipt remoteVaultPartReceiptResponse
	if err = json.Unmarshal(stored.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.PartNumber != 1 || receipt.SizeBytes != int64(len(part)) || receipt.SHA256 != partSHA || receipt.ReceivedAt.IsZero() {
		t.Fatalf("unexpected part receipt: %+v", receipt)
	}

	replay := remoteVaultPartRequest(t, handler, owner, session.UploadID, 1, part, contentRange, digest, nil)
	if replay.Code != http.StatusOK {
		t.Fatalf("exact part replay status=%d body=%s", replay.Code, replay.Body.String())
	}
	var replayReceipt remoteVaultPartReceiptResponse
	if err = json.Unmarshal(replay.Body.Bytes(), &replayReceipt); err != nil {
		t.Fatal(err)
	}
	if !replayReceipt.ReceivedAt.Equal(receipt.ReceivedAt) {
		t.Fatalf("replay changed received_at: first=%s replay=%s", receipt.ReceivedAt, replayReceipt.ReceivedAt)
	}

	conflictingPart := append([]byte(nil), part...)
	conflictingPart[15] = 'x'
	conflict := remoteVaultPartRequest(t, handler, owner, session.UploadID, 1, conflictingPart, contentRange, remoteVaultContentDigest(conflictingPart), nil)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflicting replay status=%d body=%s, want 409", conflict.Code, conflict.Body.String())
	}
	crossTenant := remoteVaultPartRequest(t, handler, other, session.UploadID, 1, part, contentRange, digest, nil)
	if crossTenant.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant part access status=%d body=%s, want 404", crossTenant.Code, crossTenant.Body.String())
	}

	secondPart := []byte("abcdefghijklmnop")
	wrongDigest := remoteVaultContentDigest([]byte("ponmlkjihgfedcba"))
	mismatch := remoteVaultPartRequest(t, handler, owner, session.UploadID, 2, secondPart, "bytes 16-31/60", wrongDigest, nil)
	if mismatch.Code != http.StatusUnprocessableEntity {
		t.Fatalf("digest mismatch status=%d body=%s, want 422", mismatch.Code, mismatch.Body.String())
	}

	after := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/uploads/"+session.UploadID, owner, "", "")
	if after.Code != http.StatusOK {
		t.Fatalf("upload GET after parts status=%d body=%s", after.Code, after.Body.String())
	}
	var afterProjection remoteVaultUploadSessionResponse
	if err = json.Unmarshal(after.Body.Bytes(), &afterProjection); err != nil {
		t.Fatal(err)
	}
	if len(afterProjection.ReceivedParts) != 1 || afterProjection.ReceivedParts[0].PartNumber != 1 {
		t.Fatalf("unexpected received parts after digest failure: %+v", afterProjection.ReceivedParts)
	}

	cancelled := remoteVaultRecordingRequest(t, handler, http.MethodDelete, "/v1/uploads/"+session.UploadID, owner, "", "")
	if cancelled.Code != http.StatusAccepted {
		t.Fatalf("upload cancellation status=%d body=%s", cancelled.Code, cancelled.Body.String())
	}
	var cancelledProjection remoteVaultUploadSessionResponse
	if err = json.Unmarshal(cancelled.Body.Bytes(), &cancelledProjection); err != nil {
		t.Fatal(err)
	}
	if cancelledProjection.State != "cancelled" || len(cancelledProjection.ReceivedParts) != 1 {
		t.Fatalf("unexpected cancelled upload projection: %+v", cancelledProjection)
	}
	repeatedCancel := remoteVaultRecordingRequest(t, handler, http.MethodDelete, "/v1/uploads/"+session.UploadID, owner, "", "")
	if repeatedCancel.Code != http.StatusAccepted {
		t.Fatalf("repeated upload cancellation status=%d body=%s, want 202", repeatedCancel.Code, repeatedCancel.Body.String())
	}
}

func TestRemoteVaultExpiredUploadProjectionAndCleanup(t *testing.T) {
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

	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "metadata-expiry-key-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	sessionBody := `{"expected_size_bytes":32,"expected_sha256":"` + strings.Repeat("a", 64) + `"}`
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, sessionBody, "upload-expiry-key-0001")
	if created.Code != http.StatusCreated {
		t.Fatalf("upload create status=%d body=%s", created.Code, created.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

	firstPart := []byte("RIFF\\x04\\x00\\x00\\x00WAVEfmt ")
	stored := remoteVaultPartRequest(t, handler, owner, session.UploadID, 1, firstPart,
		"bytes 0-15/32", remoteVaultContentDigest(firstPart), nil)
	if stored.Code != http.StatusOK {
		t.Fatalf("first part upload status=%d body=%s", stored.Code, stored.Body.String())
	}
	if _, err = pool.Exec(ctx, "UPDATE upload_sessions SET expires_at=now()-interval '1 second' WHERE id=$1", session.UploadID); err != nil {
		t.Fatal(err)
	}
	if err = uploadService.ExpireSessions(ctx); err != nil {
		t.Fatalf("expire upload session: %v", err)
	}

	expired := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/uploads/"+session.UploadID, owner, "", "")
	if expired.Code != http.StatusOK {
		t.Fatalf("expired upload GET status=%d body=%s", expired.Code, expired.Body.String())
	}
	var expiredProjection remoteVaultUploadSessionResponse
	if err = json.Unmarshal(expired.Body.Bytes(), &expiredProjection); err != nil {
		t.Fatal(err)
	}
	if expiredProjection.State != "expired" {
		t.Fatalf("expired upload state=%q, want expired", expiredProjection.State)
	}

	secondPart := []byte("abcdefghijklmnop")
	rejectedPart := remoteVaultPartRequest(t, handler, owner, session.UploadID, 2, secondPart,
		"bytes 16-31/32", remoteVaultContentDigest(secondPart), nil)
	if rejectedPart.Code != http.StatusConflict || !strings.Contains(rejectedPart.Body.String(), `"code":"STATE_CONFLICT"`) {
		t.Fatalf("part after expiry status=%d body=%s, want 409 STATE_CONFLICT", rejectedPart.Code, rejectedPart.Body.String())
	}
	rejectedFinalize := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/uploads/"+session.UploadID+"/complete", owner, "", "complete-expiry-key-0001")
	if rejectedFinalize.Code != http.StatusConflict || !strings.Contains(rejectedFinalize.Body.String(), `"code":"STATE_CONFLICT"`) {
		t.Fatalf("finalize after expiry status=%d body=%s, want 409 STATE_CONFLICT", rejectedFinalize.Code, rejectedFinalize.Body.String())
	}

	var pendingCleanup int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1 AND state<>'succeeded'", recording.RecordingID).Scan(&pendingCleanup); err != nil {
		t.Fatal(err)
	}
	if pendingCleanup == 0 {
		t.Fatal("expired upload did not durably schedule cleanup for its stored part")
	}
}
