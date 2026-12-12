package identity

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseBearerTokenRequiresOneStrictBearerValue(t *testing.T) {
	tests := []struct {
		name   string
		values []string
		want   string
		ok     bool
	}{
		{name: "valid", values: []string{"Bearer signed-token"}, want: "signed-token", ok: true},
		{name: "wrong scheme", values: []string{"Basic signed-token"}},
		{name: "lowercase scheme", values: []string{"bearer signed-token"}},
		{name: "extra spaces", values: []string{"Bearer  signed-token"}},
		{name: "trailing space", values: []string{"Bearer signed-token "}},
		{name: "missing token", values: []string{"Bearer"}},
		{name: "multiple header values", values: []string{"Bearer token-a", "Bearer token-b"}},
		{name: "tab separator", values: []string{"Bearer\tsigned-token"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			header := make(http.Header)
			for _, value := range test.values {
				header.Add("Authorization", value)
			}
			got, ok := parseBearerToken(header)
			if ok != test.ok || got != test.want {
				t.Fatalf("parseBearerToken() = (%q, %v), want (%q, %v)", got, ok, test.want, test.ok)
			}
		})
	}
}

func TestRemoteVaultScopeDeniedBeforeHandler(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	})
	handler := requireRemoteVaultPrincipalScope(ScopeVaultWrite, next)
	request := httptest.NewRequest(http.MethodPost, "/v1/recordings", nil)
	request = request.WithContext(context.WithValue(request.Context(), principalKey{}, Principal{
		UserID: "user-1", SessionID: "session-1", Scopes: []string{ScopeVaultRead},
	}))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("read-only token returned %d, want 403", recorder.Code)
	}
	if called {
		t.Fatal("write handler ran before scope denial")
	}
}

func TestRemoteVaultReadScopeAllowsHandler(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	handler := requireRemoteVaultPrincipalScope(ScopeVaultRead, next)
	request := httptest.NewRequest(http.MethodGet, "/v1/recordings", nil)
	request = request.WithContext(context.WithValue(request.Context(), principalKey{}, Principal{
		UserID: "user-1", SessionID: "session-1", Scopes: []string{ScopeVaultRead},
	}))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent || !called {
		t.Fatalf("read scope did not reach handler: status=%d called=%v", recorder.Code, called)
	}
}

func TestJWKSHandlerPublishesOnlyConfiguredPublicKeys(t *testing.T) {
	_, oldPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, newPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewTokenManagerWithKeySet(
		newPrivate, "key-new",
		map[string]ed25519.PublicKey{
			"key-old": oldPrivate.Public().(ed25519.PublicKey),
			"key-new": newPrivate.Public().(ed25519.PublicKey),
		},
		"ghif-test", "ghif-api",
	)
	if err != nil {
		t.Fatal(err)
	}
	service := &Service{tokens: manager}
	recorder := httptest.NewRecorder()
	service.handleJWKS(recorder, httptest.NewRequest(http.MethodGet, "/.well-known/jwks.json", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("JWKS status = %d, want 200", recorder.Code)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "public, max-age=60" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/jwk-set+json" {
		t.Fatalf("Content-Type = %q", got)
	}
	var set JSONWebKeySet
	if err := json.Unmarshal(recorder.Body.Bytes(), &set); err != nil {
		t.Fatal(err)
	}
	if len(set.Keys) != 2 {
		t.Fatalf("JWKS published %d keys, want 2", len(set.Keys))
	}
	for _, key := range set.Keys {
		if key.Kty != "OKP" || key.Crv != "Ed25519" || key.Alg != "EdDSA" || key.X == "" {
			t.Fatalf("invalid public JWK: %+v", key)
		}
	}
	if bytesContainPrivateJWK(recorder.Body.Bytes()) {
		t.Fatal("JWKS response exposed private key material")
	}
}

func bytesContainPrivateJWK(value []byte) bool {
	return bytes.Contains(value, []byte("\"d\""))
}
