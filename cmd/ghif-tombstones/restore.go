package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/restoretarget"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

const maxRestorePlanBytes = 16 << 20

type applyCommandSummary struct {
	ReceiptSequence uint64                    `json:"receipt_sequence"`
	AppliedThrough  uint64                    `json:"applied_through_sequence"`
	PlanHash        string                    `json:"plan_hash"`
	Summary         tombstones.ReceiptSummary `json:"summary"`
}

type restoreVerificationSummary struct {
	Verified        bool   `json:"verified"`
	ReceiptSequence uint64 `json:"receipt_sequence"`
	AppliedThrough  uint64 `json:"applied_through_sequence"`
	PlanHash        string `json:"plan_hash"`
	BackupID        string `json:"backup_id"`
}

func runSnapshot(args []string, getenv environment, output io.Writer) error {
	flags := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	backupID := flags.String("backup-id", "", "paired database/object-store backup identifier")
	checkpointSequence := flags.Uint64("checkpoint-sequence", 0, "register sequence represented by the backup")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New("invalid snapshot arguments")
	}
	if strings.TrimSpace(*backupID) == "" {
		return errors.New("--backup-id is required")
	}
	configuredBackup := strings.TrimSpace(getenv("GHIF_RESTORE_BACKUP_ID"))
	if configuredBackup == "" || configuredBackup != *backupID {
		return errors.New("--backup-id must match the required GHIF_RESTORE_BACKUP_ID")
	}
	registerPath := strings.TrimSpace(getenv("GHIF_RESTORE_TOMBSTONE_REGISTER_PATH"))
	if registerPath == "" || !filepath.IsAbs(registerPath) {
		return errors.New("GHIF_RESTORE_TOMBSTONE_REGISTER_PATH must be an absolute path to the independent source register")
	}
	publicKey, err := restorePublicKey(getenv)
	if err != nil {
		return err
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		return fmt.Errorf("verify external register: %w", err)
	}
	if *checkpointSequence > uint64(len(events)) {
		return errors.New("backup checkpoint exceeds the verified register head")
	}
	plan := tombstones.ReadOnlyPlan{
		BackupID: *backupID, CheckpointSequence: *checkpointSequence,
		EvaluatedAt: time.Now().UTC(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	pool, store, identifierKey, cleanup, err := openRestoreRuntime(ctx, getenv)
	if err != nil {
		return err
	}
	defer cleanup()
	_, snapshot, err := restoretarget.New(ctx, pool, store, identifierKey, plan, events)
	if err != nil {
		return fmt.Errorf("read content-free restore snapshot: %w", err)
	}
	return writeRestoreSnapshot(output, snapshot)
}

func runApply(args []string, getenv environment, output io.Writer) error {
	flags := flag.NewFlagSet("apply", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	planPath := flags.String("plan-file", "", "verified read-only restore plan JSON")
	confirmedHash := flags.String("confirm-plan-hash", "", "exact plan_hash printed by the plan command")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New("invalid apply arguments")
	}
	if strings.TrimSpace(*planPath) == "" || strings.TrimSpace(*confirmedHash) == "" {
		return errors.New("--plan-file and --confirm-plan-hash are required")
	}
	plan, err := readRestorePlan(*planPath)
	if err != nil {
		return err
	}
	if *confirmedHash != plan.PlanHash {
		return tombstones.ErrPlanConfirmationRequired
	}
	configuredBackup := strings.TrimSpace(getenv("GHIF_RESTORE_BACKUP_ID"))
	if configuredBackup == "" || configuredBackup != plan.BackupID {
		return errors.New("restore plan backup_id must match the required GHIF_RESTORE_BACKUP_ID")
	}
	reconciliationRequired, parseErr := strconv.ParseBool(strings.TrimSpace(getenv("GHIF_RESTORE_RECONCILIATION_REQUIRED")))
	if parseErr != nil || !reconciliationRequired {
		return errors.New("GHIF_RESTORE_RECONCILIATION_REQUIRED=true is required while applying a restore plan")
	}
	registerPath := strings.TrimSpace(getenv("GHIF_RESTORE_TOMBSTONE_REGISTER_PATH"))
	if registerPath == "" || !filepath.IsAbs(registerPath) {
		return errors.New("GHIF_RESTORE_TOMBSTONE_REGISTER_PATH must be an absolute path to the independent source register")
	}
	publicKey, err := restorePublicKey(getenv)
	if err != nil {
		return err
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		return fmt.Errorf("verify external register: %w", err)
	}
	if plan.CheckpointSequence > uint64(len(events)) {
		return errors.New("restore plan checkpoint exceeds the verified register head")
	}
	checkpoint := tombstones.RestoreCheckpoint{
		BackupID: plan.BackupID, Sequence: plan.CheckpointSequence,
		SourceKeyFingerprint: plan.SourceKeyFingerprint,
	}
	if plan.CheckpointSequence > 0 {
		checkpoint.EventHash = events[plan.CheckpointSequence-1].EventHash
	}
	receiptPath := strings.TrimSpace(getenv("GHIF_TOMBSTONE_RECEIPT_PATH"))
	if receiptPath == "" || !filepath.IsAbs(receiptPath) ||
		filepath.Clean(receiptPath) == filepath.Clean(registerPath) ||
		filepath.Clean(receiptPath) == filepath.Clean(*planPath) {
		return errors.New("GHIF_TOMBSTONE_RECEIPT_PATH must be an absolute path separate from the plan and source register")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	pool, store, identifierKey, cleanup, err := openRestoreRuntime(ctx, getenv)
	if err != nil {
		return err
	}
	defer cleanup()
	target, snapshot, err := restoretarget.New(ctx, pool, store, identifierKey, plan, events)
	if err != nil {
		return fmt.Errorf("initialize PostgreSQL/MinIO restore target: %w", err)
	}
	receipt, err := tombstones.ApplyReadOnlyPlan(ctx, plan, events, publicKey, checkpoint, snapshot,
		target, receiptPath, identifierKey, *confirmedHash, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("apply verified restore plan: %w", err)
	}
	receipt, err = tombstones.VerifyRestoreReceipt(registerPath, receiptPath, publicKey, identifierKey, plan.BackupID)
	if err != nil {
		return fmt.Errorf("verify receipt coverage of current register head: %w", err)
	}
	summary := applyCommandSummary{
		ReceiptSequence: receipt.Sequence, AppliedThrough: receipt.AppliedThrough,
		PlanHash: receipt.PlanHash, Summary: receipt.Summary,
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(summary); err != nil {
		return errors.New("restore apply summary could not be written")
	}
	return nil
}

func runVerifyRestore(args []string, getenv environment, output io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: ghif-tombstones verify-restore")
	}
	backupID := strings.TrimSpace(getenv("GHIF_RESTORE_BACKUP_ID"))
	registerPath := strings.TrimSpace(getenv("GHIF_RESTORE_TOMBSTONE_REGISTER_PATH"))
	receiptPath := strings.TrimSpace(getenv("GHIF_TOMBSTONE_RECEIPT_PATH"))
	if backupID == "" || registerPath == "" || !filepath.IsAbs(registerPath) ||
		receiptPath == "" || !filepath.IsAbs(receiptPath) ||
		filepath.Clean(registerPath) == filepath.Clean(receiptPath) {
		return errors.New("verify-restore requires a backup ID and distinct absolute source-register and receipt paths")
	}
	publicKey, err := restorePublicKey(getenv)
	if err != nil {
		return err
	}
	identifierKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(getenv("GHIF_RESTORE_IDENTIFIER_HMAC_KEY")))
	if err != nil || len(identifierKey) < 32 {
		return errors.New("GHIF_RESTORE_IDENTIFIER_HMAC_KEY must be base64-encoded HMAC key bytes of at least 32 bytes")
	}
	receipt, err := tombstones.VerifyRestoreReceipt(registerPath, receiptPath, publicKey, identifierKey, backupID)
	if err != nil {
		return fmt.Errorf("verify restore receipt against current register head: %w", err)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(restoreVerificationSummary{
		Verified: true, ReceiptSequence: receipt.Sequence, AppliedThrough: receipt.AppliedThrough,
		PlanHash: receipt.PlanHash, BackupID: receipt.BackupID,
	}); err != nil {
		return errors.New("restore verification summary could not be written")
	}
	return nil
}

func readRestorePlan(path string) (tombstones.ReadOnlyPlan, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan must be an existing regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan could not be opened")
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRestorePlanBytes+1))
	if err != nil || len(data) > maxRestorePlanBytes {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan exceeds the 16 MiB limit or could not be read")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var plan tombstones.ReadOnlyPlan
	if err = decoder.Decode(&plan); err != nil {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan JSON is invalid")
	}
	var trailing any
	if err = decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan must contain exactly one JSON document")
	}
	if plan.Version != 1 || plan.BackupID == "" || plan.EvaluatedAt.IsZero() ||
		plan.Actions == nil || plan.Conflicts == nil || plan.PlanHash == "" {
		return tombstones.ReadOnlyPlan{}, errors.New("restore plan is missing required versioned fields")
	}
	return plan, nil
}

func writeRestoreSnapshot(output io.Writer, snapshot tombstones.RestoreSnapshot) error {
	sequence := snapshot.RegisterSequence
	hash := snapshot.RegisterHash
	input := restoreSnapshotInput{
		BackupID: snapshot.BackupID, RegisterSequence: &sequence, RegisterHash: &hash,
		Accounts:   make([]restoreSnapshotAccount, 0, len(snapshot.Accounts)),
		Recordings: make([]restoreSnapshotRecording, 0, len(snapshot.Recordings)),
	}
	for _, account := range snapshot.Accounts {
		input.Accounts = append(input.Accounts, restoreSnapshotAccount{Ref: account.Ref})
	}
	for _, recording := range snapshot.Recordings {
		objectPresent, resultRows, providerReferences := recording.ObjectPresent, recording.ResultRows, recording.ProviderReferences
		mapped := restoreSnapshotRecording{
			Ref: recording.Ref, AccountRef: recording.AccountRef,
			ObjectPresent: &objectPresent, ResultRows: &resultRows, ProviderReferences: &providerReferences,
			Holds: make([]restoreSnapshotHold, 0, len(recording.Holds)),
		}
		for _, hold := range recording.Holds {
			mapped.Holds = append(mapped.Holds, restoreSnapshotHold{
				Ref: hold.Ref, ReasonCode: hold.ReasonCode, ReferenceHash: hold.ReferenceHash,
				ActorRole: hold.ActorRole, ExpiresAt: hold.ExpiresAt, ReleasedAt: hold.ReleasedAt,
				ReleasedBy: hold.ReleasedBy, ReleaseReasonCode: hold.ReleaseReasonCode,
			})
		}
		input.Recordings = append(input.Recordings, mapped)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(input); err != nil {
		return errors.New("restore snapshot could not be written")
	}
	return nil
}

func restoreRegisterPath(getenv environment) string {
	path := strings.TrimSpace(getenv("GHIF_RESTORE_TOMBSTONE_REGISTER_PATH"))
	if path == "" {
		path = strings.TrimSpace(getenv("GHIF_TOMBSTONE_REGISTER_PATH"))
	}
	return path
}

func restorePublicKey(getenv environment) (ed25519.PublicKey, error) {
	encoded := strings.TrimSpace(getenv("GHIF_TOMBSTONE_PUBLIC_KEY"))
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("GHIF_TOMBSTONE_PUBLIC_KEY must be a base64-encoded Ed25519 public key")
	}
	return ed25519.PublicKey(key), nil
}

func openRestoreRuntime(ctx context.Context, getenv environment) (*pgxpool.Pool, *objectstore.MinIO, []byte, func(), error) {
	databaseURL := strings.TrimSpace(getenv("GHIF_DATABASE_URL"))
	if databaseURL == "" {
		return nil, nil, nil, nil, errors.New("GHIF_DATABASE_URL is required")
	}
	identifierKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(getenv("GHIF_RESTORE_IDENTIFIER_HMAC_KEY")))
	if err != nil || len(identifierKey) < 32 {
		return nil, nil, nil, nil, errors.New("GHIF_RESTORE_IDENTIFIER_HMAC_KEY must be base64-encoded HMAC key bytes of at least 32 bytes")
	}
	useSSL := false
	if raw := strings.TrimSpace(getenv("GHIF_S3_USE_SSL")); raw != "" {
		useSSL, err = strconv.ParseBool(raw)
		if err != nil {
			return nil, nil, nil, nil, errors.New("GHIF_S3_USE_SSL must be a boolean")
		}
	}
	region := strings.TrimSpace(getenv("GHIF_S3_REGION"))
	if region == "" {
		region = "us-east-1"
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, nil, nil, nil, errors.New("database connection could not be configured")
	}
	cleanupPool := func() { pool.Close() }
	if err = pool.Ping(ctx); err != nil {
		cleanupPool()
		return nil, nil, nil, nil, errors.New("restored PostgreSQL database is unavailable")
	}
	store, err := objectstore.NewMinIOExistingBucket(ctx, objectstore.MinIOConfig{
		Endpoint:  strings.TrimSpace(getenv("GHIF_S3_ENDPOINT")),
		AccessKey: strings.TrimSpace(getenv("GHIF_S3_ACCESS_KEY")),
		SecretKey: strings.TrimSpace(getenv("GHIF_S3_SECRET_KEY")),
		Bucket:    strings.TrimSpace(getenv("GHIF_S3_BUCKET")),
		Region:    region, UseSSL: useSSL,
	})
	if err != nil {
		cleanupPool()
		return nil, nil, nil, nil, fmt.Errorf("open existing restore object bucket: %w", err)
	}
	cleanup := func() { pool.Close() }
	return pool, store, identifierKey, cleanup, nil
}
