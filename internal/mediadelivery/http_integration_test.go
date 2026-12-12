package mediadelivery

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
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
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

type deliveryFixture struct {
	pool        *pgxpool.Pool
	store       *objectstore.MinIO
	handler     http.Handler
	recordingID string
	objectKey   string
	audio       []byte
	sha         string
	ownerToken  string
	otherToken  string
	ownerDevice string
	auth        *identity.Service
}

func newTestUUID(t *testing.T) string {
	t.Helper()
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	value := hex.EncodeToString(raw[:])
	return value[:8] + "-" + value[8:12] + "-" + value[12:16] + "-" + value[16:20] + "-" + value[20:]
}

func newDeliveryFixture(t *testing.T) *deliveryFixture {
	t.Helper()
	databaseURL := os.Getenv("GHIF_TEST_DATABASE_URL")
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	if databaseURL == "" || endpoint == "" {
		t.Skip("media delivery integration services are not configured")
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
	store, err := objectstore.NewMinIO(ctx, objectstore.MinIOConfig{
		Endpoint:  endpoint,
		AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"),
		Bucket:    os.Getenv("GHIF_TEST_S3_BUCKET"),
		Region:    "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := identity.NewTokenManager(privateKey, "delivery-test", "ghif-delivery-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	auth, err := identity.NewService(identity.NewRepository(pool), identity.DisabledDelivery{}, tokens,
		[]byte(strings.Repeat("p", 32)), []byte(strings.Repeat("r", 32)))
	if err != nil {
		t.Fatal(err)
	}

	makePrincipal := func() (string, string) {
		userID := newTestUUID(t)
		deviceID := newTestUUID(t)
		sessionID := newTestUUID(t)
		familyID := newTestUUID(t)
		phone := "+1999" + strings.ReplaceAll(userID, "-", "")[:10]
		if _, err := pool.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, phone); err != nil {
			t.Fatal(err)
		}
		clientDeviceID := "delivery-" + strings.ReplaceAll(deviceID, "-", "")[:12]
		if _, err := pool.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Delivery test','other')",
			deviceID, userID, clientDeviceID); err != nil {
			t.Fatal(err)
		}
		refresh := make([]byte, 32)
		if _, err := rand.Read(refresh); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO sessions(id,user_id,device_id,family_id,refresh_token_hash,expires_at) VALUES($1,$2,$3,$4,$5,$6)",
			sessionID, userID, deviceID, familyID, refresh, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		token, _, err := tokens.Issue(userID, sessionID)
		if err != nil {
			t.Fatal(err)
		}
		return token, deviceID
	}
	ownerToken, ownerDevice := makePrincipal()
	otherToken, _ := makePrincipal()

	audio := make([]byte, 60)
	copy(audio[0:4], "RIFF")
	audio[4] = 52
	copy(audio[8:12], "WAVE")
	copy(audio[12:16], "fmt ")
	audio[16] = 16
	audio[20] = 1
	audio[22] = 1
	audio[24] = 0x40
	audio[25] = 0x1f
	audio[28] = 0x80
	audio[29] = 0x3e
	audio[32] = 2
	audio[34] = 16
	copy(audio[36:40], "data")
	audio[40] = 16
	sum := sha256.Sum256(audio)
	digest := hex.EncodeToString(sum[:])
	recordingID := newTestUUID(t)
	objectKey := "recordings/final/" + newTestUUID(t)
	if _, err = store.Put(ctx, objectKey, bytes.NewReader(audio), int64(len(audio)), "audio/wav", map[string]string{"sha256": digest}); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO recordings(id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at)
		SELECT $1,u.id,d.id,'uploaded','audio/mpeg',$2,$2,$3,$3,$4,999,now()
		FROM users u JOIN devices d ON d.user_id=u.id WHERE d.id=$5`, recordingID, len(audio), digest, objectKey, ownerDevice)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO recording_media_validations(recording_id,state,declared_content_type,declared_duration_ms,
		verified_content_type,container_format,codec,sample_rate,channels,bits_per_sample,verified_duration_ms,data_bytes,metadata_bytes,
		content_type_mismatch,duration_mismatch)
		VALUES($1,'accepted','audio/mpeg',999,'audio/wav','riff-wav','pcm_s16le',8000,1,16,1,16,16,true,true)`, recordingID)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := auth.Authenticate(ctx, ownerToken)
	if err != nil {
		t.Fatalf("fixture access token is not valid: %v", err)
	}
	if principal.UserID == "" || principal.DeviceID != ownerDevice {
		t.Fatalf("unexpected fixture principal: user=%s device=%s expected_device=%s", principal.UserID, principal.DeviceID, ownerDevice)
	}
	var eligibleRows int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM recordings r
		JOIN devices d ON d.id=r.device_id
		JOIN recording_media_validations v ON v.recording_id=r.id
		WHERE r.id=$1 AND r.user_id=$2 AND r.device_id=$3 AND d.revoked_at IS NULL
			AND r.status='uploaded' AND r.deleted_at IS NULL AND v.state='accepted'`,
		recordingID, principal.UserID, principal.DeviceID).Scan(&eligibleRows); err != nil {
		t.Fatal(err)
	}
	if eligibleRows != 1 {
		t.Fatalf("fixture recording not eligible: rows=%d recording=%s user=%s device=%s", eligibleRows, recordingID, principal.UserID, principal.DeviceID)
	}
	mediaHandler, err := NewHTTPHandler(pool, store, auth, 512<<20)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /v1/recording-media/{recordingID}", mediaHandler)
	mux.Handle("GET /v1/recording-downloads/{recordingID}", mediaHandler)
	mux.Handle("GET /remote-vault/v1/recordings/{recordingID}/content", mediaHandler)
	t.Cleanup(func() {
		_ = store.Delete(context.Background(), objectKey)
	})
	return &deliveryFixture{
		pool: pool, store: store, handler: mux, recordingID: recordingID, objectKey: objectKey,
		audio: audio, sha: digest, ownerToken: ownerToken, otherToken: otherToken,
		ownerDevice: ownerDevice, auth: auth,
	}
}

func requestMedia(handler http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func TestAuthorizedMediaDeliveryVerifiesAndStreamsOnlyOwnedAssets(t *testing.T) {
	f := newDeliveryFixture(t)
	path := "/remote-vault/v1/recordings/" + f.recordingID + "/content"
	other := requestMedia(f.handler, path, f.otherToken)
	if other.Code != http.StatusNotFound {
		t.Fatalf("cross-user read status=%d", other.Code)
	}
	got := requestMedia(f.handler, path, f.ownerToken)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), f.audio) {
		t.Fatalf("media response status=%d bytes=%d", got.Code, got.Body.Len())
	}
	if got.Header().Get("Content-Type") != "application/octet-stream" || got.Header().Get("Content-Length") != "60" ||
		got.Header().Get("Accept-Ranges") != "bytes" || got.Header().Get("Content-Digest") != "sha-256=:"+base64.StdEncoding.EncodeToString(mustDecodeSHA(t, f.sha))+":" ||
		got.Header().Get("ETag") != `"`+f.sha+`"` || !strings.Contains(got.Header().Get("Content-Disposition"), "inline") {
		t.Fatalf("unexpected media headers: %v", got.Header())
	}
	if strings.Contains(got.Body.String(), f.objectKey) || strings.Contains(got.Header().Get("Content-Disposition"), f.objectKey) {
		t.Fatal("storage object key leaked")
	}
	rangeRequest := httptest.NewRequest(http.MethodGet, path, nil)
	rangeRequest.Header.Set("Authorization", "Bearer "+f.ownerToken)
	rangeRequest.Header.Set("Range", "bytes=0-9")
	rangeResponse := httptest.NewRecorder()
	f.handler.ServeHTTP(rangeResponse, rangeRequest)
	rangeDigest := sha256.Sum256(f.audio[:10])
	if rangeResponse.Code != http.StatusPartialContent || !bytes.Equal(rangeResponse.Body.Bytes(), f.audio[:10]) ||
		rangeResponse.Header().Get("Content-Range") != "bytes 0-9/60" ||
		rangeResponse.Header().Get("Content-Length") != "10" ||
		rangeResponse.Header().Get("Content-Digest") != "sha-256=:"+base64.StdEncoding.EncodeToString(rangeDigest[:])+":" {
		t.Fatalf("invalid range response: status=%d headers=%v body=%x", rangeResponse.Code, rangeResponse.Header(), rangeResponse.Body.Bytes())
	}
	multipleRanges := httptest.NewRequest(http.MethodGet, path, nil)
	multipleRanges.Header.Set("Authorization", "Bearer "+f.ownerToken)
	multipleRanges.Header.Set("Range", "bytes=0-1,2-3")
	invalidRangeResponse := httptest.NewRecorder()
	f.handler.ServeHTTP(invalidRangeResponse, multipleRanges)
	if invalidRangeResponse.Code != http.StatusRequestedRangeNotSatisfiable ||
		invalidRangeResponse.Header().Get("Content-Range") != "bytes */60" ||
		!strings.Contains(invalidRangeResponse.Body.String(), `"code":"INVALID_RANGE"`) {
		t.Fatalf("multiple ranges must be rejected: status=%d headers=%v", invalidRangeResponse.Code, invalidRangeResponse.Header())
	}
	changedRepresentation := httptest.NewRequest(http.MethodGet, path, nil)
	changedRepresentation.Header.Set("Authorization", "Bearer "+f.ownerToken)
	changedRepresentation.Header.Set("Range", "bytes=0-9")
	changedRepresentation.Header.Set("If-Range", `"stale-etag"`)
	fullResponse := httptest.NewRecorder()
	f.handler.ServeHTTP(fullResponse, changedRepresentation)
	if fullResponse.Code != http.StatusOK || !bytes.Equal(fullResponse.Body.Bytes(), f.audio) {
		t.Fatalf("If-Range mismatch must return full representation: status=%d", fullResponse.Code)
	}
	download := requestMedia(f.handler, "/v1/recording-downloads/"+f.recordingID, f.ownerToken)
	if download.Code != http.StatusOK || !strings.Contains(download.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download response status=%d headers=%v", download.Code, download.Header())
	}
}

func TestRemoteVaultMediaDeliveryReturnsStateConflictForUnavailableOwnedRecordings(t *testing.T) {
	f := newDeliveryFixture(t)
	remotePath := "/remote-vault/v1/recordings/" + f.recordingID + "/content"
	states := []string{"created", "uploading", "finalizing", "deletion_pending", "deleted", "failed", "expired", "cancelled"}
	for _, state := range states {
		deleted := state == "deleted"
		if _, err := f.pool.Exec(context.Background(),
			"UPDATE recordings SET status=$2,deleted_at=CASE WHEN $3 THEN now() ELSE NULL END WHERE id=$1",
			f.recordingID, state, deleted); err != nil {
			t.Fatalf("set recording state %q: %v", state, err)
		}
		got := requestMedia(f.handler, remotePath, f.ownerToken)
		if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), `"code":"STATE_CONFLICT"`) {
			t.Fatalf("Remote Vault state %q status=%d body=%s, want 409 STATE_CONFLICT", state, got.Code, got.Body.String())
		}
	}
	if _, err := f.pool.Exec(context.Background(),
		"UPDATE recordings SET status='uploaded',deleted_at=NULL WHERE id=$1", f.recordingID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(context.Background(),
		"UPDATE recording_media_validations SET state='rejected',error_code='validation_rejected' WHERE recording_id=$1", f.recordingID); err != nil {
		t.Fatal(err)
	}
	got := requestMedia(f.handler, remotePath, f.ownerToken)
	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), `"code":"STATE_CONFLICT"`) {
		t.Fatalf("Remote Vault rejected media status=%d body=%s, want 409 STATE_CONFLICT", got.Code, got.Body.String())
	}

	// Preserve the legacy core media route's historical not-found projection.
	legacy := requestMedia(f.handler, "/v1/recording-media/"+f.recordingID, f.ownerToken)
	if legacy.Code != http.StatusNotFound {
		t.Fatalf("legacy core route status=%d, want 404", legacy.Code)
	}
}

func TestMediaDeliveryRejectsMissingCorruptAndDeletedObjects(t *testing.T) {
	f := newDeliveryFixture(t)
	path := "/v1/recording-media/" + f.recordingID
	if err := f.store.Delete(context.Background(), f.objectKey); err != nil {
		t.Fatal(err)
	}
	if got := requestMedia(f.handler, path, f.ownerToken); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing object status=%d", got.Code)
	}
	corrupt := append([]byte(nil), f.audio...)
	corrupt[45] = 1
	if _, err := f.store.Put(context.Background(), f.objectKey, bytes.NewReader(corrupt), int64(len(corrupt)), "audio/wav", map[string]string{"sha256": f.sha}); err != nil {
		t.Fatal(err)
	}
	if got := requestMedia(f.handler, path, f.ownerToken); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("corrupt object status=%d", got.Code)
	}
	if _, err := f.pool.Exec(context.Background(), "UPDATE recordings SET status='deleted',deleted_at=now() WHERE id=$1", f.recordingID); err != nil {
		t.Fatal(err)
	}
	if got := requestMedia(f.handler, path, f.ownerToken); got.Code != http.StatusNotFound {
		t.Fatalf("deleted recording status=%d", got.Code)
	}
}

type blockingStore struct {
	objectstore.Store
	mu      sync.Mutex
	gets    int
	started chan struct{}
	reader  *blockingReader
}

func (s *blockingStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	s.gets++
	n := s.gets
	s.mu.Unlock()
	if n == 2 {
		s.reader = &blockingReader{ctx: ctx, closed: make(chan struct{})}
		close(s.started)
		return s.reader, nil
	}
	return s.Store.Get(ctx, key)
}

type blockingReader struct {
	ctx    context.Context
	closed chan struct{}
	once   sync.Once
}

func (r *blockingReader) Read([]byte) (int, error) {
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

func (r *blockingReader) Close() error {
	r.once.Do(func() { close(r.closed) })
	return nil
}

func TestMediaDeliveryCancellationClosesReaderAndReleasesDeletionLock(t *testing.T) {
	f := newDeliveryFixture(t)
	blocked := &blockingStore{Store: f.store, started: make(chan struct{})}
	handler, err := NewHTTPHandler(f.pool, blocked, f.auth, 512<<20)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /v1/recording-media/{recordingID}", handler)
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/v1/recording-media/"+f.recordingID, nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+f.ownerToken)
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		mux.ServeHTTP(response, req)
	}()
	select {
	case <-blocked.started:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("delivery did not reach streaming read")
	}

	deleteCtx, deleteCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	_, deleteErr := f.pool.Exec(deleteCtx, "UPDATE recordings SET status='deletion_pending' WHERE id=$1", f.recordingID)
	deleteCancel()
	if deleteErr == nil {
		cancel()
		t.Fatal("deletion did not wait for the active media read lock")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("media handler did not stop after client cancellation")
	}
	select {
	case <-blocked.reader.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream object reader was not closed after cancellation")
	}
	if _, err = f.pool.Exec(context.Background(), "UPDATE recordings SET status='deletion_pending' WHERE id=$1", f.recordingID); err != nil {
		t.Fatalf("deletion did not proceed after stream cancellation: %v", err)
	}
}

func TestParseRangeEnforcesSingleBoundedRange(t *testing.T) {
	if got, ok, oversized := parseRange("bytes=10-19", 100); !ok || oversized || got != (byteRange{start: 10, end: 19}) {
		t.Fatalf("unexpected explicit range: got=%+v ok=%v", got, ok)
	}
	if got, ok, oversized := parseRange("bytes=-10", 100); !ok || oversized || got != (byteRange{start: 90, end: 99}) {
		t.Fatalf("unexpected suffix range: got=%+v ok=%v", got, ok)
	}
	if got, ok, oversized := parseRange("bytes=90-", 100); !ok || oversized || got != (byteRange{start: 90, end: 99}) {
		t.Fatalf("unexpected open-ended range: got=%+v ok=%v", got, ok)
	}
	if _, ok, oversized := parseRange("bytes=0-8388608", 16<<20); ok || !oversized {
		t.Fatal("range larger than 8 MiB must be rejected")
	}
	if _, ok, oversized := parseRange("bytes=0-1,2-3", 100); ok || oversized {
		t.Fatal("multiple ranges must be rejected")
	}
	if _, ok, oversized := parseRange("bytes=100-101", 100); ok || oversized {
		t.Fatal("unsatisfiable range must be rejected")
	}
	oversizedRequest := httptest.NewRequest(http.MethodGet, "/v1/recordings/"+"00000000-0000-4000-8000-000000000001"+"/content", nil)
	oversizedRequest.Header.Set("Range", "bytes=0-8388608")
	_, ranged, oversized, valid := requestedRange(oversizedRequest, "\"etag\"", 16<<20)
	if !valid || ranged || !oversized {
		t.Fatalf("oversized range must be distinguished from malformed range: ranged=%v oversized=%v valid=%v", ranged, oversized, valid)
	}
	invalidRequest := httptest.NewRequest(http.MethodGet, "/v1/recordings/"+"00000000-0000-4000-8000-000000000001"+"/content", nil)
	invalidRequest.Header.Set("Range", "bytes=0-1,2-3")
	_, ranged, oversized, valid = requestedRange(invalidRequest, "\"etag\"", 100)
	if valid || ranged || oversized {
		t.Fatalf("malformed range must remain distinct from size limit: ranged=%v oversized=%v valid=%v", ranged, oversized, valid)
	}
}

func mustDecodeSHA(t *testing.T, value string) []byte {
	t.Helper()
	decoded, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}
