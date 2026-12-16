package pushtokens

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/pushdelivery"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidInput = errors.New("invalid push token registration")
	ErrTokenInUse   = errors.New("push token is already registered to another installation")
	ErrNotFound     = errors.New("push token registration not found")
)

type Registration struct {
	ID        string
	Provider  string
	Platform  string
	CreatedAt time.Time
	UpdatedAt time.Time
	RevokedAt *time.Time
}

type Store interface {
	Upsert(ctx context.Context, userID, deviceID, provider, platform string, ciphertext, tokenHash []byte) (Registration, error)
	List(ctx context.Context, userID, deviceID string) ([]Registration, error)
	Revoke(ctx context.Context, userID, deviceID, provider string) error
}

type Service struct {
	store         Store
	encryptionKey []byte
	hashKey       []byte
}

func NewService(store Store, encryptionKey []byte) (*Service, error) {
	if store == nil || len(encryptionKey) != 32 {
		return nil, errors.New("push token service requires a store and a 32-byte encryption key")
	}
	hash := hmac.New(sha256.New, encryptionKey)
	_, _ = hash.Write([]byte("ghif-push-token-hash-v1"))
	return &Service{
		store:         store,
		encryptionKey: append([]byte(nil), encryptionKey...),
		hashKey:       hash.Sum(nil),
	}, nil
}

func (s *Service) Register(ctx context.Context, userID, deviceID, provider, platform, rawToken string) (Registration, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(deviceID) == "" ||
		!validProviderPlatform(provider, platform) || !validToken(rawToken) {
		return Registration{}, ErrInvalidInput
	}
	ciphertext, err := s.encrypt(rawToken)
	if err != nil {
		return Registration{}, err
	}
	return s.store.Upsert(ctx, userID, deviceID, provider, platform, ciphertext, s.tokenHash(rawToken))
}

func (s *Service) List(ctx context.Context, userID, deviceID string) ([]Registration, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(deviceID) == "" {
		return nil, ErrInvalidInput
	}
	return s.store.List(ctx, userID, deviceID)
}

type activeTokenStore interface {
	ResolveActive(context.Context, string, string, string) ([]byte, error)
}

// Resolve decrypts an active token only for the owning device's internal
// delivery worker. It is never exposed by the HTTP registration API.
func (s *Service) Resolve(ctx context.Context, userID, deviceID, provider string) (string, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(deviceID) == "" ||
		(provider != "apns" && provider != "fcm") {
		return "", ErrInvalidInput
	}
	store, ok := s.store.(activeTokenStore)
	if !ok {
		return "", pushdelivery.ErrUnregistered
	}
	ciphertext, err := store.ResolveActive(ctx, userID, deviceID, provider)
	if errors.Is(err, ErrNotFound) {
		return "", pushdelivery.ErrUnregistered
	}
	if err != nil {
		return "", err
	}
	token, err := decryptToken(s.encryptionKey, ciphertext)
	if err != nil {
		return "", err
	}
	if !validToken(token) {
		return "", ErrInvalidInput
	}
	return token, nil
}

type tokenHashRevoker interface {
	RevokeIfHashMatches(context.Context, string, string, string, []byte) error
}

func (s *Service) RevokeIfMatches(ctx context.Context, userID, deviceID, provider, rawToken string) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(deviceID) == "" ||
		(provider != "apns" && provider != "fcm") || !validToken(rawToken) {
		return ErrInvalidInput
	}
	store, ok := s.store.(tokenHashRevoker)
	if !ok {
		return ErrNotFound
	}
	return store.RevokeIfHashMatches(ctx, userID, deviceID, provider, s.tokenHash(rawToken))
}

func (s *Service) tokenHash(rawToken string) []byte {
	digest := hmac.New(sha256.New, s.hashKey)
	_, _ = digest.Write([]byte(rawToken))
	return digest.Sum(nil)
}

func (s *Service) Revoke(ctx context.Context, userID, deviceID, provider string) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(deviceID) == "" ||
		(provider != "apns" && provider != "fcm") {
		return ErrInvalidInput
	}
	return s.store.Revoke(ctx, userID, deviceID, provider)
}

func validProviderPlatform(provider, platform string) bool {
	switch provider {
	case "apns":
		return platform == "ios"
	case "fcm":
		return platform == "android" || platform == "ios"
	default:
		return false
	}
}

func validToken(value string) bool {
	if !utf8.ValidString(value) || len(value) < 16 || len(value) > 4096 ||
		strings.TrimSpace(value) != value {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) || unicode.IsSpace(character) {
			return false
		}
	}
	return true
}

func (s *Service) encrypt(value string) ([]byte, error) {
	block, err := aes.NewCipher(s.encryptionKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return append(nonce, aead.Seal(nil, nonce, []byte(value), []byte("ghif-push-token-v1"))...), nil
}


func decryptToken(key, ciphertext []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(ciphertext) < aead.NonceSize()+aead.Overhead() {
		return "", ErrInvalidInput
	}
	nonce, encrypted := ciphertext[:aead.NonceSize()], ciphertext[aead.NonceSize():]
	plaintext, err := aead.Open(nil, nonce, encrypted, []byte("ghif-push-token-v1"))
	if err != nil {
		return "", ErrInvalidInput
	}
	return string(plaintext), nil
}
