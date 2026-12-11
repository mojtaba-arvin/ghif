package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPGetSessionRequiresBearerAndReturnsCurrentPrincipalProjection(t *testing.T) {
	service, fake, _ := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, contextForTest(t), "+1 202 555 0196", "192.0.2.196", &DeviceInput{
		ClientDeviceID: "mobile-session-inspection", DisplayName: "Test phone", Platform: "ios",
	})
	handler := NewHTTPHandler(service)

	unauthenticated := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/v1/auth/session", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated session status = %d, want 401", unauthenticated.Code)
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/auth/session", nil)
	request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("session status = %d, body=%s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("session cache policy = %q, want no-store", response.Header().Get("Cache-Control"))
	}
	var got struct {
		SessionID string    `json:"session_id"`
		DeviceID  *string   `json:"device_id"`
		ExpiresAt time.Time `json:"expires_at"`
		Active    bool      `json:"active"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SessionID == "" || got.DeviceID == nil || *got.DeviceID == "" || !got.Active || got.ExpiresAt.IsZero() {
		t.Fatalf("incomplete session projection: %+v", got)
	}
	for _, secret := range []string{tokens.AccessToken, tokens.RefreshToken, "+12025550196"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("session projection leaked a token or phone number")
		}
	}

	logout := httptest.NewRequest(http.MethodPost, "/v1/auth/logout", nil)
	logout.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	logoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(logoutResponse, logout)
	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, body=%s", logoutResponse.Code, logoutResponse.Body.String())
	}
	afterLogout := httptest.NewRequest(http.MethodGet, "/v1/auth/session", nil)
	afterLogout.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	afterLogoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(afterLogoutResponse, afterLogout)
	if afterLogoutResponse.Code != http.StatusUnauthorized {
		t.Fatalf("session remained inspectable after logout: status=%d body=%s", afterLogoutResponse.Code, afterLogoutResponse.Body.String())
	}
}

func contextForTest(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}
