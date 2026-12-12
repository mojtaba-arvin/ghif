package recordings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/processing"
)

type composeFakeProvider struct {
	uploaded []byte
}

func (p *composeFakeProvider) Create(_ context.Context, request processing.CreateRequest, _ string) (processing.Session, error) {
	return processing.Session{
		ID: "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01", State: "created", UploadURL: "mock://upload",
		ExpectedSizeBytes: request.ExpectedSizeBytes, ExpectedSHA256: request.ExpectedSHA256,
	}, nil
}

func (p *composeFakeProvider) Upload(_ context.Context, _ processing.Session, body io.Reader, size int64) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return io.ErrUnexpectedEOF
	}
	p.uploaded = data
	return nil
}

func (p *composeFakeProvider) Finalize(_ context.Context, session processing.Session) (processing.AcceptedJob, error) {
	return processing.AcceptedJob{
		SessionID: session.ID, JobID: "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10", State: "pending",
	}, nil
}

func (p *composeFakeProvider) Status(_ context.Context, sessionID string) (processing.Status, error) {
	return processing.Status{SessionID: sessionID, State: "completed"}, nil
}

func (p *composeFakeProvider) Cancel(context.Context, string) error { return nil }

func (p *composeFakeProvider) GetResult(_ context.Context, sessionID, _ string, _, limit, offset int) (processing.IngestionResult, error) {
	sum := sha256.Sum256(p.uploaded)
	return processing.IngestionResult{
		SessionID: sessionID,
		State:     "completed",
		Result: &processing.TranscriptResult{
			SchemaVersion: "1.0.0",
			TranscriptID:  "cccccccc-cccc-4ccc-8ccc-cccccccccccc",
			Revision:      1,
			AssetID:       "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
			Language:      "en-US",
			Text:          "compose e2e transcript",
			Provider:      "fixture-provider",
			Model:         "fixture-model",
			AudioSHA256:   hex.EncodeToString(sum[:]),
			GeneratedAt:   time.Now().UTC(),
			Speakers:      []processing.TranscriptSpeaker{},
			Segments:      []processing.TranscriptSegment{},
			TotalSegments: 0,
			Offset:        offset,
			Limit:         limit,
		},
	}, nil
}

// TestComposeProcessingEndToEnd runs against the disposable PostgreSQL and
// MinIO services started by compose.e2e.yaml. The HTTP handlers and worker
// use their production constructors; only the external VoxPipe provider is fake.
func TestComposeProcessingEndToEnd(t *testing.T) {
	_, recordingsAPI, store, pool, owner, other, ctx, authService := newRecordingIntegrationWithAuth(t)
	audio := syntheticWAV()
	audioHash := sha256.Sum256(audio)
	hash := hex.EncodeToString(audioHash[:])

	createBody, err := json.Marshal(CreateRequest{
		ContentType: "audio/wav", ExpectedSize: int64(len(audio)),
		ExpectedSHA256: hash, DurationMS: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	created := performRecordingRequest(recordingsAPI, http.MethodPost, "/v1/recordings/uploads",
		owner.token, createBody, map[string]string{"Idempotency-Key": "compose-e2e-upload-0001"})
	if created.Code != http.StatusCreated {
		t.Fatalf("create upload status=%d body=%s", created.Code, created.Body.String())
	}
	var session Session
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	for partNumber, start := range []int{0, 16, 32, 48} {
		end := start + 16
		if end > len(audio) {
			end = len(audio)
		}
		part := audio[start:end]
		partHash := sha256.Sum256(part)
		response := performRecordingRequest(recordingsAPI, http.MethodPut,
			"/v1/recordings/uploads/"+session.ID+"/parts/"+strconv.Itoa(partNumber+1),
			owner.token, part, map[string]string{"X-Part-SHA256": hex.EncodeToString(partHash[:])})
		if response.Code != http.StatusOK {
			t.Fatalf("upload part %d status=%d body=%s", partNumber+1, response.Code, response.Body.String())
		}
	}
	finalized := performRecordingRequest(recordingsAPI, http.MethodPost,
		"/v1/recordings/uploads/"+session.ID+"/finalize", owner.token, nil, nil)
	if finalized.Code != http.StatusOK {
		t.Fatalf("finalize status=%d body=%s", finalized.Code, finalized.Body.String())
	}
	var recording Recording
	if err = json.Unmarshal(finalized.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	if recording.Status != "uploaded" || recording.SHA256 != hash {
		t.Fatalf("unexpected finalized recording: %+v", recording)
	}
	var jobs, outbox int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_jobs WHERE recording_id=$1", recording.ID).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_outbox o JOIN processing_jobs j ON j.id=o.job_id WHERE j.recording_id=$1", recording.ID).Scan(&outbox); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 || outbox != 1 {
		t.Fatalf("finalization created jobs=%d outbox=%d, want one each", jobs, outbox)
	}

	repository, err := processing.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	source, err := processing.NewVerifiedMediaSource(pool, store, 128)
	if err != nil {
		t.Fatal(err)
	}
	provider := &composeFakeProvider{}
	worker, err := processing.NewWorker(repository, provider, source, processing.WorkerConfig{
		LeaseDuration: time.Minute,
		PollInterval:  time.Second,
		Retry:         processing.RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(provider.uploaded, audio) {
		t.Fatal("fake provider did not receive the exact verified MinIO object bytes")
	}
	if _, err = pool.Exec(ctx, "UPDATE processing_jobs SET next_attempt_at=now()-interval '1 second' WHERE recording_id=$1", recording.ID); err != nil {
		t.Fatal(err)
	}
	if err = worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE recording_id=$1", recording.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "succeeded" {
		t.Fatalf("worker result state=%s, want succeeded", state)
	}

	resultsAPI := processing.NewHTTPHandler(repository, authService)
	result := performRecordingRequest(resultsAPI, http.MethodGet,
		"/v1/recordings/"+recording.ID+"/processing/result", owner.token, nil, nil)
	if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "compose e2e transcript") {
		t.Fatalf("authenticated result status=%d body=%s", result.Code, result.Body.String())
	}
	crossUser := performRecordingRequest(resultsAPI, http.MethodGet,
		"/v1/recordings/"+recording.ID+"/processing/result", other.token, nil, nil)
	if crossUser.Code != http.StatusNotFound {
		t.Fatalf("cross-user result status=%d, want 404", crossUser.Code)
	}
}

func TestComposeRemoteVaultPartTransferUsesMinIO(t *testing.T) {
	recordingService, _, _, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	var err error
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	audio := syntheticWAV()
	audioHash := sha256.Sum256(audio)
	durationMS := int64(1)

	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "remote-vault-compose-metadata-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var createdRecording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &createdRecording); err != nil {
		t.Fatal(err)
	}
	sessionBody, err := json.Marshal(remoteVaultUploadCreateRequest{
		ExpectedSizeBytes: int64(len(audio)),
		ExpectedSHA256:    hex.EncodeToString(audioHash[:]),
		ContentTypeHint:   "audio/wav",
		DurationMS:        &durationMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	createdSession := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+createdRecording.RecordingID+"/uploads", owner, string(sessionBody),
		"remote-vault-compose-session-0001")
	if createdSession.Code != http.StatusCreated {
		t.Fatalf("upload session create status=%d body=%s", createdSession.Code, createdSession.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(createdSession.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

	expectedParts := (len(audio) + 15) / 16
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
			t.Fatalf("Remote Vault part %d status=%d body=%s", partNumber, response.Code, response.Body.String())
		}
	}

	_, parts, err := recordingService.GetSession(ctx, owner.userID, owner.deviceID, session.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != expectedParts {
		t.Fatalf("stored part count=%d, want %d", len(parts), expectedParts)
	}
	for _, part := range parts {
		if part.Status != "stored" || part.ReceivedAt.IsZero() {
			t.Fatalf("part was not durably stored in MinIO: %+v", part)
		}
	}

	get := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/uploads/"+session.UploadID, owner, "", "")
	if get.Code != http.StatusOK {
		t.Fatalf("Remote Vault upload GET status=%d body=%s", get.Code, get.Body.String())
	}
	var projected remoteVaultUploadSessionResponse
	if err = json.Unmarshal(get.Body.Bytes(), &projected); err != nil {
		t.Fatal(err)
	}
	if len(projected.ReceivedParts) != expectedParts {
		t.Fatalf("Remote Vault received_parts=%d, want %d", len(projected.ReceivedParts), expectedParts)
	}
}

type composeBlockingStore struct {
	delegate    objectstore.Store
	started     chan struct{}
	release     chan struct{}
	startOnce   sync.Once
	releaseOnce sync.Once
}

func (s *composeBlockingStore) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string, metadata map[string]string) (objectstore.ObjectInfo, error) {
	info, err := s.delegate.Put(ctx, key, body, size, contentType, metadata)
	if err == nil && strings.HasPrefix(key, "recordings/staging/") {
		s.startOnce.Do(func() {
			close(s.started)
			<-s.release
		})
	}
	return info, err
}

func (s *composeBlockingStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.delegate.Get(ctx, key)
}

func (s *composeBlockingStore) Head(ctx context.Context, key string) (objectstore.ObjectInfo, error) {
	return s.delegate.Head(ctx, key)
}

func (s *composeBlockingStore) Delete(ctx context.Context, key string) error {
	return s.delegate.Delete(ctx, key)
}

func (s *composeBlockingStore) unblock() {
	s.releaseOnce.Do(func() { close(s.release) })
}

type composeSignalReader struct {
	io.Reader
	readComplete chan struct{}
	once         sync.Once
}

func (r *composeSignalReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err == io.EOF {
		r.once.Do(func() { close(r.readComplete) })
	}
	return n, err
}

func remoteVaultPartRequestWithReader(
	t *testing.T,
	handler http.Handler,
	principal testPrincipal,
	uploadID string,
	partNumber int,
	body io.Reader,
	contentLength int64,
	contentRange string,
	contentDigest string,
) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPut,
		"/v1/uploads/"+uploadID+"/parts/"+strconv.Itoa(partNumber), body)
	request.ContentLength = contentLength
	request.Header.Set("Authorization", "Bearer "+principal.token)
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("Content-Range", contentRange)
	request.Header.Set("Content-Digest", contentDigest)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func createComposeRemoteVaultUploadSession(t *testing.T, handler http.Handler, owner testPrincipal, key string) string {
	t.Helper()
	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, key+"-metadata")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err := json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	duration := int64(1)
	sessionBody, err := json.Marshal(remoteVaultUploadCreateRequest{
		ExpectedSizeBytes: 60,
		ExpectedSHA256:    strings.Repeat("a", 64),
		ContentTypeHint:   "audio/wav",
		DurationMS:        &duration,
	})
	if err != nil {
		t.Fatal(err)
	}
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, string(sessionBody), key+"-session")
	if created.Code != http.StatusCreated {
		t.Fatalf("upload session create status=%d body=%s", created.Code, created.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	return session.UploadID
}

func TestComposeDurabilityDUR001LostPartResponseAndRetry(t *testing.T) {
	recordingService, _, store, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	uploadID := createComposeRemoteVaultUploadSession(t, handler, owner, "dur001-compose-0001")

	part := []byte("RIFF\x04\x00\x00\x00WAVEfmt ")
	contentRange := "bytes 0-15/60"
	digest := remoteVaultContentDigest(part)
	// The client intentionally discards this response after the server commits
	// the MinIO object and PostgreSQL receipt, modelling a lost network response.
	lostResponse := remoteVaultPartRequest(t, handler, owner, uploadID, 1, part, contentRange, digest, nil)
	if lostResponse.Code != http.StatusOK {
		t.Fatalf("initial part write status=%d body=%s", lostResponse.Code, lostResponse.Body.String())
	}

	get := remoteVaultRecordingRequest(t, handler, http.MethodGet, "/v1/uploads/"+uploadID, owner, "", "")
	if get.Code != http.StatusOK {
		t.Fatalf("GET after lost part response status=%d body=%s", get.Code, get.Body.String())
	}
	var projection remoteVaultUploadSessionResponse
	if err := json.Unmarshal(get.Body.Bytes(), &projection); err != nil {
		t.Fatal(err)
	}
	if len(projection.ReceivedParts) != 1 {
		t.Fatalf("durable received_parts=%+v, want exactly one part", projection.ReceivedParts)
	}
	receipt := projection.ReceivedParts[0]
	if receipt.PartNumber != 1 || receipt.SizeBytes != int64(len(part)) ||
		receipt.SHA256 != remoteVaultPartSHA256(part) || receipt.ReceivedAt.IsZero() {
		t.Fatalf("GET did not expose the durable part receipt: %+v", receipt)
	}

	var objectKey, status, storedHash string
	var actualSize int64
	if err := pool.QueryRow(ctx, `SELECT object_key,status,actual_size,sha256_hex FROM upload_parts WHERE session_id=$1 AND part_number=1`,
		uploadID).Scan(&objectKey, &status, &actualSize, &storedHash); err != nil {
		t.Fatal(err)
	}
	if status != "stored" || actualSize != int64(len(part)) || storedHash != remoteVaultPartSHA256(part) {
		t.Fatalf("durable receipt row status=%s size=%d hash=%s", status, actualSize, storedHash)
	}
	object, err := store.Get(ctx, objectKey)
	if err != nil {
		t.Fatalf("read durable staging object: %v", err)
	}
	storedBytes, readErr := io.ReadAll(object)
	closeErr := object.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if !bytes.Equal(storedBytes, part) {
		t.Fatalf("durable object bytes differ: got=%q want=%q", storedBytes, part)
	}

	retry := remoteVaultPartRequest(t, handler, owner, uploadID, 1, part, contentRange, digest, nil)
	if retry.Code != http.StatusOK {
		t.Fatalf("identical retry status=%d body=%s", retry.Code, retry.Body.String())
	}
	var replayed remoteVaultPartReceiptResponse
	if err = json.Unmarshal(retry.Body.Bytes(), &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed != receipt {
		t.Fatalf("identical retry changed durable receipt: first=%+v replay=%+v", receipt, replayed)
	}
}

func TestComposeDurabilityDUR002ConcurrentIdenticalPartPuts(t *testing.T) {
	recordingService, _, store, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	uploadID := createComposeRemoteVaultUploadSession(t, handler, owner, "dur002-compose-0001")

	part := []byte("RIFF\\x04\\x00\\x00\\x00WAVEfmt ")
	contentRange := "bytes 0-15/60"
	digest := remoteVaultContentDigest(part)
	blocker := &composeBlockingStore{
		delegate: store,
		started:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	recordingService.store = blocker
	defer blocker.unblock()

	firstResponse := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		firstResponse <- remoteVaultPartRequest(t, handler, owner, uploadID, 1, part, contentRange, digest, nil)
	}()
	<-blocker.started

	bodyRead := make(chan struct{})
	secondResponse := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		reader := &composeSignalReader{Reader: bytes.NewReader(part), readComplete: bodyRead}
		secondResponse <- remoteVaultPartRequestWithReader(t, handler, owner, uploadID, 1, reader,
			int64(len(part)), contentRange, digest)
	}()
	select {
	case <-bodyRead:
		// The second request reached the identical in-flight claim and consumed
		// its own body while the first request is held before receipt commit.
	case response := <-secondResponse:
		blocker.unblock()
		<-firstResponse
		t.Fatalf("identical in-flight retry returned before reading body: status=%d body=%s", response.Code, response.Body.String())
	case <-time.After(5 * time.Second):
		blocker.unblock()
		<-firstResponse
		<-secondResponse
		t.Fatal("identical in-flight retry did not reach the body verification path")
	}
	blocker.unblock()
	first := <-firstResponse
	second := <-secondResponse
	for index, response := range []*httptest.ResponseRecorder{first, second} {
		if response == nil || response.Code != http.StatusOK {
			if response == nil {
				t.Fatalf("concurrent identical part request %d returned no response", index)
			}
			t.Fatalf("concurrent identical part request %d status=%d body=%s", index, response.Code, response.Body.String())
		}
	}
	var receipts [2]remoteVaultPartReceiptResponse
	if err := json.Unmarshal(first.Body.Bytes(), &receipts[0]); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(second.Body.Bytes(), &receipts[1]); err != nil {
		t.Fatal(err)
	}
	if receipts[0] != receipts[1] {
		t.Fatalf("concurrent identical callers received different receipts: first=%+v second=%+v", receipts[0], receipts[1])
	}

	_, parts, err := recordingService.GetSession(ctx, owner.userID, owner.deviceID, uploadID)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 || parts[0].Status != "stored" || parts[0].SHA256 != remoteVaultPartSHA256(part) {
		t.Fatalf("durable part inventory after concurrent identical PUTs: %+v", parts)
	}
	var partCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM upload_parts WHERE session_id=$1 AND part_number=1", uploadID).Scan(&partCount); err != nil {
		t.Fatal(err)
	}
	if partCount != 1 {
		t.Fatalf("concurrent identical PUTs created %d part rows, want one", partCount)
	}
	var partID, objectKey, status, storedHash string
	var actualSize int64
	if err = pool.QueryRow(ctx, `SELECT id,object_key,status,actual_size,sha256_hex FROM upload_parts WHERE session_id=$1 AND part_number=1`,
		uploadID).Scan(&partID, &objectKey, &status, &actualSize, &storedHash); err != nil {
		t.Fatal(err)
	}
	if status != "stored" || actualSize != int64(len(part)) || storedHash != remoteVaultPartSHA256(part) {
		t.Fatalf("stored part row status=%s size=%d hash=%s", status, actualSize, storedHash)
	}
	var cleanupCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE part_id=$1", partID).Scan(&cleanupCount); err != nil {
		t.Fatal(err)
	}
	if cleanupCount != 0 {
		t.Fatalf("concurrent identical PUTs created %d cleanup jobs", cleanupCount)
	}
	object, err := store.Get(ctx, objectKey)
	if err != nil {
		t.Fatal(err)
	}
	storedBytes, readErr := io.ReadAll(object)
	closeErr := object.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if !bytes.Equal(storedBytes, part) {
		t.Fatalf("stored object bytes differ after concurrent identical PUTs")
	}
}

func TestComposeDurabilityDUR003ConcurrentDifferentPartPayloadsHaveSingleWinner(t *testing.T) {
	recordingService, _, store, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	uploadID := createComposeRemoteVaultUploadSession(t, handler, owner, "dur003-compose-0001")

	firstPayload := []byte("RIFF\\x04\\x00\\x00\\x00WAVEfmt ")
	secondPayload := append([]byte(nil), firstPayload...)
	secondPayload[15] = 'x'
	contentRange := "bytes 0-15/60"
	blocker := &composeBlockingStore{
		delegate: store,
		started:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	recordingService.store = blocker
	defer blocker.unblock()

	firstResponse := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		firstResponse <- remoteVaultPartRequest(t, handler, owner, uploadID, 1, firstPayload,
			contentRange, remoteVaultContentDigest(firstPayload), nil)
	}()
	<-blocker.started

	loser := remoteVaultPartRequest(t, handler, owner, uploadID, 1, secondPayload,
		contentRange, remoteVaultContentDigest(secondPayload), nil)
	if loser.Code != http.StatusConflict || !strings.Contains(loser.Body.String(), "PART_CONFLICT") {
		blocker.unblock()
		<-firstResponse
		t.Fatalf("different in-flight payload status=%d body=%s, want 409 PART_CONFLICT", loser.Code, loser.Body.String())
	}
	blocker.unblock()
	winner := <-firstResponse
	if winner == nil || winner.Code != http.StatusOK {
		if winner == nil {
			t.Fatal("winning part request returned no response")
		}
		t.Fatalf("winning part request status=%d body=%s", winner.Code, winner.Body.String())
	}

	expectedHash := remoteVaultPartSHA256(firstPayload)
	_, parts, err := recordingService.GetSession(ctx, owner.userID, owner.deviceID, uploadID)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 || parts[0].Status != "stored" || parts[0].SHA256 != expectedHash {
		t.Fatalf("stored part does not match the winning payload: %+v want_sha=%s", parts, expectedHash)
	}
	var partCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM upload_parts WHERE session_id=$1 AND part_number=1", uploadID).Scan(&partCount); err != nil {
		t.Fatal(err)
	}
	if partCount != 1 {
		t.Fatalf("conflicting PUTs created %d part rows, want one", partCount)
	}
	var partID, objectKey, status, storedHash string
	var actualSize int64
	if err = pool.QueryRow(ctx, `SELECT id,object_key,status,actual_size,sha256_hex FROM upload_parts WHERE session_id=$1 AND part_number=1`,
		uploadID).Scan(&partID, &objectKey, &status, &actualSize, &storedHash); err != nil {
		t.Fatal(err)
	}
	if status != "stored" || actualSize != int64(len(firstPayload)) || storedHash != expectedHash {
		t.Fatalf("winner row status=%s size=%d hash=%s", status, actualSize, storedHash)
	}
	var cleanupCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE part_id=$1", partID).Scan(&cleanupCount); err != nil {
		t.Fatal(err)
	}
	if cleanupCount != 0 {
		t.Fatalf("losing payload created %d cleanup jobs or overwrote the winner", cleanupCount)
	}
	object, err := store.Get(ctx, objectKey)
	if err != nil {
		t.Fatal(err)
	}
	storedBytes, readErr := io.ReadAll(object)
	closeErr := object.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if !bytes.Equal(storedBytes, firstPayload) {
		t.Fatalf("object bytes do not match winning payload")
	}
}

// failFinalObjectHeadOnce simulates a process failure after the final object is
// durably written to MinIO but before the PostgreSQL completion transaction.
type failFinalObjectHeadOnce struct {
	delegate objectstore.Store
	finalPut bool
	failed   bool
}

func (s *failFinalObjectHeadOnce) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string, metadata map[string]string) (objectstore.ObjectInfo, error) {
	info, err := s.delegate.Put(ctx, key, body, size, contentType, metadata)
	if err == nil && strings.HasPrefix(key, "recordings/final/") {
		s.finalPut = true
	}
	return info, err
}

func (s *failFinalObjectHeadOnce) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.delegate.Get(ctx, key)
}

func (s *failFinalObjectHeadOnce) Head(ctx context.Context, key string) (objectstore.ObjectInfo, error) {
	if s.finalPut && !s.failed && strings.HasPrefix(key, "recordings/final/") {
		s.failed = true
		return objectstore.ObjectInfo{}, errors.New("injected crash boundary after durable final object write")
	}
	return s.delegate.Head(ctx, key)
}

func (s *failFinalObjectHeadOnce) Delete(ctx context.Context, key string) error {
	return s.delegate.Delete(ctx, key)
}

func TestComposeRemoteVaultFinalizeRecoveryAfterProcessRestart(t *testing.T) {
	recordingService, _, store, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	var err error
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	audio := syntheticWAV()
	audioHash := sha256.Sum256(audio)
	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "restart-finalize-metadata-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	duration := int64(1)
	sessionBody, err := json.Marshal(remoteVaultUploadCreateRequest{
		ExpectedSizeBytes: int64(len(audio)), ExpectedSHA256: hex.EncodeToString(audioHash[:]),
		ContentTypeHint: "audio/wav", DurationMS: &duration,
	})
	if err != nil {
		t.Fatal(err)
	}
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, string(sessionBody), "restart-finalize-session-0001")
	if created.Code != http.StatusCreated {
		t.Fatalf("upload create status=%d body=%s", created.Code, created.Body.String())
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
			t.Fatalf("part %d status=%d body=%s", partNumber, response.Code, response.Body.String())
		}
	}

	limits := Limits{MaxBytes: 128, PartBytes: 16, MaxParts: 8, SessionTTL: time.Hour, Retention: 24 * time.Hour, MaxDuration: time.Hour}
	// Recreate the service after all part writes, before finalization. PostgreSQL
	// receipts and MinIO objects must be sufficient to resume without client guesswork.
	restartedUploadService, err := NewService(pool, store, limits)
	if err != nil {
		t.Fatal(err)
	}
	_, recoveredParts, err := restartedUploadService.GetSession(ctx, owner.userID, owner.deviceID, session.UploadID)
	if err != nil {
		t.Fatalf("load upload after service restart: %v", err)
	}
	if len(recoveredParts) != 4 {
		t.Fatalf("restart recovered %d durable parts, want 4", len(recoveredParts))
	}
	crashingStore := &failFinalObjectHeadOnce{delegate: store}
	crashingService, err := NewService(pool, crashingStore, limits)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = crashingService.Finalize(ctx, owner.userID, owner.deviceID, session.UploadID); !errors.Is(err, ErrStorageUnavailable) {
		t.Fatalf("injected process boundary error=%v, want ErrStorageUnavailable", err)
	}
	if !crashingStore.failed {
		t.Fatal("fault injection did not occur after the final object was written")
	}
	var finalKey, uploadState string
	if err = pool.QueryRow(ctx, "SELECT COALESCE(final_object_key,''),status FROM upload_sessions WHERE id=$1", session.UploadID).Scan(&finalKey, &uploadState); err != nil {
		t.Fatal(err)
	}
	if finalKey == "" || uploadState != "finalizing" {
		t.Fatalf("crash boundary was not durably represented: final_key=%q state=%q", finalKey, uploadState)
	}
	if _, err = store.Head(ctx, finalKey); err != nil {
		t.Fatalf("final object was not durable in MinIO after simulated crash: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE upload_sessions SET finalize_lease_until=now()-interval '1 second' WHERE id=$1", session.UploadID); err != nil {
		t.Fatal(err)
	}

	// A new Service instance models a restarted API/worker process. It must
	// recover from PostgreSQL state and the already-written MinIO final object.
	restarted, err := NewService(pool, store, limits)
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.RecoverFinalizations(ctx); err != nil {
		t.Fatalf("recover finalization after restart: %v", err)
	}
	completed, err := restarted.Finalize(ctx, owner.userID, owner.deviceID, session.UploadID)
	if err != nil {
		t.Fatalf("idempotent finalize after recovery: %v", err)
	}
	if completed.Status != "uploaded" || completed.SHA256 != hex.EncodeToString(audioHash[:]) {
		t.Fatalf("recovered recording=%+v, want uploaded with verified digest", completed)
	}
	var jobs, outbox int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_jobs WHERE recording_id=$1", recording.RecordingID).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM processing_outbox o JOIN processing_jobs j ON j.id=o.job_id WHERE j.recording_id=$1", recording.RecordingID).Scan(&outbox); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 || outbox != 1 {
		t.Fatalf("recovered finalize duplicated/lost durable dispatch: jobs=%d outbox=%d", jobs, outbox)
	}
}

func TestComposeRemoteVaultExpiryCleanupRecoveryAfterProcessRestart(t *testing.T) {
	recordingService, _, store, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	var err error
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "restart-expiry-metadata-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	part := append([]byte("RIFF"), []byte{4, 0, 0, 0}...)
	part = append(part, []byte("WAVEfmt ")...)
	sessionBody := `{"expected_size_bytes":32,"expected_sha256":"` + strings.Repeat("a", 64) + `"}`
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, sessionBody, "restart-expiry-session-0001")
	if created.Code != http.StatusCreated {
		t.Fatalf("upload create status=%d body=%s", created.Code, created.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	stored := remoteVaultPartRequest(t, handler, owner, session.UploadID, 1, part,
		"bytes 0-15/32", remoteVaultContentDigest(part), nil)
	if stored.Code != http.StatusOK {
		t.Fatalf("part status=%d body=%s", stored.Code, stored.Body.String())
	}
	var objectKey string
	if err = pool.QueryRow(ctx, "SELECT object_key FROM upload_parts WHERE session_id=$1 AND part_number=1", session.UploadID).Scan(&objectKey); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE upload_sessions SET expires_at=now()-interval '1 second' WHERE id=$1", session.UploadID); err != nil {
		t.Fatal(err)
	}
	if err = recordingService.ExpireSessions(ctx); err != nil {
		t.Fatal(err)
	}

	// Claiming a cleanup lease then deleting the MinIO object models a worker
	// process dying after DeleteObject but before its PostgreSQL completion.
	jobID, claimedKey, _, _, err := recordingService.ClaimCleanup(ctx)
	if err != nil {
		t.Fatalf("claim cleanup: %v", err)
	}
	if claimedKey != objectKey {
		t.Fatalf("cleanup claimed %q, want %q", claimedKey, objectKey)
	}
	if err = store.Delete(ctx, objectKey); err != nil {
		t.Fatalf("delete object before simulated crash: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE recording_cleanup_jobs SET lease_until=now()-interval '1 second' WHERE id=$1", jobID); err != nil {
		t.Fatal(err)
	}

	// Recreate the service to model worker restart. Delete is idempotent and
	// missing object verification must allow the durable ledger to complete.
	restarted, err := NewService(pool, store, Limits{MaxBytes: 128, PartBytes: 16, MaxParts: 8, SessionTTL: time.Hour, Retention: 24 * time.Hour, MaxDuration: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.ProcessCleanup(ctx); err != nil {
		t.Fatalf("cleanup recovery after restart: %v", err)
	}
	var state, partState string
	if err = pool.QueryRow(ctx, "SELECT state FROM recording_cleanup_jobs WHERE id=$1", jobID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT status FROM upload_parts WHERE session_id=$1 AND part_number=1", session.UploadID).Scan(&partState); err != nil {
		t.Fatal(err)
	}
	if state != "succeeded" || partState != "deleted" {
		t.Fatalf("cleanup recovery states job=%q part=%q, want succeeded/deleted", state, partState)
	}
	if _, err = store.Head(ctx, objectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
		t.Fatalf("expired staged object still exists after cleanup recovery: %v", err)
	}
}

func TestComposeRemoteVaultCancellationAndFinalizeRaceIsSerialized(t *testing.T) {
	recordingService, _, store, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	var err error
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	audio := syntheticWAV()
	audioHash := sha256.Sum256(audio)
	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "cancel-race-metadata-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	duration := int64(1)
	body, err := json.Marshal(remoteVaultUploadCreateRequest{
		ExpectedSizeBytes: int64(len(audio)), ExpectedSHA256: hex.EncodeToString(audioHash[:]),
		ContentTypeHint: "audio/wav", DurationMS: &duration,
	})
	if err != nil {
		t.Fatal(err)
	}
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, string(body), "cancel-race-session-0001")
	if created.Code != http.StatusCreated {
		t.Fatalf("session create status=%d body=%s", created.Code, created.Body.String())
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
		response := remoteVaultPartRequest(t, handler, owner, session.UploadID, partNumber, part, contentRange, remoteVaultContentDigest(part), nil)
		if response.Code != http.StatusOK {
			t.Fatalf("part %d status=%d body=%s", partNumber, response.Code, response.Body.String())
		}
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var cancelResponse, finalizeResponse *httptest.ResponseRecorder
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		cancelResponse = remoteVaultRecordingRequest(t, handler, http.MethodDelete, "/v1/uploads/"+session.UploadID, owner, "", "")
	}()
	go func() {
		defer wg.Done()
		<-start
		finalizeResponse = remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/uploads/"+session.UploadID+"/complete", owner, "", "cancel-race-complete-0001")
	}()
	close(start)
	wg.Wait()
	if cancelResponse == nil || finalizeResponse == nil {
		t.Fatal("race did not produce both operation results")
	}
	cancelOK := cancelResponse.Code == http.StatusAccepted
	finalizeOK := finalizeResponse.Code == http.StatusOK || finalizeResponse.Code == http.StatusAccepted
	if cancelOK == finalizeOK {
		t.Fatalf("exactly one lifecycle transition must win: cancel=%d %s finalize=%d %s",
			cancelResponse.Code, cancelResponse.Body.String(), finalizeResponse.Code, finalizeResponse.Body.String())
	}
	if !cancelOK && cancelResponse.Code != http.StatusConflict {
		t.Fatalf("losing cancellation status=%d body=%s, want 409", cancelResponse.Code, cancelResponse.Body.String())
	}
	if !finalizeOK && finalizeResponse.Code != http.StatusConflict {
		t.Fatalf("losing finalization status=%d body=%s, want 409", finalizeResponse.Code, finalizeResponse.Body.String())
	}
	var finalState string
	if err = pool.QueryRow(ctx, "SELECT status FROM upload_sessions WHERE id=$1", session.UploadID).Scan(&finalState); err != nil {
		t.Fatal(err)
	}
	if cancelOK && finalState != "cancelled" {
		t.Fatalf("cancel won but durable state=%q", finalState)
	}
	if finalizeOK && finalState != "completed" && finalState != "finalizing" {
		t.Fatalf("finalize won but durable state=%q", finalState)
	}

	// If finalization won but its response was accepted/in-progress, recover
	// the expired lease as a restarted worker would. If cancellation won,
	// cleanup the staged parts through the same durable worker.
	limits := Limits{MaxBytes: 128, PartBytes: 16, MaxParts: 8, SessionTTL: time.Hour, Retention: 24 * time.Hour, MaxDuration: time.Hour}
	restarted, err := NewService(pool, store, limits)
	if err != nil {
		t.Fatal(err)
	}
	if cancelOK {
		for i := 0; i < 10; i++ {
			err = restarted.ProcessCleanup(ctx)
			if errors.Is(err, ErrNotFound) {
				break
			}
			if err != nil {
				t.Fatalf("cleanup after cancellation: %v", err)
			}
		}
	} else if finalState == "finalizing" {
		if _, err = pool.Exec(ctx, "UPDATE upload_sessions SET finalize_lease_until=now()-interval '1 second' WHERE id=$1", session.UploadID); err != nil {
			t.Fatal(err)
		}
		if err = restarted.RecoverFinalizations(ctx); err != nil {
			t.Fatalf("recover winning finalize: %v", err)
		}
	}
}
