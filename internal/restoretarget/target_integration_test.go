package restoretarget

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func newRestoreIntegration(t *testing.T) (context.Context, *pgxpool.Pool, *objectstore.MinIO) {
	t.Helper()
	databaseURL := os.Getenv("GHIF_TEST_DATABASE_URL")
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET")
	if databaseURL == "" || endpoint == "" || bucket == "" {
		t.Skip("restore integration database and object store are not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = database.MigrateUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	// The integration database is disposable and shared by tests in this package.
	// Reset relational fixtures so each register is complete for the snapshot it plans.
	if _, err = pool.Exec(ctx, "TRUNCATE TABLE users CASCADE"); err != nil {
		t.Fatalf("reset disposable restore integration database: %v", err)
	}
	store, err := objectstore.NewMinIO(ctx, objectstore.MinIOConfig{
		Endpoint: endpoint, AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"), Bucket: bucket, Region: "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return ctx, pool, store
}

func seedRestoreRecording(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *objectstore.MinIO) (string, string, string, string) {
	t.Helper()
	userID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	compact := strings.ReplaceAll(userID, "-", "")
	if _, err = pool.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, "+1999"+compact[:10]); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Restore test device','other')",
		deviceID, userID, "restore-"+compact[:12]); err != nil {
		t.Fatal(err)
	}
	objectKey := "restore-target/" + recordingID + ".wav"
	data := []byte("ghif restore target audio")
	hash := sha256.Sum256(data)
	if _, err = store.Put(ctx, objectKey, bytes.NewReader(data), int64(len(data)), "audio/wav", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO recordings(id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at) "+
		"VALUES($1,$2,$3,'uploaded','audio/wav',$4,$4,$5,$5,$6,100,now())",
		recordingID, userID, deviceID, len(data), hex.EncodeToString(hash[:]), objectKey); err != nil {
		t.Fatal(err)
	}
	return userID, deviceID, recordingID, objectKey
}

func newRestorePlan(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *objectstore.MinIO, identifierKey []byte,
	events []tombstones.Event, publicKey ed25519.PublicKey, backupID string, evaluatedAt time.Time) (*Target, tombstones.RestoreSnapshot, tombstones.RestoreCheckpoint, tombstones.ReadOnlyPlan) {
	t.Helper()
	checkpoint := tombstones.RestoreCheckpoint{
		BackupID: backupID, SourceKeyFingerprint: tombstones.PublicKeyFingerprint(publicKey),
	}
	stub := tombstones.ReadOnlyPlan{BackupID: backupID, EvaluatedAt: evaluatedAt.UTC()}
	target, snapshot, err := New(ctx, pool, store, identifierKey, stub, events)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := tombstones.BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot, evaluatedAt.UTC())
	if err != nil {
		t.Fatal(err)
	}
	return target, snapshot, checkpoint, plan
}

func TestTargetAppliesRecordingDeletionAndVerifiesLocalCleanup(t *testing.T) {
	ctx, pool, store := newRestoreIntegration(t)
	userID, _, recordingID, objectKey := seedRestoreRecording(t, ctx, pool, store)
	_, _, otherRecordingID, otherObjectKey := seedRestoreRecording(t, ctx, pool, store)
	otherJobID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE recordings SET status='deletion_pending' WHERE id=$1", otherRecordingID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO recording_cleanup_jobs(id,recording_id,object_key,state,next_attempt_at) VALUES($1,$2,$3,'pending',now()-interval '1 minute')",
		otherJobID, otherRecordingID, otherObjectKey); err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identifierKey := bytes.Repeat([]byte{0x71}, 32)
	registerPath := filepath.Join(t.TempDir(), "register.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRecordingDeleted(userID, recordingID, "user_requested"); err != nil {
		t.Fatal(err)
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	evaluatedAt := time.Now().UTC().Add(time.Second)
	target, snapshot, checkpoint, plan := newRestorePlan(t, ctx, pool, store, identifierKey, events, publicKey, "restore-recording-test", evaluatedAt)
	receiptPath := filepath.Join(t.TempDir(), "receipts.jsonl")
	receipt, err := tombstones.ApplyReadOnlyPlan(ctx, plan, events, publicKey, checkpoint, snapshot,
		target, receiptPath, identifierKey, plan.PlanHash, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Summary.Applied != 1 || receipt.Summary.ProviderReferencesPending != 0 {
		t.Fatalf("unexpected receipt summary: %+v", receipt.Summary)
	}
	if _, err = store.Head(ctx, objectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
		t.Fatalf("recording object remains after apply: %v", err)
	}
	var status string
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "deleted" {
		t.Fatalf("recording status = %q, want deleted", status)
	}
	if _, err = store.Head(ctx, otherObjectKey); err != nil {
		t.Fatalf("scoped cleanup touched an unrelated recording object: %v", err)
	}
	var otherStatus, otherJobState string
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", otherRecordingID).Scan(&otherStatus); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM recording_cleanup_jobs WHERE id=$1", otherJobID).Scan(&otherJobState); err != nil {
		t.Fatal(err)
	}
	if otherStatus != "deletion_pending" || otherJobState != "pending" {
		t.Fatalf("unrelated cleanup job was consumed: recording=%q job=%q", otherStatus, otherJobState)
	}
	if _, err = tombstones.VerifyRestoreReceipt(registerPath, receiptPath, publicKey, identifierKey, "restore-recording-test"); err != nil {
		t.Fatalf("receipt does not cover the verified register: %v", err)
	}
}

func TestTargetRestoresAndPreservesV2RetentionHoldDuringAccountDeletion(t *testing.T) {
	ctx, pool, store := newRestoreIntegration(t)
	userID, _, recordingID, objectKey := seedRestoreRecording(t, ctx, pool, store)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identifierKey := bytes.Repeat([]byte{0x72}, 32)
	registerPath := filepath.Join(t.TempDir(), "register.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	holdID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldCreated(userID, recordingID, holdID, "legal_hold",
		strings.Repeat("a", 64), "compliance-operator", nil); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendAccountDeleted(userID); err != nil {
		t.Fatal(err)
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	evaluatedAt := time.Now().UTC().Add(time.Second)
	target, snapshot, checkpoint, plan := newRestorePlan(t, ctx, pool, store, identifierKey, events, publicKey, "restore-hold-test", evaluatedAt)
	receiptPath := filepath.Join(t.TempDir(), "receipts.jsonl")
	receipt, err := tombstones.ApplyReadOnlyPlan(ctx, plan, events, publicKey, checkpoint, snapshot,
		target, receiptPath, identifierKey, plan.PlanHash, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Summary.Preserved != 1 || receipt.Summary.RetentionExceptions != 1 {
		t.Fatalf("active hold was not preserved in the receipt: %+v", receipt.Summary)
	}
	if _, err = store.Head(ctx, objectKey); err != nil {
		t.Fatalf("retention-held recording object was removed: %v", err)
	}
	holdRef, err := tombstones.OpaqueRef(identifierKey, "hold", recordingID+"\x00"+holdID)
	if err != nil {
		t.Fatal(err)
	}
	var storedRef, releasedAt string
	if err = pool.QueryRow(ctx, "SELECT register_hold_ref,COALESCE(released_at::text,'') FROM recording_retention_exceptions WHERE recording_id=$1",
		recordingID).Scan(&storedRef, &releasedAt); err != nil {
		t.Fatal(err)
	}
	if storedRef != holdRef || releasedAt != "" {
		t.Fatalf("restored hold reference/release state mismatch: ref=%q released_at=%q", storedRef, releasedAt)
	}
	var deletionState string
	if err = pool.QueryRow(ctx, "SELECT deletion_state FROM users WHERE id=$1", userID).Scan(&deletionState); err != nil {
		t.Fatal(err)
	}
	if deletionState != "retention_exception" {
		t.Fatalf("account deletion state = %q, want retention_exception", deletionState)
	}
}

func seedRestoreEmptyRecording(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (string, string) {
	t.Helper()
	userID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	recordingID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	compact := strings.ReplaceAll(userID, "-", "")
	if _, err = pool.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, "+1999"+compact[:10]); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Restore empty device','other')",
		deviceID, userID, "restore-empty-"+compact[:10]); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO recordings(id,user_id,device_id,status,content_type,expected_size,expected_sha256) "+
		"VALUES($1,$2,$3,'failed','audio/wav',1,$4)", recordingID, userID, deviceID, strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	return userID, recordingID
}

func TestTargetFinalizesAccountDeletionForRecordingWithoutLocalObject(t *testing.T) {
	ctx, pool, store := newRestoreIntegration(t)
	userID, recordingID := seedRestoreEmptyRecording(t, ctx, pool)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identifierKey := bytes.Repeat([]byte{0x73}, 32)
	registerPath := filepath.Join(t.TempDir(), "register.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendAccountDeleted(userID); err != nil {
		t.Fatal(err)
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	evaluatedAt := time.Now().UTC().Add(time.Second)
	target, snapshot, checkpoint, plan := newRestorePlan(t, ctx, pool, store, identifierKey, events, publicKey, "restore-empty-account-test", evaluatedAt)
	receiptPath := filepath.Join(t.TempDir(), "receipts.jsonl")
	if _, err = tombstones.ApplyReadOnlyPlan(ctx, plan, events, publicKey, checkpoint, snapshot,
		target, receiptPath, identifierKey, plan.PlanHash, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	var recordingStatus, deletionState string
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&recordingStatus); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT deletion_state FROM users WHERE id=$1", userID).Scan(&deletionState); err != nil {
		t.Fatal(err)
	}
	if recordingStatus != "deleted" || deletionState != "completed" {
		t.Fatalf("empty account deletion did not finalize: recording=%q account=%q", recordingStatus, deletionState)
	}
}

func TestTargetKeepsRecordingPendingUntilLocalVoxPipeErasure(t *testing.T) {
	ctx, pool, store := newRestoreIntegration(t)
	userID, _, recordingID, objectKey := seedRestoreRecording(t, ctx, pool, store)
	jobID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO processing_jobs(
		id,recording_id,workflow_version,provider,state,attempts,max_attempts,idempotency_key
	) VALUES($1,$2,'speech-v1','voxpipe','dispatching',1,5,$3)`,
		jobID, recordingID, "restore-ingestion-"+jobID); err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identifierKey := bytes.Repeat([]byte{0x74}, 32)
	registerPath := filepath.Join(t.TempDir(), "register.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRecordingDeleted(userID, recordingID, "user_requested"); err != nil {
		t.Fatal(err)
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	evaluatedAt := time.Now().UTC().Add(time.Second)
	target, snapshot, checkpoint, plan := newRestorePlan(t, ctx, pool, store, identifierKey, events, publicKey, "restore-local-erasure-test", evaluatedAt)
	receiptPath := filepath.Join(t.TempDir(), "receipts.jsonl")
	receipt, err := tombstones.ApplyReadOnlyPlan(ctx, plan, events, publicKey, checkpoint, snapshot,
		target, receiptPath, identifierKey, plan.PlanHash, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Summary.Applied != 1 || receipt.Summary.ProviderReferencesPending != 1 {
		t.Fatalf("restore receipt did not retain the local erasure dependency: %+v", receipt.Summary)
	}
	var status, erasureState string
	if err = pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT state FROM recording_provider_erasure_jobs WHERE processing_job_id=$1", jobID).Scan(&erasureState); err != nil {
		t.Fatal(err)
	}
	if status != "deletion_pending" || erasureState != "pending" {
		t.Fatalf("restore replay claimed local deletion too early: recording=%s erasure=%s", status, erasureState)
	}
	if _, err = store.Head(ctx, objectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
		t.Fatalf("GHif original media remains after local cleanup: %v", err)
	}
}
