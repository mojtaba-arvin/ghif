package processing

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type passThroughProcessingAuth struct{}

func (passThroughProcessingAuth) RequireAuth(next http.Handler) http.Handler {
	return next
}

func TestProcessingStatusHandlerRequiresAuthenticatedPrincipal(t *testing.T) {
	handler := NewHTTPHandler(nil, passThroughProcessingAuth{})
	request := httptest.NewRequest(http.MethodGet, "/v1/recordings/11111111-1111-4111-8111-111111111111/processing", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want unauthorized", response.Code)
	}
}
