package processing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testSessionID = "9c31a4d6-7d91-4a2a-a5a2-2b41d7a09a01"
const testJobID = "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10"
const testDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func testClient(t *testing.T, server *httptest.Server, maxResponse int64, timeout time.Duration) *VoxPipeClient {
	t.Helper()
	client, err := NewVoxPipeClient(VoxPipeConfig{BaseURL: server.URL, BearerToken: "test-token", RequestTimeout: timeout, MaxResponseBytes: maxResponse})
	if err != nil { t.Fatal(err) }
	return client
}

func TestVoxPipeConsumerAPIContract(t *testing.T) {
	audio := []byte("verified-audio-bytes")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" { t.Errorf("authorization header missing") }
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/ingestions":
			if r.Header.Get("Idempotency-Key") != "stable-job-key-0001" { t.Errorf("idempotency key missing") }
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil { t.Error(err) }
			if _, ok := payload["tenant_id"]; ok { t.Error("tenant identifier must not be sent") }
			source, ok := payload["source"].(map[string]any)
			if !ok || source["kind"] != "file_upload" { t.Errorf("unexpected source: %#v", payload["source"]) }
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, "{"session_id":"%s","state":"created","expected_size_bytes":%d,"expected_sha256":"%s","upload_url":"/v1/ingestions/%s/content"}", testSessionID, len(audio), testDigest, testSessionID)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/ingestions/"+testSessionID+"/content":
			if r.Header.Get("Content-Type") != "application/octet-stream" || r.ContentLength != int64(len(audio)) { t.Errorf("unexpected upload headers: %v", r.Header) }
			got, _ := io.ReadAll(r.Body)
			if !bytes.Equal(got, audio) { t.Errorf("uploaded bytes mismatch") }
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/ingestions/"+testSessionID+"/finalize":
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprintf(w, "{"session_id":"%s","job_id":"%s","state":"pending"}", testSessionID, testJobID)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/ingestions/"+testSessionID:
			_, _ = fmt.Fprintf(w, "{"session_id":"%s","state":"completed","job":{"job_id":"%s","state":"completed","attempts":1,"max_attempts":5,"last_error_code":null}}", testSessionID, testJobID)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/ingestions/"+testSessionID:
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := testClient(t, server, 4096, time.Second)
	session, err := client.Create(context.Background(), CreateRequest{ExpectedSizeBytes: int64(len(audio)), ExpectedSHA256: testDigest, ContentTypeHint: "audio/wav", SourceKind: "file_upload"}, "stable-job-key-0001")
	if err != nil { t.Fatal(err) }
	if session.ID != testSessionID || session.UploadURL != server.URL+"/v1/ingestions/"+testSessionID+"/content" { t.Fatalf("unexpected session: %+v", session) }
	if err = client.Upload(context.Background(), session, bytes.NewReader(audio), int64(len(audio))); err != nil { t.Fatal(err) }
	accepted, err := client.Finalize(context.Background(), session)
	if err != nil { t.Fatal(err) }
	if accepted.JobID != testJobID || accepted.State != "pending" { t.Fatalf("unexpected accepted job: %+v", accepted) }
	status, err := client.Status(context.Background(), session.ID)
	if err != nil { t.Fatal(err) }
	if status.State != "completed" || status.Job == nil || status.Job.State != "completed" { t.Fatalf("unexpected provider status: %+v", status) }
	if err = client.Cancel(context.Background(), session.ID); err != nil { t.Fatal(err) }
}

func TestVoxPipeRejectsCrossOriginAndUnexpectedUploadPaths(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "{"session_id":"%s","state":"created","expected_size_bytes":1,"expected_sha256":"%s","upload_url":"https://attacker.invalid/upload"}", testSessionID, testDigest)
	}))
	defer server.Close()
	client := testClient(t, server, 4096, time.Second)
	_, err := client.Create(context.Background(), CreateRequest{ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload"}, "stable-job-key-0001")
	if !errors.Is(err, ErrUnsafeUploadURL) { t.Fatalf("got %v, want unsafe upload URL", err) }
}

func TestVoxPipeClassifiesHTTPFailuresAndRetryAfter(t *testing.T) {
	for _, tc := range []struct { status int; retryable bool }{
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
				_, _ = io.WriteString(w, "{"code":"upstream_busy"}")
			}))
			defer server.Close()
			client := testClient(t, server, 4096, time.Second)
			_, err := client.Create(context.Background(), CreateRequest{ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload"}, "stable-job-key-0001")
			var providerErr *ProviderError
			if !errors.As(err, &providerErr) || providerErr.Retryable != tc.retryable || providerErr.StatusCode != tc.status {
				t.Fatalf("unexpected provider error: %#v (%v)", providerErr, err)
			}
			if tc.retryable && providerErr.RetryAfter != 2*time.Second { t.Fatalf("Retry-After=%s", providerErr.RetryAfter) }
		})
	}
}

func TestVoxPipeRejectsMalformedOversizedAndUnknownStatus(t *testing.T) {
	for _, tc := range []struct { name string; body string; max int64 }{
		{name: "malformed", body: "{", max: 4096},
		{name: "oversized", body: "{"padding":""+strings.Repeat("x", 400)+""}", max: 256},
		{name: "unknown state", body: fmt.Sprintf("{"session_id":"%s","state":"mystery","expected_size_bytes":1,"expected_sha256":"%s","upload_url":"/v1/ingestions/%s/content"}", testSessionID, testDigest, testSessionID), max: 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, tc.body) }))
			defer server.Close()
			client := testClient(t, server, tc.max, time.Second)
			_, err := client.Create(context.Background(), CreateRequest{ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload"}, "stable-job-key-0001")
			if err == nil { t.Fatal("expected invalid provider response") }
		})
	}
}

func TestVoxPipeRequestTimeoutIsRetryable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	client := testClient(t, server, 4096, 50*time.Millisecond)
	_, err := client.Create(context.Background(), CreateRequest{ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload"}, "stable-job-key-0001")
	var providerErr *ProviderError
	if !errors.As(err, &providerErr) || !providerErr.Retryable { t.Fatalf("timeout was not retryable: %v", err) }
}

func TestVoxPipeDoesNotFollowRedirects(t *testing.T) {
	var targetCalls int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetCalls++ }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect) }))
	defer source.Close()
	client := testClient(t, source, 4096, time.Second)
	_, err := client.Create(context.Background(), CreateRequest{ExpectedSizeBytes: 1, ExpectedSHA256: testDigest, SourceKind: "file_upload"}, "stable-job-key-0001")
	if err == nil { t.Fatal("expected redirect rejection") }
	if targetCalls != 0 { t.Fatal("redirect target was contacted") }
}
