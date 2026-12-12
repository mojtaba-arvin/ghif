package recordings

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/identity"
)

func newMetadataIntegration(t *testing.T) (*MetadataService, *pgxpool.Pool, testPrincipal, testPrincipal, context.Context, *identity.Service) {
	t.Helper()
	databaseURL := os.Getenv("GHIF_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("recording metadata integration database is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = database.MigrateUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "TRUNCATE TABLE recordings CASCADE"); err != nil {
		t.Fatal(err)
	}

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tokenManager, err := identity.NewTokenManager(privateKey, "metadata-test-key", "ghif-metadata-test", "ghif-metadata-api")
	if err != nil {
		t.Fatal(err)
	}
	authService, err := identity.NewService(
		identity.NewRepository(pool),
		identity.DisabledDelivery{},
		tokenManager,
		[]byte("metadata-test-otp-pepper-32-bytes"),
		[]byte("metadata-test-refresh-pepper-32-bytes"),
	)
	if err != nil {
		t.Fatal(err)
	}
	first := insertRecordingPrincipal(t, ctx, pool, tokenManager)
	second := insertRecordingPrincipal(t, ctx, pool, tokenManager)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	return metadataService, pool, first, second, ctx, authService
}

func remoteVaultRecordingRequest(
	t *testing.T,
	handler http.Handler,
	method string,
	path string,
	principal testPrincipal,
	body string,
	idempotencyKey string,
) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+principal.token)
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestMetadataOnlyCreateIdempotencyAndTenantIsolation(t *testing.T) {
	metadataService, pool, first, second, ctx, authService := newMetadataIntegration(t)
	handler := NewRemoteVaultRecordingHandler(metadataService, authService)
	idempotencyKey := "metadata-create-key-0001"
	body := "{\"recorded_at\":\"2026-12-05T12:00:00Z\",\"duration_ms\":1500,\"content_type_hint\":\" AUDIO/WAV \",\"client_reference\":\"client-42\"}"

	missingKeyResponse := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", first, body, "")
	if missingKeyResponse.Code != http.StatusBadRequest {
		t.Fatalf("missing Idempotency-Key status = %d, want 400", missingKeyResponse.Code)
	}
	createdResponse := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", first, body, idempotencyKey)
	if createdResponse.Code != http.StatusCreated {
		t.Fatalf("metadata create status = %d, body = %s", createdResponse.Code, createdResponse.Body.String())
	}
	var created remoteVaultRecordingResponse
	if err := json.Unmarshal(createdResponse.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.RecordingID == "" || created.State != "created" || created.CreatedAt.IsZero() {
		t.Fatalf("unexpected metadata-only recording: %+v", created)
	}
	if created.ExpectedSizeBytes != nil || created.SizeBytes != nil || created.SHA256 != nil || created.ContentType != nil {
		t.Fatalf("metadata-only create must not invent media facts: %+v", created)
	}

	replayBody := "{\"recorded_at\":\"2026-12-05T15:00:00+03:00\",\"duration_ms\":1500,\"content_type_hint\":\"audio/wav\",\"client_reference\":\"client-42\"}"
	replayResponse := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", first, replayBody, idempotencyKey)
	if replayResponse.Code != http.StatusOK {
		t.Fatalf("idempotent replay status = %d, body = %s", replayResponse.Code, replayResponse.Body.String())
	}
	var replayed remoteVaultRecordingResponse
	if err := json.Unmarshal(replayResponse.Body.Bytes(), &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed.RecordingID != created.RecordingID {
		t.Fatalf("idempotent replay returned %s, want %s", replayed.RecordingID, created.RecordingID)
	}

	conflictBody := "{\"recorded_at\":\"2026-12-05T12:00:00Z\",\"duration_ms\":1600,\"content_type_hint\":\"audio/wav\",\"client_reference\":\"client-42\"}"
	conflictResponse := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", first, conflictBody, idempotencyKey)
	if conflictResponse.Code != http.StatusConflict {
		t.Fatalf("conflicting idempotency reuse status = %d, body = %s", conflictResponse.Code, conflictResponse.Body.String())
	}

	ownerGet := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/recordings/"+created.RecordingID, first, "", "")
	if ownerGet.Code != http.StatusOK {
		t.Fatalf("owner GET status = %d, body = %s", ownerGet.Code, ownerGet.Body.String())
	}
	otherGet := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/recordings/"+created.RecordingID, second, "", "")
	if otherGet.Code != http.StatusNotFound {
		t.Fatalf("cross-user GET status = %d, want 404; body = %s", otherGet.Code, otherGet.Body.String())
	}
	listResponse := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/recordings?limit=1", first, "", "")
	if listResponse.Code != http.StatusOK {
		t.Fatalf("owner list status = %d, body = %s", listResponse.Code, listResponse.Body.String())
	}

	var uploadCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM upload_sessions WHERE recording_id=$1", created.RecordingID).Scan(&uploadCount); err != nil {
		t.Fatal(err)
	}
	if uploadCount != 0 {
		t.Fatalf("metadata create opened %d upload sessions", uploadCount)
	}
	var objectKey, expectedSHA, contentType, contentTypeHint, clientReference, verifiedSHA *string
	var expectedSize, actualSize *int64
	query := "SELECT object_key,expected_size,expected_sha256,content_type,actual_size,sha256_hex,content_type_hint,client_reference " +
		"FROM recordings WHERE id=$1"
	if err := pool.QueryRow(ctx, query, created.RecordingID).Scan(
		&objectKey, &expectedSize, &expectedSHA, &contentType, &actualSize, &verifiedSHA, &contentTypeHint, &clientReference,
	); err != nil {
		t.Fatal(err)
	}
	if objectKey != nil || expectedSize != nil || expectedSHA != nil || contentType != nil || actualSize != nil || verifiedSHA != nil {
		t.Fatalf("metadata create persisted upload/media placeholders: object=%v expected_size=%v expected_sha=%v content_type=%v actual_size=%v sha=%v",
			objectKey, expectedSize, expectedSHA, contentType, actualSize, verifiedSHA)
	}
	if contentTypeHint == nil || *contentTypeHint != "audio/wav" || clientReference == nil || *clientReference != "client-42" {
		t.Fatalf("normalized metadata declarations not persisted: content_type_hint=%v client_reference=%v", contentTypeHint, clientReference)
	}
	var idempotencyCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM recording_metadata_idempotency WHERE user_id=$1", first.userID).Scan(&idempotencyCount); err != nil {
		t.Fatal(err)
	}
	if idempotencyCount != 1 {
		t.Fatalf("idempotency outcomes = %d, want 1", idempotencyCount)
	}
}

func TestMetadataOnlyCreateConcurrentReplayCreatesOneResource(t *testing.T) {
	metadataService, pool, first, _, ctx, _ := newMetadataIntegration(t)
	duration := int64(2000)
	request := MetadataCreateRequest{DurationMS: &duration, ContentTypeHint: "audio/wav"}
	const workers = 8
	type result struct {
		recording MetadataRecording
		replayed  bool
		err       error
	}
	results := make(chan result, workers)
	var wait sync.WaitGroup
	for i := 0; i < workers; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			recording, replayed, err := metadataService.Create(ctx, first.userID, first.deviceID, "metadata-concurrent-key-0001", request)
			results <- result{recording: recording, replayed: replayed, err: err}
		}()
	}
	wait.Wait()
	close(results)

	var recordingID string
	createdCount := 0
	replayCount := 0
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent metadata create failed: %v", result.err)
		}
		if recordingID == "" {
			recordingID = result.recording.ID
		}
		if result.recording.ID != recordingID {
			t.Fatalf("concurrent replay returned different recording IDs: %s and %s", recordingID, result.recording.ID)
		}
		if result.replayed {
			replayCount++
		} else {
			createdCount++
		}
	}
	if createdCount != 1 || replayCount != workers-1 {
		t.Fatalf("concurrent create outcomes: created=%d replay=%d", createdCount, replayCount)
	}
	var recordingCount, idempotencyCount, uploadCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM recordings WHERE user_id=$1", first.userID).Scan(&recordingCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM recording_metadata_idempotency WHERE user_id=$1", first.userID).Scan(&idempotencyCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM upload_sessions WHERE recording_id=$1", recordingID).Scan(&uploadCount); err != nil {
		t.Fatal(err)
	}
	if recordingCount != 1 || idempotencyCount != 1 || uploadCount != 0 {
		t.Fatalf("concurrent create persisted recording=%d idempotency=%d upload_sessions=%d", recordingCount, idempotencyCount, uploadCount)
	}
}

func TestMetadataListCursorIsStableAndSubjectScoped(t *testing.T) {
	metadataService, _, first, second, ctx, _ := newMetadataIntegration(t)
	duration := int64(500)
	for i := 0; i < 3; i++ {
		request := MetadataCreateRequest{
			DurationMS:      &duration,
			ClientReference: fmt.Sprintf("page-%d", i),
		}
		_, _, err := metadataService.Create(ctx, first.userID, first.deviceID, fmt.Sprintf("metadata-list-key-%08d", i), request)
		if err != nil {
			t.Fatal(err)
		}
	}

	firstPage, err := metadataService.List(ctx, first.userID, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(firstPage.Items) != 1 || firstPage.NextCursor == nil || firstPage.Limit != 1 {
		t.Fatalf("unexpected first metadata page: %+v", firstPage)
	}
	secondPage, err := metadataService.List(ctx, first.userID, *firstPage.NextCursor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(secondPage.Items) != 1 || secondPage.NextCursor == nil {
		t.Fatalf("unexpected second metadata page: %+v", secondPage)
	}
	thirdPage, err := metadataService.List(ctx, first.userID, *secondPage.NextCursor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(thirdPage.Items) != 1 || thirdPage.NextCursor != nil {
		t.Fatalf("unexpected terminal metadata page: %+v", thirdPage)
	}
	seen := map[string]bool{}
	for _, page := range []MetadataRecordingPage{firstPage, secondPage, thirdPage} {
		for _, recording := range page.Items {
			if seen[recording.ID] {
				t.Fatalf("cursor pagination repeated recording %s", recording.ID)
			}
			seen[recording.ID] = true
		}
	}
	otherPage, err := metadataService.List(ctx, second.userID, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherPage.Items) != 0 {
		t.Fatalf("another subject received %d recordings", len(otherPage.Items))
	}
}

func TestRemoteVaultUploadSessionAttachesToExistingMetadataRecording(t *testing.T) {
	metadataService, pool, owner, other, ctx, authService := newMetadataIntegration(t)
	recordingService, err := NewService(pool, newFakeStore(), Limits{
		MaxBytes: 1024, PartBytes: 16, MaxParts: 64, SessionTTL: time.Hour,
		Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)

	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "metadata-upload-key-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err := json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	if recording.RecordingID == "" || recording.State != "created" {
		t.Fatalf("unexpected metadata-only recording: %+v", recording)
	}

	expectedSHA := strings.Repeat("a", 64)
	body := `{"expected_size_bytes":60,"expected_sha256":"` + expectedSHA + `"}`
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings/"+recording.RecordingID+"/uploads", owner, body, "upload-session-key-0001")
	if created.Code != http.StatusCreated {
		t.Fatalf("attached upload create status=%d body=%s", created.Code, created.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err := json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.UploadID == "" || session.RecordingID != recording.RecordingID || session.State != "open" ||
		session.PartSizeBytes != 16 || session.PartCount != 4 || len(session.ReceivedParts) != 0 || session.ExpiresAt.IsZero() {
		t.Fatalf("unexpected attached upload session: %+v", session)
	}

	replay := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings/"+recording.RecordingID+"/uploads", owner, body, "upload-session-key-0001")
	if replay.Code != http.StatusOK {
		t.Fatalf("attached upload replay status=%d body=%s", replay.Code, replay.Body.String())
	}
	var replayed remoteVaultUploadSessionResponse
	if err := json.Unmarshal(replay.Body.Bytes(), &replayed); err != nil || replayed.UploadID != session.UploadID {
		t.Fatalf("attached upload replay mismatch: %+v err=%v", replayed, err)
	}

	conflictBody := `{"expected_size_bytes":61,"expected_sha256":"` + expectedSHA + `"}`
	conflict := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings/"+recording.RecordingID+"/uploads", owner, conflictBody, "upload-session-key-0001")
	if conflict.Code != http.StatusConflict || decodeRemoteVaultErrorCode(t, conflict) != "IDEMPOTENCY_CONFLICT" {
		t.Fatalf("idempotency conflict status=%d body=%s", conflict.Code, conflict.Body.String())
	}
	otherOwner := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings/"+recording.RecordingID+"/uploads", other, body, "other-upload-key-0001")
	if otherOwner.Code != http.StatusNotFound {
		t.Fatalf("cross-user upload attachment status=%d body=%s", otherOwner.Code, otherOwner.Body.String())
	}
	secondSession := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings/"+recording.RecordingID+"/uploads", owner, body, "upload-session-key-0002")
	if secondSession.Code != http.StatusConflict || decodeRemoteVaultErrorCode(t, secondSession) != "STATE_CONFLICT" {
		t.Fatalf("second upload for one recording status=%d body=%s", secondSession.Code, secondSession.Body.String())
	}

	var status string
	var contentType *string
	var expectedSize *int64
	var expectedHash *string
	var durationMS *int64
	if err := pool.QueryRow(ctx, `SELECT status,content_type,expected_size,expected_sha256,duration_ms FROM recordings WHERE id=$1`, recording.RecordingID).
		Scan(&status, &contentType, &expectedSize, &expectedHash, &durationMS); err != nil {
		t.Fatal(err)
	}
	if status != "uploading" || contentType != nil || expectedSize == nil || *expectedSize != 60 ||
		expectedHash == nil || *expectedHash != expectedSHA || durationMS != nil {
		t.Fatalf("metadata recording was not updated in place: status=%s content_type=%v size=%v hash=%v duration=%v",
			status, contentType, expectedSize, expectedHash, durationMS)
	}
	var uploadCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM upload_sessions WHERE recording_id=$1", recording.RecordingID).Scan(&uploadCount); err != nil {
		t.Fatal(err)
	}
	if uploadCount != 1 {
		t.Fatalf("attached upload sessions=%d, want 1", uploadCount)
	}
	var eventType, fromStatus, toStatus string
	if err := pool.QueryRow(ctx, `SELECT event_type,from_status,to_status FROM recording_events WHERE recording_id=$1 ORDER BY sequence_no DESC LIMIT 1`, recording.RecordingID).
		Scan(&eventType, &fromStatus, &toStatus); err != nil {
		t.Fatal(err)
	}
	if eventType != "upload_started" || fromStatus != "created" || toStatus != "uploading" {
		t.Fatalf("unexpected upload transition event: %s %s->%s", eventType, fromStatus, toStatus)
	}
}

func decodeRemoteVaultErrorCode(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Error.Code
}

func TestRemoteVaultUploadSessionInheritsOptionalMetadataHints(t *testing.T) {
	metadataService, pool, owner, _, ctx, authService := newMetadataIntegration(t)
	recordingService, err := NewService(pool, newFakeStore(), Limits{
		MaxBytes: 1024, PartBytes: 16, MaxParts: 64, SessionTTL: time.Hour,
		Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	metadataBody := `{"recorded_at":"2026-12-05T12:00:00Z","duration_ms":1500,"content_type_hint":" AUDIO/WAV "}`
	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, metadataBody, "metadata-hints-key-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err := json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	body := `{"expected_size_bytes":60,"expected_sha256":"` + strings.Repeat("b", 64) + `"}`
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings/"+recording.RecordingID+"/uploads", owner, body, "upload-hints-key-0001")
	if created.Code != http.StatusCreated {
		t.Fatalf("upload create status=%d body=%s", created.Code, created.Body.String())
	}
	var contentType *string
	var durationMS *int64
	var recordedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT content_type,duration_ms,recorded_at FROM recordings WHERE id=$1", recording.RecordingID).
		Scan(&contentType, &durationMS, &recordedAt); err != nil {
		t.Fatal(err)
	}
	if contentType == nil || *contentType != "audio/wav" || durationMS == nil || *durationMS != 1500 ||
		recordedAt == nil || !recordedAt.Equal(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("upload did not preserve optional metadata hints: type=%v duration=%v recorded_at=%v", contentType, durationMS, recordedAt)
	}
}

func newTestMetadataService(t *testing.T, pool *pgxpool.Pool, maxDuration time.Duration) *MetadataService {
	t.Helper()
	service, err := NewMetadataServiceWithCursorKeys(pool, maxDuration, "test-2026", map[string][]byte{
		"test-2026": bytes.Repeat([]byte{0x41}, 32),
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation(t *testing.T) {
	metadataService, _, first, second, ctx, _ := newMetadataIntegration(t)
	duration := int64(500)
	for i := 0; i < 3; i++ {
		_, _, err := metadataService.Create(ctx, first.userID, first.deviceID,
			fmt.Sprintf("cursor-aead-key-%08d", i),
			MetadataCreateRequest{DurationMS: &duration})
		if err != nil {
			t.Fatal(err)
		}
	}
	page, err := metadataService.List(ctx, first.userID, "", 1)
	if err != nil || page.NextCursor == nil {
		t.Fatalf("create first cursor page: page=%+v err=%v", page, err)
	}
	cursor := *page.NextCursor
	if !strings.HasPrefix(cursor, "v1.test-2026.") {
		t.Fatalf("cursor does not carry version and key ID: %q", cursor)
	}

	// A repeated identical cursor is an idempotent page retry; it cannot be
	// replayed under another subject or a different query limit.
	replay, err := metadataService.List(ctx, first.userID, cursor, 1)
	if err != nil || len(replay.Items) != 1 {
		t.Fatalf("same-scope cursor retry failed: page=%+v err=%v", replay, err)
	}
	if _, err = metadataService.List(ctx, second.userID, cursor, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("cross-subject cursor replay error=%v, want ErrInvalidInput", err)
	}
	if _, err = metadataService.List(ctx, first.userID, cursor, 2); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("cross-filter cursor replay error=%v, want ErrInvalidInput", err)
	}

	parts := strings.Split(cursor, ".")
	encoded := []byte(parts[2])
	if len(encoded) < 2 {
		t.Fatalf("unexpected short cursor payload: %q", cursor)
	}
	if encoded[0] == 'A' {
		encoded[0] = 'B'
	} else {
		encoded[0] = 'A'
	}
	parts[2] = string(encoded)
	tampered := strings.Join(parts, ".")
	if _, err = metadataService.List(ctx, first.userID, tampered, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("tampered cursor error=%v, want ErrInvalidInput", err)
	}

	// Key rotation retains the previous key for the 15-minute cursor overlap,
	// while all newly issued cursors use the configured active key.
	rotated, err := NewMetadataServiceWithCursorKeys(nil, time.Hour, "next-2026", map[string][]byte{
		"test-2026": bytes.Repeat([]byte{0x41}, 32),
		"next-2026": bytes.Repeat([]byte{0x42}, 32),
	})
	if err == nil {
		t.Fatal("cursor service must still require a PostgreSQL pool")
	}
	rotated, err = NewMetadataServiceWithCursorKeys(metadataService.pool, time.Hour, "next-2026", map[string][]byte{
		"test-2026": bytes.Repeat([]byte{0x41}, 32),
		"next-2026": bytes.Repeat([]byte{0x42}, 32),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rotated.decodeMetadataCursor(first.userID, cursor, 1); err != nil {
		t.Fatalf("rotation overlap rejected old cursor: %v", err)
	}
	newCursor, err := rotated.encodeMetadataCursor(first.userID, page.Items[0].CreatedAt, page.Items[0].ID, 1)
	if err != nil || !strings.HasPrefix(newCursor, "v1.next-2026.") {
		t.Fatalf("new cursor did not use active rotation key: cursor=%q err=%v", newCursor, err)
	}
	retired, err := NewMetadataServiceWithCursorKeys(metadataService.pool, time.Hour, "next-2026", map[string][]byte{
		"next-2026": bytes.Repeat([]byte{0x42}, 32),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = retired.decodeMetadataCursor(first.userID, cursor, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("retired cursor key must fail closed, got %v", err)
	}
	unknownKey := strings.Replace(cursor, "test-2026", "missing-2026", 1)
	if _, err = metadataService.decodeMetadataCursor(first.userID, unknownKey, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown cursor key ID must fail closed, got %v", err)
	}
	malformedEncoding := cursor + "="
	if _, err = metadataService.decodeMetadataCursor(first.userID, malformedEncoding, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("non-canonical cursor encoding must fail closed, got %v", err)
	}

	originalTTL := metadataService.cursorTTL
	metadataService.cursorTTL = -time.Second
	expired, err := metadataService.encodeMetadataCursor(first.userID, page.Items[0].CreatedAt, page.Items[0].ID, 1)
	metadataService.cursorTTL = originalTTL
	if err != nil {
		t.Fatal(err)
	}
	if _, err = metadataService.decodeMetadataCursor(first.userID, expired, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expired cursor error=%v, want ErrInvalidInput", err)
	}
}
