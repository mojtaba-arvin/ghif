package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/retentionholds"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

type environment func(string) string

type verificationSummary struct {
	Verified bool           `json:"verified"`
	Sequence uint64         `json:"latest_sequence"`
	Events   int            `json:"verified_events"`
	ByType   map[string]int `json:"events_by_type"`
}

type receiptVerificationSummary struct {
	Verified       bool   `json:"verified"`
	Receipts       int    `json:"verified_receipts"`
	LatestSequence uint64 `json:"latest_receipt_sequence"`
	LatestPlanHash string `json:"latest_plan_hash,omitempty"`
	LatestBackupID string `json:"latest_backup_id,omitempty"`
	AppliedThrough uint64 `json:"applied_through_sequence,omitempty"`
}

type commandResult struct {
	Result string `json:"result"`
}

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ghif tombstone operation failed:", err)
		os.Exit(1)
	}
}

func run(args []string, getenv environment, output io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: ghif-tombstones verify | verify-receipts | verify-restore | snapshot | plan | apply | public-key | hold-create | hold-release")
	}
	switch args[0] {
	case "snapshot":
		return runSnapshot(args[1:], getenv, output)
	case "plan":
		return runPlan(args[1:], getenv, output)
	case "apply":
		return runApply(args[1:], getenv, output)
	case "verify-restore":
		return runVerifyRestore(args[1:], getenv, output)
	case "verify":
		return runVerify(args[1:], getenv, output)
	case "verify-receipts":
		return runVerifyReceipts(args[1:], getenv, output)
	case "public-key":
		return runPublicKey(args[1:], getenv, output)
	case "hold-create":
		return runHoldCreate(args[1:], getenv, output)
	case "hold-release":
		return runHoldRelease(args[1:], getenv, output)
	default:
		return errors.New("usage: ghif-tombstones verify | verify-receipts | verify-restore | snapshot | plan | apply | public-key | hold-create | hold-release")
	}
}

func runPublicKey(args []string, getenv environment, output io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: ghif-tombstones public-key")
	}
	privateBytes, err := base64.StdEncoding.DecodeString(getenv("GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY"))
	if err != nil || (len(privateBytes) != ed25519.SeedSize && len(privateBytes) != ed25519.PrivateKeySize) {
		return errors.New("GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY must be a base64 Ed25519 seed or private key")
	}
	privateKey := ed25519.NewKeyFromSeed(privateBytes[:ed25519.SeedSize])
	if len(privateBytes) == ed25519.PrivateKeySize && !ed25519.PrivateKey(privateBytes).Equal(privateKey) {
		return errors.New("GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY is inconsistent")
	}
	_, err = fmt.Fprintln(output, base64.StdEncoding.EncodeToString(privateKey.Public().(ed25519.PublicKey)))
	return err
}

func runVerify(args []string, getenv environment, output io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: ghif-tombstones verify")
	}
	path := getenv("GHIF_TOMBSTONE_REGISTER_PATH")
	if path == "" {
		return errors.New("GHIF_TOMBSTONE_REGISTER_PATH is required")
	}
	encodedKey := getenv("GHIF_TOMBSTONE_PUBLIC_KEY")
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("GHIF_TOMBSTONE_PUBLIC_KEY must be base64-encoded Ed25519 public key bytes")
	}
	events, err := tombstones.Verify(path, ed25519.PublicKey(key))
	if err != nil {
		return fmt.Errorf("verify external register: %w", err)
	}
	counts := make(map[string]int)
	for _, event := range events {
		counts[event.EventType]++
	}
	summary := verificationSummary{Verified: true, Events: len(events), ByType: counts}
	if len(events) > 0 {
		summary.Sequence = events[len(events)-1].Sequence
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(summary); err != nil {
		return fmt.Errorf("write verification summary: %w", err)
	}
	return nil
}

func runVerifyReceipts(args []string, getenv environment, output io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: ghif-tombstones verify-receipts")
	}
	path := getenv("GHIF_TOMBSTONE_RECEIPT_PATH")
	if path == "" {
		return errors.New("GHIF_TOMBSTONE_RECEIPT_PATH is required")
	}
	identifierKey, err := base64.StdEncoding.DecodeString(getenv("GHIF_RESTORE_IDENTIFIER_HMAC_KEY"))
	if err != nil || len(identifierKey) < 32 {
		return errors.New("GHIF_RESTORE_IDENTIFIER_HMAC_KEY must be base64-encoded HMAC key bytes of at least 32 bytes")
	}
	receiptPrivateKey, err := tombstones.DeriveReceiptSigningKey(identifierKey)
	if err != nil {
		return fmt.Errorf("derive receipt verification key: %w", err)
	}
	receipts, err := tombstones.VerifyReceipts(path, receiptPrivateKey.Public().(ed25519.PublicKey))
	if err != nil {
		return fmt.Errorf("verify reconciliation receipts: %w", err)
	}
	summary := receiptVerificationSummary{Verified: true, Receipts: len(receipts)}
	if len(receipts) > 0 {
		latest := receipts[len(receipts)-1]
		summary.LatestSequence = latest.Sequence
		summary.LatestPlanHash = latest.PlanHash
		summary.LatestBackupID = latest.BackupID
		summary.AppliedThrough = latest.AppliedThrough
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(summary); err != nil {
		return fmt.Errorf("write receipt verification summary: %w", err)
	}
	return nil
}

func runHoldCreate(args []string, getenv environment, output io.Writer) error {
	flags := flag.NewFlagSet("hold-create", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	recordingID := flags.String("recording-id", "", "recording UUID")
	holdID := flags.String("hold-id", "", "new retention hold UUID")
	reasonCode := flags.String("reason-code", "", "legal_hold, regulatory_retention or investigation")
	referenceHash := flags.String("reference-hash", "", "lowercase SHA-256 of the external case reference")
	createdBy := flags.String("created-by", "", "operator role")
	expiresAt := flags.String("expires-at", "", "optional RFC3339 expiry")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New("invalid hold-create arguments")
	}
	var expiry *time.Time
	if *expiresAt != "" {
		value, err := time.Parse(time.RFC3339, *expiresAt)
		if err != nil {
			return errors.New("--expires-at must be RFC3339 with an explicit timezone")
		}
		expiry = &value
	}
	service, cleanup, err := loadService(getenv)
	if err != nil {
		return err
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = service.Create(ctx, retentionholds.CreateRequest{
		HoldID: *holdID, RecordingID: *recordingID, ReasonCode: *reasonCode,
		ReferenceHash: *referenceHash, CreatedBy: *createdBy, ExpiresAt: expiry,
	}); err != nil {
		return err
	}
	return writeResult(output, "hold_applied")
}

func runHoldRelease(args []string, getenv environment, output io.Writer) error {
	flags := flag.NewFlagSet("hold-release", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	holdID := flags.String("hold-id", "", "retention hold UUID")
	releasedBy := flags.String("released-by", "", "operator role")
	reasonCode := flags.String("release-reason-code", "", "hold_lifted, expiry_confirmed, superseded or other")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New("invalid hold-release arguments")
	}
	service, cleanup, err := loadService(getenv)
	if err != nil {
		return err
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = service.Release(ctx, retentionholds.ReleaseRequest{
		HoldID: *holdID, ReleasedBy: *releasedBy, ReleaseReasonCode: *reasonCode,
	}); err != nil {
		return err
	}
	return writeResult(output, "hold_released")
}

func loadService(getenv environment) (*retentionholds.Service, func(), error) {
	databaseURL := strings.TrimSpace(getenv("GHIF_DATABASE_URL"))
	if databaseURL == "" {
		return nil, nil, errors.New("GHIF_DATABASE_URL is required")
	}
	path := strings.TrimSpace(getenv("GHIF_TOMBSTONE_REGISTER_PATH"))
	if path == "" {
		return nil, nil, errors.New("GHIF_TOMBSTONE_REGISTER_PATH is required")
	}
	privateBytes, err := base64.StdEncoding.DecodeString(getenv("GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY"))
	if err != nil || (len(privateBytes) != ed25519.SeedSize && len(privateBytes) != ed25519.PrivateKeySize) {
		return nil, nil, errors.New("GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY must be a base64 Ed25519 seed or private key")
	}
	identifierKey, err := base64.StdEncoding.DecodeString(getenv("GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY"))
	if err != nil || len(identifierKey) < 32 {
		return nil, nil, errors.New("GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY must be base64-encoded and at least 32 bytes")
	}
	writer, err := tombstones.NewWriter(path, privateBytes, identifierKey)
	if err != nil {
		return nil, nil, errors.New("tombstone writer configuration is invalid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		cancel()
		return nil, nil, errors.New("database connection could not be configured")
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		cancel()
		return nil, nil, errors.New("database is unavailable")
	}
	service, err := retentionholds.New(pool, writer)
	if err != nil {
		pool.Close()
		cancel()
		return nil, nil, err
	}
	cleanup := func() {
		pool.Close()
		cancel()
	}
	return service, cleanup, nil
}

func writeResult(output io.Writer, result string) error {
	if err := json.NewEncoder(output).Encode(commandResult{Result: result}); err != nil {
		return errors.New("command result could not be written")
	}
	return nil
}
