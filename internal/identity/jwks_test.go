package identity

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type jwksTestServer struct {
	server   *httptest.Server
	mu       sync.Mutex
	body     []byte
	status   int
	etag     string
	calls    int
	seenETag string
	redirect string
}

func newJWKSTestServer(t *testing.T, body []byte) *jwksTestServer {
	t.Helper()
	fixture := &jwksTestServer{body: append([]byte(nil), body...), status: http.StatusOK}
	fixture.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.mu.Lock()
		fixture.calls++
		status := fixture.status
		body := append([]byte(nil), fixture.body...)
		etag := fixture.etag
		redirect := fixture.redirect
		fixture.seenETag = r.Header.Get("If-None-Match")
		fixture.mu.Unlock()
		if redirect != "" {
			w.Header().Set("Location", redirect)
			w.WriteHeader(http.StatusFound)
			return
		}
		if status == http.StatusNotModified {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/jwk-set+json")
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *jwksTestServer) setDocument(keys ...JSONWebKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body, _ = json.Marshal(JSONWebKeySet{Keys: keys})
	f.status = http.StatusOK
	f.redirect = ""
}

func (f *jwksTestServer) setStatus(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
	f.redirect = ""
}

func (f *jwksTestServer) setRedirect(location string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.redirect = location
	f.status = http.StatusFound
}

func (f *jwksTestServer) setETag(etag string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.etag = etag
}

func (f *jwksTestServer) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *jwksTestServer) lastIfNoneMatch() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seenETag
}

func newTestJWKSKey(t *testing.T, kid string) (ed25519.PublicKey, ed25519.PrivateKey, JSONWebKey) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return publicKey, privateKey, JSONWebKey{
		Kty: "OKP", Crv: "Ed25519", Use: "sig", Alg: "EdDSA",
		Kid: kid, X: base64.RawURLEncoding.EncodeToString(publicKey),
	}
}

func newTestJWKSResolver(t *testing.T, fixture *jwksTestServer, now *time.Time) *JWKSResolver {
	t.Helper()
	resolver, err := NewJWKSResolver(JWKSConfig{
		Issuer:           "https://issuer.example.test",
		URL:              fixture.server.URL + "/.well-known/jwks.json",
		CacheTTL:         time.Minute,
		MaxStale:         5 * time.Minute,
		FetchTimeout:     time.Second,
		RefreshCooldown:  time.Second,
		MaxResponseBytes: 64 << 10,
		HTTPClient:       fixture.server.Client(),
		Clock:            func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return resolver
}

func TestNewJWKSResolverRejectsUntrustedEndpointURLs(t *testing.T) {
	for _, endpoint := range []string{
		"http://issuer.example.test/jwks.json",
		"/.well-known/jwks.json",
		"https://user:password@issuer.example.test/jwks.json",
		"https://issuer.example.test/jwks.json?token=secret",
		"https://issuer.example.test/jwks.json#fragment",
	} {
		t.Run(endpoint, func(t *testing.T) {
			if _, err := NewJWKSResolver(JWKSConfig{Issuer: "https://issuer.example.test", URL: endpoint}); err == nil {
				t.Fatal("untrusted JWKS endpoint URL must be rejected")
			}
		})
	}
}

func TestJWKSResolverFetchesAndCachesTrustedEd25519Key(t *testing.T) {
	publicKey, _, jwk := newTestJWKSKey(t, "key-current")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(jwk)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)

	resolved, err := resolver.Resolve(context.Background(), jwk.Kid)
	if err != nil || !bytes.Equal(resolved, publicKey) {
		t.Fatalf("trusted key was not resolved: err=%v", err)
	}
	fixture.setStatus(http.StatusServiceUnavailable)
	resolved, err = resolver.Resolve(context.Background(), jwk.Kid)
	if err != nil || !bytes.Equal(resolved, publicKey) {
		t.Fatalf("fresh cached key should not require another fetch: err=%v", err)
	}
	if fixture.callCount() != 1 {
		t.Fatalf("fresh cache performed %d HTTP requests, want 1", fixture.callCount())
	}
}

func TestJWKSResolverUnknownKIDRefreshIsRateLimited(t *testing.T) {
	_, _, current := newTestJWKSKey(t, "key-current")
	newPublicKey, _, rotated := newTestJWKSKey(t, "key-next")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(current)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	if _, err := resolver.Resolve(context.Background(), current.Kid); err != nil {
		t.Fatal(err)
	}
	fixture.setDocument(current, rotated)
	now = now.Add(2 * time.Second)
	resolved, err := resolver.Resolve(context.Background(), rotated.Kid)
	if err != nil || !bytes.Equal(resolved, newPublicKey) {
		t.Fatalf("unknown kid did not refresh from trusted JWKS: err=%v", err)
	}
	if fixture.callCount() != 2 {
		t.Fatalf("unknown kid refresh count=%d, want 2", fixture.callCount())
	}
	if _, err := resolver.Resolve(context.Background(), "key-untrusted"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("unknown key must fail closed during refresh cooldown, got %v", err)
	}
	if fixture.callCount() != 2 {
		t.Fatalf("unknown key bypassed refresh rate limit: calls=%d", fixture.callCount())
	}
}

func TestJWKSResolverUsesKnownStaleKeyOnlyWithinMaximumStaleWindow(t *testing.T) {
	publicKey, _, jwk := newTestJWKSKey(t, "key-stale")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(jwk)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	if _, err := resolver.Resolve(context.Background(), jwk.Kid); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	fixture.setStatus(http.StatusServiceUnavailable)
	resolved, err := resolver.Resolve(context.Background(), jwk.Kid)
	if err != nil || !bytes.Equal(resolved, publicKey) {
		t.Fatalf("known key should be usable within stale grace after refresh failure: err=%v", err)
	}
	if err := resolver.Check(context.Background()); err != nil {
		t.Fatalf("readiness should remain healthy within the declared stale grace: %v", err)
	}
	now = now.Add(4 * time.Minute)
	if _, err := resolver.Resolve(context.Background(), jwk.Kid); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("cached key beyond maximum stale window must fail closed, got %v", err)
	}
	if err := resolver.Check(context.Background()); !errors.Is(err, errTrustedJWKSUnavailable) {
		t.Fatalf("readiness must fail after maximum stale window, got %v", err)
	}
}

func TestJWKSResolverFailsClosedOnOutageWithoutCachedKeys(t *testing.T) {
	fixture := newJWKSTestServer(t, nil)
	fixture.setStatus(http.StatusServiceUnavailable)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	if _, err := resolver.Resolve(context.Background(), "key-missing"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("JWKS outage without cached keys must reject token, got %v", err)
	}
	if err := resolver.Check(context.Background()); !errors.Is(err, errTrustedJWKSUnavailable) {
		t.Fatalf("readiness must fail closed without trusted keys, got %v", err)
	}
}

func TestJWKSResolverRejectsUnsolicitedNotModifiedResponse(t *testing.T) {
	fixture := newJWKSTestServer(t, nil)
	fixture.setStatus(http.StatusNotModified)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	if _, err := resolver.Resolve(context.Background(), "key-untrusted"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("304 without a prior conditional cache must fail closed, got %v", err)
	}
}

func TestJWKSResolverRejectsUnknownKIDAfterTrustedRefresh(t *testing.T) {
	_, _, current := newTestJWKSKey(t, "key-current")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(current)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	if _, err := resolver.Resolve(context.Background(), current.Kid); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if _, err := resolver.Resolve(context.Background(), "key-not-published"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("unknown kid must remain unauthorized after trusted refresh, got %v", err)
	}
	if fixture.callCount() != 2 {
		t.Fatalf("unknown kid did not cause exactly one bounded refresh: calls=%d", fixture.callCount())
	}
}

func TestJWKSResolverRejectsRedirectsAndOversizedResponses(t *testing.T) {
	_, _, jwk := newTestJWKSKey(t, "key-current")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(jwk)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	fixture.setRedirect("https://other.example.test/jwks.json")
	if _, err := resolver.Resolve(context.Background(), jwk.Kid); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("redirected JWKS endpoint must be rejected, got %v", err)
	}

	largeFixture := newJWKSTestServer(t, []byte(strings.Repeat("x", 1025)))
	largeResolver, err := NewJWKSResolver(JWKSConfig{
		Issuer:   "https://issuer.example.test",
		URL:      largeFixture.server.URL + "/jwks.json",
		CacheTTL: time.Minute, MaxStale: 5 * time.Minute,
		FetchTimeout: time.Second, RefreshCooldown: time.Second,
		MaxResponseBytes: 1024, HTTPClient: largeFixture.server.Client(),
		Clock: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := largeResolver.Resolve(context.Background(), jwk.Kid); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("oversized JWKS response must be rejected, got %v", err)
	}
}

func TestJWKSResolverRejectsMalformedAndPrivateJWKMaterial(t *testing.T) {
	validPublicKey, _, valid := newTestJWKSKey(t, "key-valid")
	validJSON, err := json.Marshal(JSONWebKeySet{Keys: []JSONWebKey{valid}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseTrustedJWKS(validJSON); err != nil {
		t.Fatalf("valid Ed25519 JWKS rejected: %v", err)
	}
	x := base64.RawURLEncoding.EncodeToString(validPublicKey)
	cases := map[string]string{
		"wrong key type":             `{"keys":[{"kty":"RSA","crv":"Ed25519","use":"sig","alg":"EdDSA","kid":"key-a","x":"` + x + `"}]}`,
		"wrong algorithm":            `{"keys":[{"kty":"OKP","crv":"Ed25519","use":"sig","alg":"HS256","kid":"key-a","x":"` + x + `"}]}`,
		"private key material":       `{"keys":[{"kty":"OKP","crv":"Ed25519","use":"sig","alg":"EdDSA","kid":"key-a","x":"` + x + `","d":"private"}]}`,
		"duplicate key ID":           `{"keys":[{"kty":"OKP","crv":"Ed25519","use":"sig","alg":"EdDSA","kid":"key-a","x":"` + x + `"},{"kty":"OKP","crv":"Ed25519","use":"sig","alg":"EdDSA","kid":"key-a","x":"` + x + `"}]}`,
		"duplicate JSON member":      `{"keys":[{"kty":"OKP","crv":"Ed25519","use":"sig","alg":"EdDSA","kid":"key-a","kid":"key-b","x":"` + x + `"}]}`,
		"invalid public bytes":       `{"keys":[{"kty":"OKP","crv":"Ed25519","use":"sig","alg":"EdDSA","kid":"key-a","x":"not-base64"}]}`,
		"empty key set":              `{"keys":[]}`,
		"duplicate top-level member": `{"keys":[],"keys":[]}`,
	}
	for name, document := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseTrustedJWKS([]byte(document)); err == nil {
				t.Fatal("malformed trusted JWKS must be rejected")
			}
		})
	}
}

func TestJWKSResolverETagNotModifiedRefreshesCacheBounds(t *testing.T) {
	_, _, jwk := newTestJWKSKey(t, "key-etag")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(jwk)
	fixture.setETag("issuer-jwks-v1")
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	if _, err := resolver.Resolve(context.Background(), jwk.Kid); err != nil {
		t.Fatal(err)
	}
	fixture.setStatus(http.StatusNotModified)
	now = now.Add(2 * time.Minute)
	if _, err := resolver.Resolve(context.Background(), jwk.Kid); err != nil {
		t.Fatalf("304 response should refresh the cached representation: %v", err)
	}
	if fixture.callCount() != 2 || fixture.lastIfNoneMatch() != "issuer-jwks-v1" {
		t.Fatalf("conditional refresh was not used: calls=%d if-none-match=%q", fixture.callCount(), fixture.lastIfNoneMatch())
	}
}

func TestJWKSResolverTwoReplicasObserveRotationRetirementAndEmergencyInvalidation(t *testing.T) {
	oldPublicKey, _, oldJWK := newTestJWKSKey(t, "key-old")
	newPublicKey, _, newJWK := newTestJWKSKey(t, "key-new")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(oldJWK)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	replicaA := newTestJWKSResolver(t, fixture, &now)
	replicaB := newTestJWKSResolver(t, fixture, &now)
	for _, resolver := range []*JWKSResolver{replicaA, replicaB} {
		key, err := resolver.Resolve(context.Background(), oldJWK.Kid)
		if err != nil || !bytes.Equal(key, oldPublicKey) {
			t.Fatalf("initial key unavailable on replica: err=%v", err)
		}
	}

	fixture.setDocument(oldJWK, newJWK)
	now = now.Add(2 * time.Minute)
	for _, resolver := range []*JWKSResolver{replicaA, replicaB} {
		oldKey, oldErr := resolver.Resolve(context.Background(), oldJWK.Kid)
		newKey, newErr := resolver.Resolve(context.Background(), newJWK.Kid)
		if oldErr != nil || newErr != nil || !bytes.Equal(oldKey, oldPublicKey) || !bytes.Equal(newKey, newPublicKey) {
			t.Fatalf("rotation overlap was not observed on both replicas: old=%v new=%v", oldErr, newErr)
		}
	}

	fixture.setDocument(newJWK)
	now = now.Add(2 * time.Minute)
	for _, resolver := range []*JWKSResolver{replicaA, replicaB} {
		if _, err := resolver.Resolve(context.Background(), oldJWK.Kid); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("retired key remained trusted after successful refresh: %v", err)
		}
		if key, err := resolver.Resolve(context.Background(), newJWK.Kid); err != nil || !bytes.Equal(key, newPublicKey) {
			t.Fatalf("current key was lost during retirement: err=%v", err)
		}
	}

	fixture.setStatus(http.StatusServiceUnavailable)
	for _, resolver := range []*JWKSResolver{replicaA, replicaB} {
		resolver.Invalidate()
		if _, err := resolver.Resolve(context.Background(), newJWK.Kid); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("emergency invalidation must discard cached trust during outage: %v", err)
		}
		if err := resolver.Check(context.Background()); !errors.Is(err, errTrustedJWKSUnavailable) {
			t.Fatalf("readiness must remain blocked after invalidation until a fresh key set is fetched: %v", err)
		}
	}
}

func TestTokenManagerReadinessRequiresMatchingActiveIssuerKey(t *testing.T) {
	localPublicKey, localPrivateKey, localJWK := newTestJWKSKey(t, "key-active")
	_, _, unrelatedJWK := newTestJWKSKey(t, "key-active")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(unrelatedJWK)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	manager, err := NewTokenManagerWithJWKSResolver(
		localPrivateKey, localJWK.Kid, map[string]ed25519.PublicKey{localJWK.Kid: localPublicKey},
		"https://issuer.example.test", "ghif-api", resolver,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.CheckTrustedKeySet(context.Background()); err == nil {
		t.Fatal("readiness must reject a JWKS key that does not match the active local signer")
	}
	fixture.setDocument(localJWK)
	resolver.Invalidate()
	if err := manager.CheckTrustedKeySet(context.Background()); err != nil {
		t.Fatalf("readiness should pass when trusted JWKS contains the active signer key: %v", err)
	}
}

func TestTokenManagerUsesConfiguredTrustedJWKSResolver(t *testing.T) {
	publicKey, privateKey, jwk := newTestJWKSKey(t, "key-issuer")
	fixture := newJWKSTestServer(t, nil)
	fixture.setDocument(jwk)
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	resolver := newTestJWKSResolver(t, fixture, &now)
	manager, err := NewTokenManagerWithJWKSResolver(
		privateKey, jwk.Kid, map[string]ed25519.PublicKey{jwk.Kid: publicKey},
		"https://issuer.example.test", "ghif-api", resolver,
	)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := manager.Issue("user-1", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ParseContext(context.Background(), token); err != nil {
		t.Fatalf("token signed by configured issuer key was not verified through JWKS: %v", err)
	}
	fixture.setDocument()
	resolver.Invalidate()
	if _, err := manager.ParseContext(context.Background(), token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("token must fail after its issuer key is removed and cache invalidated: %v", err)
	}
}
