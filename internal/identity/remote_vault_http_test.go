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
	handler := NewRemoteVaultProjectionHandler(service)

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

func TestRemoteVaultDeviceListProjectionMapsContractShapeAndScopesByUser(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	firstTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0178", "192.0.2.178", &DeviceInput{
		ClientDeviceID: "remote-vault-primary-device", DisplayName: "Primary phone", Platform: "ios",
	})
	firstPrincipal, err := service.Authenticate(ctx, firstTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	secondDevice, err := service.RegisterDevice(ctx, firstPrincipal.UserID, DeviceInput{
		ClientDeviceID: "remote-vault-revoked-device", DisplayName: "Revoked device", Platform: "web",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RevokeDevice(ctx, firstPrincipal.UserID, secondDevice.ID); err != nil {
		t.Fatal(err)
	}
	secondTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0179", "192.0.2.179", &DeviceInput{
		ClientDeviceID: "remote-vault-other-user-device", DisplayName: "Other user phone", Platform: "android",
	})

	handler := NewRemoteVaultProjectionHandler(service)
	request := httptest.NewRequest(http.MethodGet, "/v1/devices", nil)
	request.Header.Set("Authorization", "Bearer "+firstTokens.AccessToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("Remote Vault GET /v1/devices status=%d body=%s", response.Code, response.Body.String())
	}
	var public struct {
		Items []struct {
			DeviceID       string `json:"device_id"`
			ClientDeviceID string `json:"client_device_id"`
			DisplayName    string `json:"display_name"`
			Platform       string `json:"platform"`
			CreatedAt      string `json:"created_at"`
			Revoked        bool   `json:"revoked"`
		} `json:"items"`
		Devices json.RawMessage `json:"devices"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	if len(public.Items) != 2 || public.Devices != nil {
		t.Fatalf("unexpected public device collection shape: %+v body=%s", public, response.Body.String())
	}
	foundPrimary, foundRevoked := false, false
	for _, item := range public.Items {
		if item.DeviceID == "" || item.ClientDeviceID == "" || item.CreatedAt == "" {
			t.Fatalf("missing required contract device fields: %+v", item)
		}
		if item.DeviceID == firstPrincipal.DeviceID {
			foundPrimary = item.Platform == "ios" && item.DisplayName == "Primary phone" && !item.Revoked
		}
		if item.DeviceID == secondDevice.ID {
			foundRevoked = item.Platform == "web" && item.Revoked
		}
	}
	if !foundPrimary || !foundRevoked {
		t.Fatalf("contract device projection did not map active/revoked devices: %+v", public.Items)
	}

	otherUserRequest := httptest.NewRequest(http.MethodGet, "/v1/devices", nil)
	otherUserRequest.Header.Set("Authorization", "Bearer "+secondTokens.AccessToken)
	otherUserResponse := httptest.NewRecorder()
	handler.ServeHTTP(otherUserResponse, otherUserRequest)
	var otherUser struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(otherUserResponse.Body.Bytes(), &otherUser); err != nil {
		t.Fatal(err)
	}
	if otherUserResponse.Code != http.StatusOK || len(otherUser.Items) != 1 {
		t.Fatalf("device list crossed user boundary: status=%d body=%s", otherUserResponse.Code, otherUserResponse.Body.String())
	}

	coreRequest := httptest.NewRequest(http.MethodGet, "/v1/devices", nil)
	coreRequest.Header.Set("Authorization", "Bearer "+firstTokens.AccessToken)
	coreResponse := httptest.NewRecorder()
	NewHTTPHandler(service).ServeHTTP(coreResponse, coreRequest)
	var core struct {
		Devices []Device        `json:"devices"`
		Items   json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(coreResponse.Body.Bytes(), &core); err != nil {
		t.Fatal(err)
	}
	if coreResponse.Code != http.StatusOK || len(core.Devices) != 2 || core.Items != nil {
		t.Fatalf("core device API was changed by the optional projection: status=%d body=%s", coreResponse.Code, coreResponse.Body.String())
	}
}
