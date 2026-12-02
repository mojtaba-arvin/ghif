package identity

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var ErrUnauthorized = errors.New("unauthorized")

type AccessClaims struct {
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}

type TokenManager struct {
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	keyID      string
	issuer     string
	audience   string
	ttl        time.Duration
}

func NewTokenManager(privateKey ed25519.PrivateKey, keyID, issuer, audience string) (*TokenManager, error) {
	if len(privateKey) != ed25519.PrivateKeySize || keyID == "" || issuer == "" || audience == "" {
		return nil, errors.New("invalid access token configuration")
	}
	derived := ed25519.NewKeyFromSeed(privateKey[:ed25519.SeedSize])
	if !bytes.Equal(derived, privateKey) {
		return nil, errors.New("access token private key is inconsistent")
	}
	publicKey := privateKey.Public().(ed25519.PublicKey)
	return &TokenManager{privateKey: privateKey, publicKey: publicKey, keyID: keyID, issuer: issuer, audience: audience, ttl: 15 * time.Minute}, nil
}

func (m *TokenManager) Issue(userID, sessionID string) (string, time.Time, error) {
	now := time.Now().UTC()
	expires := now.Add(m.ttl)
	jti, err := newID()
	if err != nil {
		return "", time.Time{}, err
	}
	claims := AccessClaims{
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: m.issuer, Subject: userID, Audience: jwt.ClaimStrings{m.audience},
			ExpiresAt: jwt.NewNumericDate(expires), IssuedAt: jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now), ID: jti,
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	token.Header["kid"] = m.keyID
	signed, err := token.SignedString(m.privateKey)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expires, nil
}

func (m *TokenManager) Parse(raw string) (*AccessClaims, error) {
	claims := &AccessClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodEdDSA || token.Header["kid"] != m.keyID {
			return nil, ErrUnauthorized
		}
		return m.publicKey, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(m.issuer),
		jwt.WithAudience(m.audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(30*time.Second),
	)
	if err != nil || token == nil || !token.Valid || claims.SessionID == "" || claims.Subject == "" {
		return nil, ErrUnauthorized
	}
	return claims, nil
}
