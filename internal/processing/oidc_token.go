package processing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const maxOIDCTokenResponseBytes = 64 << 10

type BearerTokenSource interface {
	Token(context.Context) (string, error)
}

type OIDCTokenConfig struct {
	TokenURL       string
	ClientID       string
	ClientSecret   string
	Issuer         string
	Audience       string
	TenantID       string
	Scope          string
	RequestTimeout time.Duration
}

type OIDCTokenSource struct {
	tokenURL     *url.URL
	clientID     string
	clientSecret string
	issuer       string
	audience     string
	tenantID     string
	scope        string
	client       *http.Client

	mu        sync.Mutex
	cached    string
	expiresAt time.Time
}

// NewOIDCTokenSource configures the deployment-scoped service principal used by
// the worker. It never signs tokens or forwards a Ghif end-user credential.
func NewOIDCTokenSource(cfg OIDCTokenConfig) (*OIDCTokenSource, error) {
	tokenURL, err := url.Parse(strings.TrimSpace(cfg.TokenURL))
	if err != nil || tokenURL.Host == "" || tokenURL.User != nil || tokenURL.RawQuery != "" ||
		tokenURL.Fragment != "" || (tokenURL.Scheme != "https" && tokenURL.Scheme != "http") {
		return nil, errors.New("VoxPipe OIDC token URL must be an absolute HTTPS URL")
	}
	if tokenURL.Scheme == "http" && !isLoopbackHost(tokenURL.Hostname()) {
		return nil, errors.New("VoxPipe OIDC token URL must use HTTPS outside loopback tests")
	}
	scope := normalizedIngestionScopes(cfg.Scope)
	if strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.ClientSecret) == "" ||
		strings.TrimSpace(cfg.Issuer) == "" || strings.TrimSpace(cfg.Audience) == "" ||
		!validUUID(strings.TrimSpace(cfg.TenantID)) || scope == "" || cfg.RequestTimeout <= 0 {
		return nil, errors.New("VoxPipe OIDC requires a client credential, exact issuer/audience, UUID tenant mapping and ingestion-only scopes")
	}
	return &OIDCTokenSource{
		tokenURL: tokenURL, clientID: strings.TrimSpace(cfg.ClientID),
		clientSecret: cfg.ClientSecret, issuer: strings.TrimSpace(cfg.Issuer),
		audience: strings.TrimSpace(cfg.Audience), tenantID: strings.ToLower(strings.TrimSpace(cfg.TenantID)),
		scope: scope,
		client: &http.Client{
			Timeout: cfg.RequestTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (s *OIDCTokenSource) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached != "" && time.Until(s.expiresAt) > time.Minute {
		return s.cached, nil
	}
	return s.fetch(ctx)
}

func (s *OIDCTokenSource) fetch(ctx context.Context) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", s.clientID)
	form.Set("client_secret", s.clientSecret)
	form.Set("audience", s.audience)
	form.Set("scope", s.scope)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURL.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("create VoxPipe OIDC token request")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := s.client.Do(request)
	if err != nil {
		return "", errors.New("VoxPipe OIDC token endpoint is unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("VoxPipe OIDC token endpoint returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxOIDCTokenResponseBytes+1))
	if err != nil || len(body) > maxOIDCTokenResponseBytes {
		return "", errors.New("VoxPipe OIDC token response is invalid or too large")
	}
	var result map[string]json.RawMessage
	if err = json.Unmarshal(body, &result); err != nil {
		return "", errors.New("VoxPipe OIDC token response is invalid")
	}
	var accessToken, tokenType string
	var expiresIn int64
	if json.Unmarshal(result["access_token"], &accessToken) != nil ||
		json.Unmarshal(result["token_type"], &tokenType) != nil ||
		json.Unmarshal(result["expires_in"], &expiresIn) != nil ||
		accessToken == "" || len(accessToken) > 16<<10 ||
		!strings.EqualFold(tokenType, "Bearer") || expiresIn < 60 {
		return "", errors.New("VoxPipe OIDC token response is missing a bounded bearer token or expiry")
	}
	expiresAt, err := s.validateClaims(accessToken)
	if err != nil {
		return "", err
	}
	responseExpiry := time.Now().Add(time.Duration(expiresIn) * time.Second)
	if responseExpiry.Before(expiresAt) {
		expiresAt = responseExpiry
	}
	if time.Until(expiresAt) <= time.Minute {
		return "", errors.New("VoxPipe OIDC access token expires too soon")
	}
	s.cached = accessToken
	s.expiresAt = expiresAt
	return s.cached, nil
}

// validateClaims is a configuration preflight, not signature verification.
// VoxPipe remains authoritative for RS256/JWKS verification and token
// introspection before accepting any request.
func (s *OIDCTokenSource) validateClaims(token string) (time.Time, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, errors.New("VoxPipe access token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(payload) > 32<<10 {
		return time.Time{}, errors.New("VoxPipe access token claims are invalid")
	}
	var claims map[string]json.RawMessage
	if err = json.Unmarshal(payload, &claims); err != nil {
		return time.Time{}, errors.New("VoxPipe access token claims are invalid")
	}
	var issuer, tenantID, scope, authorizedParty string
	var expires, notBefore int64
	if json.Unmarshal(claims["iss"], &issuer) != nil ||
		json.Unmarshal(claims["tenant_id"], &tenantID) != nil ||
		json.Unmarshal(claims["scope"], &scope) != nil ||
		json.Unmarshal(claims["exp"], &expires) != nil {
		return time.Time{}, errors.New("VoxPipe access token is missing required identity claims")
	}
	if raw := claims["azp"]; len(raw) > 0 {
		if err = json.Unmarshal(raw, &authorizedParty); err != nil || authorizedParty != s.clientID {
			return time.Time{}, errors.New("VoxPipe access token authorized party does not match configured service client")
		}
	}
	if raw := claims["nbf"]; len(raw) > 0 {
		if err = json.Unmarshal(raw, &notBefore); err != nil {
			return time.Time{}, errors.New("VoxPipe access token not-before claim is invalid")
		}
	}
	if issuer != s.issuer || !audienceMatches(claims["aud"], s.audience) ||
		!strings.EqualFold(tenantID, s.tenantID) || normalizedIngestionScopes(scope) != s.scope {
		return time.Time{}, errors.New("VoxPipe service token issuer, audience, tenant or ingestion scope does not match configured mapping")
	}
	now := time.Now()
	if expires <= now.Add(time.Minute).Unix() ||
		(notBefore != 0 && notBefore > now.Add(30*time.Second).Unix()) {
		return time.Time{}, errors.New("VoxPipe service token is expired or not yet valid")
	}
	return time.Unix(expires, 0), nil
}

func audienceMatches(raw json.RawMessage, expected string) bool {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single == expected
	}
	var multiple []string
	if json.Unmarshal(raw, &multiple) == nil {
		for _, value := range multiple {
			if value == expected {
				return true
			}
		}
	}
	return false
}

func normalizedIngestionScopes(value string) string {
	fields := strings.Fields(value)
	if len(fields) != 3 {
		return ""
	}
	seen := map[string]bool{}
	for _, field := range fields {
		if seen[field] {
			return ""
		}
		seen[field] = true
	}
	if seen["ingestion:read"] && seen["ingestion:write"] && seen["transcript:result:read"] {
		return "ingestion:read ingestion:write transcript:result:read"
	}
	return ""
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type staticBearerTokenSource string

func (s staticBearerTokenSource) Token(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if strings.TrimSpace(string(s)) == "" {
		return "", errors.New("empty bearer token")
	}
	return string(s), nil
}
