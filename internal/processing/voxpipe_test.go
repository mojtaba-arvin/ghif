package processing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testSessionID = "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01"
const testJobID = "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10"
const testDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func testClient(t *testing.T, server *httptest.Server, maxResponse int64, timeout time.Duration) *VoxPipeClient {
	t.Helper()
	client, err := NewVoxPipeClient(VoxPipeConfig{
		BaseURL: server.URL, BearerToken: "test-token",
		RequestTimeout: timeout, MaxResponseBytes: maxResponse,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestVoxPipeClientAllowsOnlyExplicitLocalProductHTTP(t *testing.T) {
	_, err := NewVoxPipeClient(VoxPipeConfig{
		BaseURL: "http://voxpipe-api:8080", BearerToken: "ephemeral-local-token",
		AllowInsecureHTTP: true, RequestTimeout: time.Second, MaxResponseBytes: 1024,
	})
	if err != nil {
		t.Fatalf("explicit private local product endpoint was rejected: %v", err)
	}
	if _, err = NewVoxPipeClient(VoxPipeConfig{
		BaseURL: "http://voxpipe-api:8080", BearerToken: "ephemeral-local-token",
		RequestTimeout: time.Second, MaxResponseBytes: 1024,
	}); err == nil {
		t.Fatal("private product HTTP must be rejected without the explicit local-only flag")
	}
	if _, err = NewVoxPipeClient(VoxPipeConfig{
		BaseURL: "http://voxpipe-fault-proxy:8080", BearerToken: "ephemeral-local-token",
		AllowInsecureHTTP: true, RequestTimeout: time.Second, MaxResponseBytes: 1024,
	}); err != nil {
		t.Fatalf("explicit E2E-only fault proxy was rejected: %v", err)
	}
	if _, err = NewVoxPipeClient(VoxPipeConfig{
		BaseURL: "http://voxpipe-fault-proxy:8080", BearerToken: "ephemeral-local-token",
		RequestTimeout: time.Second, MaxResponseBytes: 1024,
	}); err == nil {
		t.Fatal("fault proxy HTTP must be rejected without the explicit local-only flag")
	}
	if _, err = NewVoxPipeClient(VoxPipeConfig{
		BaseURL: "http://external.example.invalid:8080", BearerToken: "ephemeral-local-token",
		AllowInsecureHTTP: true, RequestTimeout: time.Second, MaxResponseBytes: 1024,
	}); err == nil {
		t.Fatal("local-only HTTP exception must not permit arbitrary hosts")
	}
}

func TestVoxPipeConsumerAPIContract(t *testing.T) {
	audio := []byte("verified-audio-bytes")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("authorization header missing")
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/ingestions":
			if r.Header.Get("Idempotency-Key") != "stable-job-key-0001" {
				t.Errorf("idempotency key missing")
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if _, ok := payload["tenant_id"]; ok {
				t.Error("tenant identifier must not be sent")
			}
			source, ok := payload["source"].(map[string]any)
			if !ok || source["kind"] != "file_upload" {
				t.Errorf("unexpected source: %#v", payload["source"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": testSessionID, "state": "created",
				"expected_size_bytes": len(audio), "expected_sha256": testDigest,
				"upload_url": "/v1/ingestions/" + testSessionID + "/content",
			})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/ingestions/"+testSessionID+"/content":
			if r.Header.Get("Content-Type") != "application/octet-stream" || r.ContentLength != int64(len(audio)) {
				t.Errorf("unexpected upload headers: %v", r.Header)
			}
			got, _ := io.ReadAll(r.Body)
			if !bytes.Equal(got, audio) {
				t.Errorf("uploaded bytes mismatch")
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/ingestions/"+testSessionID+"/finalize":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"session_id": testSessionID, "job_id": testJobID, "state": "pending",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/ingestions/"+testSessionID:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": testSessionID, "state": "completed", "asset_id": testSessionID,
				"created_at": time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
				"updated_at": time.Date(2026, 12, 15, 0, 1, 0, 0, time.UTC),
				"job": map[string]any{
					"job_id": testJobID, "state": "completed",
					"attempts": 1, "max_attempts": 5, "last_error_code": nil,
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/ingestions/"+testSessionID:
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := testClient(t, server, 4096, time.Second)
	session, err := client.Create(context.Background(), CreateRequest{
		ExpectedSizeBytes: int64(len(audio)), ExpectedSHA256: testDigest,
		ContentTypeHint: "audio/wav", SourceKind: "file_upload",
	}, "stable-job-key-0001")
	if err != nil {
		t.Fatal(err)
	}
	if session.ID != testSessionID || session.UploadURL != server.URL+"/v1/ingestions/"+testSessionID+"/content" {
		t.Fatalf("unexpected session: %+v", session)
	}
	if err = client.Upload(context.Background(), session, bytes.NewReader(audio), int64(len(audio))); err != nil {
		t.Fatal(err)
	}
	accepted, err := client.Finalize(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.JobID != testJobID || accepted.State != "pending" {
		t.Fatalf("unexpected accepted job: %+v", accepted)
	}
	status, err := client.Status(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "completed" || status.Job == nil || status.Job.State != "completed" {
		t.Fatalf("unexpected provider status: %+v", status)
	}
	if err = client.Cancel(context.Background(), session.ID); err != nil {
		t.Fatal(err)
	}
}

func TestVoxPipeCreateReplaysAcceptedRequestAfterLostResponse(t *testing.T) {
	var requests int
	var acceptedCount int
	var acceptedSession Session
	var acceptedKey string
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/ingestions" {
			http.NotFound(w, r)
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Errorf("read create request body: %v", err)
			return
		}
		key := r.Header.Get("Idempotency-Key")
		mu.Lock()
		requests++
		firstRequest := requests == 1
		if acceptedKey == "" {
			acceptedKey = key
			acceptedSession = Session{
				ID: testSessionID, State: "created", UploadURL: "/v1/ingestions/" + testSessionID + "/content",
				ExpectedSizeBytes: 1, ExpectedSHA256: testDigest,
			}
			acceptedCount++
		}
		session := acceptedSession
		acceptedKeySnapshot := acceptedKey
		mu.Unlock()

		if firstRequest {
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				t.Error("test server does not support connection hijacking")
				return
			}
			connection, _, err := hijacker.Hijack()
			if err != nil {
				t.Errorf("hijack accepted create response: %v", err)
				return
			}
			_ = connection.Close()
			return
		}
		if key != acceptedKeySnapshot {
			t.Errorf("retry idempotency key=%q, want %q", key, acceptedKeySnapshot)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": session.ID, "state": session.State,
			"expected_size_bytes": session.ExpectedSizeBytes, "expected_sha256": session.ExpectedSHA256,
			"upload_url": session.UploadURL,
		})
	}))
	defer server.Close()

	client := testClient(t, server, 4096, time.Second)
	request := CreateRequest{ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload"}
	_, err := client.Create(context.Background(), request, "stable-job-key-0001")
	var providerErr *ProviderError
	if !errors.As(err, &providerErr) || !providerErr.Retryable {
		t.Fatalf("first accepted create response loss error=%v, want retryable provider error", err)
	}

	session, err := client.Create(context.Background(), request, "stable-job-key-0001")
	if err != nil {
		t.Fatalf("retry did not reconcile the accepted create: %v", err)
	}
	if session.ID != testSessionID || session.ExpectedSizeBytes != 1 || session.ExpectedSHA256 != testDigest {
		t.Fatalf("retry returned unexpected provider session: %+v", session)
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 2 || acceptedCount != 1 || acceptedKey != "stable-job-key-0001" {
		t.Fatalf("requests=%d accepted=%d key=%q; want two requests, one accepted session and the same key", requests, acceptedCount, acceptedKey)
	}
}

func TestVoxPipeRejectsCompletedStatusWithoutAssetID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": testSessionID,
			"state":      "completed",
			"created_at": time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
			"updated_at": time.Date(2026, 12, 15, 0, 1, 0, 0, time.UTC),
			"job": map[string]any{
				"job_id": testJobID, "state": "completed",
				"attempts": 1, "max_attempts": 5, "last_error_code": nil,
			},
		})
	}))
	defer server.Close()
	client := testClient(t, server, 4096, time.Second)
	_, err := client.Status(context.Background(), testSessionID)
	if !errors.Is(err, ErrInvalidProviderResponse) {
		t.Fatalf("got %v, want invalid provider response for missing completed asset ID", err)
	}
}

func TestVoxPipeRejectsCrossOriginAndUnexpectedUploadPaths(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": testSessionID, "state": "created", "expected_size_bytes": 1,
			"expected_sha256": testDigest, "upload_url": "https://attacker.invalid/upload",
		})
	}))
	defer server.Close()
	client := testClient(t, server, 4096, time.Second)
	_, err := client.Create(context.Background(), CreateRequest{
		ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload",
	}, "stable-job-key-0001")
	if !errors.Is(err, ErrUnsafeUploadURL) {
		t.Fatalf("got %v, want unsafe upload URL", err)
	}
}

func TestVoxPipeClassifiesHTTPFailuresAndRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		status    int
		retryable bool
	}{
		{status: http.StatusUnauthorized, retryable: false},
		{status: http.StatusBadRequest, retryable: false},
		{status: http.StatusRequestTimeout, retryable: true},
		{status: http.StatusTooManyRequests, retryable: true},
		{status: http.StatusServiceUnavailable, retryable: true},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "2")
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": "upstream_busy"})
			}))
			defer server.Close()
			client := testClient(t, server, 4096, time.Second)
			_, err := client.Create(context.Background(), CreateRequest{
				ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload",
			}, "stable-job-key-0001")
			var providerErr *ProviderError
			if !errors.As(err, &providerErr) || providerErr.Retryable != tc.retryable || providerErr.StatusCode != tc.status {
				t.Fatalf("unexpected provider error: %#v (%v)", providerErr, err)
			}
			if tc.retryable && providerErr.RetryAfter != 2*time.Second {
				t.Fatalf("Retry-After=%s", providerErr.RetryAfter)
			}
		})
	}
}

func TestVoxPipeRejectsMalformedOversizedAndUnknownStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		body func(http.ResponseWriter)
		max  int64
	}{
		{name: "malformed", body: func(w http.ResponseWriter) { _, _ = io.WriteString(w, "{") }, max: 4096},
		{name: "oversized", body: func(w http.ResponseWriter) {
			_ = json.NewEncoder(w).Encode(map[string]string{"padding": strings.Repeat("x", 400)})
		}, max: 256},
		{name: "unknown state", body: func(w http.ResponseWriter) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": testSessionID, "state": "mystery", "expected_size_bytes": 1,
				"expected_sha256": testDigest, "upload_url": "/v1/ingestions/" + testSessionID + "/content",
			})
		}, max: 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				tc.body(w)
			}))
			defer server.Close()
			client := testClient(t, server, tc.max, time.Second)
			_, err := client.Create(context.Background(), CreateRequest{
				ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload",
			}, "stable-job-key-0001")
			if err == nil {
				t.Fatal("expected invalid provider response")
			}
		})
	}
}

func TestVoxPipeRequestTimeoutIsRetryable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	defer server.Close()
	client := testClient(t, server, 4096, 50*time.Millisecond)
	_, err := client.Create(context.Background(), CreateRequest{
		ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload",
	}, "stable-job-key-0001")
	var providerErr *ProviderError
	if !errors.As(err, &providerErr) || !providerErr.Retryable {
		t.Fatalf("timeout was not retryable: %v", err)
	}
}

func TestVoxPipeDoesNotFollowRedirects(t *testing.T) {
	var targetCalls int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCalls++
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	client := testClient(t, source, 4096, time.Second)
	_, err := client.Create(context.Background(), CreateRequest{
		ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload",
	}, "stable-job-key-0001")
	if err == nil {
		t.Fatal("expected redirect rejection")
	}
	if targetCalls != 0 {
		t.Fatal("redirect target was contacted")
	}
}

func TestVoxPipeClientRejectsUnboundedResponseConfiguration(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	_, err := NewVoxPipeClient(VoxPipeConfig{
		BaseURL: server.URL, BearerToken: "test-token",
		RequestTimeout: time.Second, MaxResponseBytes: (1 << 20) + 1,
	})
	if err == nil {
		t.Fatal("expected response limit above 1 MiB to be rejected")
	}
}

func TestVoxPipeRejectsRemoteHTTPBaseURL(t *testing.T) {
	_, err := NewVoxPipeClient(VoxPipeConfig{
		BaseURL: "http://voxpipe.example", BearerToken: "test-token",
		RequestTimeout: time.Second, MaxResponseBytes: 4096,
	})
	if err == nil {
		t.Fatal("remote VoxPipe API URL must require HTTPS")
	}
}

func TestVoxPipeRetrievesPinnedTenantResultPages(t *testing.T) {
	transcriptID := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	assetID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	speakerID := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	segmentID := "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/ingestions/"+testSessionID+"/result" {
			t.Fatalf("unexpected result request: %s %s", r.Method, r.URL.String())
		}
		if r.URL.Query().Get("limit") != "100" || r.URL.Query().Get("offset") != "0" ||
			r.URL.Query().Get("transcript_id") != transcriptID || r.URL.Query().Get("revision") != "2" {
			t.Fatalf("result selector/pagination missing: %s", r.URL.RawQuery)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatal("provider token missing")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": testSessionID, "state": "completed",
			"result": map[string]any{
				"schema_version": "1.0.0", "transcript_id": transcriptID, "revision": 2,
				"asset_id": assetID, "language": "fa-IR", "text": "سلام",
				"provider": "fixture-provider", "model": "fixture-model", "model_version": "v1",
				"audio_sha256": testDigest, "generated_at": "2026-12-03T00:00:00Z",
				"speakers": []any{map[string]any{"speaker_id": speakerID, "label": "speaker_1", "confidence": 0.99}},
				"segments": []any{map[string]any{
					"segment_id": segmentID, "start_ms": 0, "end_ms": 500, "text": "سلام",
					"speaker_id": speakerID, "confidence": 0.98,
					"words": []any{map[string]any{"word_index": 0, "start_ms": 0, "end_ms": 300, "text": "سلام"}},
				}},
				"total_segments": 1, "offset": 0, "limit": 100,
			},
		})
	}))
	defer server.Close()
	client := testClient(t, server, 1<<20, time.Second)
	result, err := client.GetResult(context.Background(), testSessionID, transcriptID, 2, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != "completed" || result.Result == nil || result.Result.Revision != 2 ||
		result.Result.Text != "سلام" || len(result.Result.Segments) != 1 ||
		len(result.Result.Segments[0].Words) != 1 {
		t.Fatalf("unexpected immutable transcript result: %#v", result)
	}
}

func TestVoxPipeResultStatesAndUnknownFields(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{name: "not ready", body: `{"session_id":"` + testSessionID + `","state":"not_ready"}`, want: "not_ready"},
		{name: "pending", body: `{"session_id":"` + testSessionID + `","state":"pending","error_code":"TRANSCRIPT_NOT_READY"}`, want: "pending"},
		{name: "failed", body: `{"session_id":"` + testSessionID + `","state":"failed","error_code":"STT_FAILED"}`, want: "failed"},
		{name: "unknown tenant field", body: `{"session_id":"` + testSessionID + `","state":"pending","tenant_id":"secret"}`, wantErr: true},
		{name: "unknown state", body: `{"session_id":"` + testSessionID + `","state":"ready"}`, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client := testClient(t, server, 4096, time.Second)
			got, err := client.GetResult(context.Background(), testSessionID, "", 0, 100, 0)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected result validation error")
				}
				return
			}
			if err != nil || got.State != tc.want {
				t.Fatalf("result state=%+v err=%v", got, err)
			}
		})
	}
}

func TestVoxPipeResultRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": testSessionID, "state": "pending", "padding": strings.Repeat("x", 400),
		})
	}))
	defer server.Close()
	client := testClient(t, server, 256, time.Second)
	if _, err := client.GetResult(context.Background(), testSessionID, "", 0, 100, 0); err == nil {
		t.Fatal("expected oversized provider response to be rejected")
	}
}
