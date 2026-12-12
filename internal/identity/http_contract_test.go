package identity

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPGetSessionRequiresBearerAndReturnsCurrentPrincipalProjection(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0196", "192.0.2.196", &DeviceInput{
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

func TestHTTPOTPChallengeVerificationAndRefreshContract(t *testing.T) {
	service, fake, _ := newIntegrationIdentity(t)
	handler := NewHTTPHandler(service)

	challengeRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/challenges", strings.NewReader(`{"phone":"+1 202 555 0195"}`))
	challengeResponse := httptest.NewRecorder()
	handler.ServeHTTP(challengeResponse, challengeRequest)
	if challengeResponse.Code != http.StatusAccepted {
		t.Fatalf("OTP challenge status=%d body=%s", challengeResponse.Code, challengeResponse.Body.String())
	}
	var challenge struct {
		ChallengeID string `json:"challenge_id"`
		ExpiresAt   string `json:"expires_at"`
	}
	if err := json.Unmarshal(challengeResponse.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	message, ok := fake.Last()
	if !ok || challenge.ChallengeID == "" || challenge.ExpiresAt == "" {
		t.Fatalf("OTP challenge response or fake delivery missing: challenge=%+v delivered=%v", challenge, ok)
	}

	verifyBody, err := json.Marshal(map[string]string{"challenge_id": challenge.ChallengeID, "code": message.Code})
	if err != nil {
		t.Fatal(err)
	}
	verifyRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/verify", strings.NewReader(string(verifyBody)))
	verifyResponse := httptest.NewRecorder()
	handler.ServeHTTP(verifyResponse, verifyRequest)
	if verifyResponse.Code != http.StatusOK {
		t.Fatalf("OTP verify status=%d body=%s", verifyResponse.Code, verifyResponse.Body.String())
	}
	var issued IssuedTokens
	if err := json.Unmarshal(verifyResponse.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	if issued.AccessToken == "" || issued.RefreshToken == "" || issued.TokenType != "Bearer" || issued.ExpiresAt.IsZero() {
		t.Fatalf("incomplete token response: %+v", issued)
	}

	refreshBody, err := json.Marshal(map[string]string{"refresh_token": issued.RefreshToken})
	if err != nil {
		t.Fatal(err)
	}
	refreshRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", strings.NewReader(string(refreshBody)))
	refreshResponse := httptest.NewRecorder()
	handler.ServeHTTP(refreshResponse, refreshRequest)
	if refreshResponse.Code != http.StatusOK {
		t.Fatalf("refresh status=%d body=%s", refreshResponse.Code, refreshResponse.Body.String())
	}
	var rotated IssuedTokens
	if err := json.Unmarshal(refreshResponse.Body.Bytes(), &rotated); err != nil {
		t.Fatal(err)
	}
	if rotated.AccessToken == "" || rotated.RefreshToken == "" || rotated.AccessToken == issued.AccessToken || rotated.RefreshToken == issued.RefreshToken {
		t.Fatalf("refresh did not rotate both credentials: before=%+v after=%+v", issued, rotated)
	}

	replayRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", strings.NewReader(string(refreshBody)))
	replayResponse := httptest.NewRecorder()
	handler.ServeHTTP(replayResponse, replayRequest)
	if replayResponse.Code != http.StatusUnauthorized {
		t.Fatalf("replayed refresh token status=%d body=%s, want 401", replayResponse.Code, replayResponse.Body.String())
	}
}

func TestHTTPDeviceLifecycleIsAuthenticatedAndOwnerScoped(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	firstTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0193", "192.0.2.193", nil)
	secondTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0194", "192.0.2.194", nil)
	handler := NewHTTPHandler(service)

	unauthenticated := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/v1/devices", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated device list status=%d, want 401", unauthenticated.Code)
	}

	register := httptest.NewRequest(http.MethodPost, "/v1/devices", strings.NewReader(`{"client_device_id":"contract-device-193","display_name":"Test phone","platform":"ios"}`))
	register.Header.Set("Authorization", "Bearer "+firstTokens.AccessToken)
	registerResponse := httptest.NewRecorder()
	handler.ServeHTTP(registerResponse, register)
	if registerResponse.Code != http.StatusOK {
		t.Fatalf("device registration status=%d body=%s", registerResponse.Code, registerResponse.Body.String())
	}
	var created Device
	if err := json.Unmarshal(registerResponse.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.ClientDeviceID != "contract-device-193" || created.Platform != "ios" {
		t.Fatalf("incomplete device response: %+v", created)
	}

	reregister := httptest.NewRequest(http.MethodPost, "/v1/devices", strings.NewReader(`{"client_device_id":"contract-device-193","display_name":"Updated phone","platform":"android"}`))
	reregister.Header.Set("Authorization", "Bearer "+firstTokens.AccessToken)
	reregisterResponse := httptest.NewRecorder()
	handler.ServeHTTP(reregisterResponse, reregister)
	var updated Device
	if err := json.Unmarshal(reregisterResponse.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if reregisterResponse.Code != http.StatusOK || updated.ID != created.ID || updated.DisplayName != "Updated phone" || updated.Platform != "android" {
		t.Fatalf("device re-registration was not idempotent: status=%d created=%+v updated=%+v body=%s", reregisterResponse.Code, created, updated, reregisterResponse.Body.String())
	}

	list := httptest.NewRequest(http.MethodGet, "/v1/devices", nil)
	list.Header.Set("Authorization", "Bearer "+firstTokens.AccessToken)
	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, list)
	var firstOwner struct {
		Devices []Device `json:"devices"`
	}
	if err := json.Unmarshal(listResponse.Body.Bytes(), &firstOwner); err != nil {
		t.Fatal(err)
	}
	if listResponse.Code != http.StatusOK || len(firstOwner.Devices) != 1 || firstOwner.Devices[0].ID != created.ID {
		t.Fatalf("owner device list mismatch: status=%d devices=%+v body=%s", listResponse.Code, firstOwner.Devices, listResponse.Body.String())
	}

	foreignRevoke := httptest.NewRequest(http.MethodDelete, "/v1/devices/"+created.ID, nil)
	foreignRevoke.Header.Set("Authorization", "Bearer "+secondTokens.AccessToken)
	foreignResponse := httptest.NewRecorder()
	handler.ServeHTTP(foreignResponse, foreignRevoke)
	if foreignResponse.Code != http.StatusNotFound {
		t.Fatalf("foreign device revoke status=%d, want 404", foreignResponse.Code)
	}

	revoke := httptest.NewRequest(http.MethodDelete, "/v1/devices/"+created.ID, nil)
	revoke.Header.Set("Authorization", "Bearer "+firstTokens.AccessToken)
	revokeResponse := httptest.NewRecorder()
	handler.ServeHTTP(revokeResponse, revoke)
	if revokeResponse.Code != http.StatusNoContent {
		t.Fatalf("device revoke status=%d body=%s", revokeResponse.Code, revokeResponse.Body.String())
	}
}
func TestHTTPOTPUnknownFieldsAndResendCooldownContract(t *testing.T) {
	service, _, _ := newIntegrationIdentity(t)
	handler := NewHTTPHandler(service)

	unknown := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/challenges", strings.NewReader(`{"phone":"+1 202 555 0181","unexpected":"value"}`))
	unknownResponse := httptest.NewRecorder()
	handler.ServeHTTP(unknownResponse, unknown)
	if unknownResponse.Code != http.StatusBadRequest {
		t.Fatalf("unknown OTP field status=%d body=%s, want 400", unknownResponse.Code, unknownResponse.Body.String())
	}

	body := `{"phone":"+1 202 555 0168"}`
	first := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/challenges", strings.NewReader(body))
	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, first)
	if firstResponse.Code != http.StatusAccepted {
		t.Fatalf("first OTP challenge status=%d body=%s", firstResponse.Code, firstResponse.Body.String())
	}

	resend := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/challenges", strings.NewReader(body))
	resendResponse := httptest.NewRecorder()
	handler.ServeHTTP(resendResponse, resend)
	if resendResponse.Code != http.StatusTooManyRequests {
		t.Fatalf("OTP resend status=%d body=%s, want 429", resendResponse.Code, resendResponse.Body.String())
	}
	if got := resendResponse.Header().Get("Retry-After"); got != "60" {
		t.Fatalf("OTP resend Retry-After=%q, want 60", got)
	}
	if !strings.Contains(resendResponse.Body.String(), `"error":"rate_limited"`) {
		t.Fatalf("OTP resend error envelope mismatch: %s", resendResponse.Body.String())
	}
}

func TestHTTPAccountDeletionReceiptFlowContract(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0167", "192.0.2.183", nil)
	handler := NewHTTPHandler(service)
	receiptBytes := make([]byte, 32)
	if _, err := rand.Read(receiptBytes); err != nil {
		t.Fatal(err)
	}
	receipt := base64.RawURLEncoding.EncodeToString(receiptBytes)

	unauthenticated := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodDelete, "/v1/account", strings.NewReader(`{"confirm":true}`)))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated account deletion status=%d, want 401", unauthenticated.Code)
	}

	request := httptest.NewRequest(http.MethodDelete, "/v1/account", strings.NewReader(`{"confirm":true}`))
	request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	request.Header.Set("X-Deletion-Receipt", receipt)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("account deletion status=%d body=%s", response.Code, response.Body.String())
	}
	var accepted AccountDeletionStatus
	if err := json.Unmarshal(response.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.State == "" || accepted.RequestedAt.IsZero() {
		t.Fatalf("incomplete account deletion response: %+v", accepted)
	}
	if strings.Contains(response.Body.String(), receipt) {
		t.Fatal("account deletion response exposed its receipt")
	}

	statusRequest := httptest.NewRequest(http.MethodGet, "/v1/account/deletion", nil)
	statusRequest.Header.Set("X-Deletion-Receipt", receipt)
	statusResponse := httptest.NewRecorder()
	handler.ServeHTTP(statusResponse, statusRequest)
	if statusResponse.Code != http.StatusOK {
		t.Fatalf("account deletion status lookup=%d body=%s", statusResponse.Code, statusResponse.Body.String())
	}
	var observed AccountDeletionStatus
	if err := json.Unmarshal(statusResponse.Body.Bytes(), &observed); err != nil {
		t.Fatal(err)
	}
	if observed.State != accepted.State || observed.RequestedAt.IsZero() {
		t.Fatalf("account deletion status projection mismatch: accepted=%+v observed=%+v", accepted, observed)
	}
	if strings.Contains(statusResponse.Body.String(), receipt) {
		t.Fatal("account deletion status response exposed its receipt")
	}
}
