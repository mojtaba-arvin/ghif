package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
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

	sourceConn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connect source database: %w", err)
	}
	defer sourceConn.Close(ctx)
	schema := "drill_" + id[:12]
	schemaSQL := pgx.Identifier{schema}.Sanitize()
	fixtureID := "fixture-" + id
	fixturePayload := "ghif-backup-restore-" + id
	if _, err = sourceConn.Exec(ctx, "CREATE SCHEMA "+schemaSQL); err != nil {
		return fmt.Errorf("create source fixture schema: %w", err)
	}
	defer sourceConn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaSQL+" CASCADE")
	if _, err = sourceConn.Exec(ctx, "CREATE TABLE "+schemaSQL+".proof (id TEXT PRIMARY KEY, payload TEXT NOT NULL)"); err != nil {
		return fmt.Errorf("create source fixture table: %w", err)
	}
	if _, err = sourceConn.Exec(ctx, "INSERT INTO "+schemaSQL+".proof(id,payload) VALUES($1,$2)", fixtureID, fixturePayload); err != nil {
		return fmt.Errorf("insert source fixture: %w", err)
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
		"-v", backupMount+":/backup", "postgres:17.2", "pg_dump",
		"--format=custom", "--no-owner", "--file", "/backup/postgres.dump", "--dbname", databaseURL)
	if output, runErr := dump.CombinedOutput(); runErr != nil {
		return fmt.Errorf("pg_dump container failed: %w: %s", runErr, strings.TrimSpace(string(output)))
	}
	if info, statErr := os.Stat(dumpPath); statErr != nil || info.Size() == 0 {
		return errors.New("database backup dump is empty")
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
	restore := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", dockerNetwork,
		"-v", backupMount+":/backup", "postgres:17.2", "pg_restore",
		"--clean", "--if-exists", "--no-owner", "--exit-on-error", "--dbname", targetURL.String(), "/backup/postgres.dump")
	if output, runErr := restore.CombinedOutput(); runErr != nil {
		return fmt.Errorf("pg_restore container failed: %w: %s", runErr, strings.TrimSpace(string(output)))
	}
	restoredConn, err := pgx.Connect(ctx, targetURL.String())
	if err != nil {
		return fmt.Errorf("connect restored database: %w", err)
	}
	var restoredPayload string
	err = restoredConn.QueryRow(ctx, "SELECT payload FROM "+schemaSQL+".proof WHERE id=$1", fixtureID).Scan(&restoredPayload)
	_ = restoredConn.Close(ctx)
	if err != nil || restoredPayload != fixturePayload {
		return fmt.Errorf("restored database fixture mismatch (query error: %v)", err)
	}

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
	objectKey := "fixtures/" + id + ".wav"
	if err = client.MakeBucket(ctx, sourceBucket, minio.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		return fmt.Errorf("create source fixture bucket: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.RemoveObject(cleanupCtx, sourceBucket, objectKey, minio.RemoveObjectOptions{})
		_ = client.RemoveBucket(cleanupCtx, sourceBucket)
	}()
	if err = client.MakeBucket(ctx, targetBucket, minio.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		return fmt.Errorf("create isolated restore bucket: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.RemoveObject(cleanupCtx, targetBucket, objectKey, minio.RemoveObjectOptions{})
		_ = client.RemoveBucket(cleanupCtx, targetBucket)
	}()
	objectBytes := []byte("synthetic-ghif-media-backup-restore-fixture-" + id)
	objectHash := sha256.Sum256(objectBytes)
	expectedHash := hex.EncodeToString(objectHash[:])
	if _, err = client.PutObject(ctx, sourceBucket, objectKey, strings.NewReader(string(objectBytes)), int64(len(objectBytes)),
		minio.PutObjectOptions{ContentType: "audio/wav", UserMetadata: map[string]string{"sha256": expectedHash}}); err != nil {
		return fmt.Errorf("write source media fixture: %w", err)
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

	fmt.Printf("backup/restore drill passed: database fixture restored; object size=%d sha256=%s; elapsed=%s\n",
		len(restoredBytes), expectedHash, time.Since(started).Round(time.Millisecond))
	return nil
}

func validFixture(data []byte, expectedSize int64, expectedSHA string) bool {
	if int64(len(data)) != expectedSize {
		return false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) == expectedSHA
}

func randomID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
