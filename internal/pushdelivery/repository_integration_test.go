package pushdelivery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
)

func pushDeliveryTestDB(t *testing.T) (context.Context, *pgxpool.Pool) {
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

func insertPushDeliverySubject(t *testing.T, ctx context.Context, pool *pgxpool.Pool, register bool) (string, string) {
	t.Helper()
	userID := pushDeliveryTestUUID(t)
	deviceID := pushDeliveryTestUUID(t)
	phone := "+1999" + strings.ReplaceAll(userID, "-", "")[:10]
	if _, err := pool.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, phone); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Push delivery test','android')",
		deviceID, userID, "push-delivery-"+strings.ReplaceAll(deviceID, "-", "")[:12]); err != nil {
		t.Fatal(err)
	}
	if register {
		tokenHash := sha256.Sum256([]byte(userID + deviceID))
		if _, err := pool.Exec(ctx, `INSERT INTO push_token_registrations(
			id,user_id,device_id,provider,platform,token_ciphertext,token_hash
		) VALUES($1,$2,$3,'fcm','android',$4,$5)`,
			pushDeliveryTestUUID(t), userID, deviceID, []byte("encrypted-test-token"), tokenHash[:]); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM users WHERE id=$1", userID); cleanupErr != nil {
			t.Errorf("clean up push delivery test user: %v", cleanupErr)
		}
	})
	return userID, deviceID
}

func pushDeliveryTestUUID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
}

func TestPushDeliveryOutboxIdempotencyAndVerifiedReceipt(t *testing.T) {
	ctx, pool := pushDeliveryTestDB(t)
	userID, deviceID := insertPushDeliverySubject(t, ctx, pool, true)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	notification := Notification{Category: "recording_ready", ResourceID: "recording-opaque-id"}
	first, err := repository.Enqueue(ctx, userID, deviceID, "fcm", "delivery-idempotency-0001", notification)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := repository.Enqueue(ctx, userID, deviceID, "fcm", "delivery-idempotency-0001", notification)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("same idempotency key = %+v, err=%v", replay, err)
	}
	if _, err = repository.Enqueue(ctx, userID, deviceID, "fcm", "delivery-idempotency-0001", Notification{Category: "recording_failed"}); err != ErrIdempotencyConflict {
		t.Fatalf("same key with a different payload = %v", err)
	}

	claimed, leaseToken, err := repository.Claim(ctx, "push-worker-test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.ID != first.ID || claimed.State != StateSubmitted || claimed.Attempts != 1 || claimed.MaxAttempts != defaultMaxAttempts {
		t.Fatalf("claimed delivery = %+v", claimed)
	}
	if err = repository.MarkAccepted(ctx, claimed.ID, leaseToken, "fcm-message-1"); err != nil {
		t.Fatal(err)
	}

	hash := sha256.Sum256([]byte("signed-provider-event"))
	receipt := VerifiedReceipt{Receipt: Receipt{
		Provider: "fcm", EventID: "event-1", DeliveryID: first.ID,
		ProviderMessageID: "fcm-message-1", State: StateDelivered,
		OccurredAt: time.Now().UTC(), PayloadHash: hash[:],
	}}
	if err = repository.ApplyReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	if err = repository.ApplyReceipt(ctx, receipt); err != ErrDuplicateReceipt {
		t.Fatalf("same receipt replay = %v", err)
	}
	conflictHash := sha256.Sum256([]byte("different-signed-provider-event"))
	conflicting := receipt
	conflicting.PayloadHash = conflictHash[:]
	if err = repository.ApplyReceipt(ctx, conflicting); err != ErrReceiptConflict {
		t.Fatalf("conflicting receipt replay = %v", err)
	}
	var state, messageID string
	if err = pool.QueryRow(ctx, "SELECT state,provider_message_id FROM push_deliveries WHERE id=$1", first.ID).Scan(&state, &messageID); err != nil {
		t.Fatal(err)
	}
	if state != string(StateDelivered) || messageID != "fcm-message-1" {
		t.Fatalf("persisted delivery state/message = %q/%q", state, messageID)
	}
	if _, err = pool.Exec(ctx, "UPDATE push_token_registrations SET revoked_at=now() WHERE user_id=$1 AND device_id=$2", userID, deviceID); err != nil {
		t.Fatal(err)
	}
	replayAfterRevocation, err := repository.Enqueue(ctx, userID, deviceID, "fcm", "delivery-idempotency-0001", notification)
	if err != nil || replayAfterRevocation.ID != first.ID {
		t.Fatalf("idempotent replay after token revocation = %+v, err=%v", replayAfterRevocation, err)
	}
}

func TestPushDeliveryReceiptCanRaceProviderAcceptancePersistence(t *testing.T) {
	ctx, pool := pushDeliveryTestDB(t)
	userID, deviceID := insertPushDeliverySubject(t, ctx, pool, true)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := repository.Enqueue(ctx, userID, deviceID, "fcm", "delivery-idempotency-race-01", Notification{Category: "recording_ready"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, leaseToken, err := repository.Claim(ctx, "push-worker-race", time.Minute)
	if err != nil || claimed.ID != delivery.ID {
		t.Fatalf("claim = %+v, err=%v", claimed, err)
	}
	hash := sha256.Sum256([]byte("receipt-before-acceptance"))
	receipt := VerifiedReceipt{Receipt: Receipt{
		Provider: "fcm", EventID: "event-before-acceptance", DeliveryID: delivery.ID,
		ProviderMessageID: "fcm-message-race", State: StateDelivered,
		OccurredAt: time.Now().UTC(), PayloadHash: hash[:],
	}}
	if err = repository.ApplyReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	if err = repository.MarkAccepted(ctx, delivery.ID, leaseToken, "fcm-message-race"); err != nil {
		t.Fatalf("late provider acceptance write must be idempotent after receipt: %v", err)
	}
	var state string
	if err = pool.QueryRow(ctx, "SELECT state FROM push_deliveries WHERE id=$1", delivery.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != string(StateDelivered) {
		t.Fatalf("receipt-first state = %q", state)
	}
}

func TestPushDeliveryLeaseFencesAndUnregisteredReceiptDoesNotRevokeCurrentToken(t *testing.T) {
	ctx, pool := pushDeliveryTestDB(t)
	userID, deviceID := insertPushDeliverySubject(t, ctx, pool, true)
	otherUserID, otherDeviceID := insertPushDeliverySubject(t, ctx, pool, true)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := repository.Enqueue(ctx, userID, deviceID, "fcm", "delivery-idempotency-revoke", Notification{Category: "recording_ready"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, leaseToken, err := repository.Claim(ctx, "push-worker-fence", time.Minute)
	if err != nil || claimed.ID != delivery.ID {
		t.Fatalf("claim = %+v, err=%v", claimed, err)
	}
	if err = repository.MarkAccepted(ctx, delivery.ID, "stale-lease-token", "fcm-message-stale"); err != ErrLeaseLost {
		t.Fatalf("stale worker update = %v", err)
	}
	hash := sha256.Sum256([]byte("unregistered-receipt"))
	receipt := VerifiedReceipt{Receipt: Receipt{
		Provider: "fcm", EventID: "event-unregistered", DeliveryID: delivery.ID,
		ProviderMessageID: "fcm-message-revoked", State: StateUnregistered,
		OccurredAt: time.Now().UTC(), PayloadHash: hash[:],
	}}
	if err = repository.ApplyReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	if err = repository.MarkAccepted(ctx, delivery.ID, leaseToken, "fcm-message-revoked"); err != nil {
		t.Fatalf("late acceptance after unregistered receipt = %v", err)
	}
	var ownerRevoked, otherRevoked int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM push_token_registrations WHERE user_id=$1 AND device_id=$2 AND revoked_at IS NOT NULL", userID, deviceID).Scan(&ownerRevoked); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM push_token_registrations WHERE user_id=$1 AND device_id=$2 AND revoked_at IS NOT NULL", otherUserID, otherDeviceID).Scan(&otherRevoked); err != nil {
		t.Fatal(err)
	}
	if ownerRevoked != 0 || otherRevoked != 0 {
		t.Fatalf("a delayed unregistered receipt must not revoke a possibly rotated token; owner/other revoked = %d/%d", ownerRevoked, otherRevoked)
	}
}

func TestPushDeliveryEnqueueRequiresAnActiveOwnedRegistration(t *testing.T) {
	ctx, pool := pushDeliveryTestDB(t)
	userID, deviceID := insertPushDeliverySubject(t, ctx, pool, false)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	_, err = repository.Enqueue(ctx, userID, deviceID, "fcm", "delivery-idempotency-no-token", Notification{Category: "generic"})
	if err != ErrUnregistered {
		t.Fatalf("enqueue without active registration = %v", err)
	}
}
