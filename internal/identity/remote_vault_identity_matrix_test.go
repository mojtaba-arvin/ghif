package identity

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestRemoteVaultIdentityAuthorizationMatrix(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	handler := NewRemoteVaultProjectionHandler(service)

	newPhone := func() string {
		t.Helper()
		suffix, err := rand.Int(rand.Reader, big.NewInt(9000))
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("+1202555%04d", 1000+suffix.Int64())
	}
	firstTokens := requestAndVerify(t, service, fake, ctx, newPhone(), "192.0.2.201", &DeviceInput{
		ClientDeviceID: "identity-matrix-first", DisplayName: "First synthetic device", Platform: "ios",
	})
	firstPrincipal, err := service.Authenticate(ctx, firstTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	secondTokens := requestAndVerify(t, service, fake, ctx, newPhone(), "192.0.2.202", &DeviceInput{
		ClientDeviceID: "identity-matrix-second", DisplayName: "Second synthetic device", Platform: "android",
	})
	secondPrincipal, err := service.Authenticate(ctx, secondTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	validClaims := func() jwt.MapClaims {
		return jwt.MapClaims{
			"iss": "ghif-test", "sub": firstPrincipal.UserID, "aud": []string{"ghif-api"},
			"exp": now.Add(5 * time.Minute).Unix(), "iat": now.Add(-time.Minute).Unix(),
			"nbf": now.Add(-time.Minute).Unix(), "jti": "identity-matrix-valid",
			"sid": firstPrincipal.SessionID, "scope": "vault:read vault:write",
		}
	}
	_, otherPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	makeToken := func(claims jwt.MapClaims, typ, keyID string, signer ed25519.PrivateKey) string {
		t.Helper()
		token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
		if keyID != "" {
			token.Header["kid"] = keyID
		}
		token.Header["typ"] = typ
		encoded, err := token.SignedString(signer)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	sign := func(claims jwt.MapClaims, typ, keyID string) string {
		return makeToken(claims, typ, keyID, service.tokens.signingPrivateKey)
	}
	call := func(method, path, token string, extraHeaders map[string]string, body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		for key, value := range extraHeaders {
			request.Header.Set(key, value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	assertError := func(response *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if response.Code != status {
			t.Fatalf("status=%d body=%s, want %d/%s", response.Code, response.Body.String(), status, code)
		}
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.Error.Code != code {
			t.Fatalf("error code=%q, want %q; body=%s", envelope.Error.Code, code, response.Body.String())
		}
	}

	expiredClaims := validClaims()
	expiredClaims["iat"] = now.Add(-10 * time.Minute).Unix()
	expiredClaims["nbf"] = now.Add(-10 * time.Minute).Unix()
	expiredClaims["exp"] = now.Add(-2 * time.Minute).Unix()
	wrongIssuer := validClaims()
	wrongIssuer["iss"] = "https://untrusted.invalid"
	wrongAudience := validClaims()
	wrongAudience["aud"] = []string{"another-api"}
	invalidSignature := makeToken(validClaims(), "at+jwt", "test-key", otherPrivate)
	unknownKey := sign(validClaims(), "at+jwt", "unknown-key")
	idToken := sign(validClaims(), "JWT", "test-key")
	missingKeyID := makeToken(validClaims(), "at+jwt", "", service.tokens.signingPrivateKey)
	disallowedAlgorithmObject := jwt.NewWithClaims(jwt.SigningMethodHS256, validClaims())
	disallowedAlgorithmObject.Header["kid"] = "test-key"
	disallowedAlgorithmObject.Header["typ"] = "at+jwt"
	disallowedAlgorithm, err := disallowedAlgorithmObject.SignedString([]byte("synthetic-only-secret"))
	if err != nil {
		t.Fatal(err)
	}
	noneAlgorithmObject := jwt.NewWithClaims(jwt.SigningMethodNone, validClaims())
	noneAlgorithmObject.Header["kid"] = "test-key"
	noneAlgorithmObject.Header["typ"] = "at+jwt"
	noneAlgorithm, err := noneAlgorithmObject.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	validToken := sign(validClaims(), "at+jwt", "test-key")
	invalidCases := []struct {
		name    string
		token   string
		headers map[string]string
	}{
		{name: "missing bearer"},
		{name: "malformed bearer", headers: map[string]string{"Authorization": "Bearer"}},
		{name: "wrong issuer", token: sign(wrongIssuer, "at+jwt", "test-key")},
		{name: "wrong audience", token: sign(wrongAudience, "at+jwt", "test-key")},
		{name: "expired token", token: sign(expiredClaims, "at+jwt", "test-key")},
		{name: "invalid signature", token: invalidSignature},
		{name: "unknown key id", token: unknownKey},
		{name: "missing key id", token: missingKeyID},
		{name: "disallowed symmetric algorithm", token: disallowedAlgorithm},
		{name: "none algorithm", token: noneAlgorithm},
		{name: "ID token type", token: idToken},
	}
	for _, test := range invalidCases {
		t.Run(test.name, func(t *testing.T) {
			response := call(http.MethodGet, "/v1/session", test.token, test.headers, "")
			assertError(response, http.StatusUnauthorized, "UNAUTHENTICATED")
		})
	}

	duplicateAuthorizationRequest := httptest.NewRequest(http.MethodGet, "/v1/session", nil)
	duplicateAuthorizationRequest.Header.Add("Authorization", "Bearer "+validToken)
	duplicateAuthorizationRequest.Header.Add("Authorization", "Bearer "+validToken)
	duplicateAuthorizationResponse := httptest.NewRecorder()
	handler.ServeHTTP(duplicateAuthorizationResponse, duplicateAuthorizationRequest)
	assertError(duplicateAuthorizationResponse, http.StatusUnauthorized, "UNAUTHENTICATED")

	if response := call(http.MethodGet, "/v1/session", validToken, nil, ""); response.Code != http.StatusOK {
		t.Fatalf("valid synthetic access token status=%d body=%s", response.Code, response.Body.String())
	}

	readOnlyClaims := validClaims()
	readOnlyClaims["scope"] = "vault:read"
	readOnlyToken := sign(readOnlyClaims, "at+jwt", "test-key")
	assertError(call(http.MethodDelete, "/v1/session", readOnlyToken, nil, ""), http.StatusForbidden, "FORBIDDEN")
	if response := call(http.MethodGet, "/v1/session", validToken, nil, ""); response.Code != http.StatusOK {
		t.Fatalf("scope denial mutated the session: status=%d body=%s", response.Code, response.Body.String())
	}

	assertError(call(http.MethodDelete, "/v1/devices/"+secondPrincipal.DeviceID, firstTokens.AccessToken, nil, ""), http.StatusNotFound, "NOT_FOUND")
	overrideBody := `{"client_device_id":"identity-matrix-override","display_name":"Verified subject wins","platform":"web"}`
	overrideResponse := call(http.MethodPost, "/v1/devices?subject="+secondPrincipal.UserID, firstTokens.AccessToken,
		map[string]string{"X-Subject-ID": secondPrincipal.UserID, "Idempotency-Key": "identity-matrix-override-0001"}, overrideBody)
	if overrideResponse.Code != http.StatusCreated {
		t.Fatalf("client subject override request status=%d body=%s", overrideResponse.Code, overrideResponse.Body.String())
	}
	firstDevices, err := service.ListDevices(ctx, firstPrincipal.UserID)
	if err != nil {
		t.Fatal(err)
	}
	secondDevices, err := service.ListDevices(ctx, secondPrincipal.UserID)
	if err != nil {
		t.Fatal(err)
	}
	firstOwnsOverride, secondOwnsOverride := false, false
	for _, device := range firstDevices {
		firstOwnsOverride = firstOwnsOverride || device.ClientDeviceID == "identity-matrix-override"
	}
	for _, device := range secondDevices {
		secondOwnsOverride = secondOwnsOverride || device.ClientDeviceID == "identity-matrix-override"
	}
	if !firstOwnsOverride || secondOwnsOverride {
		t.Fatalf("subject override changed ownership: first_has=%v second_has=%v", firstOwnsOverride, secondOwnsOverride)
	}

	if err := service.Logout(ctx, firstPrincipal); err != nil {
		t.Fatal(err)
	}
	assertError(call(http.MethodGet, "/v1/session", validToken, nil, ""), http.StatusUnauthorized, "UNAUTHENTICATED")

	// A second service instance with an independent token manager but the same
	// database must observe session revocation without process-local state.
	replicaTokens, err := NewTokenManagerWithKeySet(
		service.tokens.signingPrivateKey, service.tokens.activeKeyID, service.tokens.publicKeys,
		service.tokens.issuer, service.tokens.audience,
	)
	if err != nil {
		t.Fatal(err)
	}
	replica, err := NewServiceWithRemoteVaultReceiptKey(
		NewRepository(service.repository.pool), fake, replicaTokens,
		[]byte("otp-pepper-for-integration-tests-32-bytes"),
		[]byte("refresh-pepper-for-integration-tests-32"),
		"receipt-test", bytes.Repeat([]byte{0x63}, 32),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := replica.Authenticate(ctx, secondTokens.AccessToken); err != nil {
		t.Fatalf("independent replica rejected active session before logout: %v", err)
	}
	revocationStarted := time.Now()
	if err := service.Logout(ctx, secondPrincipal); err != nil {
		t.Fatal(err)
	}
	if _, err := replica.Authenticate(ctx, secondTokens.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("independent replica did not observe shared-database revocation: %v", err)
	}
	revocationPropagation := time.Since(revocationStarted)
	t.Logf("IDN-008 cross-replica session revocation propagation: %s", revocationPropagation)
	if revocationPropagation > time.Second {
		t.Fatalf("cross-replica revocation propagation exceeded 1s: %s", revocationPropagation)
	}
}
