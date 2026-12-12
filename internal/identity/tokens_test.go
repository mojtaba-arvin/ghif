package identity

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAccessTokenValidation(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(public, private.Public().(ed25519.PublicKey)) {
		t.Fatal("generated public key does not match private key")
	}
	manager, err := NewTokenManager(private, "key-1", "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	signed, _, err := manager.Issue("user-1", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := manager.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != "user-1" || claims.SessionID != "session-1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	wrongAudience, err := NewTokenManager(private, "key-1", "ghif-test", "other-api")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = wrongAudience.Parse(signed); err == nil {
		t.Fatal("wrong audience must be rejected")
	}
	signatureStart := strings.LastIndex(signed, ".") + 1
	signature := []byte(signed[signatureStart:])
	if signature[0] == 'A' {
		signature[0] = 'B'
	} else {
		signature[0] = 'A'
	}
	tampered := signed[:signatureStart] + string(signature)
	if _, err = manager.Parse(tampered); err == nil {
		t.Fatal("tampered token must be rejected")
	}
}

func TestTokenManagerRejectsInconsistentPrivateKey(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	private[len(private)-1] ^= 0xff
	if _, err = NewTokenManager(private, "key-1", "ghif-test", "ghif-api"); err == nil {
		t.Fatal("inconsistent ed25519 private key must be rejected")
	}
}

func TestAccessTokenCarriesTypeAndOperationScopes(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewTokenManager(private, "key-1", "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	signed, _, err := manager.Issue("user-1", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(signed, ".")
	if len(parts) != 3 {
		t.Fatalf("issued token is not compact JWT: %q", signed)
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	var header map[string]any
	if err = json.Unmarshal(headerBytes, &header); err != nil {
		t.Fatal(err)
	}
	if header["typ"] != "at+jwt" || header["kid"] != "key-1" || header["alg"] != "EdDSA" {
		t.Fatalf("unexpected access token header: %+v", header)
	}
	claims, err := manager.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Scope != "vault:read vault:write" {
		t.Fatalf("unexpected default scopes: %q", claims.Scope)
	}
	readOnly, _, err := manager.IssueWithScopes("user-1", "session-1", []string{ScopeVaultRead})
	if err != nil {
		t.Fatal(err)
	}
	readClaims, err := manager.Parse(readOnly)
	if err != nil || readClaims.Scope != ScopeVaultRead {
		t.Fatalf("read-only token scope was not preserved: claims=%+v err=%v", readClaims, err)
	}
	if _, _, err = manager.IssueWithScopes("user-1", "session-1", []string{"vault:admin"}); err == nil {
		t.Fatal("unsupported scope must not be issued")
	}
}

func TestTokenManagerKeyRotationOverlapAndJWKS(t *testing.T) {
	_, oldPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, newPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	verifyKeys := map[string]ed25519.PublicKey{
		"key-old": oldPrivate.Public().(ed25519.PublicKey),
		"key-new": newPrivate.Public().(ed25519.PublicKey),
	}
	oldSigner, err := NewTokenManagerWithKeySet(oldPrivate, "key-old", verifyKeys, "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	newSigner, err := NewTokenManagerWithKeySet(newPrivate, "key-new", verifyKeys, "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	oldToken, _, err := oldSigner.Issue("user-1", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	newToken, _, err := newSigner.Issue("user-1", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = newSigner.Parse(oldToken); err != nil {
		t.Fatalf("overlap key set rejected old token: %v", err)
	}
	if _, err = newSigner.Parse(newToken); err != nil {
		t.Fatalf("active key set rejected new token: %v", err)
	}
	jwks := newSigner.JWKS()
	if len(jwks.Keys) != 2 || jwks.Keys[0].Kid != "key-new" && jwks.Keys[1].Kid != "key-new" {
		t.Fatalf("JWKS did not publish both overlap keys: %+v", jwks)
	}
	encoded, err := json.Marshal(jwks)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("\"d\"")) {
		t.Fatal("JWKS must not expose private key material")
	}
	retired, err := NewTokenManagerWithKeySet(newPrivate, "key-new", map[string]ed25519.PublicKey{"key-new": newPrivate.Public().(ed25519.PublicKey)}, "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = retired.Parse(oldToken); err == nil {
		t.Fatal("retired key must no longer validate old tokens")
	}
}

func TestTokenManagerRejectsIDTokensUnknownKeysAndDuplicateJSON(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewTokenManager(private, "key-1", "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	claims := fmt.Sprintf(`{"iss":"ghif-test","sub":"user-1","aud":["ghif-api"],"exp":%d,"iat":%d,"nbf":%d,"jti":"jti-1","sid":"session-1","scope":"vault:read vault:write"}`,
		now.Add(10*time.Minute).Unix(), now.Unix(), now.Unix())
	tests := []struct {
		name   string
		header string
		claims string
	}{
		{name: "id token type", header: `{"alg":"EdDSA","kid":"key-1","typ":"JWT"}`, claims: claims},
		{name: "unknown key id", header: `{"alg":"EdDSA","kid":"unknown","typ":"at+jwt"}`, claims: claims},
		{name: "duplicate header member", header: `{"alg":"EdDSA","kid":"key-1","kid":"key-1","typ":"at+jwt"}`, claims: claims},
		{name: "duplicate claim member", header: `{"alg":"EdDSA","kid":"key-1","typ":"at+jwt"}`, claims: strings.Replace(claims, `"sub":"user-1"`, `"sub":"user-1","sub":"user-1"`, 1)},
		{name: "unsupported remote key header", header: `{"alg":"EdDSA","kid":"key-1","typ":"at+jwt","jku":"https://attacker.invalid/jwks"}`, claims: claims},
		{name: "missing scope", header: `{"alg":"EdDSA","kid":"key-1","typ":"at+jwt"}`, claims: strings.Replace(claims, `,"scope":"vault:read vault:write"`, "", 1)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := signRawAccessToken(t, private, test.header, test.claims)
			if _, err := manager.Parse(raw); err == nil {
				t.Fatal("invalid access token must be rejected")
			}
		})
	}
}

func TestTokenManagerRejectsTokensBeyondMaximumAge(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewTokenManager(private, "key-1", "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	issuedAt := now.Add(-20 * time.Minute)
	claims := fmt.Sprintf(`{"iss":"ghif-test","sub":"user-1","aud":["ghif-api"],"exp":%d,"iat":%d,"nbf":%d,"jti":"jti-old","sid":"session-1","scope":"vault:read vault:write"}`,
		now.Add(5*time.Minute).Unix(), issuedAt.Unix(), issuedAt.Unix())
	raw := signRawAccessToken(t, private, `{"alg":"EdDSA","kid":"key-1","typ":"at+jwt"}`, claims)
	if _, err = manager.Parse(raw); err == nil {
		t.Fatal("access token older than the configured maximum age must be rejected")
	}
}

func signRawAccessToken(t *testing.T, private ed25519.PrivateKey, header, claims string) string {
	t.Helper()
	headerSegment := base64.RawURLEncoding.EncodeToString([]byte(header))
	claimsSegment := base64.RawURLEncoding.EncodeToString([]byte(claims))
	message := headerSegment + "." + claimsSegment
	signature := ed25519.Sign(private, []byte(message))
	return message + "." + base64.RawURLEncoding.EncodeToString(signature)
}


func TestTokenManagerRejectsWrongIssuerAndInvalidTimeClaims(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewTokenManager(private, "key-1", "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	validClaims := func(issuer string, issuedAt, notBefore, expiresAt time.Time) string {
		return fmt.Sprintf(`{"iss":%q,"sub":"user-1","aud":["ghif-api"],"exp":%d,"iat":%d,"nbf":%d,"jti":"jti-test","sid":"session-1","scope":"vault:read vault:write"}`,
			issuer, expiresAt.Unix(), issuedAt.Unix(), notBefore.Unix())
	}
	tests := []struct {
		name   string
		claims string
	}{
		{name: "wrong issuer", claims: validClaims("https://attacker.example", now, now, now.Add(10*time.Minute))},
		{name: "expired", claims: validClaims("ghif-test", now.Add(-20*time.Minute), now.Add(-20*time.Minute), now.Add(-time.Minute))},
		{name: "future not before", claims: validClaims("ghif-test", now, now.Add(time.Minute), now.Add(10*time.Minute))},
		{name: "expiry before issue", claims: validClaims("ghif-test", now, now, now.Add(-time.Second))},
		{name: "token lifetime exceeds policy", claims: validClaims("ghif-test", now.Add(-time.Minute), now.Add(-time.Minute), now.Add(20*time.Minute))},
		{name: "future issued at", claims: validClaims("ghif-test", now.Add(time.Minute), now.Add(time.Minute), now.Add(10*time.Minute))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := signRawAccessToken(t, private, `{"alg":"EdDSA","kid":"key-1","typ":"at+jwt"}`, test.claims)
			if _, err := manager.Parse(raw); err == nil {
				t.Fatal("invalid issuer/time claims must be rejected")
			}
		})
	}
}
