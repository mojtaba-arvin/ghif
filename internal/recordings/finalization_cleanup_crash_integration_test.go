package recordings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

type crashTestFixture struct {
	service   *Service
	store     *objectstore.MinIO
	pool      *pgxpool.Pool
	owner     testPrincipal
	ctx       context.Context
	bucket    string
	sessionID string
	audio     []byte
}

func newCrashTestFixture(t *testing.T) crashTestFixture {
	t.Helper()
	suffix, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET") + "-" + strings.ReplaceAll(suffix, "-", "")[:8]
	service, _, store, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuthForBucket(t, bucket, true)
	metadataService := newTestMetadataService(t, pool, time.Hour)
	handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, service, authService)
	audio := syntheticWAV()
	sessionID := createCrashTestUploadSession(t, handler, owner, audio)
	return crashTestFixture{
		service: service, store: store, pool: pool, owner: owner, ctx: ctx,
		bucket: bucket, sessionID: sessionID, audio: audio,
	}
}

func uploadCrashTestPart(t *testing.T, fixture crashTestFixture, partNumber int) {
	t.Helper()
	partBytes := int(fixture.service.limits.PartBytes)
	offset := (partNumber - 1) * partBytes
	end := offset + partBytes
	if end > len(fixture.audio) {
		end = len(fixture.audio)
	}
	part := fixture.audio[offset:end]
	digest := sha256.Sum256(part)
	partHash := hex.EncodeToString(digest[:])
	receipt, err := fixture.service.UploadPart(fixture.ctx, fixture.owner.userID, fixture.owner.deviceID,
		fixture.sessionID, partNumber, bytes.NewReader(part), int64(len(part)), partHash)
	if err != nil {
		t.Fatalf("upload part %d: %v", partNumber, err)
	}
	if receipt.Status != "stored" {
		t.Fatalf("part %d receipt=%+v, want stored", partNumber, receipt)
	}
}

func uploadCrashTestParts(t *testing.T, fixture crashTestFixture) {
	t.Helper()
	partBytes := int(fixture.service.limits.PartBytes)
	for offset, partNumber := 0, 1; offset < len(fixture.audio); offset, partNumber = offset+partBytes, partNumber+1 {
		uploadCrashTestPart(t, fixture, partNumber)
	}
}

func TestComposeFinalizeProcessCrashRecovery(t *testing.T) {
	cases := []struct {
		name       string
		crashPoint string
	}{
		{name: "DUR-006-crash-after-finalize-claim", crashPoint: "after_finalize_claim"},
		{name: "DUR-007-crash-after-final-object-write", crashPoint: "after_final_object_put"},
		{name: "DUR-008-crash-after-finalize-commit", crashPoint: "after_finalize_complete"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newCrashTestFixture(t)
			uploadCrashTestParts(t, fixture)
			runCrashChildOperation(t, "finalize", fixture.bucket, fixture.owner.userID, fixture.owner.deviceID,
				fixture.sessionID, "", testCase.crashPoint)

			var sessionStatus, finalObjectKey string
			if err := fixture.pool.QueryRow(fixture.ctx,
				"SELECT status,final_object_key FROM upload_sessions WHERE id=$1", fixture.sessionID).
				Scan(&sessionStatus, &finalObjectKey); err != nil {
				t.Fatal(err)
			}
			if finalObjectKey == "" {
				t.Fatal("finalization claim did not persist its final object key")
			}
			if testCase.crashPoint == "after_finalize_complete" {
				if sessionStatus != "completed" {
					t.Fatalf("session state after committed-finalize crash=%q, want completed", sessionStatus)
				}
			} else if sessionStatus != "finalizing" {
				t.Fatalf("session state after interrupted finalization=%q, want finalizing", sessionStatus)
			}

			if testCase.crashPoint == "after_finalize_claim" {
				if _, err := fixture.store.Head(fixture.ctx, finalObjectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
					t.Fatalf("final object unexpectedly exists before recovery: %v", err)
				}
			} else if _, err := fixture.store.Head(fixture.ctx, finalObjectKey); err != nil {
				t.Fatalf("final object did not survive process exit: %v", err)
			}

			restartedService, restartedPool, restartedCtx := openCrashTestService(t, fixture.bucket)
			if testCase.crashPoint != "after_finalize_complete" {
				if _, err := restartedPool.Exec(restartedCtx,
					"UPDATE upload_sessions SET finalize_lease_until=now()-interval '1 second' WHERE id=$1", fixture.sessionID); err != nil {
					t.Fatal(err)
				}
				if err := restartedService.RecoverFinalizations(restartedCtx); err != nil {
					t.Fatalf("recover finalization after process restart: %v", err)
				}
			}
			recording, err := restartedService.Finalize(restartedCtx, fixture.owner.userID, fixture.owner.deviceID, fixture.sessionID)
			if err != nil {
				t.Fatalf("idempotent finalize after restart: %v", err)
			}
			if recording.Status != "uploaded" {
				t.Fatalf("recording status after recovery=%q, want uploaded", recording.Status)
			}

			var finalStatus, storedHash string
			var actualSize int64
			if err = restartedPool.QueryRow(restartedCtx, "SELECT r.status,r.sha256_hex,r.actual_size FROM recordings r JOIN upload_sessions s ON s.recording_id=r.id WHERE s.id=$1", fixture.sessionID).
				Scan(&finalStatus, &storedHash, &actualSize); err != nil {
				t.Fatal(err)
			}
			expectedDigest := sha256.Sum256(fixture.audio)
			expectedHash := hex.EncodeToString(expectedDigest[:])
			if finalStatus != "uploaded" || storedHash != expectedHash || actualSize != int64(len(fixture.audio)) {
				t.Fatalf("recording durable metadata status=%q hash=%q size=%d", finalStatus, storedHash, actualSize)
			}
			if info, headErr := fixture.store.Head(restartedCtx, finalObjectKey); headErr != nil ||
				info.Size != int64(len(fixture.audio)) || !storageInfoHasHash(info, expectedHash) {
				t.Fatalf("final object info=%+v err=%v", info, headErr)
			}
		})
	}
}

func TestComposeCleanupProcessCrashRecovery(t *testing.T) {
	cases := []struct {
		name       string
		crashPoint string
	}{
		{name: "DUR-009-crash-after-cleanup-claim", crashPoint: "after_cleanup_claim"},
		{name: "DUR-010-crash-after-object-delete", crashPoint: "after_cleanup_object_delete"},
		{name: "DUR-010-crash-after-cleanup-commit", crashPoint: "after_cleanup_complete"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newCrashTestFixture(t)
			uploadCrashTestPart(t, fixture, 1)
			if _, err := fixture.pool.Exec(fixture.ctx,
				"UPDATE upload_sessions SET expires_at=now()-interval '1 second' WHERE id=$1", fixture.sessionID); err != nil {
				t.Fatal(err)
			}
			if err := fixture.service.ExpireSessions(fixture.ctx); err != nil {
				t.Fatalf("expire interrupted upload session: %v", err)
			}

			var jobID, objectKey, jobState string
			if err := fixture.pool.QueryRow(fixture.ctx, "SELECT id::text,object_key,state FROM recording_cleanup_jobs WHERE recording_id=(SELECT recording_id FROM upload_sessions WHERE id=$1) LIMIT 1", fixture.sessionID).
				Scan(&jobID, &objectKey, &jobState); err != nil {
				t.Fatal(err)
			}
			if jobState != "pending" {
				t.Fatalf("cleanup job state before child process=%q, want pending", jobState)
			}
			if _, err := fixture.store.Head(fixture.ctx, objectKey); err != nil {
				t.Fatalf("staging object missing before cleanup: %v", err)
			}

			runCrashChildOperation(t, "cleanup", fixture.bucket, fixture.owner.userID, fixture.owner.deviceID,
				fixture.sessionID, "", testCase.crashPoint)

			if err := fixture.pool.QueryRow(fixture.ctx,
				"SELECT state FROM recording_cleanup_jobs WHERE id=$1", jobID).Scan(&jobState); err != nil {
				t.Fatal(err)
			}
			objectMissing := testCase.crashPoint != "after_cleanup_claim"
			if objectMissing {
				if _, err := fixture.store.Head(fixture.ctx, objectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
					t.Fatalf("object should already be deleted at %s: %v", testCase.crashPoint, err)
				}
			} else if _, err := fixture.store.Head(fixture.ctx, objectKey); err != nil {
				t.Fatalf("object should remain before delete at %s: %v", testCase.crashPoint, err)
			}
			if testCase.crashPoint == "after_cleanup_complete" {
				if jobState != "succeeded" {
					t.Fatalf("cleanup state after commit crash=%q, want succeeded", jobState)
				}
			} else if jobState != "running" {
				t.Fatalf("cleanup state after interrupted worker=%q, want running", jobState)
			}

			restartedService, restartedPool, restartedCtx := openCrashTestService(t, fixture.bucket)
			if jobState != "succeeded" {
				if _, err := restartedPool.Exec(restartedCtx,
					"UPDATE recording_cleanup_jobs SET lease_until=now()-interval '1 second' WHERE id=$1", jobID); err != nil {
					t.Fatal(err)
				}
				if err := restartedService.ProcessCleanup(restartedCtx); err != nil {
					t.Fatalf("resume cleanup after process restart: %v", err)
				}
			}

			if err := restartedPool.QueryRow(restartedCtx,
				"SELECT state FROM recording_cleanup_jobs WHERE id=$1", jobID).Scan(&jobState); err != nil {
				t.Fatal(err)
			}
			var partStatus string
			if err := restartedPool.QueryRow(restartedCtx,
				"SELECT status FROM upload_parts WHERE session_id=$1 AND part_number=1", fixture.sessionID).Scan(&partStatus); err != nil {
				t.Fatal(err)
			}
			if jobState != "succeeded" || partStatus != "deleted" {
				t.Fatalf("cleanup durable state job=%q part=%q", jobState, partStatus)
			}
			if _, err := fixture.store.Head(restartedCtx, objectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
				t.Fatalf("staging object remains after cleanup recovery: %v", err)
			}
		})
	}
}
