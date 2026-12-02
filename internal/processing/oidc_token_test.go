package processing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testOIDCIssuer   = "https://identity.example.invalid/"
	testOIDCAudience = "voxpipe-api"
	testOIDCTenant   = "8d20a4e1-4d6b-4c4a-9c2a-8b2f3e6d5a10"
	testOIDCClientID = "ghif-worker-test"
)

func validOIDCClaims() map[string]any {
	return map[string]any{
		"iss":       testOIDCIssuer,
		"aud":       testOIDCAudience,
		"tenant_id": testOIDCTenant,
		"scope":     "ingestion:read ingestion:write transcript:result:read",
		"azp":       testOIDCClientID,
		"exp":       time.Now().Add(10 * time.Minute).Unix(),
		"nbf":       time.Now().Add(-time.Minute).Unix(),
	}
}

func testJWT(claims map[string]any) string {
	payload, _ := json.Marshal(claims)
	return "test-header." + base64.RawURLEncoding.EncodeToString(payload) + ".test-signature"
}

func newTestOIDCTokenSource(t *testing.T, handler http.HandlerFunc) *OIDCTokenSource {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	source, err := NewOIDCTokenSource(OIDCTokenConfig{
		TokenURL: server.URL + "/oauth/token", ClientID: testOIDCClientID,
		ClientSecret: "test-client-secret", Issuer: testOIDCIssuer,
		Audience: testOIDCAudience, TenantID: testOIDCTenant,
		Scope: "transcript:result:read ingestion:write ingestion:read", RequestTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func TestOIDCTokenSourceUsesClientCredentialsAndCachesScopedToken(t *testing.T) {
	claims := validOIDCClaims()
	token := testJWT(claims)
	var calls atomic.Int32
	source := newTestOIDCTokenSource(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/oauth/token" {
			t.Errorf("unexpected token request: %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("grant_type") != "client_credentials" ||
			r.Form.Get("client_id") != testOIDCClientID ||
			r.Form.Get("client_secret") != "test-client-secret" ||
			r.Form.Get("audience") != testOIDCAudience ||
			r.Form.Get("scope") != "ingestion:read ingestion:write transcript:result:read" {
			t.Errorf("unexpected client credentials request: %v", r.Form)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": token, "token_type": "Bearer", "expires_in": 600,
		})
	})
	first, err := source.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := source.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first != token || second != token || calls.Load() != 1 {
		t.Fatalf("token cache failed: calls=%d", calls.Load())
	}
}

func TestOIDCTokenSourceRejectsMismatchedClaims(t *testing.T) {
	tests := map[string]func(map[string]any){
		"issuer":           func(c map[string]any) { c["iss"] = "https://other.example.invalid/" },
		"audience":         func(c map[string]any) { c["aud"] = "other-api" },
		"tenant":           func(c map[string]any) { c["tenant_id"] = "11111111-1111-4111-8111-111111111111" },
		"scope escalation": func(c map[string]any) { c["scope"] = "ingestion:read ingestion:write transcript:result:read transcript:read" },
		"missing scope":    func(c map[string]any) { c["scope"] = "ingestion:read" },
		"authorized party": func(c map[string]any) { c["azp"] = "another-client" },
		"expired":          func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() },
		"not yet valid":    func(c map[string]any) { c["nbf"] = time.Now().Add(time.Hour).Unix() },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			claims := validOIDCClaims()
			mutate(claims)
			token := testJWT(claims)
			source := newTestOIDCTokenSource(t, func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": token, "token_type": "Bearer", "expires_in": 600,
				})
			})
			if _, err := source.Token(context.Background()); err == nil {
				t.Fatal("mismatched OIDC service token must fail closed")
			}
		})
	}
}

func TestOIDCTokenSourceRejectsUnsafeTokenEndpointAndScope(t *testing.T) {
	for name, cfg := range map[string]OIDCTokenConfig{
		"non-loopback http": {
			TokenURL: "http://identity.example.invalid/token", ClientID: testOIDCClientID,
			ClientSecret: "secret", Issuer: testOIDCIssuer, Audience: testOIDCAudience,
			TenantID: testOIDCTenant, Scope: "ingestion:read ingestion:write transcript:result:read", RequestTimeout: time.Second,
		},
		"extra scope": {
			TokenURL: "https://identity.example.invalid/token", ClientID: testOIDCClientID,
			ClientSecret: "secret", Issuer: testOIDCIssuer, Audience: testOIDCAudience,
			TenantID: testOIDCTenant, Scope: "ingestion:read ingestion:write transcript:result:read transcript:read", RequestTimeout: time.Second,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewOIDCTokenSource(cfg); err == nil {
				t.Fatal("unsafe OIDC configuration must fail closed")
			}
		})
	}
}

func TestOIDCTokenSourceRejectsOversizedAndFailedResponses(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"upstream failure": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		},
		"oversized response": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", maxOIDCTokenResponseBytes+1)))
		},
		"malformed response": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("{"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := newTestOIDCTokenSource(t, handler)
			if _, err := source.Token(context.Background()); err == nil {
				t.Fatal("invalid token endpoint response must fail closed")
			}
		})
	}
}

func TestVoxPipeClientCheckSeparatesProviderReadinessFromAPIReadiness(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health/ready" || r.Header.Get("Authorization") != "" {
			t.Errorf("provider health probe must be unauthenticated: %s %v", r.URL.Path, r.Header)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client, err := NewVoxPipeClient(VoxPipeConfig{
		BaseURL: server.URL, TokenSource: staticBearerTokenSource("test-service-token"),
		RequestTimeout: time.Second, MaxResponseBytes: 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestOIDCTokenSourceAcceptsAudienceArray(t *testing.T) {
	claims := validOIDCClaims()
	claims["aud"] = []string{"other-api", testOIDCAudience}
	token := testJWT(claims)
	source := newTestOIDCTokenSource(t, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": token, "token_type": "Bearer", "expires_in": 600,
		})
	})
	if _, err := source.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestOIDCTokenSourceRejectsExpiredContext(t *testing.T) {
	source := newTestOIDCTokenSource(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("cancelled context must not call token endpoint")
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := source.Token(ctx); err == nil {
		t.Fatal("cancelled token request must fail")
	}
}

func TestOIDCTokenSourceDoesNotLeakClientSecretInErrors(t *testing.T) {
	source := newTestOIDCTokenSource(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := source.Token(context.Background())
	if err == nil || strings.Contains(err.Error(), "test-client-secret") {
		t.Fatalf("unexpected token endpoint error: %v", err)
	}
}

func TestOIDCTokenURLRejectsQueryAndUserInfo(t *testing.T) {
	for _, raw := range []string{
		"https://identity.example.invalid/token?next=https://attacker.invalid",
		"https://user:pass@identity.example.invalid/token",
	} {
		if _, err := url.Parse(raw); err != nil {
			t.Fatal(err)
		}
		_, err := NewOIDCTokenSource(OIDCTokenConfig{
			TokenURL: raw, ClientID: testOIDCClientID, ClientSecret: "secret",
			Issuer: testOIDCIssuer, Audience: testOIDCAudience, TenantID: testOIDCTenant,
			Scope: "ingestion:read ingestion:write transcript:result:read", RequestTimeout: time.Second,
		})
		if err == nil {
			t.Fatalf("unsafe token URL accepted: %s", raw)
		}
	}
}
