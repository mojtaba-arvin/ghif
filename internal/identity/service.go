package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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
	repository              *Repository
	delivery                OTPDelivery
	tokens                  *TokenManager
	otpPepper               []byte
	refreshPepper           []byte
	remoteVaultReceiptKeyID string
	remoteVaultReceiptKey   []byte
	remoteVaultReceiptKeys  map[string][]byte
	logger                  *slog.Logger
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
	DeviceID  string
	ExpiresAt time.Time
	Scopes    []string
}

func (s *Service) SetLogger(logger *slog.Logger) {
	s.logger = logger
	s.repository.SetLogger(logger)
}

func (s *Service) logOTPStage(stage string, started time.Time, err error) {
	if s.logger == nil {
		return
	}
	attributes := []any{"stage", stage, "duration_ms", time.Since(started).Milliseconds()}
	if err != nil {
		s.logger.Warn("otp challenge stage failed", append(attributes, "error_type", fmt.Sprintf("%T", err))...)
		return
	}
	s.logger.Info("otp challenge stage completed", attributes...)
}

func (p Principal) HasScope(scope string) bool {
	for _, granted := range p.Scopes {
		if granted == scope {
			return true
		}
	}
	return false
}

func NewService(repository *Repository, delivery OTPDelivery, tokens *TokenManager, otpPepper, refreshPepper []byte) (*Service, error) {
	if repository == nil || delivery == nil || tokens == nil || len(otpPepper) < 32 || len(refreshPepper) < 32 {
		return nil, errors.New("invalid identity service dependencies")
	}
	return &Service{repository: repository, delivery: delivery, tokens: tokens, otpPepper: append([]byte(nil), otpPepper...), refreshPepper: append([]byte(nil), refreshPepper...)}, nil
}

// NewServiceWithRemoteVaultReceiptKey configures a single active receipt key.
func NewServiceWithRemoteVaultReceiptKey(repository *Repository, delivery OTPDelivery, tokens *TokenManager, otpPepper, refreshPepper []byte, keyID string, key []byte) (*Service, error) {
	return NewServiceWithRemoteVaultReceiptKeySet(repository, delivery, tokens, otpPepper, refreshPepper, keyID, map[string][]byte{keyID: key})
}

// NewServiceWithRemoteVaultReceiptKeySet configures one active HMAC key and
// up to three verify-only/overlap keys. New receipts always use the active key;
// old receipts remain resolvable by the key ID stored with their digest.
func NewServiceWithRemoteVaultReceiptKeySet(repository *Repository, delivery OTPDelivery, tokens *TokenManager, otpPepper, refreshPepper []byte, activeKeyID string, keys map[string][]byte) (*Service, error) {
	if !validRemoteVaultReceiptKeyID(activeKeyID) || len(keys) == 0 || len(keys) > 4 {
		return nil, errors.New("invalid Remote Vault receipt HMAC keyring configuration")
	}
	copied := make(map[string][]byte, len(keys))
	for keyID, key := range keys {
		if !validRemoteVaultReceiptKeyID(keyID) || len(key) < 32 {
			return nil, errors.New("receipt key IDs must be valid and each key must contain at least 32 bytes")
		}
		copied[keyID] = append([]byte(nil), key...)
	}
	activeKey, ok := copied[activeKeyID]
	if !ok {
		return nil, errors.New("active receipt key ID is not present in the keyring")
	}
	service, err := NewService(repository, delivery, tokens, otpPepper, refreshPepper)
	if err != nil {
		return nil, err
	}
	service.remoteVaultReceiptKeyID = activeKeyID
	service.remoteVaultReceiptKey = append([]byte(nil), activeKey...)
	service.remoteVaultReceiptKeys = copied
	return service, nil
}

func validRemoteVaultReceiptKeyID(value string) bool {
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

func (s *Service) RequestOTP(ctx context.Context, phone, region, remoteIP string) (string, time.Time, error) {
	stageStarted := time.Now()
	normalized, err := NormalizePhone(phone, region)
	s.logOTPStage("normalize_phone", stageStarted, err)
	if err != nil {
		return "", time.Time{}, ErrInvalidPhone
	}
	stageStarted = time.Now()
	code, err := newOTP()
	s.logOTPStage("generate_challenge_code", stageStarted, err)
	if err != nil {
		return "", time.Time{}, err
	}
	stageStarted = time.Now()
	challengeID, err := newID()
	s.logOTPStage("generate_identifier", stageStarted, err)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(otpLifetime)
	verifier := keyedDigest(s.otpPepper, challengeID+":"+code)
	phoneRateKey := keyedDigest(s.otpPepper, "phone:"+normalized)
	ipRateKey := keyedDigest(s.otpPepper, "ip:"+remoteIP)
	stageStarted = time.Now()
	err = s.repository.CreateChallenge(ctx, ChallengeInput{
		ID: challengeID, Phone: normalized, VerifierHash: verifier,
		ExpiresAt: expiresAt, ResendAfter: now.Add(otpResendCooldown),
		MaxAttempts: otpMaxAttempts, CreatedAt: now,
	}, phoneRateKey, ipRateKey)
	s.logOTPStage("persist_challenge", stageStarted, err)
	if err != nil {
		return "", time.Time{}, err
	}
	stageStarted = time.Now()
	err = s.delivery.Send(ctx, normalized, code)
	if err == nil {
		err = ctx.Err()
	}
	s.logOTPStage("deliver_challenge", stageStarted, err)
	if err != nil {
		markCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		markStarted := time.Now()
		markErr := s.repository.MarkDeliveryFailed(markCtx, challengeID)
		s.logOTPStage("mark_delivery_failed", markStarted, markErr)
		if ctx.Err() != nil {
			return "", time.Time{}, ctx.Err()
		}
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
		if err := normalizeDeviceInput(device); err != nil {
			return IssuedTokens{}, err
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
	claims, err := s.tokens.ParseContext(ctx, rawAccessToken)
	if err != nil {
		return Principal{}, ErrUnauthorized
	}
	deviceID, expiresAt, active := s.repository.SessionDetails(ctx, claims.SessionID, claims.Subject)
	if !active {
		return Principal{}, ErrUnauthorized
	}
	scopes, err := normalizeAccessScopeString(claims.Scope)
	if err != nil {
		return Principal{}, ErrUnauthorized
	}
	return Principal{UserID: claims.Subject, SessionID: claims.SessionID, DeviceID: deviceID, ExpiresAt: expiresAt, Scopes: scopes}, nil
}

func (s *Service) Logout(ctx context.Context, principal Principal) error {
	return s.repository.Logout(ctx, principal.SessionID)
}

func (s *Service) RegisterDevice(ctx context.Context, userID string, input DeviceInput) (Device, error) {
	if err := normalizeDeviceInput(&input); err != nil {
		return Device{}, err
	}
	return s.repository.RegisterDevice(ctx, userID, input)
}

func (s *Service) RegisterRemoteVaultDevice(ctx context.Context, userID string, input DeviceInput, idempotencyKey string) (Device, int, error) {
	if !validRemoteVaultIdempotencyKey(idempotencyKey) {
		return Device{}, 0, ErrInvalidInput
	}
	if err := normalizeDeviceInput(&input); err != nil {
		return Device{}, 0, err
	}
	canonicalRequest, err := json.Marshal(struct {
		ClientDeviceID string `json:"client_device_id"`
		DisplayName    string `json:"display_name"`
		Platform       string `json:"platform"`
	}{
		ClientDeviceID: input.ClientDeviceID,
		DisplayName:    input.DisplayName,
		Platform:       input.Platform,
	})
	if err != nil {
		return Device{}, 0, fmt.Errorf("encode remote vault device request: %w", err)
	}
	requestHash := sha256.Sum256(canonicalRequest)
	keyHash := keyedDigest(s.otpPepper, "remote-vault:device.create:"+idempotencyKey)
	return s.repository.RegisterRemoteVaultDevice(ctx, userID, input, keyHash, requestHash[:])
}

func validRemoteVaultIdempotencyKey(key string) bool {
	if len(key) < 16 || len(key) > 128 {
		return false
	}
	for _, character := range key {
		if character < '!' || character > '~' {
			return false
		}
	}
	return true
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

func normalizeDeviceInput(input *DeviceInput) error {
	input.ClientDeviceID = strings.TrimSpace(input.ClientDeviceID)
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	input.Platform = strings.ToLower(strings.TrimSpace(input.Platform))
	if input.ClientDeviceID == "" || len(input.ClientDeviceID) > 128 || len(input.DisplayName) > 128 || len(input.Platform) > 32 {
		return ErrInvalidInput
	}
	switch input.Platform {
	case "", "android", "ios", "web", "desktop", "other":
		return nil
	default:
		return ErrInvalidInput
	}
}
