package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/restoretarget"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "backup/restore drill failed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	databaseURL := strings.TrimSpace(os.Getenv("GHIF_TEST_DATABASE_URL"))
	endpoint := strings.TrimSpace(os.Getenv("GHIF_TEST_S3_ENDPOINT"))
	accessKey := os.Getenv("GHIF_TEST_S3_ACCESS_KEY")
	secretKey := os.Getenv("GHIF_TEST_S3_SECRET_KEY")
	bucketBase := strings.ToLower(strings.TrimSpace(os.Getenv("GHIF_TEST_S3_BUCKET")))
	if databaseURL == "" || endpoint == "" || accessKey == "" || secretKey == "" || bucketBase == "" {
		return errors.New("GHIF_TEST_DATABASE_URL and GHIF_TEST_S3_* test settings are required")
	}
	if len(bucketBase) > 40 {
		bucketBase = bucketBase[:40]
	}
	id, err := randomID()
	if err != nil {
		return err
	}
	started := time.Now()
	backupDir, err := os.MkdirTemp("", "ghif-backup-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(backupDir)
	if err = os.Chmod(backupDir, 0700); err != nil {
		return err
	}

	migrationPool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("create source migration pool: %w", err)
	}
	defer migrationPool.Close()
	if err = database.MigrateUp(ctx, migrationPool); err != nil {
		return fmt.Errorf("migrate disposable source database: %w", err)
	}
	sourceConn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connect source database: %w", err)
	}
	defer sourceConn.Close(ctx)
	userRaw, err := randomID()
	if err != nil {
		return err
	}
	deviceRaw, err := randomID()
	if err != nil {
		return err
	}
	recordingRaw, err := randomID()
	if err != nil {
		return err
	}
	userID, deviceID, recordingID := formatUUID(userRaw), formatUUID(deviceRaw), formatUUID(recordingRaw)
	objectKey := "backup-drill/" + recordingID + ".wav"
	objectBytes := syntheticWAV()
	objectHash := sha256.Sum256(objectBytes)
	expectedHash := hex.EncodeToString(objectHash[:])
	phone := "+1555" + id[:7]
	if _, err = sourceConn.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", userID, phone); err != nil {
		return fmt.Errorf("insert synthetic user: %w", err)
	}
	if _, err = sourceConn.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id) VALUES($1,$2,$3)", deviceID, userID, "backup-drill-"+id); err != nil {
		return fmt.Errorf("insert synthetic device: %w", err)
	}
	if _, err = sourceConn.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',$4,$4,$5,$5,$6,1,now())`,
		recordingID, userID, deviceID, len(objectBytes), expectedHash, objectKey); err != nil {
		return fmt.Errorf("insert synthetic recording: %w", err)
	}
	if _, err = sourceConn.Exec(ctx, `INSERT INTO recording_media_validations(
		recording_id,state,declared_content_type,declared_duration_ms,verified_content_type,container_format,codec,
		sample_rate,channels,bits_per_sample,verified_duration_ms,data_bytes,metadata_bytes,content_type_mismatch,duration_mismatch
	) VALUES($1,'accepted','audio/wav',1,'audio/wav','riff-wav','pcm_s16le',16000,1,16,1,$2,$3,false,false)`,
		recordingID, len(objectBytes)-44, 44); err != nil {
		return fmt.Errorf("insert accepted media validation: %w", err)
	}
	otherUserRaw, err := randomID()
	if err != nil {
		return err
	}
	otherDeviceRaw, err := randomID()
	if err != nil {
		return err
	}
	otherRecordingRaw, err := randomID()
	if err != nil {
		return err
	}
	otherUserID := formatUUID(otherUserRaw)
	otherDeviceID := formatUUID(otherDeviceRaw)
	otherRecordingID := formatUUID(otherRecordingRaw)
	otherObjectKey := "backup-drill/" + otherRecordingID + ".wav"
	if _, err = sourceConn.Exec(ctx, "INSERT INTO users(id,phone_e164) VALUES($1,$2)", otherUserID, "+1556"+id[:7]); err != nil {
		return fmt.Errorf("insert unrelated synthetic user: %w", err)
	}
	if _, err = sourceConn.Exec(ctx, "INSERT INTO devices(id,user_id,client_device_id) VALUES($1,$2,$3)", otherDeviceID, otherUserID, "backup-drill-other-"+id); err != nil {
		return fmt.Errorf("insert unrelated synthetic device: %w", err)
	}
	if _, err = sourceConn.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',$4,$4,$5,$5,$6,1,now())`,
		otherRecordingID, otherUserID, otherDeviceID, len(objectBytes), expectedHash, otherObjectKey); err != nil {
		return fmt.Errorf("insert unrelated synthetic recording: %w", err)
	}
	if _, err = sourceConn.Exec(ctx, `INSERT INTO recording_media_validations(
		recording_id,state,declared_content_type,declared_duration_ms,verified_content_type,container_format,codec,
		sample_rate,channels,bits_per_sample,verified_duration_ms,data_bytes,metadata_bytes,content_type_mismatch,duration_mismatch
	) VALUES($1,'accepted','audio/wav',1,'audio/wav','riff-wav','pcm_s16le',16000,1,16,1,$2,$3,false,false)`,
		otherRecordingID, len(objectBytes)-44, 44); err != nil {
		return fmt.Errorf("insert unrelated accepted media validation: %w", err)
	}
	holdFixtures := make([]holdFixture, 0, 3)
	for _, kind := range []string{"active", "released", "expired"} {
		raw, randomErr := randomID()
		if randomErr != nil {
			return randomErr
		}
		recordingID := formatUUID(raw)
		objectKey := "backup-drill/" + recordingID + ".wav"
		if _, err = sourceConn.Exec(ctx, `INSERT INTO recordings(
			id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at
		) VALUES($1,$2,$3,'uploaded','audio/wav',$4,$4,$5,$5,$6,1,now())`,
			recordingID, userID, deviceID, len(objectBytes), expectedHash, objectKey); err != nil {
			return fmt.Errorf("insert %s-hold recording: %w", kind, err)
		}
		if _, err = sourceConn.Exec(ctx, `INSERT INTO recording_media_validations(
			recording_id,state,declared_content_type,declared_duration_ms,verified_content_type,container_format,codec,
			sample_rate,channels,bits_per_sample,verified_duration_ms,data_bytes,metadata_bytes,content_type_mismatch,duration_mismatch
		) VALUES($1,'accepted','audio/wav',1,'audio/wav','riff-wav','pcm_s16le',16000,1,16,1,$2,$3,false,false)`,
			recordingID, len(objectBytes)-44, 44); err != nil {
			return fmt.Errorf("insert %s-hold media validation: %w", kind, err)
		}
		holdFixtures = append(holdFixtures, holdFixture{kind: kind, recordingID: recordingID, objectKey: objectKey})
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = sourceConn.Exec(cleanupCtx, "DELETE FROM recordings WHERE id=$1", recordingID)
		_, _ = sourceConn.Exec(cleanupCtx, "DELETE FROM recordings WHERE id=$1", otherRecordingID)
		for _, fixture := range holdFixtures {
			_, _ = sourceConn.Exec(cleanupCtx, "DELETE FROM recordings WHERE id=$1", fixture.recordingID)
		}
		_, _ = sourceConn.Exec(cleanupCtx, "DELETE FROM users WHERE id=$1", userID)
		_, _ = sourceConn.Exec(cleanupCtx, "DELETE FROM users WHERE id=$1", otherUserID)
	}()

	useSSL := strings.EqualFold(os.Getenv("GHIF_TEST_S3_USE_SSL"), "true")
	client, err := minio.New(strings.TrimPrefix(strings.TrimPrefix(endpoint, "http://"), "https://"), &minio.Options{
		Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure: useSSL,
		Region: "us-east-1",
	})
	if err != nil {
		return fmt.Errorf("create object-store client: %w", err)
	}
	sourceBucket := bucketBase + "-src-" + id[:8]
	targetBucket := bucketBase + "-dst-" + id[:8]
	if err = client.MakeBucket(ctx, sourceBucket, minio.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		return fmt.Errorf("create source fixture bucket: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.RemoveObject(cleanupCtx, sourceBucket, objectKey, minio.RemoveObjectOptions{})
		_ = client.RemoveObject(cleanupCtx, sourceBucket, otherObjectKey, minio.RemoveObjectOptions{})
		for _, fixture := range holdFixtures {
			_ = client.RemoveObject(cleanupCtx, sourceBucket, fixture.objectKey, minio.RemoveObjectOptions{})
		}
		_ = client.RemoveBucket(cleanupCtx, sourceBucket)
	}()
	if _, err = client.PutObject(ctx, sourceBucket, objectKey, strings.NewReader(string(objectBytes)), int64(len(objectBytes)),
		minio.PutObjectOptions{ContentType: "audio/wav", UserMetadata: map[string]string{"sha256": expectedHash}}); err != nil {
		return fmt.Errorf("write source media fixture: %w", err)
	}
	if _, err = client.PutObject(ctx, sourceBucket, otherObjectKey, strings.NewReader(string(objectBytes)), int64(len(objectBytes)),
		minio.PutObjectOptions{ContentType: "audio/wav", UserMetadata: map[string]string{"sha256": expectedHash}}); err != nil {
		return fmt.Errorf("write unrelated source media fixture: %w", err)
	}
	for _, fixture := range holdFixtures {
		if _, err = client.PutObject(ctx, sourceBucket, fixture.objectKey, strings.NewReader(string(objectBytes)), int64(len(objectBytes)),
			minio.PutObjectOptions{ContentType: "audio/wav", UserMetadata: map[string]string{"sha256": expectedHash}}); err != nil {
			return fmt.Errorf("write %s-hold source media fixture: %w", fixture.kind, err)
		}
	}
	sourceObject, err := client.GetObject(ctx, sourceBucket, objectKey, minio.GetObjectOptions{})
	if err != nil {
		return fmt.Errorf("read source media fixture: %w", err)
	}
	backupFile, err := os.OpenFile(backupDir+"/media.wav", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		_ = sourceObject.Close()
		return err
	}
	_, copyErr := io.Copy(backupFile, sourceObject)
	closeObjectErr := sourceObject.Close()
	closeFileErr := backupFile.Close()
	if copyErr != nil || closeObjectErr != nil || closeFileErr != nil {
		return errors.New("copy source media into protected backup directory failed")
	}
	backedUpBytes, err := os.ReadFile(backupDir + "/media.wav")
	if err != nil || !validFixture(backedUpBytes, int64(len(objectBytes)), expectedHash) {
		return errors.New("media backup fixture checksum validation failed")
	}
	otherSourceObject, err := client.GetObject(ctx, sourceBucket, otherObjectKey, minio.GetObjectOptions{})
	if err != nil {
		return fmt.Errorf("read unrelated source media fixture: %w", err)
	}
	otherBackupFile, err := os.OpenFile(backupDir+"/media-other.wav", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		_ = otherSourceObject.Close()
		return err
	}
	_, otherCopyErr := io.Copy(otherBackupFile, otherSourceObject)
	otherCloseObjectErr := otherSourceObject.Close()
	otherCloseFileErr := otherBackupFile.Close()
	if otherCopyErr != nil || otherCloseObjectErr != nil || otherCloseFileErr != nil {
		return errors.New("copy unrelated source media into protected backup directory failed")
	}
	otherBackedUpBytes, err := os.ReadFile(backupDir + "/media-other.wav")
	if err != nil || !validFixture(otherBackedUpBytes, int64(len(objectBytes)), expectedHash) {
		return errors.New("unrelated media backup fixture checksum validation failed")
	}
	for _, fixture := range holdFixtures {
		sourceHoldObject, getErr := client.GetObject(ctx, sourceBucket, fixture.objectKey, minio.GetObjectOptions{})
		if getErr != nil {
			return fmt.Errorf("read %s-hold source media: %w", fixture.kind, getErr)
		}
		holdBackupPath := filepath.Join(backupDir, "media-hold-"+fixture.kind+".wav")
		holdBackupFile, openErr := os.OpenFile(holdBackupPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if openErr != nil {
			_ = sourceHoldObject.Close()
			return openErr
		}
		_, holdCopyErr := io.Copy(holdBackupFile, sourceHoldObject)
		holdCloseObjectErr := sourceHoldObject.Close()
		holdCloseFileErr := holdBackupFile.Close()
		if holdCopyErr != nil || holdCloseObjectErr != nil || holdCloseFileErr != nil {
			return fmt.Errorf("copy %s-hold media into protected backup directory failed", fixture.kind)
		}
		holdBytes, readErr := os.ReadFile(holdBackupPath)
		if readErr != nil || !validFixture(holdBytes, int64(len(objectBytes)), expectedHash) {
			return fmt.Errorf("%s-hold media backup checksum validation failed", fixture.kind)
		}
	}

	dumpPath := backupDir + "/postgres.dump"
	dumpFile, err := os.OpenFile(dumpPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("create protected database dump file: %w", err)
	}
	if err = dumpFile.Close(); err != nil {
		return err
	}
	backupMount, err := filepath.Abs(backupDir)
	if err != nil {
		return err
	}
	dockerNetwork := strings.TrimSpace(os.Getenv("GHIF_BACKUP_DOCKER_NETWORK"))
	if dockerNetwork == "" {
		dockerNetwork = "host"
	}
	dump := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", dockerNetwork,
		"-v", backupMount+":/backup", "postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3", "pg_dump",
		"--format=custom", "--no-owner", "--file", "/backup/postgres.dump", "--dbname", databaseURL)
	if output, runErr := dump.CombinedOutput(); runErr != nil {
		return fmt.Errorf("pg_dump container failed: %w: %s", runErr, strings.TrimSpace(string(output)))
	}
	if info, statErr := os.Stat(dumpPath); statErr != nil || info.Size() == 0 {
		return errors.New("database backup dump is empty")
	}
	dumpHash, err := fileSHA256(dumpPath)
	if err != nil {
		return fmt.Errorf("checksum database backup: %w", err)
	}
	manifest := fmt.Sprintf("%s  postgres.dump\n%s  media.wav\n%s  media-other.wav\n", dumpHash, expectedHash, expectedHash)
	for _, fixture := range holdFixtures {
		manifest += fmt.Sprintf("%s  media-hold-%s.wav\n", expectedHash, fixture.kind)
	}
	if err = os.WriteFile(backupDir+"/SHA256SUMS", []byte(manifest), 0600); err != nil {
		return fmt.Errorf("write backup checksum manifest: %w", err)
	}

	// Keep deletion intent outside the paired database/object backup. The
	// restore below demonstrates pre-replay resurrection before applying the
	// independently signed events through the production PostgreSQL/MinIO target.
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("generate disposable tombstone signing key: %w", err)
	}
	identifierKey := make([]byte, 32)
	if _, err = rand.Read(identifierKey); err != nil {
		return fmt.Errorf("generate disposable tombstone identifier key: %w", err)
	}
	registerDir, err := os.MkdirTemp("", "ghif-independent-register-")
	if err != nil {
		return fmt.Errorf("create independent tombstone fixture directory: %w", err)
	}
	defer os.RemoveAll(registerDir)
	registerPath := filepath.Join(registerDir, "tombstones.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, identifierKey)
	if err != nil {
		return fmt.Errorf("create independent tombstone writer: %w", err)
	}
	if err = writer.AppendRecordingDeleted(userID, recordingID, "user_requested"); err != nil {
		return fmt.Errorf("append recording deletion event after backup: %w", err)
	}
	for index := range holdFixtures {
		fixture := &holdFixtures[index]
		fixture.holdID, err = randomID()
		if err != nil {
			return err
		}
		var expiresAt *time.Time
		if fixture.kind == "expired" {
			expiry := started.UTC().Add(-time.Hour)
			expiresAt = &expiry
		}
		referenceHash := strings.Repeat(string(rune('a'+index)), 64)
		if err = writer.AppendRetentionHoldCreated(userID, fixture.recordingID, fixture.holdID,
			"legal_hold", referenceHash, "compliance-operator", expiresAt); err != nil {
			return fmt.Errorf("append %s hold-created event: %w", fixture.kind, err)
		}
		fixture.holdRef, err = writer.RetentionHoldRef(fixture.recordingID, fixture.holdID)
		if err != nil {
			return fmt.Errorf("derive %s hold reference: %w", fixture.kind, err)
		}
		if fixture.kind == "released" {
			if err = writer.AppendRetentionHoldReleased(userID, fixture.recordingID, fixture.holdID,
				"hold_lifted", "compliance-operator"); err != nil {
				return fmt.Errorf("append released hold event: %w", err)
			}
		}
	}
	if err = writer.AppendAccountDeleted(userID); err != nil {
		return fmt.Errorf("append account deletion event after backup: %w", err)
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil || len(events) != 6 {
		return errors.New("independent tombstone fixture did not verify as six events")
	}
	if relative, relErr := filepath.Rel(backupDir, registerPath); relErr != nil ||
		relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator))) {
		return errors.New("independent tombstone register unexpectedly resides inside the paired backup directory")
	}
	if _, err = sourceConn.Exec(ctx, "DELETE FROM recordings WHERE id=$1", recordingID); err != nil {
		return fmt.Errorf("delete source recording after backup: %w", err)
	}
	for _, fixture := range holdFixtures {
		if _, err = sourceConn.Exec(ctx, "DELETE FROM recordings WHERE id=$1", fixture.recordingID); err != nil {
			return fmt.Errorf("delete source %s-hold recording after backup: %w", fixture.kind, err)
		}
	}
	if _, err = sourceConn.Exec(ctx, "DELETE FROM devices WHERE id=$1", deviceID); err != nil {
		return fmt.Errorf("delete source device after backup: %w", err)
	}
	if _, err = sourceConn.Exec(ctx, "DELETE FROM users WHERE id=$1", userID); err != nil {
		return fmt.Errorf("delete source account after backup: %w", err)
	}
	if err = client.RemoveObject(ctx, sourceBucket, objectKey, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("delete source object after backup: %w", err)
	}
	if _, statErr := client.StatObject(ctx, sourceBucket, otherObjectKey, minio.StatObjectOptions{}); statErr != nil {
		return fmt.Errorf("unrelated tenant object was unexpectedly removed: %w", statErr)
	}
	var sourceRecordingCount int
	if err = sourceConn.QueryRow(ctx, "SELECT count(*) FROM recordings WHERE id=$1", recordingID).Scan(&sourceRecordingCount); err != nil {
		return fmt.Errorf("verify source recording deletion: %w", err)
	}
	if sourceRecordingCount != 0 {
		return errors.New("source recording remained after post-backup deletion")
	}
	if _, statErr := client.StatObject(ctx, sourceBucket, objectKey, minio.StatObjectOptions{}); statErr == nil {
		return errors.New("source object remained after post-backup deletion")
	}

	parsedURL, err := url.Parse(databaseURL)
	if err != nil || (parsedURL.Scheme != "postgres" && parsedURL.Scheme != "postgresql") {
		return errors.New("GHIF_TEST_DATABASE_URL must be a postgres:// or postgresql:// URI")
	}
	targetDB := "ghif_restore_" + id[:12]
	adminConfig, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return fmt.Errorf("parse database configuration: %w", err)
	}
	adminConfig.Database = "postgres"
	adminConn, err := pgx.ConnectConfig(ctx, adminConfig)
	if err != nil {
		return fmt.Errorf("connect database administrator: %w", err)
	}
	if _, err = adminConn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{targetDB}.Sanitize()); err != nil {
		adminConn.Close(ctx)
		return fmt.Errorf("create isolated restore database: %w", err)
	}
	adminConn.Close(ctx)
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if conn, connectErr := pgx.ConnectConfig(cleanupCtx, adminConfig); connectErr == nil {
			_, _ = conn.Exec(cleanupCtx, "DROP DATABASE IF EXISTS "+pgx.Identifier{targetDB}.Sanitize()+" WITH (FORCE)")
			_ = conn.Close(cleanupCtx)
		}
	}()

	targetURL := *parsedURL
	targetURL.Path = "/" + targetDB
	restoreStarted := time.Now()
	restore := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", dockerNetwork,
		"-v", backupMount+":/backup", "postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3", "pg_restore",
		"--clean", "--if-exists", "--no-owner", "--exit-on-error", "--dbname", targetURL.String(), "/backup/postgres.dump")
	if output, runErr := restore.CombinedOutput(); runErr != nil {
		return fmt.Errorf("pg_restore container failed: %w: %s", runErr, strings.TrimSpace(string(output)))
	}
	restoredConn, err := pgx.Connect(ctx, targetURL.String())
	if err != nil {
		return fmt.Errorf("connect restored database: %w", err)
	}
	var restoredStatus, restoredUserID, restoredDeviceID, restoredObjectKey, restoredHash, validationState, verifiedType string
	var restoredSize int64
	err = restoredConn.QueryRow(ctx, `SELECT r.status,r.user_id::text,r.device_id::text,r.object_key,r.actual_size,r.sha256_hex,
		v.state,v.verified_content_type
		FROM recordings r JOIN recording_media_validations v ON v.recording_id=r.id
		WHERE r.id=$1`, recordingID).Scan(&restoredStatus, &restoredUserID, &restoredDeviceID, &restoredObjectKey,
		&restoredSize, &restoredHash, &validationState, &verifiedType)
	_ = restoredConn.Close(ctx)
	if err != nil {
		return fmt.Errorf("query restored recording fixture: %w", err)
	}
	if restoredStatus != "uploaded" || restoredUserID != userID || restoredDeviceID != deviceID ||
		restoredObjectKey != objectKey || restoredSize != int64(len(objectBytes)) ||
		!strings.EqualFold(strings.TrimSpace(restoredHash), expectedHash) ||
		validationState != "accepted" || verifiedType != "audio/wav" {
		return errors.New("restored Ghif user/device/recording metadata does not match the backup fixture")
	}

	if err = client.MakeBucket(ctx, targetBucket, minio.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		return fmt.Errorf("create isolated restore bucket: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.RemoveObject(cleanupCtx, targetBucket, objectKey, minio.RemoveObjectOptions{})
		_ = client.RemoveObject(cleanupCtx, targetBucket, otherObjectKey, minio.RemoveObjectOptions{})
		for _, fixture := range holdFixtures {
			_ = client.RemoveObject(cleanupCtx, targetBucket, fixture.objectKey, minio.RemoveObjectOptions{})
		}
		_ = client.RemoveBucket(cleanupCtx, targetBucket)
	}()
	restoredFile, err := os.Open(backupDir + "/media.wav")
	if err != nil {
		return err
	}
	if _, err = client.PutObject(ctx, targetBucket, objectKey, restoredFile, int64(len(backedUpBytes)),
		minio.PutObjectOptions{ContentType: "audio/wav", UserMetadata: map[string]string{"sha256": expectedHash}}); err != nil {
		_ = restoredFile.Close()
		return fmt.Errorf("restore media fixture: %w", err)
	}
	_ = restoredFile.Close()
	otherRestoredFile, err := os.Open(backupDir + "/media-other.wav")
	if err != nil {
		return err
	}
	if _, err = client.PutObject(ctx, targetBucket, otherObjectKey, otherRestoredFile, int64(len(otherBackedUpBytes)),
		minio.PutObjectOptions{ContentType: "audio/wav", UserMetadata: map[string]string{"sha256": expectedHash}}); err != nil {
		_ = otherRestoredFile.Close()
		return fmt.Errorf("restore unrelated tenant media fixture: %w", err)
	}
	_ = otherRestoredFile.Close()
	for _, fixture := range holdFixtures {
		holdFile, openErr := os.Open(filepath.Join(backupDir, "media-hold-"+fixture.kind+".wav"))
		if openErr != nil {
			return openErr
		}
		if _, err = client.PutObject(ctx, targetBucket, fixture.objectKey, holdFile, int64(len(objectBytes)),
			minio.PutObjectOptions{ContentType: "audio/wav", UserMetadata: map[string]string{"sha256": expectedHash}}); err != nil {
			_ = holdFile.Close()
			return fmt.Errorf("restore %s-hold media fixture: %w", fixture.kind, err)
		}
		_ = holdFile.Close()
	}
	restoredObject, err := client.GetObject(ctx, targetBucket, objectKey, minio.GetObjectOptions{})
	if err != nil {
		return fmt.Errorf("read restored media fixture: %w", err)
	}
	restoredBytes, readErr := io.ReadAll(restoredObject)
	_ = restoredObject.Close()
	if readErr != nil || !validFixture(restoredBytes, int64(len(objectBytes)), expectedHash) {
		return errors.New("restored object bytes or SHA-256 mismatch")
	}
	missingObject, missingErr := client.GetObject(ctx, targetBucket, "fixtures/missing-"+id+".wav", minio.GetObjectOptions{})
	if missingErr != nil {
		return fmt.Errorf("request missing fixture object: %w", missingErr)
	}
	_, missingStatErr := missingObject.Stat()
	_ = missingObject.Close()
	if missingStatErr == nil {
		return errors.New("missing object fixture unexpectedly existed")
	}
	corrupt := append([]byte(nil), restoredBytes...)
	corrupt[0] ^= 0xff
	corruptKey := "fixtures/corrupt-" + id + ".wav"
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.RemoveObject(cleanupCtx, targetBucket, corruptKey, minio.RemoveObjectOptions{})
	}()
	if _, err = client.PutObject(ctx, targetBucket, corruptKey, strings.NewReader(string(corrupt)), int64(len(corrupt)),
		minio.PutObjectOptions{ContentType: "audio/wav", UserMetadata: map[string]string{"sha256": expectedHash}}); err != nil {
		return fmt.Errorf("write corrupt object fixture: %w", err)
	}
	corruptObject, err := client.GetObject(ctx, targetBucket, corruptKey, minio.GetObjectOptions{})
	if err != nil {
		return fmt.Errorf("read corrupt object fixture: %w", err)
	}
	corruptBytes, corruptReadErr := io.ReadAll(corruptObject)
	_ = corruptObject.Close()
	if corruptReadErr != nil {
		return fmt.Errorf("read corrupt object bytes: %w", corruptReadErr)
	}
	if validFixture(corruptBytes, int64(len(objectBytes)), expectedHash) {
		return errors.New("corrupt object fixture unexpectedly passed validation")
	}

	restorePool, err := database.Open(ctx, targetURL.String())
	if err != nil {
		return fmt.Errorf("open restored database for replay: %w", err)
	}
	defer restorePool.Close()
	restoreStore, err := objectstore.NewMinIOExistingBucket(ctx, objectstore.MinIOConfig{
		Endpoint:  strings.TrimPrefix(strings.TrimPrefix(endpoint, "http://"), "https://"),
		AccessKey: accessKey,
		SecretKey: secretKey,
		Bucket:    targetBucket,
		Region:    "us-east-1",
		UseSSL:    useSSL,
	})
	if err != nil {
		return fmt.Errorf("open restored object bucket without creating it: %w", err)
	}
	evaluatedAt := started.UTC()
	checkpoint := tombstones.RestoreCheckpoint{
		BackupID: id, Sequence: 0, EventHash: "",
		SourceKeyFingerprint: tombstones.PublicKeyFingerprint(publicKey),
	}
	stub := tombstones.ReadOnlyPlan{BackupID: id, EvaluatedAt: evaluatedAt}
	applyTarget, snapshot, err := restoretarget.New(ctx, restorePool, restoreStore, identifierKey, stub, events)
	if err != nil {
		return fmt.Errorf("snapshot restored PostgreSQL/MinIO target: %w", err)
	}
	plan, err := tombstones.BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot, evaluatedAt)
	if err != nil {
		return fmt.Errorf("build live restore plan from restored snapshot: %w", err)
	}
	if plan.Summary.EventsToReplay != len(events) || plan.Summary.Actions == 0 {
		return fmt.Errorf("live restore plan does not cover the complete register: events=%d actions=%d",
			plan.Summary.EventsToReplay, plan.Summary.Actions)
	}
	for _, conflict := range plan.Conflicts {
		if conflict.Code != "active_hold_preserved" {
			return fmt.Errorf("live restore plan contains unexpected conflict %q", conflict.Code)
		}
	}
	receiptPath := filepath.Join(registerDir, "receipts.jsonl")
	faultTarget := &failOnceTarget{target: applyTarget, operation: "fence_account"}
	if _, err = tombstones.ApplyReadOnlyPlan(ctx, plan, events, publicKey, checkpoint, snapshot,
		faultTarget, receiptPath, identifierKey, plan.PlanHash, time.Now().UTC()); err == nil {
		return errors.New("injected partial failure unexpectedly completed without an error")
	}
	if _, statErr := os.Stat(receiptPath); !errors.Is(statErr, os.ErrNotExist) {
		return errors.New("partial replay failure unexpectedly wrote a reconciliation receipt")
	}
	var partialRecordingStatus string
	if err = restorePool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&partialRecordingStatus); err != nil {
		return fmt.Errorf("read partial replay recording state: %w", err)
	}
	if partialRecordingStatus != "deleted" {
		return fmt.Errorf("partial replay did not durably clean the first recording action: %q", partialRecordingStatus)
	}
	if _, err = tombstones.ApplyReadOnlyPlan(ctx, plan, events, publicKey, checkpoint, snapshot,
		faultTarget, receiptPath, identifierKey, plan.PlanHash, time.Now().UTC()); err != nil {
		return fmt.Errorf("retry partial restore replay: %w", err)
	}
	repeatedReceipt, err := tombstones.ApplyReadOnlyPlan(ctx, plan, events, publicKey, checkpoint, snapshot,
		faultTarget, receiptPath, identifierKey, plan.PlanHash, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("repeat completed restore replay: %w", err)
	}
	if repeatedReceipt.AppliedThrough != uint64(len(events)) {
		return errors.New("repeated restore replay did not return the completed receipt")
	}
	verifiedReceipt, err := tombstones.VerifyRestoreReceipt(registerPath, receiptPath, publicKey, identifierKey, id)
	if err != nil {
		return fmt.Errorf("verify signed receipt against current independent register: %w", err)
	}
	if verifiedReceipt.Summary.RetentionExceptions != 1 || verifiedReceipt.Summary.Preserved != 1 {
		return fmt.Errorf("signed receipt does not record exactly one active-hold exception: preserved=%d exceptions=%d",
			verifiedReceipt.Summary.Preserved, verifiedReceipt.Summary.RetentionExceptions)
	}
	var finalRecordingStatus, deletionState string
	if err = restorePool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&finalRecordingStatus); err != nil {
		return fmt.Errorf("read replayed recording state: %w", err)
	}
	if err = restorePool.QueryRow(ctx, "SELECT deletion_state FROM users WHERE id=$1", userID).Scan(&deletionState); err != nil {
		return fmt.Errorf("read replayed account state: %w", err)
	}
	if finalRecordingStatus != "deleted" || deletionState != "retention_exception" {
		return fmt.Errorf("replay did not finalize account deletion with the active-hold exception: recording=%q account=%q",
			finalRecordingStatus, deletionState)
	}
	if _, statErr := client.StatObject(ctx, targetBucket, objectKey, minio.StatObjectOptions{}); statErr == nil {
		return errors.New("deleted recording media reappeared after replay")
	}
	holdStatuses := map[string]string{}
	for _, fixture := range holdFixtures {
		var status string
		if err = restorePool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", fixture.recordingID).Scan(&status); err != nil {
			return fmt.Errorf("read %s-hold recording state: %w", fixture.kind, err)
		}
		holdStatuses[fixture.kind] = status
	}
	if holdStatuses["active"] != "deletion_pending" || holdStatuses["released"] != "deleted" || holdStatuses["expired"] != "deleted" {
		return fmt.Errorf("hold lifecycle replay mismatch: active=%q released=%q expired=%q",
			holdStatuses["active"], holdStatuses["released"], holdStatuses["expired"])
	}
	var activeRef, activeReason, activeHash, activeActor string
	var activeReleasedAt, activeExpiresAt *time.Time
	activeFixture := holdFixtures[0]
	if err = restorePool.QueryRow(ctx, "SELECT register_hold_ref,reason_code,reference_hash,created_by,released_at,expires_at FROM recording_retention_exceptions WHERE recording_id=$1", activeFixture.recordingID).
		Scan(&activeRef, &activeReason, &activeHash, &activeActor, &activeReleasedAt, &activeExpiresAt); err != nil {
		return fmt.Errorf("read reconstructed active hold evidence: %w", err)
	}
	if activeRef != activeFixture.holdRef || activeReason != "legal_hold" || activeHash != strings.Repeat("a", 64) ||
		activeActor != "compliance-operator" || activeReleasedAt != nil || activeExpiresAt != nil {
		return errors.New("active hold evidence was not reconstructed exactly")
	}
	var releasedAt *time.Time
	var releasedBy, releaseReason string
	releasedFixture := holdFixtures[1]
	if err = restorePool.QueryRow(ctx, "SELECT released_at,released_by,release_reason_code FROM recording_retention_exceptions WHERE recording_id=$1", releasedFixture.recordingID).
		Scan(&releasedAt, &releasedBy, &releaseReason); err != nil {
		return fmt.Errorf("read released hold evidence: %w", err)
	}
	if releasedAt == nil || releasedBy != "compliance-operator" || releaseReason != "hold_lifted" {
		return errors.New("released hold evidence was not reconstructed")
	}
	var expiredAt, expiredReleasedAt *time.Time
	expiredFixture := holdFixtures[2]
	if err = restorePool.QueryRow(ctx, "SELECT expires_at,released_at FROM recording_retention_exceptions WHERE recording_id=$1", expiredFixture.recordingID).
		Scan(&expiredAt, &expiredReleasedAt); err != nil {
		return fmt.Errorf("read expired hold evidence: %w", err)
	}
	if expiredAt == nil || !expiredAt.Before(evaluatedAt) || expiredReleasedAt != nil {
		return errors.New("expired hold did not retain its original expiry evidence")
	}
	if _, err = client.StatObject(ctx, targetBucket, activeFixture.objectKey, minio.StatObjectOptions{}); err != nil {
		return fmt.Errorf("active-hold media was not preserved: %w", err)
	}
	for _, fixture := range []holdFixture{releasedFixture, expiredFixture} {
		if _, statErr := client.StatObject(ctx, targetBucket, fixture.objectKey, minio.StatObjectOptions{}); statErr == nil {
			return fmt.Errorf("%s-hold media remained after deletion replay", fixture.kind)
		}
	}
	var otherStatus string
	if err = restorePool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", otherRecordingID).Scan(&otherStatus); err != nil {
		return fmt.Errorf("read unrelated tenant recording state: %w", err)
	}
	if otherStatus != "uploaded" {
		return fmt.Errorf("replay changed unrelated tenant recording state: %q", otherStatus)
	}
	if _, err = client.StatObject(ctx, targetBucket, otherObjectKey, minio.StatObjectOptions{}); err != nil {
		return fmt.Errorf("replay removed unrelated tenant media: %w", err)
	}

	restoreDuration := time.Since(restoreStarted).Round(time.Millisecond)
	commit := os.Getenv("GITHUB_SHA")
	if commit == "" {
		commit = "local"
	}
	runID := os.Getenv("GITHUB_RUN_ID")
	if runID == "" {
		runID = "local"
	}
	fmt.Printf("backup/restore replay fixture passed: commit=%s run=%s tombstone_events=%d source_deleted=true pre_replay_resurrection=confirmed live_snapshot=true planned_events=%d planned_actions=%d partial_failure_retry=verified repeated_replay=idempotent tenant_isolation=verified active_hold_preserved=true released_hold_cleanup=true expired_hold_cleanup=true signed_receipt=verified restored_users=2 restored_devices=2 restored_recordings=5 object_size=%d sha256=%s restore_duration=%s total_duration=%s\n",
		commit, runID, len(events), plan.Summary.EventsToReplay, plan.Summary.Actions, len(restoredBytes), expectedHash, restoreDuration, time.Since(started).Round(time.Millisecond))
	return nil
}

func verifyRestorePlan(events []tombstones.Event, publicKey ed25519.PublicKey, backupID, accountRef, recordingRef string, evaluatedAt time.Time) (tombstones.ReadOnlyPlan, error) {
	if len(events) != 2 || events[0].EventType != "recording_deleted" || events[1].EventType != "account_deleted" {
		return tombstones.ReadOnlyPlan{}, errors.New("restore fixture must contain recording and account deletion events")
	}
	checkpoint := tombstones.RestoreCheckpoint{
		BackupID: backupID, Sequence: 0, EventHash: "",
		SourceKeyFingerprint: tombstones.PublicKeyFingerprint(publicKey),
	}
	snapshot := tombstones.RestoreSnapshot{
		BackupID: backupID, RegisterSequence: 0, RegisterHash: "",
		Accounts: []tombstones.SnapshotAccount{{Ref: accountRef}},
		Recordings: []tombstones.SnapshotRecording{{
			Ref: recordingRef, AccountRef: accountRef, ObjectPresent: true,
			ResultRows: 0, ProviderReferences: 0, Holds: []tombstones.SnapshotHold{},
		}},
	}
	plan, err := tombstones.BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot, evaluatedAt)
	if err != nil {
		return tombstones.ReadOnlyPlan{}, err
	}
	if plan.BackupID != backupID || plan.EventFrom != 1 || plan.EventThrough != uint64(len(events)) ||
		plan.Summary.EventsToReplay != 2 || plan.Summary.Actions != 2 ||
		plan.Summary.AccountsToFence != 1 || plan.Summary.RecordingsToClean != 1 ||
		plan.Summary.Conflicts != 0 || len(plan.Conflicts) != 0 || len(plan.Actions) != 2 {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan does not describe the expected account fence and recording cleanup")
	}
	if plan.Actions[0].Sequence != 1 || plan.Actions[0].Operation != "cleanup_recording" ||
		plan.Actions[0].Outcome != "apply" || plan.Actions[0].RecordingRef != recordingRef ||
		plan.Actions[1].Sequence != 2 || plan.Actions[1].Operation != "fence_account" ||
		plan.Actions[1].Outcome != "apply" || plan.Actions[1].AccountRef != accountRef {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan actions do not match the deleted fixture targets")
	}
	return plan, nil
}

type holdFixture struct {
	kind        string
	recordingID string
	objectKey   string
	holdID      string
	holdRef     string
}

type failOnceTarget struct {
	target    tombstones.RestoreApplyTarget
	operation string
	failed    bool
}

func (t *failOnceTarget) ApplyAction(ctx context.Context, action tombstones.PlanAction, event tombstones.Event) (tombstones.ApplyActionResult, error) {
	if action.Operation == t.operation && !t.failed {
		t.failed = true
		return tombstones.ApplyActionResult{}, errors.New("injected restore replay failure")
	}
	return t.target.ApplyAction(ctx, action, event)
}

func (t *failOnceTarget) VerifyAction(ctx context.Context, action tombstones.PlanAction, event tombstones.Event) error {
	return t.target.VerifyAction(ctx, action, event)
}

func (t *failOnceTarget) VerifyEvent(ctx context.Context, event tombstones.Event, plan tombstones.ReadOnlyPlan) (tombstones.ApplyActionResult, error) {
	return t.target.VerifyEvent(ctx, event, plan)
}

func (t *failOnceTarget) Summary(ctx context.Context, plan tombstones.ReadOnlyPlan) (tombstones.ApplyTargetSummary, error) {
	return t.target.Summary(ctx, plan)
}

func syntheticWAV() []byte {
	const dataBytes = 32 // 16 mono PCM16 samples at 16 kHz = 1 ms.
	wav := make([]byte, 44+dataBytes)
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], 1)
	binary.LittleEndian.PutUint32(wav[24:28], 16000)
	binary.LittleEndian.PutUint32(wav[28:32], 32000)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], dataBytes)
	return wav
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err = io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func validFixture(data []byte, expectedSize int64, expectedSHA string) bool {
	if int64(len(data)) != expectedSize {
		return false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) == expectedSHA
}

func formatUUID(raw string) string {
	return raw[:8] + "-" + raw[8:12] + "-" + raw[12:16] + "-" + raw[16:20] + "-" + raw[20:32]
}

func randomID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
