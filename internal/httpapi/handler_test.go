package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthAndReadinessEndpoints(t *testing.T) {
	readiness := NewReadiness()
	handler := NewHandler(readiness)
	tests := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{name: "liveness", path: "/healthz", wantStatus: http.StatusOK},
		{name: "not ready", path: "/readyz", wantStatus: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
			if response.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("unexpected content type: %q", response.Header().Get("Content-Type"))
			}
		})
	}
	readiness.SetReady(true)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("ready status = %d, want %d", response.Code, http.StatusOK)
	}
}

func TestReadinessChecksConfiguredDependencies(t *testing.T) {
	readiness := NewReadiness()
	readiness.SetReady(true)
	readiness.AddCheck(func(context.Context) error { return errors.New("dependency unavailable") })
	if readiness.IsReady(context.Background()) {
		t.Fatal("readiness must fail when a configured dependency fails")
	}
}

func TestApplicationRoutesIncludeRemoteVaultMount(t *testing.T) {
	readiness := NewReadiness()
	readiness.SetReady(true)
	application := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Application-Path", r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	})
	handler := NewHandler(readiness, application)
	for _, path := range []string{"/v1/session", "/remote-vault/v1/session", "/.well-known/jwks.json"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNoContent || response.Header().Get("X-Application-Path") != path {
			t.Fatalf("application route %q was not dispatched: status=%d headers=%v", path, response.Code, response.Header())
		}
	}
}
