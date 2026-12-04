package identity

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRemoteVaultSessionProjectionAndRevocation(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0177", "192.0.2.177", &DeviceInput{
		ClientDeviceID: "remote-vault-session-device", DisplayName: "Test device", Platform: "ios",
	})
	handler := NewSessionProjectionHandler(service)

	coreRequest := httptest.NewRequest(http.MethodGet, "/v1/session", nil)
	coreRequest.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	coreResponse := httptest.NewRecorder()
	NewHTTPHandler(service).ServeHTTP(coreResponse, coreRequest)
	if coreResponse.Code != http.StatusNotFound {
		t.Fatalf("core API unexpectedly exposes the optional Remote Vault route: status=%d body=%s", coreResponse.Code, coreResponse.Body.String())
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/session", nil)
	request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET /v1/session status=%d body=%s", response.Code, response.Body.String())
	}
	var projection struct {
		SessionID string  `json:"session_id"`
		DeviceID  *string `json:"device_id"`
		ExpiresAt string  `json:"expires_at"`
		Active    bool    `json:"active"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &projection); err != nil {
		t.Fatal(err)
	}
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if projection.SessionID != principal.SessionID || projection.DeviceID == nil ||
		*projection.DeviceID != principal.DeviceID || projection.ExpiresAt == "" || !projection.Active {
		t.Fatalf("unexpected session projection: %+v principal=%+v", projection, principal)
	}

	revoke := httptest.NewRequest(http.MethodDelete, "/v1/session", nil)
	revoke.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	revokeResponse := httptest.NewRecorder()
	handler.ServeHTTP(revokeResponse, revoke)
	if revokeResponse.Code != http.StatusNoContent {
		t.Fatalf("DELETE /v1/session status=%d body=%s", revokeResponse.Code, revokeResponse.Body.String())
	}

	afterRevoke := httptest.NewRequest(http.MethodGet, "/v1/session", nil)
	afterRevoke.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	afterResponse := httptest.NewRecorder()
	handler.ServeHTTP(afterResponse, afterRevoke)
	if afterResponse.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session projection status=%d, want 401", afterResponse.Code)
	}
}
