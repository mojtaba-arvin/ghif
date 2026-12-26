package identity

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRemoteVaultVersionHandlerRejectsUnsupportedMajor(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := NewRemoteVaultVersionHandler(next)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v2/session", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unsupported major status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if response.Header().Get("X-Request-Id") == "" {
		t.Fatal("unsupported major response must include request ID")
	}
	var envelope struct {
		Error struct {
			Code      string `json:"code"`
			Retryable bool   `json:"retryable"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if envelope.Error.Code != "UNSUPPORTED_API_VERSION" || envelope.Error.Retryable {
		t.Fatalf("unsupported major envelope = %+v", envelope.Error)
	}
}

func TestRemoteVaultVersionHandlerPassesSupportedMajor(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	handler := NewRemoteVaultVersionHandler(next)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/session", nil))
	if !called || response.Code != http.StatusNoContent {
		t.Fatalf("supported v1 request was not passed through: called=%t status=%d", called, response.Code)
	}
}

func TestRemoteVaultVersionHandlerLeavesUnversionedPathsToMux(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.NotFound(w, r)
	})
	handler := NewRemoteVaultVersionHandler(next)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if !called || response.Code != http.StatusNotFound {
		t.Fatalf("unversioned path should be delegated: called=%t status=%d", called, response.Code)
	}
}

func TestWriteRemoteVaultErrorRequestIDMatchesHeader(t *testing.T) {
	response := httptest.NewRecorder()
	writeRemoteVaultError(response, http.StatusConflict, "IDEMPOTENCY_CONFLICT", false)

	var envelope struct {
		Error struct {
			Code      string `json:"code"`
			Retryable bool   `json:"retryable"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	requestID := response.Header().Get("X-Request-Id")
	if response.Code != http.StatusConflict || envelope.Error.Code != "IDEMPOTENCY_CONFLICT" || envelope.Error.Retryable {
		t.Fatalf("unexpected idempotency error response: status=%d envelope=%+v", response.Code, envelope.Error)
	}
	if requestID == "" || envelope.Error.RequestID == "" || envelope.Error.RequestID != requestID {
		t.Fatalf("request ID header/body mismatch: header=%q body=%q", requestID, envelope.Error.RequestID)
	}
}
