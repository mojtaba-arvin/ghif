package telemetry

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
)

func telemetryTestDB(t *testing.T) (context.Context, *pgxpool.Pool) {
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

func insertTelemetrySubject(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (string, string) {
	t.Helper()
	userID := telemetryTestUUID(t)
	deviceID := telemetryTestUUID(t)
	phone := "+1999" + strings.ReplaceAll(userID, "-", "")[:10]
	if _, err := pool.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, phone); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Telemetry test','ios')",
		deviceID, userID, "telemetry-"+strings.ReplaceAll(deviceID, "-", "")[:12]); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM upload_sessions WHERE user_id=$1", userID); cleanupErr != nil {
			t.Errorf("clean up telemetry test upload sessions: %v", cleanupErr)
		}
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM recordings WHERE user_id=$1", userID); cleanupErr != nil {
			t.Errorf("clean up telemetry test recordings: %v", cleanupErr)
		}
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM account_deletion_requests WHERE user_id=$1", userID); cleanupErr != nil {
			t.Errorf("clean up telemetry test account deletion requests: %v", cleanupErr)
		}
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM users WHERE id=$1", userID); cleanupErr != nil {
			t.Errorf("clean up telemetry test user: %v", cleanupErr)
		}
	})
	return userID, deviceID
}

func telemetryTestUUID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
}

func telemetryTestEvent(t *testing.T, sequence int64, now time.Time) Event {
	t.Helper()
	return Event{
		EventID: telemetryTestUUID(t), Sequence: sequence, EventType: "app_opened",
		OccurredAt: now, AppVersion: "1.2.3", Platform: "ios",
		Properties: map[string]string{"launch_source": "launcher"},
	}
}

func TestIngestIsIdempotentAndRejectsConflicts(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	userID, deviceID := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	event := telemetryTestEvent(t, 1, now)

	first, err := repository.Ingest(ctx, userID, deviceID, []Event{event}, now)
	if err != nil || first.AcceptedCount != 1 || first.DuplicateCount != 0 {
		t.Fatalf("first ingest: receipt=%+v err=%v", first, err)
	}
	replay, err := repository.Ingest(ctx, userID, deviceID, []Event{event}, now)
	if err != nil || replay.AcceptedCount != 0 || replay.DuplicateCount != 1 {
		t.Fatalf("exact replay: receipt=%+v err=%v", replay, err)
	}

	changedPayload := event
	changedPayload.Properties = map[string]string{"launch_source": "notification"}
	if _, err = repository.Ingest(ctx, userID, deviceID, []Event{changedPayload}, now); err != ErrConflict {
		t.Fatalf("same event ID with changed payload = %v, want conflict", err)
	}
	changedID := telemetryTestEvent(t, 1, now)
	if _, err = repository.Ingest(ctx, userID, deviceID, []Event{changedID}, now); err != ErrConflict {
		t.Fatalf("same sequence with another event ID = %v, want conflict", err)
	}

	var stored int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_events WHERE user_id=$1", userID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatalf("stored event count = %d, want 1", stored)
	}
}

func TestIngestBatchIsAtomicWhenSequenceConflicts(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	userID, deviceID := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	existing := telemetryTestEvent(t, 1, now)
	if _, err = repository.Ingest(ctx, userID, deviceID, []Event{existing}, now); err != nil {
		t.Fatal(err)
	}

	newEvent := telemetryTestEvent(t, 2, now)
	conflictingSequence := telemetryTestEvent(t, 1, now)
	if _, err = repository.Ingest(ctx, userID, deviceID, []Event{newEvent, conflictingSequence}, now); err != ErrConflict {
		t.Fatalf("conflicting batch = %v, want conflict", err)
	}
	var stored int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_events WHERE user_id=$1", userID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatalf("partial batch persisted %d events, want 1 original event", stored)
	}
}

func TestIngestEnforcesPerDeviceRateLimit(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	userID, deviceID := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	firstBatch := make([]Event, 50)
	for i := range firstBatch {
		firstBatch[i] = telemetryTestEvent(t, int64(i+1), now)
	}
	if receipt, ingestErr := repository.Ingest(ctx, userID, deviceID, firstBatch, now); ingestErr != nil || receipt.AcceptedCount != 50 {
		t.Fatalf("first batch: receipt=%+v err=%v", receipt, ingestErr)
	}
	secondBatch := make([]Event, 11)
	for i := range secondBatch {
		secondBatch[i] = telemetryTestEvent(t, int64(i+51), now)
	}
	if _, err = repository.Ingest(ctx, userID, deviceID, secondBatch, now); err != ErrRateLimited {
		t.Fatalf("61st event in rolling minute = %v, want rate limit", err)
	}
	var stored int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_events WHERE user_id=$1", userID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 50 {
		t.Fatalf("rate-limited batch persisted events: got %d, want 50", stored)
	}
}
