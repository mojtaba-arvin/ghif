package identity

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/database"
)

func newIntegrationIdentity(t *testing.T) (*Service, *FakeDelivery, context.Context) {
	t.Helper()
	databaseURL := os.Getenv("GHIF_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("GHIF_TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = database.MigrateUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := NewTokenManager(privateKey, "test-key", "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	fake := NewFakeDelivery()
	service, err := NewService(NewRepository(pool), fake, tokens, []byte("otp-pepper-for-integration-tests-32-bytes"), []byte("refresh-pepper-for-integration-tests-32"))
	if err != nil {
		t.Fatal(err)
	}
	return service, fake, ctx
}

func requestAndVerify(t *testing.T, service *Service, fake *FakeDelivery, ctx context.Context, phone, ip string, device *DeviceInput) IssuedTokens {
	t.Helper()
	challengeID, _, err := service.RequestOTP(ctx, phone, "", ip)
	if err != nil {
		t.Fatal(err)
	}
	message, ok := fake.Last()
	if !ok {
		t.Fatal("fake provider did not capture otp")
	}
	tokens, err := service.VerifyOTP(ctx, challengeID, message.Code, ip, device)
	if err != nil {
		t.Fatal(err)
	}
	return tokens
}

func TestOTPVerifyAndDeviceOwnership(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	firstTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0123", "192.0.2.10", &DeviceInput{
		ClientDeviceID: "android-device-1", DisplayName: "Phone", Platform: "android",
	})
	firstPrincipal, err := service.Authenticate(ctx, firstTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	devices, err := service.ListDevices(ctx, firstPrincipal.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].ClientDeviceID != "android-device-1" {
		t.Fatalf("unexpected owner devices: %+v", devices)
	}

	secondTokens := requestAndVerify(t, service, fake, ctx, "+44 20 7946 0018", "192.0.2.11", nil)
	secondPrincipal, err := service.Authenticate(ctx, secondTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.RevokeDevice(ctx, secondPrincipal.UserID, devices[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user device revoke = %v, want not found", err)
	}
	if err = service.RevokeDevice(ctx, firstPrincipal.UserID, devices[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Authenticate(ctx, firstTokens.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked device session remained active: %v", err)
	}
	if _, err = service.Authenticate(ctx, secondTokens.AccessToken); err != nil {
		t.Fatalf("revoking another user's device affected this session: %v", err)
	}
}

func TestRefreshRotationDetectsReuseAndRevokesFamily(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	initial := requestAndVerify(t, service, fake, ctx, "+1 202 555 0144", "192.0.2.20", nil)
	rotated, err := service.Refresh(ctx, initial.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Authenticate(ctx, initial.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old access token remained active after refresh: %v", err)
	}
	if _, err = service.Refresh(ctx, initial.RefreshToken); !errors.Is(err, ErrRefreshReuse) {
		t.Fatalf("refresh reuse = %v, want reuse detection", err)
	}
	if _, err = service.Authenticate(ctx, rotated.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("refresh family was not revoked after reuse: %v", err)
	}
}

func TestOTPResendCooldownAndRateLimit(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	phone := "+1 202 555 0166"
	if _, _, err := service.RequestOTP(ctx, phone, "", "192.0.2.30"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, _, err := service.RequestOTP(ctx, phone, "", "192.0.2.30"); !errors.Is(err, ErrCooldown) {
			t.Fatalf("resend %d = %v, want cooldown", i, err)
		}
	}
	if _, _, err := service.RequestOTP(ctx, phone, "", "192.0.2.30"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("fourth request = %v, want rate limit", err)
	}
}

func TestDeliveryFailureInvalidatesChallenge(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	fake.SetError(ErrDeliveryUnavailable)
	if _, _, err := service.RequestOTP(ctx, "+1 202 555 0188", "", "192.0.2.40"); !errors.Is(err, ErrDeliveryUnavailable) {
		t.Fatalf("delivery failure = %v", err)
	}
}
