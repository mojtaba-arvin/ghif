package identity

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var ErrUnauthorized = errors.New("unauthorized")

const (
	ScopeVaultRead  = "vault:read"
	ScopeVaultWrite = "vault:write"
)

type AccessClaims struct {
	SessionID string `json:"sid"`
	Scope     string `json:"scope"`
	jwt.RegisteredClaims
}

type JSONWebKey struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	X   string `json:"x"`
}

type JSONWebKeySet struct {
	Keys []JSONWebKey `json:"keys"`
}

type TokenManager struct {
	privateKeys map[string]ed25519.PrivateKey
	publicKeys  map[string]ed25519.PublicKey
	activeKeyID string
	issuer      string
	audience    string
	ttl         time.Duration
}

func NewTokenManager(privateKey ed25519.PrivateKey, keyID, issuer, audience string) (*TokenManager, error) {
	return NewTokenManagerWithKeySet(map[string]ed25519.PrivateKey{keyID: privateKey}, keyID, issuer, audience)
}

// NewTokenManagerWithKeySet configures an out-of-band trusted local key set.
// All configured keys can verify tokens; only activeKeyID signs new tokens.
func NewTokenManagerWithKeySet(keys map[string]ed25519.PrivateKey, activeKeyID, issuer, audience string) (*TokenManager, error) {
	if len(keys) == 0 || len(keys) > 4 || !validTokenKeyID(activeKeyID) || issuer == "" || audience == "" {
		return nil, errors.New("invalid access token key-set configuration")
	}
	if _, ok := keys[activeKeyID]; !ok {
		return nil, errors.New("active access token key ID is not present in the trusted key set")
	}
	privateKeys := make(map[string]ed25519.PrivateKey, len(keys))
	publicKeys := make(map[string]ed25519.PublicKey, len(keys))
	for keyID, privateKey := range keys {
		if !validTokenKeyID(keyID) || len(privateKey) != ed25519.PrivateKeySize {
			return nil, errors.New("invalid access token key ID or Ed25519 private key")
		}
		derived := ed25519.NewKeyFromSeed(privateKey[:ed25519.SeedSize])
		if !bytes.Equal(derived, privateKey) {
			return nil, errors.New("access token private key is inconsistent")
		}
		privateKeys[keyID] = append(ed25519.PrivateKey(nil), privateKey...)
		publicKeys[keyID] = append(ed25519.PublicKey(nil), privateKey.Public().(ed25519.PublicKey)...)
	}
	return &TokenManager{
		privateKeys: privateKeys,
		publicKeys:  publicKeys,
		activeKeyID: activeKeyID,
		issuer:      issuer,
		audience:    audience,
		ttl:         15 * time.Minute,
	}, nil
}

func (m *TokenManager) Issue(userID, sessionID string) (string, time.Time, error) {
	return m.IssueWithScopes(userID, sessionID, []string{ScopeVaultRead, ScopeVaultWrite})
}

func (m *TokenManager) IssueWithScopes(userID, sessionID string, scopes []string) (string, time.Time, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(sessionID) == "" {
		return "", time.Time{}, errors.New("access token subject and session are required")
	}
	normalizedScopes, err := normalizeAccessScopes(scopes)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC()
	expires := now.Add(m.ttl)
	jti, err := newID()
	if err != nil {
		return "", time.Time{}, err
	}
	claims := AccessClaims{
		SessionID: sessionID,
		Scope:     strings.Join(normalizedScopes, " "),
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: m.issuer, Subject: userID, Audience: jwt.ClaimStrings{m.audience},
			ExpiresAt: jwt.NewNumericDate(expires), IssuedAt: jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now), ID: jti,
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	token.Header["kid"] = m.activeKeyID
	token.Header["typ"] = "at+jwt"
	signed, err := token.SignedString(m.privateKeys[m.activeKeyID])
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expires, nil
}

func (m *TokenManager) Parse(raw string) (*AccessClaims, error) {
	if err := validateCompactAccessToken(raw); err != nil {
		return nil, ErrUnauthorized
	}
	claims := &AccessClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		keyID, ok := token.Header["kid"].(string)
		if !ok || token.Method != jwt.SigningMethodEdDSA || token.Header["typ"] != "at+jwt" {
			return nil, ErrUnauthorized
		}
		publicKey, ok := m.publicKeys[keyID]
		if !ok {
			return nil, ErrUnauthorized
		}
		return publicKey, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(m.issuer),
		jwt.WithAudience(m.audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(30*time.Second),
	)
	if err != nil || token == nil || !token.Valid || claims.SessionID == "" || claims.Subject == "" ||
		claims.ID == "" || claims.IssuedAt == nil || claims.ExpiresAt == nil {
		return nil, ErrUnauthorized
	}
	issuedAt := claims.IssuedAt.Time
	expiresAt := claims.ExpiresAt.Time
	now := time.Now().UTC()
	if !expiresAt.After(issuedAt) || expiresAt.Sub(issuedAt) > m.ttl+30*time.Second ||
		issuedAt.Before(now.Add(-m.ttl-30*time.Second)) {
		return nil, ErrUnauthorized
	}
	if _, err = normalizeAccessScopeString(claims.Scope); err != nil {
		return nil, ErrUnauthorized
	}
	return claims, nil
}

func (m *TokenManager) JWKS() JSONWebKeySet {
	keyIDs := make([]string, 0, len(m.publicKeys))
	for keyID := range m.publicKeys {
		keyIDs = append(keyIDs, keyID)
	}
	sort.Strings(keyIDs)
	keys := make([]JSONWebKey, 0, len(keyIDs))
	for _, keyID := range keyIDs {
		keys = append(keys, JSONWebKey{
			Kty: "OKP",
			Crv: "Ed25519",
			Use: "sig",
			Alg: jwt.SigningMethodEdDSA.Alg(),
			Kid: keyID,
			X:   base64.RawURLEncoding.EncodeToString(m.publicKeys[keyID]),
		})
	}
	return JSONWebKeySet{Keys: keys}
}

func normalizeAccessScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 || len(scopes) > 2 {
		return nil, errors.New("at least one supported access token scope is required")
	}
	seen := make(map[string]struct{}, len(scopes))
	normalized := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		if scope != ScopeVaultRead && scope != ScopeVaultWrite {
			return nil, errors.New("unsupported access token scope")
		}
		if _, exists := seen[scope]; exists {
			return nil, errors.New("duplicate access token scope")
		}
		seen[scope] = struct{}{}
		normalized = append(normalized, scope)
	}
	sort.Strings(normalized)
	return normalized, nil
}

func normalizeAccessScopeString(value string) ([]string, error) {
	scopes := strings.Fields(value)
	normalized, err := normalizeAccessScopes(scopes)
	if err != nil || strings.Join(normalized, " ") != value {
		return nil, errors.New("access token scope claim is not canonical")
	}
	return normalized, nil
}

func validTokenKeyID(value string) bool {
	if len(value) < 1 || len(value) > 32 {
		return false
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}

func validateCompactAccessToken(raw string) error {
	if len(raw) == 0 || len(raw) > 8192 {
		return ErrUnauthorized
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return ErrUnauthorized
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || base64.RawURLEncoding.EncodeToString(headerBytes) != parts[0] {
		return ErrUnauthorized
	}
	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || base64.RawURLEncoding.EncodeToString(claimsBytes) != parts[1] {
		return ErrUnauthorized
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != ed25519.SignatureSize || base64.RawURLEncoding.EncodeToString(signature) != parts[2] {
		return ErrUnauthorized
	}
	header, err := decodeStrictJSONObject(headerBytes)
	if err != nil {
		return ErrUnauthorized
	}
	claims, err := decodeStrictJSONObject(claimsBytes)
	if err != nil {
		return ErrUnauthorized
	}
	for key := range header {
		if key != "alg" && key != "kid" && key != "typ" {
			return ErrUnauthorized
		}
	}
	for _, key := range []string{"iss", "sub", "aud", "exp", "iat", "jti", "sid", "scope"} {
		if _, ok := claims[key]; !ok {
			return ErrUnauthorized
		}
	}
	for key := range claims {
		switch key {
		case "iss", "sub", "aud", "exp", "iat", "nbf", "jti", "sid", "scope":
		default:
			return ErrUnauthorized
		}
	}
	return nil
}

func decodeStrictJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, ErrUnauthorized
	}
	object := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err = decoder.Token()
		if err != nil {
			return nil, ErrUnauthorized
		}
		key, ok := token.(string)
		if !ok {
			return nil, ErrUnauthorized
		}
		if _, exists := object[key]; exists {
			return nil, ErrUnauthorized
		}
		var value json.RawMessage
		if err = decoder.Decode(&value); err != nil {
			return nil, ErrUnauthorized
		}
		object[key] = value
	}
	if token, err = decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, ErrUnauthorized
	}
	if _, err = decoder.Token(); err != io.EOF {
		return nil, ErrUnauthorized
	}
	return object, nil
}
