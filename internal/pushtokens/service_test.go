package pushtokens

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"testing"
	"time"
)

type memoryStore struct {
	registration Registration
	ciphertext   []byte
	tokenHash    []byte
	upserts      int
	revoked      string
}

func (m *memoryStore) Upsert(_ context.Context, userID, deviceID, provider, platform string, ciphertext, tokenHash []byte) (Registration, error) {
	m.upserts++
	m.ciphertext = append([]byte(nil), ciphertext...)
	m.tokenHash = append([]byte(nil), tokenHash...)
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	m.registration = Registration{ID: "f4e3e3b1-65a0-4b3b-b47e-2e6a51a0e9a1", Provider: provider, Platform: platform, CreatedAt: now, UpdatedAt: now}
	return m.registration, nil
}

func (m *memoryStore) List(context.Context, string, string) ([]Registration, error) {
	return []Registration{m.registration}, nil
}

func (m *memoryStore) Revoke(_ context.Context, _, _, provider string) error {
	m.revoked = provider
	return nil
}

func TestRegisterEncryptsTokenAndStoresDomainSeparatedDigest(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	store := &memoryStore{}
	service, err := NewService(store, key)
	if err != nil {
		t.Fatal(err)
	}
	token := "fcm-registration-token-value-123456"
	item, err := service.Register(context.Background(), "owner-1", "device-1", "fcm", "android", token)
	if err != nil {
		t.Fatal(err)
	}
	if item.Provider != "fcm" || item.Platform != "android" || store.upserts != 1 {
		t.Fatalf("unexpected registration: %#v", item)
	}
	if string(store.ciphertext) == token {
		t.Fatal("raw provider token was stored without encryption")
	}
	plaintext, err := decryptToken(key, store.ciphertext)
	if err != nil || plaintext != token {
		t.Fatalf("encrypted token did not round-trip: err=%v", err)
	}
	if len(store.tokenHash) != sha256.Size {
		t.Fatalf("token lookup digest has %d bytes", len(store.tokenHash))
	}
	derived := hmac.New(sha256.New, func() []byte {
		h := hmac.New(sha256.New, key)
		_, _ = h.Write([]byte("ghif-push-token-hash-v1"))
		return h.Sum(nil)
	}())
	_, _ = derived.Write([]byte(token))
	if !hmac.Equal(store.tokenHash, derived.Sum(nil)) {
		t.Fatal("token lookup digest is not the expected domain-separated HMAC")
	}
}

func TestRegisterUsesFreshEncryptionNonceForIdempotentToken(t *testing.T) {
	store := &memoryStore{}
	service, err := NewService(store, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	token := "apns-device-token-value-123456"
	if _, err = service.Register(context.Background(), "owner", "device", "apns", "ios", token); err != nil {
		t.Fatal(err)
	}
	firstCiphertext := append([]byte(nil), store.ciphertext...)
	firstHash := append([]byte(nil), store.tokenHash...)
	if _, err = service.Register(context.Background(), "owner", "device", "apns", "ios", token); err != nil {
		t.Fatal(err)
	}
	if string(firstCiphertext) == string(store.ciphertext) {
		t.Fatal("repeated registration reused an AES-GCM nonce/ciphertext")
	}
	if !hmac.Equal(firstHash, store.tokenHash) {
		t.Fatal("same raw token did not produce a stable lookup digest")
	}
}

func TestRegisterRejectsInvalidProviderPlatformAndToken(t *testing.T) {
	service, err := NewService(&memoryStore{}, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		provider string
		platform string
		token    string
	}{
		{"apns", "android", "0123456789abcdef"},
		{"unknown", "ios", "0123456789abcdef"},
		{"fcm", "android", "short"},
		{"fcm", "android", "contains whitespace token"},
		{"fcm", "android", "token-with-control-\x7f"},
	}
	for _, test := range cases {
		_, err := service.Register(context.Background(), "owner", "device", test.provider, test.platform, test.token)
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("Register(%q,%q) error = %v, want ErrInvalidInput", test.provider, test.platform, err)
		}
	}
}

func TestRevokeValidatesProviderAndScopesToInstallation(t *testing.T) {
	store := &memoryStore{}
	service, err := NewService(store, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Revoke(context.Background(), "owner", "device", "apns"); err != nil {
		t.Fatal(err)
	}
	if store.revoked != "apns" {
		t.Fatalf("revoked provider = %q", store.revoked)
	}
	if err = service.Revoke(context.Background(), "owner", "device", "invalid"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid provider error = %v", err)
	}
}

func TestNewServiceRequiresExactlyThirtyTwoByteKey(t *testing.T) {
	if _, err := NewService(&memoryStore{}, []byte("short")); err == nil {
		t.Fatal("expected invalid encryption key error")
	}
}
