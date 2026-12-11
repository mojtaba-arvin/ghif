package recordings

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRemoteVaultVerifiedMediaFullRangeIfRangeAndTenantIsolation(t *testing.T) {
	recordingService, _, _, pool, owner, other, _, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)
	audio := syntheticWAV()
	audioHash := sha256.Sum256(audio)
	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "media-download-metadata-0001")
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err := json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	duration := int64(1)
	createBody, err := json.Marshal(remoteVaultUploadCreateRequest{
		ExpectedSizeBytes: int64(len(audio)), ExpectedSHA256: hex.EncodeToString(audioHash[:]),
		ContentTypeHint: "audio/wav", DurationMS: &duration,
	})
	if err != nil {
		t.Fatal(err)
	}
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, string(createBody), "media-download-upload-0001")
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
		response := remoteVaultPartRequest(t, handler, owner, session.UploadID, partNumber, part, contentRange, remoteVaultContentDigest(part), nil)
		if response.Code != http.StatusOK {
			t.Fatalf("upload part %d status=%d body=%s", partNumber, response.Code, response.Body.String())
		}
	}
	finalized := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/uploads/"+session.UploadID+"/complete", owner, "", "media-download-finalize-0001")
	if finalized.Code != http.StatusOK {
		t.Fatalf("finalize status=%d body=%s", finalized.Code, finalized.Body.String())
	}

	download := func(principal testPrincipal, rangeValue, ifRange string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "/v1/recordings/"+recording.RecordingID+"/content", nil)
		request.Header.Set("Authorization", "Bearer "+principal.token)
		if rangeValue != "" {
			request.Header.Set("Range", rangeValue)
		}
		if ifRange != "" {
			request.Header.Set("If-Range", ifRange)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	full := download(owner, "", "")
	if full.Code != http.StatusOK || full.Body.Len() != len(audio) || full.Body.String() != string(audio) {
		t.Fatalf("full download status=%d bytes=%d body=%q", full.Code, full.Body.Len(), full.Body.String())
	}
	etag := "\"sha256-" + hex.EncodeToString(audioHash[:]) + "\""
	fullHash := sha256.Sum256(audio)
	if full.Header().Get("ETag") != etag ||
		full.Header().Get("Content-Digest") != "sha-256=:"+base64.StdEncoding.EncodeToString(fullHash[:])+":" ||
		full.Header().Get("Accept-Ranges") != "bytes" ||
		full.Header().Get("Cache-Control") != "private, no-store" ||
		full.Header().Get("Content-Length") != strconv.Itoa(len(audio)) {
		t.Fatalf("full download headers do not match verified representation: %v", full.Header())
	}

	ranged := download(owner, "bytes=0-15", etag)
	rangeHash := sha256.Sum256(audio[:16])
	if ranged.Code != http.StatusPartialContent || ranged.Body.String() != string(audio[:16]) ||
		ranged.Header().Get("Content-Range") != "bytes 0-15/"+strconv.Itoa(len(audio)) ||
		ranged.Header().Get("Content-Digest") != "sha-256=:"+base64.StdEncoding.EncodeToString(rangeHash[:])+":" ||
		ranged.Header().Get("ETag") != etag {
		t.Fatalf("range response status=%d headers=%v body=%q", ranged.Code, ranged.Header(), ranged.Body.String())
	}

	ifRangeMismatch := download(owner, "bytes=0-15", "\"stale-etag\"")
	if ifRangeMismatch.Code != http.StatusOK || ifRangeMismatch.Body.String() != string(audio) {
		t.Fatalf("If-Range mismatch must return full representation: status=%d body=%q", ifRangeMismatch.Code, ifRangeMismatch.Body.String())
	}
	invalidRange := download(owner, "bytes=0-1,4-5", "")
	if invalidRange.Code != http.StatusRequestedRangeNotSatisfiable ||
		invalidRange.Header().Get("Content-Range") != "bytes */"+strconv.Itoa(len(audio)) ||
		!strings.Contains(invalidRange.Body.String(), "RANGE_NOT_SATISFIABLE") {
		t.Fatalf("multiple ranges must be rejected: status=%d headers=%v", invalidRange.Code, invalidRange.Header())
	}
	crossTenant := download(other, "", "")
	if crossTenant.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant media access status=%d, want 404", crossTenant.Code)
	}
}

func TestRemoteVaultUnavailableMetadataRecordingReturnsStateConflict(t *testing.T) {
	recordingService, _, _, pool, owner, _, _, authService := newRecordingIntegrationWithAuth(t)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)

	created := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, `{}`, "media-download-unavailable-0001")
	if created.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", created.Code, created.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err := json.Unmarshal(created.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	if recording.RecordingID == "" || recording.State != "created" {
		t.Fatalf("unexpected metadata-only recording: %+v", recording)
	}

	unavailable := remoteVaultRecordingRequest(t, handler, http.MethodGet,
		"/v1/recordings/"+recording.RecordingID+"/content", owner, "", "")
	if unavailable.Code != http.StatusConflict || !strings.Contains(unavailable.Body.String(), `"code":"STATE_CONFLICT"`) {
		t.Fatalf("unavailable metadata recording download status=%d body=%s, want 409 STATE_CONFLICT",
			unavailable.Code, unavailable.Body.String())
	}
}

func TestParseRemoteVaultByteRange(t *testing.T) {
	tests := []struct {
		name       string
		value      string
		size       int64
		wantStart  int64
		wantLength int64
		wantError  bool
	}{
		{name: "closed", value: "bytes=2-5", size: 10, wantStart: 2, wantLength: 4},
		{name: "open ended", value: "bytes=7-", size: 10, wantStart: 7, wantLength: 3},
		{name: "suffix", value: "bytes=-4", size: 10, wantStart: 6, wantLength: 4},
		{name: "suffix larger than object", value: "bytes=-20", size: 10, wantStart: 0, wantLength: 10},
		{name: "multiple ranges", value: "bytes=0-1,4-5", size: 10, wantError: true},
		{name: "start outside object", value: "bytes=10-", size: 10, wantError: true},
		{name: "reversed", value: "bytes=5-2", size: 10, wantError: true},
		{name: "range over limit", value: "bytes=0-8388608", size: 10 << 20, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			start, length, err := parseRemoteVaultByteRange(test.value, test.size)
			if (err != nil) != test.wantError {
				t.Fatalf("range error=%v wantError=%v", err, test.wantError)
			}
			if test.name == "range over limit" && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("oversized range error=%v, want ErrTooLarge", err)
			}
			if !test.wantError && (start != test.wantStart || length != test.wantLength) {
				t.Fatalf("range start=%d length=%d want %d/%d", start, length, test.wantStart, test.wantLength)
			}
		})
	}
}
