package identity

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultJWKSCacheTTL        = 2 * time.Minute
	defaultJWKSMaxStale         = 10 * time.Minute
	defaultJWKSFetchTimeout     = 3 * time.Second
	defaultJWKSRefreshCooldown = 5 * time.Second
	defaultJWKSMaxResponseBytes = int64(64 << 10)
	maxJWKSResponseBytes        = int64(256 << 10)
	maxJWKSKeys                 = 4
)

var errTrustedJWKSUnavailable = errors.New("trusted JWKS unavailable")

// JWKSConfig describes one out-of-band trusted issuer key source. The URL is
// configuration only: no JWT header or claim can change the issuer or URL.
type JWKSConfig struct {
	Issuer            string
	URL               string
	CacheTTL          time.Duration
	MaxStale          time.Duration
	FetchTimeout      time.Duration
	RefreshCooldown   time.Duration
	MaxResponseBytes  int64
	HTTPClient        *http.Client
	Clock             func() time.Time
}

// JWKSResolver fetches and caches public Ed25519 verification keys for exactly
// one configured issuer. Its cache is issuer-scoped and bounded by MaxStale.
type JWKSResolver struct {
	issuer           string
	endpoint         *url.URL
	client           *http.Client
	cacheTTL         time.Duration
	maxStale         time.Duration
	refreshCooldown  time.Duration
	maxResponseBytes int64
	now              func() time.Time

	mu                 sync.Mutex
	refreshMu          sync.Mutex
	keys               map[string]ed25519.PublicKey
	fetchedAt          time.Time
	expiresAt          time.Time
	staleUntil         time.Time
	nextRefreshAttempt time.Time
	etag               string
}

func NewJWKSResolver(config JWKSConfig) (*JWKSResolver, error) {
	issuer := strings.TrimSpace(config.Issuer)
	if issuer == "" {
		return nil, errors.New("trusted JWKS issuer is required")
	}
	endpoint, err := parseTrustedJWKSURL(config.URL)
	if err != nil {
		return nil, err
	}
	cacheTTL := config.CacheTTL
	if cacheTTL == 0 {
		cacheTTL = defaultJWKSCacheTTL
	}
	maxStale := config.MaxStale
	if maxStale == 0 {
		maxStale = defaultJWKSMaxStale
	}
	fetchTimeout := config.FetchTimeout
	if fetchTimeout == 0 {
		fetchTimeout = defaultJWKSFetchTimeout
	}
	refreshCooldown := config.RefreshCooldown
	if refreshCooldown == 0 {
		refreshCooldown = defaultJWKSRefreshCooldown
	}
	maxResponseBytes := config.MaxResponseBytes
	if maxResponseBytes == 0 {
		maxResponseBytes = defaultJWKSMaxResponseBytes
	}
	if cacheTTL <= 0 || maxStale < cacheTTL || maxStale > 15*time.Minute ||
		fetchTimeout <= 0 || fetchTimeout > 15*time.Second ||
		refreshCooldown <= 0 || refreshCooldown > time.Minute ||
		maxResponseBytes < 1024 || maxResponseBytes > maxJWKSResponseBytes {
		return nil, errors.New("trusted JWKS cache, timeout, refresh and response bounds are invalid")
	}

	client := config.HTTPClient
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		client = &http.Client{Transport: transport}
	} else {
		clientCopy := *client
		client = &clientCopy
	}
	client.Timeout = fetchTimeout
	// Redirects can silently move trust to a different host. A configured
	// issuer endpoint must answer directly; 3xx responses are rejected below.
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	clock := config.Clock
	if clock == nil {
		clock = time.Now
	}
	return &JWKSResolver{
		issuer:           issuer,
		endpoint:         endpoint,
		client:           client,
		cacheTTL:         cacheTTL,
		maxStale:         maxStale,
		refreshCooldown:  refreshCooldown,
		maxResponseBytes: maxResponseBytes,
		now:              clock,
		keys:             make(map[string]ed25519.PublicKey),
	}, nil
}

func parseTrustedJWKSURL(raw string) (*url.URL, error) {
	value := strings.TrimSpace(raw)
	parsed, err := url.Parse(value)
	if err != nil || parsed == nil || parsed.Scheme != "https" || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.Contains(value, "#") {
		return nil, errors.New("GHIF_AUTH_JWKS_URL must be an absolute HTTPS URL without userinfo, query or fragment")
	}
	if parsed.Opaque != "" || parsed.Hostname() == "" {
		return nil, errors.New("GHIF_AUTH_JWKS_URL must be a hierarchical HTTPS URL")
	}
	return parsed, nil
}

func (r *JWKSResolver) Issuer() string {
	return r.issuer
}

// Resolve returns a copy of the trusted public key for kid. Unknown key IDs
// cause a rate-limited refresh from the configured URL and are never resolved
// from token-controlled headers or claims.
func (r *JWKSResolver) Resolve(ctx context.Context, kid string) (ed25519.PublicKey, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !validTokenKeyID(kid) {
		return nil, ErrUnauthorized
	}
	now := r.now().UTC()
	r.mu.Lock()
	key, found := r.keys[r.cacheKey(kid)]
	if found && now.Before(r.expiresAt) {
		result := append(ed25519.PublicKey(nil), key...)
		r.mu.Unlock()
		return result, nil
	}
	r.mu.Unlock()

	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()

	now = r.now().UTC()
	r.mu.Lock()
	key, found = r.keys[r.cacheKey(kid)]
	if found && now.Before(r.expiresAt) {
		result := append(ed25519.PublicKey(nil), key...)
		r.mu.Unlock()
		return result, nil
	}
	if now.Before(r.nextRefreshAttempt) {
		if found && now.Before(r.staleUntil) {
			result := append(ed25519.PublicKey(nil), key...)
			r.mu.Unlock()
			return result, nil
		}
		r.mu.Unlock()
		return nil, ErrUnauthorized
	}
	r.nextRefreshAttempt = now.Add(r.refreshCooldown)
	r.mu.Unlock()

	if err := r.refresh(ctx); err != nil {
		now = r.now().UTC()
		r.mu.Lock()
		key, found = r.keys[r.cacheKey(kid)]
		if found && now.Before(r.staleUntil) {
			result := append(ed25519.PublicKey(nil), key...)
			r.mu.Unlock()
			return result, nil
		}
		r.mu.Unlock()
		return nil, ErrUnauthorized
	}

	r.mu.Lock()
	key, found = r.keys[r.cacheKey(kid)]
	r.mu.Unlock()
	if !found {
		return nil, ErrUnauthorized
	}
	return append(ed25519.PublicKey(nil), key...), nil
}

// Check is suitable for the API readiness gate. A service is ready only when
// it has a trusted key set that is fresh or still inside the declared stale
// grace period.
func (r *JWKSResolver) Check(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	now := r.now().UTC()
	r.mu.Lock()
	if len(r.keys) > 0 && now.Before(r.expiresAt) {
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()

	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	now = r.now().UTC()
	r.mu.Lock()
	if len(r.keys) > 0 && now.Before(r.expiresAt) {
		r.mu.Unlock()
		return nil
	}
	if now.Before(r.nextRefreshAttempt) {
		ready := len(r.keys) > 0 && now.Before(r.staleUntil)
		r.mu.Unlock()
		if ready {
			return nil
		}
		return errTrustedJWKSUnavailable
	}
	r.nextRefreshAttempt = now.Add(r.refreshCooldown)
	r.mu.Unlock()

	if err := r.refresh(ctx); err != nil {
		now = r.now().UTC()
		r.mu.Lock()
		ready := len(r.keys) > 0 && now.Before(r.staleUntil)
		r.mu.Unlock()
		if ready {
			return nil
		}
		return errTrustedJWKSUnavailable
	}
	return nil
}

// Invalidate immediately discards all cached trust. The next verification
// must obtain a fresh key set; stale keys are never used after invalidation.
func (r *JWKSResolver) Invalidate() {
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys = make(map[string]ed25519.PublicKey)
	r.fetchedAt = time.Time{}
	r.expiresAt = time.Time{}
	r.staleUntil = time.Time{}
	r.nextRefreshAttempt = time.Time{}
	r.etag = ""
}

func (r *JWKSResolver) cacheKey(kid string) string {
	return r.issuer + "\x00" + kid
}

func (r *JWKSResolver) refresh(parent context.Context) error {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, r.client.Timeout)
	defer cancel()
	r.mu.Lock()
	etag := r.etag
	hasCachedKeys := len(r.keys) > 0
	r.mu.Unlock()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.endpoint.String(), nil)
	if err != nil {
		return errTrustedJWKSUnavailable
	}
	request.Header.Set("Accept", "application/jwk-set+json, application/json")
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	response, err := r.client.Do(request)
	if err != nil {
		return fmt.Errorf("%w: fetch failed", errTrustedJWKSUnavailable)
	}
	defer response.Body.Close()

	now := r.now().UTC()
	if response.StatusCode == http.StatusNotModified {
		if !hasCachedKeys || etag == "" {
			return errTrustedJWKSUnavailable
		}
		r.mu.Lock()
		r.fetchedAt = now
		r.expiresAt = now.Add(r.cacheTTL)
		r.staleUntil = now.Add(r.maxStale)
		r.mu.Unlock()
		return nil
	}
	if response.StatusCode != http.StatusOK {
		return errTrustedJWKSUnavailable
	}
	mediaType, _, mediaErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if mediaErr != nil || (mediaType != "application/json" && mediaType != "application/jwk-set+json") {
		return errTrustedJWKSUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, r.maxResponseBytes+1))
	if err != nil || int64(len(body)) > r.maxResponseBytes {
		return errTrustedJWKSUnavailable
	}
	keys, err := parseTrustedJWKS(body)
	if err != nil {
		return errTrustedJWKSUnavailable
	}
	r.mu.Lock()
	r.keys = make(map[string]ed25519.PublicKey, len(keys))
	for kid, key := range keys {
		r.keys[r.cacheKey(kid)] = append(ed25519.PublicKey(nil), key...)
	}
	r.fetchedAt = now
	r.expiresAt = now.Add(r.cacheTTL)
	r.staleUntil = now.Add(r.maxStale)
	r.etag = strings.TrimSpace(response.Header.Get("ETag"))
	r.mu.Unlock()
	return nil
}

func parseTrustedJWKS(raw []byte) (map[string]ed25519.PublicKey, error) {
	object, err := decodeStrictJSONObject(raw)
	if err != nil || len(object) != 1 {
		return nil, errors.New("invalid trusted JWKS document")
	}
	rawKeys, ok := object["keys"]
	if !ok {
		return nil, errors.New("trusted JWKS document has no keys array")
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(rawKeys, &entries); err != nil || len(entries) == 0 || len(entries) > maxJWKSKeys {
		return nil, errors.New("trusted JWKS key count is invalid")
	}
	keys := make(map[string]ed25519.PublicKey, len(entries))
	for _, rawEntry := range entries {
		entry, err := decodeStrictJSONObject(rawEntry)
		if err != nil || len(entry) != 6 {
			return nil, errors.New("trusted JWKS key entry is invalid")
		}
		readString := func(name string) (string, bool) {
			rawValue, exists := entry[name]
			if !exists {
				return "", false
			}
			var value string
			if json.Unmarshal(rawValue, &value) != nil || value == "" {
				return "", false
			}
			return value, true
		}
		kty, okKty := readString("kty")
		crv, okCrv := readString("crv")
		use, okUse := readString("use")
		alg, okAlg := readString("alg")
		kid, okKid := readString("kid")
		x, okX := readString("x")
		if !okKty || !okCrv || !okUse || !okAlg || !okKid || !okX ||
			kty != "OKP" || crv != "Ed25519" || use != "sig" || alg != "EdDSA" || !validTokenKeyID(kid) {
			return nil, errors.New("trusted JWKS key must be an Ed25519 signing key")
		}
		publicKey, err := base64.RawURLEncoding.DecodeString(x)
		if err != nil || len(publicKey) != ed25519.PublicKeySize ||
			base64.RawURLEncoding.EncodeToString(publicKey) != x {
			return nil, errors.New("trusted JWKS Ed25519 public key is invalid")
		}
		if _, exists := keys[kid]; exists {
			return nil, errors.New("trusted JWKS contains duplicate key IDs")
		}
		keys[kid] = append(ed25519.PublicKey(nil), publicKey...)
	}
	return keys, nil
}
