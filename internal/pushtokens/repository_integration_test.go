package pushtokens

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/pushdelivery"
)

func pushTokenTestDB(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("GHIF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PostgreSQL integration service is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	pool, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = database.MigrateUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return ctx, pool
}

func insertPushTokenSubject(t *testing.T, ctx context.Context, pool *pgxpool.Pool, platform string) (string, string) {
	t.Helper()
	userID := pushTokenTestUUID(t)
	deviceID := pushTokenTestUUID(t)
	phone := "+1999" + strings.ReplaceAll(userID, "-", "")[:10]
	if _, err := pool.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, phone); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Push token test',$4)",
		deviceID, userID, "push-token-"+strings.ReplaceAll(deviceID, "-", "")[:12], platform); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM users WHERE id=$1", userID); cleanupErr != nil {
			t.Errorf("clean up push-token test user: %v", cleanupErr)
		}
	})
	return userID, deviceID
}

func pushTokenTestUUID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
}

func TestPushTokenRegistrationIsScopedEncryptedReplaceableAndRevokedWithDevice(t *testing.T) {
	ctx, pool := pushTokenTestDB(t)
	ownerID, deviceID := insertPushTokenSubject(t, ctx, pool, "android")
	otherOwnerID, otherDeviceID := insertPushTokenSubject(t, ctx, pool, "android")
	repository := NewRepository(pool)
	key := []byte("0123456789abcdef0123456789abcdef")
	service, err := NewService(repository, key)
	if err != nil {
		t.Fatal(err)
	}

	firstToken := "fcm-first-registration-token-012345"
	first, err := service.Register(ctx, ownerID, deviceID, "fcm", "android", firstToken)
	if err != nil {
		t.Fatal(err)
	}
	var ciphertext, tokenHash []byte
	if err = pool.QueryRow(ctx, "SELECT token_ciphertext,token_hash FROM push_token_registrations WHERE id=$1", first.ID).Scan(&ciphertext, &tokenHash); err != nil {
		t.Fatal(err)
	}
	if string(ciphertext) == firstToken || len(tokenHash) != 32 {
		t.Fatal("provider token was not encrypted and represented by a fixed-size digest")
	}
	plaintext, err := decryptToken(key, ciphertext)
	if err != nil || plaintext != firstToken {
		t.Fatalf("stored token could not be decrypted by the configured service key: %v", err)
	}

	ownerRegistrations, err := service.List(ctx, ownerID, deviceID)
	if err != nil || len(ownerRegistrations) != 1 || ownerRegistrations[0].ID != first.ID {
		t.Fatalf("owner list = %+v, err=%v", ownerRegistrations, err)
	}
	crossOwnerRegistrations, err := service.List(ctx, otherOwnerID, deviceID)
	if err != nil || len(crossOwnerRegistrations) != 0 {
		t.Fatalf("cross-owner list = %+v, err=%v", crossOwnerRegistrations, err)
	}
	if _, err = service.Register(ctx, otherOwnerID, otherDeviceID, "fcm", "android", firstToken); err != ErrTokenInUse {
		t.Fatalf("cross-installation token reuse = %v, want ErrTokenInUse", err)
	}
	if err = service.Revoke(ctx, otherOwnerID, deviceID, "fcm"); err != ErrNotFound {
		t.Fatalf("cross-owner revoke = %v, want ErrNotFound", err)
	}

	secondToken := "fcm-rotated-registration-token-67890"
	rotated, err := service.Register(ctx, ownerID, deviceID, "fcm", "android", secondToken)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.ID != first.ID {
		t.Fatalf("rotation changed registration ID from %s to %s", first.ID, rotated.ID)
	}
	if err = pool.QueryRow(ctx, "SELECT token_ciphertext,token_hash FROM push_token_registrations WHERE id=$1", rotated.ID).Scan(&ciphertext, &tokenHash); err != nil {
		t.Fatal(err)
	}
	if plaintext, decryptErr := decryptToken(key, ciphertext); decryptErr != nil || plaintext != secondToken {
		t.Fatalf("rotated token could not be decrypted: %v", decryptErr)
	}
	if err = service.Revoke(ctx, ownerID, deviceID, "fcm"); err != nil {
		t.Fatal(err)
	}
	if err = service.Revoke(ctx, ownerID, deviceID, "fcm"); err != nil {
		t.Fatalf("repeated revoke was not idempotent: %v", err)
	}
	revoked, err := service.List(ctx, ownerID, deviceID)
	if err != nil || len(revoked) != 1 || revoked[0].RevokedAt == nil {
		t.Fatalf("revoked registration state = %+v, err=%v", revoked, err)
	}

	if _, err = service.Register(ctx, ownerID, deviceID, "fcm", "android", secondToken); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE devices SET revoked_at=now() WHERE id=$1", deviceID); err != nil {
		t.Fatal(err)
	}
	deviceRevoked, err := service.List(ctx, ownerID, deviceID)
	if err != nil || len(deviceRevoked) != 1 || deviceRevoked[0].RevokedAt == nil {
		t.Fatalf("device revocation did not revoke push token: %+v, err=%v", deviceRevoked, err)
	}

	if _, err = pool.Exec(ctx, "DELETE FROM users WHERE id=$1", otherOwnerID); err != nil {
		t.Fatal(err)
	}
	var otherCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM push_token_registrations WHERE user_id=$1", otherOwnerID).Scan(&otherCount); err != nil {
		t.Fatal(err)
	}
	if otherCount != 0 {
		t.Fatalf("account deletion left %d push token registrations", otherCount)
	}
	if _, err = pool.Exec(ctx, "DELETE FROM users WHERE id=$1", ownerID); err != nil {
		t.Fatal(err)
	}
	var ownerCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM push_token_registrations WHERE user_id=$1", ownerID).Scan(&ownerCount); err != nil {
		t.Fatal(err)
	}
	if ownerCount != 0 {
		t.Fatalf("account deletion left %d push token registrations", ownerCount)
	}
}


func TestPushTokenServiceResolvesOnlyActiveDeviceTokenForDeliveryWorker(t *testing.T) {
	ctx, pool := pushTokenTestDB(t)
	ownerID, deviceID := insertPushTokenSubject(t, ctx, pool, "android")
	otherOwnerID, _ := insertPushTokenSubject(t, ctx, pool, "android")
	repository := NewRepository(pool)
	key := []byte("0123456789abcdef0123456789abcdef")
	service, err := NewService(repository, key)
	if err != nil {
		t.Fatal(err)
	}
	rawToken := "fcm-delivery-worker-token-012345"
	if _, err = service.Register(ctx, ownerID, deviceID, "fcm", "android", rawToken); err != nil {
		t.Fatal(err)
	}
	resolved, err := service.Resolve(ctx, ownerID, deviceID, "fcm")
	if err != nil || resolved != rawToken {
		t.Fatalf("owner token resolution = %q, err=%v", resolved, err)
	}
	if _, err = service.Resolve(ctx, otherOwnerID, deviceID, "fcm"); !errors.Is(err, pushdelivery.ErrUnregistered) {
		t.Fatalf("cross-owner token resolution = %v", err)
	}
	if err = service.Revoke(ctx, ownerID, deviceID, "fcm"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Resolve(ctx, ownerID, deviceID, "fcm"); !errors.Is(err, pushdelivery.ErrUnregistered) {
		t.Fatalf("revoked token resolution = %v", err)
	}
}


func TestStaleProviderFeedbackCannotRevokeRotatedToken(t *testing.T) {
	ctx, pool := pushTokenTestDB(t)
	ownerID, deviceID := insertPushTokenSubject(t, ctx, pool, "android")
	repository := NewRepository(pool)
	key := []byte("0123456789abcdef0123456789abcdef")
	service, err := NewService(repository, key)
	if err != nil {
		t.Fatal(err)
	}
	deliveryTokens, err := NewDeliveryTokenSource(service)
	if err != nil {
		t.Fatal(err)
	}
	oldToken := "fcm-old-delivery-token-0123456789"
	newToken := "fcm-new-delivery-token-9876543210"
	if _, err = service.Register(ctx, ownerID, deviceID, "fcm", "android", oldToken); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Register(ctx, ownerID, deviceID, "fcm", "android", newToken); err != nil {
		t.Fatal(err)
	}
	if err = deliveryTokens.RevokeIfMatches(ctx, ownerID, deviceID, "fcm", oldToken); err != nil {
		t.Fatal(err)
	}
	resolved, err := deliveryTokens.Resolve(ctx, ownerID, deviceID, "fcm")
	if err != nil || resolved != newToken {
		t.Fatalf("stale invalid-token feedback revoked the rotated token: resolved=%q err=%v", resolved, err)
	}
	if err = deliveryTokens.RevokeIfMatches(ctx, ownerID, deviceID, "fcm", newToken); err != nil {
		t.Fatal(err)
	}
	if _, err = deliveryTokens.Resolve(ctx, ownerID, deviceID, "fcm"); !errors.Is(err, pushdelivery.ErrUnregistered) {
		t.Fatalf("matching invalid-token feedback did not revoke registration: %v", err)
	}
}
