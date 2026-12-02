package identity

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	otpLifetime       = 5 * time.Minute
	otpResendCooldown = time.Minute
	otpMaxAttempts    = 5
	sessionLifetime   = 30 * 24 * time.Hour
)

type Service struct {
	repository   *Repository
	delivery     OTPDelivery
	tokens       *TokenManager
	otpPepper    []byte
	refreshPepper []byte
}

type IssuedTokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	TokenType    string    `json:"token_type"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type Principal struct {
	UserID    string
	SessionID string
}

func NewService(repository *Repository, delivery OTPDelivery, tokens *TokenManager, otpPepper, refreshPepper []byte) (*Service, error) {
	if repository == nil || delivery == nil || tokens == nil || len(otpPepper) < 32 || len(refreshPepper) < 32 {
		return nil, errors.New("invalid identity service dependencies")
	}
	return &Service{repository: repository, delivery: delivery, tokens: tokens, otpPepper: append([]byte(nil), otpPepper...), refreshPepper: append([]byte(nil), refreshPepper...)}, nil
}

func (s *Service) RequestOTP(ctx context.Context, phone, region, remoteIP string) (string, time.Time, error) {
	normalized, err := NormalizePhone(phone, region)
	if err != nil {
		return "", time.Time{}, ErrInvalidPhone
	}
	code, err := newOTP()
	if err != nil {
		return "", time.Time{}, err
	}
	challengeID, err := newID()
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(otpLifetime)
	verifier := keyedDigest(s.otpPepper, challengeID+":"+code)
	phoneRateKey := keyedDigest(s.otpPepper, "phone:"+normalized)
	ipRateKey := keyedDigest(s.otpPepper, "ip:"+remoteIP)
	err = s.repository.CreateChallenge(ctx, ChallengeInput{
		ID: challengeID, Phone: normalized, VerifierHash: verifier,
		ExpiresAt: expiresAt, ResendAfter: now.Add(otpResendCooldown),
		MaxAttempts: otpMaxAttempts, CreatedAt: now,
	}, phoneRateKey, ipRateKey)
	if err != nil {
		return "", time.Time{}, err
	}
	if err = s.delivery.Send(ctx, normalized, code); err != nil {
		markCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.repository.MarkDeliveryFailed(markCtx, challengeID)
		return "", time.Time{}, ErrDeliveryUnavailable
	}
	return challengeID, expiresAt, nil
}

func (s *Service) VerifyOTP(ctx context.Context, challengeID, code, remoteIP string, device *DeviceInput) (IssuedTokens, error) {
	challengeID = strings.TrimSpace(challengeID)
	if !validID(challengeID) || len(code) != 6 {
		return IssuedTokens{}, ErrUnauthorized
	}
	if device != nil {
		device.ClientDeviceID = strings.TrimSpace(device.ClientDeviceID)
		device.DisplayName = strings.TrimSpace(device.DisplayName)
		device.Platform = strings.TrimSpace(device.Platform)
		if device.ClientDeviceID == "" || len(device.ClientDeviceID) > 128 || len(device.DisplayName) > 128 || len(device.Platform) > 32 {
			return IssuedTokens{}, ErrInvalidInput
		}
	}
	for _, char := range code {
		if char < '0' || char > '9' {
			return IssuedTokens{}, ErrUnauthorized
		}
	}
	sessionID, err := newID()
	if err != nil {
		return IssuedTokens{}, err
	}
	familyID, err := newID()
	if err != nil {
		return IssuedTokens{}, err
	}
	refreshToken, refreshHash, err := s.newRefreshToken()
	if err != nil {
		return IssuedTokens{}, err
	}
	now := time.Now().UTC()
	challengeRateKey := keyedDigest(s.otpPepper, "challenge:"+challengeID)
	ipRateKey := keyedDigest(s.otpPepper, "verify-ip:"+remoteIP)
	var deviceRateKey []byte
	if device != nil && device.ClientDeviceID != "" {
		deviceRateKey = keyedDigest(s.otpPepper, "verify-device:"+device.ClientDeviceID)
	}
	identity, err := s.repository.VerifyChallenge(ctx, challengeID, keyedDigest(s.otpPepper, challengeID+":"+code),
		challengeRateKey, ipRateKey, deviceRateKey, now, device,
		SessionInput{ID: sessionID, FamilyID: familyID, RefreshHash: refreshHash, ExpiresAt: now.Add(sessionLifetime)})
	if err != nil {
		return IssuedTokens{}, err
	}
	access, expires, err := s.tokens.Issue(identity.UserID, identity.SessionID)
	if err != nil {
		return IssuedTokens{}, err
	}
	return IssuedTokens{AccessToken: access, RefreshToken: refreshToken, TokenType: "Bearer", ExpiresAt: expires}, nil
}

func (s *Service) Refresh(ctx context.Context, rawRefreshToken string) (IssuedTokens, error) {
	rawRefreshToken = strings.TrimSpace(rawRefreshToken)
	decoded, err := base64.RawURLEncoding.DecodeString(rawRefreshToken)
	if err != nil || len(decoded) != 32 {
		return IssuedTokens{}, ErrUnauthorized
	}
	nextID, err := newID()
	if err != nil {
		return IssuedTokens{}, err
	}
	nextToken, nextHash, err := s.newRefreshToken()
	if err != nil {
		return IssuedTokens{}, err
	}
	now := time.Now().UTC()
	identity, err := s.repository.RefreshSession(ctx, keyedDigest(s.refreshPepper, rawRefreshToken),
		SessionInput{ID: nextID, RefreshHash: nextHash, ExpiresAt: now.Add(sessionLifetime)}, now)
	if err != nil {
		return IssuedTokens{}, err
	}
	access, expires, err := s.tokens.Issue(identity.UserID, identity.SessionID)
	if err != nil {
		return IssuedTokens{}, err
	}
	return IssuedTokens{AccessToken: access, RefreshToken: nextToken, TokenType: "Bearer", ExpiresAt: expires}, nil
}

func (s *Service) Authenticate(ctx context.Context, rawAccessToken string) (Principal, error) {
	claims, err := s.tokens.Parse(rawAccessToken)
	if err != nil {
		return Principal{}, ErrUnauthorized
	}
	if !s.repository.SessionActive(ctx, claims.SessionID, claims.Subject) {
		return Principal{}, ErrUnauthorized
	}
	return Principal{UserID: claims.Subject, SessionID: claims.SessionID}, nil
}

func (s *Service) Logout(ctx context.Context, principal Principal) error {
	return s.repository.Logout(ctx, principal.SessionID)
}

func (s *Service) RegisterDevice(ctx context.Context, userID string, input DeviceInput) (Device, error) {
	input.ClientDeviceID = strings.TrimSpace(input.ClientDeviceID)
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	input.Platform = strings.TrimSpace(input.Platform)
	if input.ClientDeviceID == "" || len(input.ClientDeviceID) > 128 || len(input.DisplayName) > 128 || len(input.Platform) > 32 {
		return Device{}, ErrInvalidInput
	}
	return s.repository.RegisterDevice(ctx, userID, input)
}

func (s *Service) ListDevices(ctx context.Context, userID string) ([]Device, error) {
	return s.repository.ListDevices(ctx, userID)
}

func (s *Service) RevokeDevice(ctx context.Context, userID, deviceID string) error {
	if !validID(deviceID) {
		return ErrNotFound
	}
	return s.repository.RevokeDevice(ctx, userID, deviceID)
}

func (s *Service) newRefreshToken() (string, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate refresh token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := keyedDigest(s.refreshPepper, token)
	return token, hash, nil
}
