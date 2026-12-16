package recordings

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/identity"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/processing"
	"github.com/mojtaba-arvin/ghif/internal/retentionholds"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

type failDeleteOnceStore struct {
	objectstore.Store
	fail bool
}

type countingRecordingDeletionTombstoneWriter struct {
	calls atomic.Int32
}

func (w *countingRecordingDeletionTombstoneWriter) AppendRecordingDeleted(userID, recordingID, reasonCode string) error {
	w.calls.Add(1)
	return nil
}

func (s *failDeleteOnceStore) Delete(ctx context.Context, key string) error {
	if s.fail {
		s.fail = false
		return errors.New("injected object deletion failure")
	}
	return s.Store.Delete(ctx, key)
}

type testPrincipal struct {
	userID   string
	deviceID string
	token    string
}

func newRecordingIntegrationWithAuth(t *testing.T) (*Service, http.Handler, *objectstore.MinIO, *pgxpool.Pool, testPrincipal, testPrincipal, context.Context, *identity.Service) {
	t.Helper()
	bucketSuffix, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET") + "-" + strings.ReplaceAll(bucketSuffix, "-", "")[:8]
	return newRecordingIntegrationWithAuthForBucket(t, bucket, true)
}

func newRecordingIntegrationWithAuthForBucket(t *testing.T, bucket string, reset bool) (*Service, http.Handler, *objectstore.MinIO, *pgxpool.Pool, testPrincipal, testPrincipal, context.Context, *identity.Service) {
	t.Helper()
	databaseURL := os.Getenv("GHIF_TEST_DATABASE_URL")
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	if databaseURL == "" || endpoint == "" {
		t.Skip("recording integration services are not configured")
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
	if reset {
		// The integration suite uses a disposable database and runs serially; clear recordings and their dependent lifecycle queues between cases.
		if _, err = pool.Exec(ctx, "TRUNCATE TABLE recordings CASCADE"); err != nil {
			t.Fatal(err)
		}
	}
	store, err := objectstore.NewMinIO(ctx, objectstore.MinIOConfig{
		Endpoint:  endpoint,
		AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"),
		Bucket:    bucket,
		Region:    "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	limits := Limits{MaxBytes: 128, PartBytes: 16, MaxParts: 8, SessionTTL: time.Hour, Retention: 24 * time.Hour, MaxDuration: time.Hour}
	service, err := NewService(pool, store, limits)
	if err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tokenManager, err := identity.NewTokenManager(privateKey, "test-key", "ghif-recordings-test", "ghif-recordings-api")
	if err != nil {
		t.Fatal(err)
	}
	authService, err := identity.NewService(identity.NewRepository(pool), identity.DisabledDelivery{}, tokenManager,
		[]byte("recording-test-otp-pepper-32-bytes"), []byte("recording-test-refresh-pepper-32"))
	if err != nil {
		t.Fatal(err)
	}
	first := insertRecordingPrincipal(t, ctx, pool, tokenManager)
	second := insertRecordingPrincipal(t, ctx, pool, tokenManager)
	return service, NewHTTPHandler(service, authService), store, pool, first, second, ctx, authService
}

func newRecordingIntegration(t *testing.T) (*Service, http.Handler, *objectstore.MinIO, *pgxpool.Pool, testPrincipal, testPrincipal, context.Context) {
	service, handler, store, pool, first, second, ctx, _ := newRecordingIntegrationWithAuth(t)
	return service, handler, store, pool, first, second, ctx
}

func insertRecordingPrincipal(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tokens *identity.TokenManager) testPrincipal {
	t.Helper()
	userID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	sessionID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	familyID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	compact := strings.ReplaceAll(userID, "-", "")
	phone := "+1999" + compact[:10]
	if _, err = pool.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, phone); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Test device','other')",
		deviceID, userID, "test-"+compact[:12]); err != nil {
		t.Fatal(err)
	}
	refreshHash := make([]byte, 32)
	if _, err = rand.Read(refreshHash); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO sessions(id,user_id,device_id,family_id,refresh_token_hash,expires_at) VALUES($1,$2,$3,$4,$5,$6)",
		sessionID, userID, deviceID, familyID, refreshHash, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	access, _, err := tokens.Issue(userID, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return testPrincipal{userID: userID, deviceID: deviceID, token: access}
}

func syntheticWAV() []byte {
	data := make([]byte, 60)
	copy(data[0:4], "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], 52)
	copy(data[8:12], "WAVE")
	copy(data[12:16], "fmt ")
	binary.LittleEndian.PutUint32(data[16:20], 16)
	binary.LittleEndian.PutUint16(data[20:22], 1)
	binary.LittleEndian.PutUint16(data[22:24], 1)
	binary.LittleEndian.PutUint32(data[24:28], 8000)
	binary.LittleEndian.PutUint32(data[28:32], 16000)
	binary.LittleEndian.PutUint16(data[32:34], 2)
	binary.LittleEndian.PutUint16(data[34:36], 16)
	copy(data[36:40], "data")
	binary.LittleEndian.PutUint32(data[40:44], 16)
	data[44], data[45] = 0, 0
	return data
}

func performRecordingRequest(handler http.Handler, method, path, token string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestAuthenticatedResumableRecordingLifecycle(t *testing.T) {
	service, handler, store, pool, owner, other, ctx, _ := newRecordingIntegrationWithAuth(t)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := t.TempDir() + "/tombstones.jsonl"
	writer, err := tombstones.NewWriter(registerPath, privateKey, bytes.Repeat([]byte{0x75}, 32))
	if err != nil {
		t.Fatal(err)
	}
	service.SetRecordingDeletionTombstoneWriter(writer)
	audio := syntheticWAV()
	fullHashBytes := sha256.Sum256(audio)
	fullHash := hex.EncodeToString(fullHashBytes[:])
	createBody, _ := json.Marshal(CreateRequest{ContentType: "audio/mpeg", ExpectedSize: int64(len(audio)), ExpectedSHA256: fullHash, DurationMS: 999})
	headers := map[string]string{"Idempotency-Key": "recording-upload-key-0001"}
	created := performRecordingRequest(handler, http.MethodPost, "/v1/recordings/uploads", owner.token, createBody, headers)
	if created.Code != http.StatusCreated {
		t.Fatalf("create session status=%d body=%s", created.Code, created.Body.String())
	}
	var session Session
	if err := json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	replayed := performRecordingRequest(handler, http.MethodPost, "/v1/recordings/uploads", owner.token, createBody, headers)
	var replayedSession Session
	if replayed.Code != http.StatusCreated || json.Unmarshal(replayed.Body.Bytes(), &replayedSession) != nil || replayedSession.ID != session.ID {
		t.Fatalf("idempotent create did not return original session: status=%d body=%s", replayed.Code, replayed.Body.String())
	}
	changedBody, _ := json.Marshal(CreateRequest{ContentType: "audio/wav", ExpectedSize: int64(len(audio)), ExpectedSHA256: strings.Repeat("a", 64), DurationMS: 1})
	conflict := performRecordingRequest(handler, http.MethodPost, "/v1/recordings/uploads", owner.token, changedBody, headers)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("idempotency conflict status=%d body=%s", conflict.Code, conflict.Body.String())
	}
	if _, _, err := service.GetSession(ctx, other.userID, other.deviceID, session.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-device session access=%v, want not found", err)
	}

	for partNumber, start := range []int{0, 16, 32, 48} {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		part := audio[start:end]
		partSum := sha256.Sum256(part)
		partHash := hex.EncodeToString(partSum[:])
		if partNumber == 0 {
			badHeaders := map[string]string{"X-Part-SHA256": strings.Repeat("0", 64)}
			bad := performRecordingRequest(handler, http.MethodPut, "/v1/recordings/uploads/"+session.ID+"/parts/1", owner.token, part, badHeaders)
			if bad.Code != http.StatusUnprocessableEntity {
				t.Fatalf("bad checksum status=%d body=%s", bad.Code, bad.Body.String())
			}
		}
		partHeaders := map[string]string{"X-Part-SHA256": partHash}
		uploaded := performRecordingRequest(handler, http.MethodPut, "/v1/recordings/uploads/"+session.ID+"/parts/"+strconv.Itoa(partNumber+1), owner.token, part, partHeaders)
		if uploaded.Code != http.StatusOK {
			t.Fatalf("upload part %d status=%d body=%s", partNumber+1, uploaded.Code, uploaded.Body.String())
		}
		if partNumber == 0 {
			duplicate := performRecordingRequest(handler, http.MethodPut, "/v1/recordings/uploads/"+session.ID+"/parts/1", owner.token, part, partHeaders)
			if duplicate.Code != http.StatusOK {
				t.Fatalf("duplicate part status=%d body=%s", duplicate.Code, duplicate.Body.String())
			}
		}
	}

	finalized := performRecordingRequest(handler, http.MethodPost, "/v1/recordings/uploads/"+session.ID+"/finalize", owner.token, nil, nil)
	if finalized.Code != http.StatusOK {
		t.Fatalf("finalize status=%d body=%s", finalized.Code, finalized.Body.String())
	}
	var recording Recording
	if err := json.Unmarshal(finalized.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	if recording.Status != "uploaded" || recording.Size != int64(len(audio)) || recording.SHA256 != fullHash {
		t.Fatalf("unexpected finalized recording: %+v", recording)
	}
	var jobCount, outboxCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processing_jobs WHERE recording_id=$1", recording.ID).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processing_outbox o JOIN processing_jobs j ON j.id=o.job_id WHERE j.recording_id=$1", recording.ID).Scan(&outboxCount); err != nil {
		t.Fatal(err)
	}
	if jobCount != 1 || outboxCount != 1 {
		t.Fatalf("finalization created jobs=%d outbox=%d, want exactly one each", jobCount, outboxCount)
	}
	replayedFinalize := performRecordingRequest(handler, http.MethodPost,
		"/v1/recordings/uploads/"+session.ID+"/finalize", owner.token, nil, nil)
	if replayedFinalize.Code != http.StatusOK {
		t.Fatalf("idempotent finalize status=%d body=%s", replayedFinalize.Code, replayedFinalize.Body.String())
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processing_jobs WHERE recording_id=$1", recording.ID).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processing_outbox o JOIN processing_jobs j ON j.id=o.job_id WHERE j.recording_id=$1", recording.ID).Scan(&outboxCount); err != nil {
		t.Fatal(err)
	}
	if jobCount != 1 || outboxCount != 1 {
		t.Fatalf("replayed finalization duplicated processing records: jobs=%d outbox=%d", jobCount, outboxCount)
	}
	validation, err := service.GetMediaValidation(ctx, recording.ID, owner.userID, owner.deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if validation.State != "accepted" || validation.VerifiedContentType != "audio/wav" ||
		validation.ContainerFormat != "riff-wav" || validation.Codec != "pcm_s16le" ||
		validation.VerifiedDurationMS != 1 || !validation.DurationMismatch || !validation.ContentTypeMismatch {
		t.Fatalf("unexpected verified media metadata: %+v", validation)
	}
	verifiedSource, err := processing.NewVerifiedMediaSource(pool, store, 128)
	if err != nil {
		t.Fatal(err)
	}
	verifiedMedia, err := verifiedSource.OpenVerified(ctx, recording.ID, owner.userID, owner.deviceID)
	if err != nil {
		t.Fatal(err)
	}
	verifiedBytes, err := io.ReadAll(verifiedMedia.Body)
	if err != nil {
		_ = verifiedMedia.Body.Close()
		t.Fatal(err)
	}
	verifier, ok := verifiedMedia.Body.(interface{ Verified() bool })
	if !ok || !verifier.Verified() || !bytes.Equal(verifiedBytes, audio) ||
		verifiedMedia.Size != int64(len(audio)) || verifiedMedia.SHA256 != fullHash || verifiedMedia.ContentType != "audio/wav" {
		_ = verifiedMedia.Body.Close()
		t.Fatal("MinIO-backed verified source did not return exact accepted media bytes and metadata")
	}
	if err = verifiedMedia.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = verifiedSource.OpenVerified(ctx, recording.ID, other.userID, other.deviceID); !errors.Is(err, processing.ErrNotEligible) {
		t.Fatalf("cross-user verified media access=%v, want not eligible", err)
	}
	validationResponse := performRecordingRequest(handler, http.MethodGet,
		"/v1/recording-validations/"+recording.ID, owner.token, nil, nil)
	if validationResponse.Code != http.StatusOK {
		t.Fatalf("validation API status=%d body=%s", validationResponse.Code, validationResponse.Body.String())
	}
	otherValidation := performRecordingRequest(handler, http.MethodGet,
		"/v1/recording-validations/"+recording.ID, other.token, nil, nil)
	if otherValidation.Code != http.StatusNotFound {
		t.Fatalf("cross-user validation status=%d body=%s", otherValidation.Code, otherValidation.Body.String())
	}
	if strings.Contains(finalized.Body.String(), "object_key") {
		t.Fatal("object storage key leaked in API response")
	}
	eventResponse := performRecordingRequest(handler, http.MethodGet, "/v1/recording-events/"+recording.ID, owner.token, nil, nil)
	if eventResponse.Code != http.StatusOK {
		t.Fatalf("recording events status=%d body=%s", eventResponse.Code, eventResponse.Body.String())
	}
	var eventPayload struct {
		Events []RecordingEvent `json:"events"`
	}
	if err := json.Unmarshal(eventResponse.Body.Bytes(), &eventPayload); err != nil {
		t.Fatal(err)
	}
	if len(eventPayload.Events) != 3 || eventPayload.Events[0].EventType != "created" ||
		eventPayload.Events[1].EventType != "finalizing" || eventPayload.Events[2].EventType != "uploaded" {
		t.Fatalf("unexpected lifecycle audit history: %+v", eventPayload.Events)
	}
	otherEvents := performRecordingRequest(handler, http.MethodGet, "/v1/recording-events/"+recording.ID, other.token, nil, nil)
	if otherEvents.Code != http.StatusNotFound {
		t.Fatalf("cross-user event access status=%d body=%s", otherEvents.Code, otherEvents.Body.String())
	}
	otherAccess := performRecordingRequest(handler, http.MethodGet, "/v1/recordings/"+recording.ID, other.token, nil, nil)
	if otherAccess.Code != http.StatusNotFound {
		t.Fatalf("cross-user recording access status=%d body=%s", otherAccess.Code, otherAccess.Body.String())
	}
	var finalObjectKey string
	if err := pool.QueryRow(ctx, "SELECT object_key FROM recordings WHERE id=$1", recording.ID).Scan(&finalObjectKey); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Head(ctx, finalObjectKey); err != nil {
		t.Fatalf("final object missing after finalize: %v", err)
	}
	var metadataSize int64
	var metadataHash string
	if err := pool.QueryRow(ctx, "SELECT size_bytes,sha256_hex FROM storage_objects WHERE object_key=$1", finalObjectKey).Scan(&metadataSize, &metadataHash); err != nil {
		t.Fatal(err)
	}
	if metadataSize != int64(len(audio)) || metadataHash != fullHash {
		t.Fatalf("storage metadata mismatch: size=%d hash=%s", metadataSize, metadataHash)
	}
	for i := 0; i < 10; i++ {
		_ = service.ProcessCleanup(ctx)
	}
	if _, err := pool.Exec(ctx, "UPDATE recordings SET uploaded_at=now()-interval '48 hours' WHERE id=$1", recording.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.ScheduleRetention(ctx); err != nil {
		t.Fatal(err)
	}
	deleted := performRecordingRequest(handler, http.MethodDelete, "/v1/recordings/"+recording.ID, owner.token, nil, nil)
	if deleted.Code != http.StatusAccepted {
		t.Fatalf("delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	tombstoneEvents, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(tombstoneEvents) != 2 || tombstoneEvents[0].ReasonCode != "retention_expired" ||
		tombstoneEvents[1].ReasonCode != "user_requested" || tombstoneEvents[0].RecordingRef == recording.ID {
		t.Fatalf("retention and user deletion intents were not durably recorded opaquely: %+v", tombstoneEvents)
	}
	service.store = &failDeleteOnceStore{Store: store, fail: true}
	if err := service.ProcessCleanup(ctx); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("injected cleanup failure=%v, want storage unavailable", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE recording_cleanup_jobs SET next_attempt_at=now()-interval '1 second' WHERE recording_id=$1 AND state='pending'", recording.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		_ = service.ProcessCleanup(ctx)
	}
	got, err := service.GetRecording(ctx, recording.ID, owner.userID, owner.deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "deleted" || got.DeletedAt == nil {
		t.Fatalf("recording not marked deleted: %+v", got)
	}
	var metadataCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM storage_objects WHERE object_key=$1", finalObjectKey).Scan(&metadataCount); err != nil {
		t.Fatal(err)
	}
	if metadataCount != 0 {
		t.Fatalf("storage metadata remains after deletion: %d", metadataCount)
	}
	finalEvents, err := service.ListEvents(ctx, recording.ID, owner.userID, owner.deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(finalEvents) != 5 || finalEvents[3].EventType != "deletion_requested" || finalEvents[4].EventType != "deleted" {
		t.Fatalf("deletion lifecycle was not auditable: %+v", finalEvents)
	}
	if _, err = store.Head(ctx, finalObjectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
		t.Fatalf("final object still exists after cleanup: %v", err)
	}
}

func TestRecordingLimitsAndMediaHeader(t *testing.T) {
	service := &Service{limits: Limits{MaxBytes: 128, MaxDuration: time.Hour}}
	if err := service.ValidateCreateRequest(CreateRequest{ContentType: "video/mp4", ExpectedSize: 64, ExpectedSHA256: strings.Repeat("a", 64), DurationMS: 1}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("video content type = %v, want invalid input", err)
	}
	if !matchesAudioHeader(syntheticWAV()[:16], "audio/wav") {
		t.Fatal("synthetic WAV header was rejected")
	}
	if matchesAudioHeader([]byte("not-an-audio-file"), "audio/wav") {
		t.Fatal("invalid WAV header was accepted")
	}
}

func TestFinalizationRecoversAfterObjectCommit(t *testing.T) {
	service, _, store, _, owner, _, ctx := newRecordingIntegration(t)
	audio := syntheticWAV()
	fullSum := sha256.Sum256(audio)
	fullHash := hex.EncodeToString(fullSum[:])
	session, err := service.CreateSession(ctx, owner.userID, owner.deviceID, "recover-finalize-key-01",
		CreateRequest{ContentType: "audio/wav", ExpectedSize: int64(len(audio)), ExpectedSHA256: fullHash, DurationMS: 1})
	if err != nil {
		t.Fatal(err)
	}
	for partNumber, start := range []int{0, 16, 32, 48} {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		part := audio[start:end]
		sum := sha256.Sum256(part)
		if _, err = service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, partNumber+1,
			bytes.NewReader(part), int64(len(part)), hex.EncodeToString(sum[:])); err != nil {
			t.Fatal(err)
		}
	}
	work, err := service.ClaimFinalize(ctx, owner.userID, owner.deviceID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Put(ctx, work.FinalObjectKey, bytes.NewReader(audio), int64(len(audio)), "audio/wav",
		map[string]string{"sha256": fullHash, "recording-id": session.RecordingID}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.pool.Exec(ctx, "UPDATE upload_sessions SET finalize_lease_until=now()-interval '1 second' WHERE id=$1", session.ID); err != nil {
		t.Fatal(err)
	}
	recording, err := service.Finalize(ctx, owner.userID, owner.deviceID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if recording.Status != "uploaded" || recording.SHA256 != fullHash {
		t.Fatalf("recovered finalization did not commit uploaded state: %+v", recording)
	}
}

func TestExpiredUploadSessionSchedulesPartCleanup(t *testing.T) {
	service, _, _, _, owner, _, ctx := newRecordingIntegration(t)
	audio := syntheticWAV()
	sum := sha256.Sum256(audio)
	session, err := service.CreateSession(ctx, owner.userID, owner.deviceID, "expire-upload-key-0001",
		CreateRequest{ContentType: "audio/wav", ExpectedSize: int64(len(audio)), ExpectedSHA256: hex.EncodeToString(sum[:]), DurationMS: 1})
	if err != nil {
		t.Fatal(err)
	}
	part := audio[:16]
	partSum := sha256.Sum256(part)
	if _, err = service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, 1, bytes.NewReader(part), int64(len(part)), hex.EncodeToString(partSum[:])); err != nil {
		t.Fatal(err)
	}
	if _, err = service.pool.Exec(ctx, "UPDATE upload_sessions SET expires_at=now()-interval '1 second' WHERE id=$1", session.ID); err != nil {
		t.Fatal(err)
	}
	if err = service.ExpireSessions(ctx); err != nil {
		t.Fatal(err)
	}
	got, _, err := service.GetSession(ctx, owner.userID, owner.deviceID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "expired" {
		t.Fatalf("session status=%s, want expired", got.Status)
	}
	recording, err := service.GetRecording(ctx, session.RecordingID, owner.userID, owner.deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if recording.Status != "expired" {
		t.Fatalf("recording status=%s, want expired", recording.Status)
	}
	for attempt := 0; attempt < 100; attempt++ {
		err = service.ProcessCleanup(ctx)
		if err == ErrNotFound {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if attempt == 99 {
			t.Fatal("expired upload cleanup queue did not drain")
		}
	}
	var pending int
	if err = service.pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1 AND state<>'succeeded'", session.RecordingID).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("expired upload staging cleanup pending jobs=%d", pending)
	}
}

func TestFinalizeRejectsMalformedMediaAndPersistsRejection(t *testing.T) {
	service, handler, _, pool, owner, _, ctx := newRecordingIntegration(t)
	audio := syntheticWAV()
	binary.LittleEndian.PutUint32(audio[4:8], 1) // valid RIFF signature, impossible declared RIFF length
	sum := sha256.Sum256(audio)
	session, err := service.CreateSession(ctx, owner.userID, owner.deviceID, "reject-media-key-0001",
		CreateRequest{ContentType: "audio/wav", ExpectedSize: int64(len(audio)), ExpectedSHA256: hex.EncodeToString(sum[:]), DurationMS: 1})
	if err != nil {
		t.Fatal(err)
	}
	for partNumber, start := range []int{0, 16, 32, 48} {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		part := audio[start:end]
		partSum := sha256.Sum256(part)
		if _, err = service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, partNumber+1,
			bytes.NewReader(part), int64(len(part)), hex.EncodeToString(partSum[:])); err != nil {
			t.Fatal(err)
		}
	}
	response := performRecordingRequest(handler, http.MethodPost,
		"/v1/recordings/uploads/"+session.ID+"/finalize", owner.token, nil, nil)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("malformed media finalize status=%d body=%s", response.Code, response.Body.String())
	}
	var state, errorCode, recordingStatus string
	if err = pool.QueryRow(ctx, "SELECT state,error_code FROM recording_media_validations WHERE recording_id=$1", session.RecordingID).
		Scan(&state, &errorCode); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", session.RecordingID).Scan(&recordingStatus); err != nil {
		t.Fatal(err)
	}
	if state != "rejected" || errorCode != "malformed_media" || recordingStatus != "failed" {
		t.Fatalf("invalid media was not rejected: validation=%s error=%s recording=%s", state, errorCode, recordingStatus)
	}
}

func TestRetentionAndCleanupRespectOperatorLegalHold(t *testing.T) {
	service, _, store, pool, owner, _, ctx := newRecordingIntegration(t)
	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	holdID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	objectKey := "recordings/legal-hold-" + recordingID + ".wav"
	audio := syntheticWAV()
	digest := sha256.Sum256(audio)
	hash := hex.EncodeToString(digest[:])
	if _, err = store.Put(ctx, objectKey, bytes.NewReader(audio), int64(len(audio)), "audio/wav", map[string]string{"sha256": hash}); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,expected_sha256,object_key,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',$4,$5,$6,now()-interval '48 hours')`,
		recordingID, owner.userID, owner.deviceID, len(audio), hash, objectKey); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO recording_retention_exceptions(
		id,recording_id,reason_code,reference_hash,created_by,expires_at
	) VALUES($1,$2,'legal_hold',$3,'operator-test',now()+interval '24 hours')`,
		holdID, recordingID, strings.Repeat("d", 64)); err != nil {
		t.Fatal(err)
	}
	if err = service.ScheduleRetention(ctx); err != nil {
		t.Fatal(err)
	}
	var cleanupJobs int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1", recordingID).Scan(&cleanupJobs); err != nil {
		t.Fatal(err)
	}
	if cleanupJobs != 0 {
		t.Fatalf("retention scheduled cleanup for a held recording: %d jobs", cleanupJobs)
	}

	if err = service.DeleteRecording(ctx, owner.userID, owner.deviceID, recordingID); err != nil {
		t.Fatal(err)
	}
	if err = service.ProcessCleanup(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cleanup should remain paused while the legal hold is active, got %v", err)
	}
	var heldJobs int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1 AND state='pending'", recordingID).Scan(&heldJobs); err != nil {
		t.Fatal(err)
	}
	if heldJobs != 1 {
		t.Fatalf("held cleanup jobs=%d, want 1 pending job", heldJobs)
	}
	if _, err = store.Head(ctx, objectKey); err != nil {
		t.Fatalf("held object was deleted: %v", err)
	}

	if _, err = pool.Exec(ctx, `UPDATE recording_retention_exceptions SET released_at=now(),
		released_by='operator-test',release_reason_code='hold_lifted' WHERE id=$1`, holdID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE recording_cleanup_jobs SET next_attempt_at='1970-01-01' WHERE recording_id=$1", recordingID); err != nil {
		t.Fatal(err)
	}
	if err = service.ProcessCleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var status string
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "deleted" {
		t.Fatalf("recording status after hold release=%s, want deleted", status)
	}
	if _, err = store.Head(ctx, objectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
		t.Fatalf("object remains after hold release and cleanup: %v", err)
	}
}

func TestRetentionHoldLifecycleIsWriteBeforeCommitAndFailsClosed(t *testing.T) {
	_, _, _, pool, first, _, ctx := newRecordingIntegration(t)
	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	objectKey := "recordings/retention-hold-test/" + recordingID + ".wav"
	digest := strings.Repeat("a", 64)
	if _, err = pool.Exec(ctx, `INSERT INTO recordings (
		id,user_id,device_id,status,content_type,expected_size,expected_sha256,
		actual_size,sha256_hex,object_key,duration_ms,uploaded_at
	) VALUES ($1,$2,$3,'uploaded','audio/wav',4,$4,4,$4,$5,100,now())`,
		recordingID, first.userID, first.deviceID, digest, objectKey); err != nil {
		t.Fatal(err)
	}

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identifierKey := bytes.Repeat([]byte{0x71}, 32)
	registerPath := filepath.Join(t.TempDir(), "register.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	service, err := retentionholds.New(pool, writer)
	if err != nil {
		t.Fatal(err)
	}
	holdID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	expiresAt := time.Now().UTC().Add(24 * time.Hour)
	create := retentionholds.CreateRequest{
		HoldID: holdID, RecordingID: recordingID, ReasonCode: "legal_hold",
		ReferenceHash: strings.Repeat("b", 64), CreatedBy: "privacy-operator",
		ExpiresAt: &expiresAt,
	}
	if err = service.Create(ctx, create); err != nil {
		t.Fatal(err)
	}
	if err = service.Create(ctx, create); err != nil {
		t.Fatalf("identical hold creation must be idempotent: %v", err)
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].EventType != "retention_hold_created" ||
		events[0].SchemaVersion != tombstones.SchemaVersion ||
		events[0].ReferenceHash != create.ReferenceHash || events[0].ActorRole != create.CreatedBy {
		t.Fatalf("expected schema v2 create event with non-sensitive evidence metadata, got %+v", events)
	}
	var registerHoldRef string
	if err = pool.QueryRow(ctx, "SELECT register_hold_ref FROM recording_retention_exceptions WHERE id=$1", holdID).Scan(&registerHoldRef); err != nil {
		t.Fatal(err)
	}
	if registerHoldRef == "" || registerHoldRef != events[0].HoldRef {
		t.Fatalf("database did not persist the stable opaque hold reference: db=%q event=%q", registerHoldRef, events[0].HoldRef)
	}
	raw, err := os.ReadFile(registerPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{first.userID, recordingID, holdID} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("external register contains a canonical identifier")
		}
	}
	if !bytes.Contains(raw, []byte(create.ReferenceHash)) {
		t.Fatal("external register omitted the validated non-sensitive reference hash")
	}

	if err = service.Release(ctx, retentionholds.ReleaseRequest{
		HoldID: holdID, ReleasedBy: "privacy-operator", ReleaseReasonCode: "expiry_confirmed",
	}); err == nil {
		t.Fatal("an unexpired hold must not be released as expiry-confirmed")
	}
	// A restore may regenerate the local row UUID; the persisted register_hold_ref
	// must keep the immutable external hold identity stable across that change.
	recoveredHoldID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	// pg_restore loads table rows before post-data triggers are recreated. Simulate
	// that restore boundary in this disposable integration schema, preserving the
	// stable external register reference while regenerating the local row UUID.
	if _, err = pool.Exec(ctx, "ALTER TABLE recording_retention_exceptions DISABLE TRIGGER USER"); err != nil {
		t.Fatalf("disable append-only guards for restore simulation: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE recording_retention_exceptions SET id=$2 WHERE id=$1", holdID, recoveredHoldID); err != nil {
		t.Fatalf("simulate restored hold row with a new local UUID: %v", err)
	}
	if _, err = pool.Exec(ctx, "ALTER TABLE recording_retention_exceptions ENABLE TRIGGER USER"); err != nil {
		t.Fatalf("restore append-only guards after restore simulation: %v", err)
	}
	release := retentionholds.ReleaseRequest{
		HoldID: recoveredHoldID, ReleasedBy: "privacy-operator", ReleaseReasonCode: "hold_lifted",
	}
	if err = service.Release(ctx, release); err != nil {
		t.Fatal(err)
	}
	if err = service.Release(ctx, release); err != nil {
		t.Fatalf("identical hold release must be idempotent: %v", err)
	}
	events, err = tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[1].EventType != "retention_hold_released" ||
		events[1].SchemaVersion != tombstones.SchemaVersion || events[1].ActorRole != release.ReleasedBy || events[1].HoldRef != registerHoldRef {
		t.Fatalf("expected immutable v2 create/release event pair with release actor role, got %+v", events)
	}
	raw, err = os.ReadFile(registerPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(recoveredHoldID)) {
		t.Fatal("external register contains the regenerated local hold row UUID")
	}
	var releasedAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT released_at FROM recording_retention_exceptions WHERE id=$1", recoveredHoldID).Scan(&releasedAt); err != nil {
		t.Fatal(err)
	}
	if releasedAt == nil {
		t.Fatal("database hold was not released")
	}

	// A register failure must prevent a new database hold from being committed.
	secondHoldID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	brokenWriter, err := tombstones.NewWriter(filepath.Join(t.TempDir(), "missing", "register.jsonl"), privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	brokenService, err := retentionholds.New(pool, brokenWriter)
	if err != nil {
		t.Fatal(err)
	}
	failedCreate := create
	failedCreate.HoldID = secondHoldID
	if err = brokenService.Create(ctx, failedCreate); err == nil {
		t.Fatal("hold creation must fail when the independent register is unavailable")
	}
	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_retention_exceptions WHERE id=$1", secondHoldID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("database hold committed despite external register failure")
	}

	// A failed release append must leave the database hold active.
	thirdHoldID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	third := create
	third.HoldID = thirdHoldID
	third.ReferenceHash = strings.Repeat("c", 64)
	if err = service.Create(ctx, third); err != nil {
		t.Fatal(err)
	}
	if err = brokenService.Release(ctx, retentionholds.ReleaseRequest{
		HoldID: thirdHoldID, ReleasedBy: "privacy-operator", ReleaseReasonCode: "hold_lifted",
	}); err == nil {
		t.Fatal("hold release must fail when the independent register is unavailable")
	}
	releasedAt = nil
	if err = pool.QueryRow(ctx, "SELECT released_at FROM recording_retention_exceptions WHERE id=$1", thirdHoldID).Scan(&releasedAt); err != nil {
		t.Fatal(err)
	}
	if releasedAt != nil {
		t.Fatal("database hold was released despite external register failure")
	}
}

func TestDeleteMetadataOnlyRecordingCompletesImmediately(t *testing.T) {
	service, _, _, pool, owner, _, ctx, _ := newRecordingIntegrationWithAuth(t)
	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,object_key
	) VALUES($1,$2,$3,'created','audio/wav','')`, recordingID, owner.userID, owner.deviceID); err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteRecording(ctx, owner.userID, owner.deviceID, recordingID); err != nil {
		t.Fatal(err)
	}
	var status string
	var deletedAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT status,deleted_at FROM recordings WHERE id=$1", recordingID).Scan(&status, &deletedAt); err != nil {
		t.Fatal(err)
	}
	if status != "deleted" || deletedAt == nil {
		t.Fatalf("metadata-only deletion status=%q deleted_at=%v, want deleted with completion timestamp", status, deletedAt)
	}
	var cleanupJobs int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1", recordingID).Scan(&cleanupJobs); err != nil {
		t.Fatal(err)
	}
	if cleanupJobs != 0 {
		t.Fatalf("metadata-only deletion created %d storage cleanup jobs, want 0", cleanupJobs)
	}
}

func TestDeleteRecordingWaitsForLocalVoxPipeErasureThenReconciles(t *testing.T) {
	service, _, store, pool, owner, other, ctx, _ := newRecordingIntegrationWithAuth(t)
	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	processingJobID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	audio := syntheticWAV()
	digest := sha256.Sum256(audio)
	hash := hex.EncodeToString(digest[:])
	objectKey := "recordings/final/" + recordingID
	if _, err = store.Put(ctx, objectKey, bytes.NewReader(audio), int64(len(audio)), "audio/wav", map[string]string{"sha256": hash}); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',$4,$4,$5,$5,$6,1000,now())`,
		recordingID, owner.userID, owner.deviceID, len(audio), hash, objectKey); err != nil {
		t.Fatal(err)
	}
	ingestionKey := "ingestion-idempotency-" + processingJobID
	if _, err = pool.Exec(ctx, `INSERT INTO processing_jobs(
		id,recording_id,workflow_version,provider,state,attempts,max_attempts,idempotency_key
	) VALUES($1,$2,'speech-v1','voxpipe','dispatching',1,5,$3)`, processingJobID, recordingID, ingestionKey); err != nil {
		t.Fatal(err)
	}

	if err = service.DeleteRecording(ctx, other.userID, other.deviceID, recordingID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant recording deletion=%v, want not found", err)
	}
	var crossTenantErasureCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_provider_erasure_jobs WHERE recording_id=$1", recordingID).Scan(&crossTenantErasureCount); err != nil {
		t.Fatal(err)
	}
	if crossTenantErasureCount != 0 {
		t.Fatalf("cross-tenant deletion created %d provider erasure jobs", crossTenantErasureCount)
	}
	tombstoneWriter := &countingRecordingDeletionTombstoneWriter{}
	service.SetRecordingDeletionTombstoneWriter(tombstoneWriter)
	startDeletes := make(chan struct{})
	deleteErrors := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-startDeletes
			deleteErrors <- service.DeleteRecording(ctx, owner.userID, owner.deviceID, recordingID)
		}()
	}
	close(startDeletes)
	for i := 0; i < 2; i++ {
		if deleteErr := <-deleteErrors; deleteErr != nil {
			t.Fatalf("concurrent duplicate recording deletion: %v", deleteErr)
		}
	}
	if got := tombstoneWriter.calls.Load(); got != 1 {
		t.Fatalf("duplicate deletion appended %d tombstones, want one", got)
	}
	var erasureCount, cleanupCount int64
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_provider_erasure_jobs WHERE processing_job_id=$1", processingJobID).Scan(&erasureCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1", recordingID).Scan(&cleanupCount); err != nil {
		t.Fatal(err)
	}
	if erasureCount != 1 || cleanupCount != 1 {
		t.Fatalf("duplicate deletion created extra durable operations: erasure=%d cleanup=%d", erasureCount, cleanupCount)
	}
	var providerSessionID, erasureKey, erasureState string
	if err = pool.QueryRow(ctx, `SELECT COALESCE(provider_session_id::text,''),erasure_idempotency_key,state
		FROM recording_provider_erasure_jobs WHERE processing_job_id=$1`, processingJobID).
		Scan(&providerSessionID, &erasureKey, &erasureState); err != nil {
		t.Fatal(err)
	}
	if providerSessionID != "" || erasureKey != "ghif-erasure:"+processingJobID || erasureState != "pending" {
		t.Fatalf("ambiguous in-flight create was not durably captured: session=%q key=%q state=%q",
			providerSessionID, erasureKey, erasureState)
	}

	if err = service.ProcessCleanup(ctx); err != nil {
		t.Fatalf("delete original GHif media: %v", err)
	}
	var status string
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "deletion_pending" {
		t.Fatalf("recording was marked deleted before VoxPipe local erasure: %s", status)
	}

	erasureID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE recording_provider_erasure_jobs
		SET provider_session_id=gen_random_uuid(),provider_erasure_id=$2,state='completed',provider_local_state='completed',
			provider_end_to_end_state='pending',provider_state='pending',completed_at=now(),updated_at=now()
		WHERE processing_job_id=$1`, processingJobID, erasureID); err != nil {
		t.Fatal(err)
	}
	if err = service.ReconcileDeletionFinalization(ctx); err != nil {
		t.Fatalf("reconcile deletion after local provider erasure: %v", err)
	}
	var deletedAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT status,deleted_at FROM recordings WHERE id=$1", recordingID).Scan(&status, &deletedAt); err != nil {
		t.Fatal(err)
	}
	if status != "deleted" || deletedAt == nil {
		t.Fatalf("recording was not finalized after both local erasure gates: status=%s deleted_at=%v", status, deletedAt)
	}
	var localState, endToEndState, providerState string
	if err = pool.QueryRow(ctx, `SELECT provider_local_state,provider_end_to_end_state,provider_state
		FROM recording_provider_erasure_jobs WHERE processing_job_id=$1`, processingJobID).
		Scan(&localState, &endToEndState, &providerState); err != nil {
		t.Fatal(err)
	}
	if localState != "completed" || endToEndState != "pending" || providerState != "pending" {
		t.Fatalf("local deletion incorrectly claimed external provider/backup completion: local=%s e2e=%s provider=%s",
			localState, endToEndState, providerState)
	}
}

func TestAccountDeletionWaitsForLocalErasureButNotExternalProviderEvidence(t *testing.T) {
	service, _, store, pool, owner, _, ctx, identityService := newRecordingIntegrationWithAuth(t)
	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	processingJobID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	audio := syntheticWAV()
	digest := sha256.Sum256(audio)
	hash := hex.EncodeToString(digest[:])
	objectKey := "recordings/account-delete/" + recordingID
	if _, err = store.Put(ctx, objectKey, bytes.NewReader(audio), int64(len(audio)), "audio/wav", map[string]string{"sha256": hash}); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',$4,$4,$5,$5,$6,1000,now())`,
		recordingID, owner.userID, owner.deviceID, len(audio), hash, objectKey); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO processing_jobs(
		id,recording_id,workflow_version,provider,state,attempts,max_attempts,idempotency_key
	) VALUES($1,$2,'speech-v1','voxpipe','dispatching',1,5,$3)`,
		processingJobID, recordingID, "account-delete-ingestion-"+processingJobID); err != nil {
		t.Fatal(err)
	}
	deletion, err := identityService.RequestAccountDeletion(ctx, owner.userID, strings.Repeat("A", 43))
	if err != nil {
		t.Fatal(err)
	}
	if deletion.State != "local_cleanup_pending" || deletion.ProviderErasurePending != 1 {
		t.Fatalf("account deletion did not expose local and provider dependencies: %+v", deletion)
	}
	if err = service.ProcessCleanup(ctx); err != nil {
		t.Fatalf("delete original GHif media: %v", err)
	}
	var recordingStatus, accountState string
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&recordingStatus); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM account_deletion_requests WHERE user_id=$1", owner.userID).Scan(&accountState); err != nil {
		t.Fatal(err)
	}
	if recordingStatus != "deletion_pending" || accountState != "local_cleanup_pending" {
		t.Fatalf("account deletion completed before VoxPipe local erasure: recording=%s account=%s", recordingStatus, accountState)
	}

	erasureID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE recording_provider_erasure_jobs
		SET provider_session_id=gen_random_uuid(),provider_erasure_id=$2,state='completed',provider_local_state='completed',
			provider_end_to_end_state='pending',provider_state='pending',completed_at=now(),updated_at=now()
		WHERE processing_job_id=$1`, processingJobID, erasureID); err != nil {
		t.Fatal(err)
	}
	if err = service.ReconcileDeletionFinalization(ctx); err != nil {
		t.Fatalf("reconcile account deletion after local erasure: %v", err)
	}
	var deletedAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT status,deleted_at FROM recordings WHERE id=$1", recordingID).Scan(&recordingStatus, &deletedAt); err != nil {
		t.Fatal(err)
	}
	if recordingStatus != "deleted" || deletedAt == nil {
		t.Fatalf("recording did not finish local deletion: status=%s deleted_at=%v", recordingStatus, deletedAt)
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM account_deletion_requests WHERE user_id=$1", owner.userID).Scan(&accountState); err != nil {
		t.Fatal(err)
	}
	if accountState != "provider_pending" {
		t.Fatalf("local erasure was incorrectly treated as external provider/backup completion: %s", accountState)
	}
	var phone *string
	var localCompletedAt, completedAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT phone_e164,deletion_state FROM users WHERE id=$1", owner.userID).
		Scan(&phone, &accountState); err != nil {
		t.Fatal(err)
	}
	if phone != nil || accountState != "provider_pending" {
		t.Fatalf("account identity was not minimized while provider evidence remains pending: phone=%v state=%s", phone, accountState)
	}
	if err = pool.QueryRow(ctx, "SELECT local_completed_at,completed_at FROM account_deletion_requests WHERE user_id=$1", owner.userID).
		Scan(&localCompletedAt, &completedAt); err != nil {
		t.Fatal(err)
	}
	if localCompletedAt == nil || completedAt != nil {
		t.Fatalf("local and end-to-end completion timestamps were conflated: local=%v complete=%v", localCompletedAt, completedAt)
	}
}
