package recordings

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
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
	metadataService, err := NewMetadataService(pool, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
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
