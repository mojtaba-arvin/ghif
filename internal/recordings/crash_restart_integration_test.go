package recordings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/identity"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

const crashChildExitCode = 86

func TestComposeUploadPartProcessCrashRecovery(t *testing.T) {
	cases := []struct {
		name       string
		crashPoint string
	}{
		{name: "DUR-004-object-written-before-receipt", crashPoint: "after_part_object_put"},
		{name: "DUR-005-receipt-committed-before-response", crashPoint: "after_part_complete"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			suffix, err := newUUID()
			if err != nil {
				t.Fatal(err)
			}
			bucket := os.Getenv("GHIF_TEST_S3_BUCKET") + "-" + strings.ReplaceAll(suffix, "-", "")[:8]
			recordingService, _, store, pool, owner, _, ctx, authService :=
				newRecordingIntegrationWithAuthForBucket(t, bucket, true)
			metadataService := newTestMetadataService(t, pool, time.Hour)
			handler := NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, authService)

			audio := syntheticWAV()
			part := audio[:16]
			partDigest := sha256.Sum256(part)
			partHash := hex.EncodeToString(partDigest[:])
			sessionID := createCrashTestUploadSession(t, handler, owner, audio)

			runCrashChild(t, bucket, owner.userID, owner.deviceID, sessionID, partHash, testCase.crashPoint)

			var originalObjectKey, status string
			if err = pool.QueryRow(ctx, "SELECT object_key,status FROM upload_parts WHERE session_id=$1 AND part_number=1", sessionID).
				Scan(&originalObjectKey, &status); err != nil {
				t.Fatal(err)
			}
			if status != "pending" && testCase.crashPoint == "after_part_object_put" {
				t.Fatalf("part state after object-write crash=%q, want pending", status)
			}
			if status != "stored" && testCase.crashPoint == "after_part_complete" {
				t.Fatalf("part state after receipt-commit crash=%q, want stored", status)
			}
			if _, err = store.Head(ctx, originalObjectKey); err != nil {
				t.Fatalf("part object did not survive child process exit: %v", err)
			}

			restartedService, restartedPool, restartedCtx := openCrashTestService(t, bucket)
			if testCase.crashPoint == "after_part_object_put" {
				if _, err = restartedPool.Exec(restartedCtx,
					"UPDATE upload_parts SET lease_until=now()-interval '1 second' WHERE session_id=$1 AND part_number=1", sessionID); err != nil {
					t.Fatal(err)
				}
			}

			receipt, err := restartedService.UploadPart(restartedCtx, owner.userID, owner.deviceID, sessionID, 1,
				bytes.NewReader(part), int64(len(part)), partHash)
			if err != nil {
				t.Fatalf("retry after process restart: %v", err)
			}
			if receipt.Status != "stored" || receipt.SHA256 != partHash || receipt.Size != int64(len(part)) {
				t.Fatalf("replayed part receipt=%+v", receipt)
			}

			var currentObjectKey, currentStatus string
			if err = restartedPool.QueryRow(restartedCtx,
				"SELECT object_key,status FROM upload_parts WHERE session_id=$1 AND part_number=1", sessionID).
				Scan(&currentObjectKey, &currentStatus); err != nil {
				t.Fatal(err)
			}
			if currentStatus != "stored" {
				t.Fatalf("part state after retry=%q, want stored", currentStatus)
			}
			if testCase.crashPoint == "after_part_complete" {
				if currentObjectKey != originalObjectKey {
					t.Fatalf("stored part object key changed across replay: %q != %q", currentObjectKey, originalObjectKey)
				}
				return
			}

			if currentObjectKey == originalObjectKey {
				t.Fatal("retry reused the object key from the unacknowledged attempt")
			}
			if err = restartedService.ProcessCleanup(restartedCtx); err != nil {
				t.Fatalf("clean orphaned object from interrupted attempt: %v", err)
			}
			if _, err = store.Head(restartedCtx, originalObjectKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
				t.Fatalf("orphaned pre-restart object still exists: %v", err)
			}
			if info, headErr := store.Head(restartedCtx, currentObjectKey); headErr != nil || info.Size != int64(len(part)) || !storageInfoHasHash(info, partHash) {
				t.Fatalf("retried durable part object info=%+v err=%v", info, headErr)
			}
		})
	}
}

func TestCrashChildProcess(t *testing.T) {
	if os.Getenv("GHIF_CRASH_CHILD") != "1" {
		t.Skip("subprocess entry point")
	}
	service, _, ctx := openCrashTestService(t, os.Getenv("GHIF_CRASH_TEST_BUCKET"))
	crashPoint := os.Getenv("GHIF_CRASH_POINT")
	service.crashHook = func(point string) {
		if point == crashPoint {
			os.Exit(crashChildExitCode)
		}
	}

	var err error
	switch os.Getenv("GHIF_CRASH_TEST_OPERATION") {
	case "create_session":
		audio := syntheticWAV()
		audioDigest := sha256.Sum256(audio)
		_, err = service.CreateSession(ctx, os.Getenv("GHIF_CRASH_TEST_USER_ID"), os.Getenv("GHIF_CRASH_TEST_DEVICE_ID"),
			os.Getenv("GHIF_CRASH_TEST_SESSION_ID"), CreateRequest{
				ContentType: "audio/wav", ExpectedSize: int64(len(audio)),
				ExpectedSHA256: hex.EncodeToString(audioDigest[:]), DurationMS: 1,
			})
	case "upload_part":
		part := syntheticWAV()[:16]
		partDigest := sha256.Sum256(part)
		partHash := hex.EncodeToString(partDigest[:])
		if partHash != os.Getenv("GHIF_CRASH_TEST_PART_HASH") {
			t.Fatal("subprocess part digest does not match parent fixture")
		}
		_, err = service.UploadPart(ctx, os.Getenv("GHIF_CRASH_TEST_USER_ID"), os.Getenv("GHIF_CRASH_TEST_DEVICE_ID"),
			os.Getenv("GHIF_CRASH_TEST_SESSION_ID"), 1, bytes.NewReader(part), int64(len(part)), partHash)
	case "finalize":
		_, err = service.Finalize(ctx, os.Getenv("GHIF_CRASH_TEST_USER_ID"), os.Getenv("GHIF_CRASH_TEST_DEVICE_ID"),
			os.Getenv("GHIF_CRASH_TEST_SESSION_ID"))
	case "cleanup":
		err = service.ProcessCleanup(ctx)
	case "cleanup_recording":
		err = service.ProcessCleanupForRecording(ctx, os.Getenv("GHIF_CRASH_TEST_RECORDING_ID"))
	default:
		t.Fatalf("unsupported crash-test operation %q", os.Getenv("GHIF_CRASH_TEST_OPERATION"))
	}
	if err != nil {
		t.Fatalf("child operation before crash point: %v", err)
	}
	t.Fatal("configured process crash point was not reached")
}

func createCrashTestUploadSession(t *testing.T, handler http.Handler, owner testPrincipal, audio []byte) string {
	t.Helper()
	metadataKey, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	metadata := remoteVaultRecordingRequest(t, handler, http.MethodPost, "/v1/recordings", owner, "{}",
		"crash-metadata-"+strings.ReplaceAll(metadataKey, "-", ""))
	if metadata.Code != http.StatusCreated {
		t.Fatalf("metadata create status=%d body=%s", metadata.Code, metadata.Body.String())
	}
	var recording remoteVaultRecordingResponse
	if err = json.Unmarshal(metadata.Body.Bytes(), &recording); err != nil {
		t.Fatal(err)
	}
	audioDigest := sha256.Sum256(audio)
	duration := int64(1)
	sessionBody, err := json.Marshal(remoteVaultUploadCreateRequest{
		ExpectedSizeBytes: int64(len(audio)),
		ExpectedSHA256:    hex.EncodeToString(audioDigest[:]),
		ContentTypeHint:   "audio/wav",
		DurationMS:        &duration,
	})
	if err != nil {
		t.Fatal(err)
	}
	sessionKey, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	created := remoteVaultRecordingRequest(t, handler, http.MethodPost,
		"/v1/recordings/"+recording.RecordingID+"/uploads", owner, string(sessionBody),
		"crash-session-"+strings.ReplaceAll(sessionKey, "-", ""))
	if created.Code != http.StatusCreated {
		t.Fatalf("upload session create status=%d body=%s", created.Code, created.Body.String())
	}
	var session remoteVaultUploadSessionResponse
	if err = json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	return session.UploadID
}

func runCrashChild(t *testing.T, bucket, userID, deviceID, sessionID, partHash, crashPoint string) {
	t.Helper()
	runCrashChildOperation(t, "upload_part", bucket, userID, deviceID, sessionID, partHash, crashPoint)
}

func runCrashChildOperation(t *testing.T, operation, bucket, userID, deviceID, sessionID, partHash, crashPoint string) {
	t.Helper()
	runCrashChildOperationWithRecordingID(t, operation, bucket, userID, deviceID, sessionID, "", partHash, crashPoint)
}

func runCrashChildRecordingCleanup(t *testing.T, bucket, userID, deviceID, recordingID, crashPoint string) {
	t.Helper()
	runCrashChildOperationWithRecordingID(t, "cleanup_recording", bucket, userID, deviceID, "", recordingID, "", crashPoint)
}

func runCrashChildOperationWithRecordingID(t *testing.T, operation, bucket, userID, deviceID, sessionID, recordingID, partHash, crashPoint string) {
	t.Helper()
	values := map[string]string{
		"GHIF_CRASH_CHILD":             "1",
		"GHIF_CRASH_TEST_OPERATION":    operation,
		"GHIF_CRASH_TEST_BUCKET":       bucket,
		"GHIF_CRASH_TEST_USER_ID":      userID,
		"GHIF_CRASH_TEST_DEVICE_ID":    deviceID,
		"GHIF_CRASH_TEST_SESSION_ID":   sessionID,
		"GHIF_CRASH_TEST_RECORDING_ID": recordingID,
		"GHIF_CRASH_TEST_PART_HASH":    partHash,
		"GHIF_CRASH_POINT":             crashPoint,
	}
	command := exec.Command(os.Args[0], "-test.run=^TestCrashChildProcess$")
	command.Env = replaceTestEnvironment(os.Environ(), values)
	output, err := command.CombinedOutput()
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) || exitError.ExitCode() != crashChildExitCode {
		t.Fatalf("child process did not terminate at %q: err=%v output=%s", crashPoint, err, output)
	}
}

func replaceTestEnvironment(environment []string, values map[string]string) []string {
	result := make([]string, 0, len(environment)+len(values))
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if _, replace := values[key]; !replace {
			result = append(result, entry)
		}
	}
	for key, value := range values {
		result = append(result, key+"="+value)
	}
	return result
}

func openCrashTestService(t *testing.T, bucket string) (*Service, *pgxpool.Pool, context.Context) {
	t.Helper()
	databaseURL := os.Getenv("GHIF_TEST_DATABASE_URL")
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	if databaseURL == "" || endpoint == "" || bucket == "" {
		t.Skip("recording crash integration services are not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store, err := objectstore.NewMinIOExistingBucket(ctx, objectstore.MinIOConfig{
		Endpoint:  endpoint,
		AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"),
		Bucket:    bucket,
		Region:    "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(pool, store, Limits{
		MaxBytes: 128, PartBytes: 16, MaxParts: 8, SessionTTL: time.Hour,
		Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, pool, ctx
}

func TestComposeIdempotencyCrashRestartRecovery(t *testing.T) {
	suffix, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET") + "-" + strings.ReplaceAll(suffix, "-", "")[:8]
	_, _, _, pool, owner, _, ctx, _ := newRecordingIntegrationWithAuthForBucket(t, bucket, true)
	const idempotencyKey = "dur013-process-restart-replay-0001"

	runCrashChildOperation(t, "create_session", bucket, owner.userID, owner.deviceID,
		idempotencyKey, "", "after_create_session_commit")

	var originalSessionID, originalRecordingID string
	if err = pool.QueryRow(ctx, `SELECT id::text,recording_id::text FROM upload_sessions
		WHERE user_id=$1 AND device_id=$2 AND idempotency_key=$3`, owner.userID, owner.deviceID, idempotencyKey).
		Scan(&originalSessionID, &originalRecordingID); err != nil {
		t.Fatalf("load committed idempotency result after child exit: %v", err)
	}

	restartedService, restartedPool, restartedCtx := openCrashTestService(t, bucket)
	audio := syntheticWAV()
	audioDigest := sha256.Sum256(audio)
	request := CreateRequest{
		ContentType: "audio/wav", ExpectedSize: int64(len(audio)),
		ExpectedSHA256: hex.EncodeToString(audioDigest[:]), DurationMS: 1,
	}
	replayed, err := restartedService.CreateSession(restartedCtx, owner.userID, owner.deviceID, idempotencyKey, request)
	if err != nil {
		t.Fatalf("DUR-013 retry after process restart: %v", err)
	}
	if replayed.ID != originalSessionID || replayed.RecordingID != originalRecordingID {
		t.Fatalf("restart replay changed resource identity: replay=%+v original_session=%s original_recording=%s",
			replayed, originalSessionID, originalRecordingID)
	}

	changed := request
	changed.DurationMS = 2
	if _, err = restartedService.CreateSession(restartedCtx, owner.userID, owner.deviceID, idempotencyKey, changed); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("DUR-012 changed payload with same key error=%v, want ErrIdempotencyConflict", err)
	}
	var sessionCount, recordingCount int
	if err = restartedPool.QueryRow(restartedCtx, "SELECT count(*) FROM upload_sessions WHERE user_id=$1 AND device_id=$2 AND idempotency_key=$3",
		owner.userID, owner.deviceID, idempotencyKey).Scan(&sessionCount); err != nil {
		t.Fatal(err)
	}
	if err = restartedPool.QueryRow(restartedCtx, "SELECT count(*) FROM recordings WHERE id=$1", originalRecordingID).Scan(&recordingCount); err != nil {
		t.Fatal(err)
	}
	if sessionCount != 1 || recordingCount != 1 {
		t.Fatalf("idempotency conflict created extra resources: sessions=%d recordings=%d", sessionCount, recordingCount)
	}
}

func TestComposeDatabaseAcknowledgementFailureNeverReturnsSuccess(t *testing.T) {
	suffix, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET") + "-" + strings.ReplaceAll(suffix, "-", "")[:8]
	service, _, store, pool, owner, _, ctx, _ := newRecordingIntegrationWithAuthForBucket(t, bucket, true)
	audio := syntheticWAV()
	audioDigest := sha256.Sum256(audio)
	session, err := service.CreateSession(ctx, owner.userID, owner.deviceID, "dur011-database-ack-failure-0001", CreateRequest{
		ContentType: "audio/wav", ExpectedSize: int64(len(audio)),
		ExpectedSHA256: hex.EncodeToString(audioDigest[:]), DurationMS: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	part := audio[:16]
	partDigest := sha256.Sum256(part)
	partHash := hex.EncodeToString(partDigest[:])

	_, err = pool.Exec(ctx, `CREATE OR REPLACE FUNCTION ghif_test_fail_part_ack() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.status='stored' THEN RAISE EXCEPTION 'injected durable metadata acknowledgement failure'; END IF;
		RETURN NEW; END $$`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, "CREATE TRIGGER ghif_test_fail_part_ack BEFORE UPDATE ON upload_parts FOR EACH ROW EXECUTE FUNCTION ghif_test_fail_part_ack()")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP TRIGGER IF EXISTS ghif_test_fail_part_ack ON upload_parts")
		_, _ = pool.Exec(context.Background(), "DROP FUNCTION IF EXISTS ghif_test_fail_part_ack()")
	})

	if _, err = service.UploadPart(ctx, owner.userID, owner.deviceID, session.ID, 1,
		bytes.NewReader(part), int64(len(part)), partHash); err == nil {
		t.Fatal("part upload returned success although the durable receipt update failed")
	}
	var status, orphanKey string
	if err = pool.QueryRow(ctx, "SELECT status,object_key FROM upload_parts WHERE session_id=$1 AND part_number=1", session.ID).
		Scan(&status, &orphanKey); err != nil {
		t.Fatal(err)
	}
	if status != "pending" {
		t.Fatalf("part status after failed acknowledgement=%q, want pending (not durably acknowledged)", status)
	}
	if _, err = store.Head(ctx, orphanKey); err != nil {
		t.Fatalf("staged object should exist for reconciliation after metadata failure: %v", err)
	}

	if _, err = pool.Exec(ctx, "DROP TRIGGER ghif_test_fail_part_ack ON upload_parts"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "DROP FUNCTION ghif_test_fail_part_ack()"); err != nil {
		t.Fatal(err)
	}
	restartedService, restartedPool, restartedCtx := openCrashTestService(t, bucket)
	if _, err = restartedPool.Exec(restartedCtx,
		"UPDATE upload_parts SET lease_until=now()-interval '1 second' WHERE session_id=$1 AND part_number=1", session.ID); err != nil {
		t.Fatal(err)
	}
	receipt, err := restartedService.UploadPart(restartedCtx, owner.userID, owner.deviceID, session.ID, 1,
		bytes.NewReader(part), int64(len(part)), partHash)
	if err != nil || receipt.Status != "stored" || receipt.SHA256 != partHash {
		t.Fatalf("retry after metadata acknowledgement recovery: receipt=%+v err=%v", receipt, err)
	}
	if err = restartedService.ProcessCleanup(restartedCtx); err != nil {
		t.Fatalf("reconcile orphan object after acknowledgement failure: %v", err)
	}
	if _, err = store.Head(restartedCtx, orphanKey); !errors.Is(err, objectstore.ErrObjectNotFound) {
		t.Fatalf("orphaned unacknowledged object remains after reconciliation: %v", err)
	}
	_, parts, err := restartedService.GetSession(restartedCtx, owner.userID, owner.deviceID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	restored, ok := remoteVaultPartReceipt(parts, 1)
	if !ok || restored.SHA256 != partHash || restored.SizeBytes != int64(len(part)) {
		t.Fatalf("durable part receipt missing after recovery: receipt=%+v found=%v", restored, ok)
	}
}

func TestComposePerUserStagedQuotaSerializesConcurrentDevices(t *testing.T) {
	suffix, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET") + "-" + strings.ReplaceAll(suffix, "-", "")[:8]
	service, _, _, pool, owner, _, ctx, authService := newRecordingIntegrationWithAuthForBucket(t, bucket, true)
	audio := syntheticWAV()
	audioDigest := sha256.Sum256(audio)
	request := CreateRequest{
		ContentType: "audio/wav", ExpectedSize: int64(len(audio)),
		ExpectedSHA256: hex.EncodeToString(audioDigest[:]), DurationMS: 1,
	}
	service.limits.MaxStagedBytesPerUser = int64(len(audio)) + int64(len(audio))/2
	secondDevice, err := authService.RegisterDevice(ctx, owner.userID, identity.DeviceInput{
		ClientDeviceID: "quota-second-device", DisplayName: "Quota second device", Platform: "ios",
	})
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		deviceID string
		session  Session
		err      error
	}
	results := make(chan result, 2)
	var wait sync.WaitGroup
	for _, deviceID := range []string{owner.deviceID, secondDevice.ID} {
		wait.Add(1)
		go func(deviceID string) {
			defer wait.Done()
			session, createErr := service.CreateSession(ctx, owner.userID, deviceID,
				"quota-race-"+strings.ReplaceAll(deviceID, "-", "")[:12], request)
			results <- result{deviceID: deviceID, session: session, err: createErr}
		}(deviceID)
	}
	wait.Wait()
	close(results)

	var accepted *result
	rejected := 0
	for outcome := range results {
		if outcome.err == nil {
			copy := outcome
			accepted = &copy
		} else if errors.Is(outcome.err, ErrQuotaExceeded) {
			rejected++
		} else {
			t.Fatalf("unexpected concurrent quota outcome: %v", outcome.err)
		}
	}
	if accepted == nil || rejected != 1 {
		t.Fatalf("concurrent quota outcomes accepted=%v quota_rejections=%d, want one each", accepted != nil, rejected)
	}
	var reservedBytes int64
	var activeSessions int
	if err = pool.QueryRow(ctx, `SELECT COALESCE(sum(expected_size),0),count(*)
		FROM upload_sessions WHERE user_id=$1 AND status IN ('open','finalizing') AND expires_at>now()`, owner.userID).
		Scan(&reservedBytes, &activeSessions); err != nil {
		t.Fatal(err)
	}
	if reservedBytes > service.limits.MaxStagedBytesPerUser || activeSessions != 1 {
		t.Fatalf("concurrent reservations exceeded quota or duplicated: reserved=%d active=%d limit=%d",
			reservedBytes, activeSessions, service.limits.MaxStagedBytesPerUser)
	}

	if err = service.CancelSession(ctx, owner.userID, accepted.deviceID, accepted.session.ID); err != nil {
		t.Fatalf("cancel upload to release quota reservation: %v", err)
	}
	if _, err = service.CreateSession(ctx, owner.userID, secondDevice.ID, "quota-released-after-cancel-0001", request); err != nil {
		t.Fatalf("released quota was not reusable after cancellation: %v", err)
	}
}
