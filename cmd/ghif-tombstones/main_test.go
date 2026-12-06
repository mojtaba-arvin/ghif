package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func TestPublicKeyCommandPrintsOnlyDerivedPublicKey(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY": base64.StdEncoding.EncodeToString(privateKey),
	}
	var output bytes.Buffer
	if err = run([]string{"public-key"}, func(key string) string { return env[key] }, &output); err != nil {
		t.Fatal(err)
	}
	expected := base64.StdEncoding.EncodeToString(publicKey)
	if strings.TrimSpace(output.String()) != expected {
		t.Fatalf("public-key command returned unexpected output")
	}
	if bytes.Contains(output.Bytes(), privateKey) {
		t.Fatal("public-key command exposed signing private key bytes")
	}
}

func TestVerifyCommandReportsOnlyAggregateMetadata(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "register.jsonl")
	event := tombstones.Event{
		EventID:    strings.Repeat("1", 64),
		EventType:  "account_deleted",
		AccountRef: strings.Repeat("a", 64),
	}
	if _, err = tombstones.Append(path, event, privateKey); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH": path,
		"GHIF_TOMBSTONE_PUBLIC_KEY":    base64.StdEncoding.EncodeToString(publicKey),
	}
	var output bytes.Buffer
	if err = run([]string{"verify"}, func(key string) string { return env[key] }, &output); err != nil {
		t.Fatal(err)
	}

	var summary verificationSummary
	if err = json.Unmarshal(output.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if !summary.Verified || summary.Sequence != 1 || summary.Events != 1 || summary.ByType["account_deleted"] != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if bytes.Contains(output.Bytes(), []byte("opaque-account")) {
		t.Fatal("verification output must not disclose opaque identifiers")
	}
}

func TestVerifyCommandFailsClosedForMissingSource(t *testing.T) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "missing.jsonl")
	env := map[string]string{
		"GHIF_TOMBSTONE_REGISTER_PATH": path,
		"GHIF_TOMBSTONE_PUBLIC_KEY":    base64.StdEncoding.EncodeToString(publicKey),
	}
	var output bytes.Buffer
	if err = run([]string{"verify"}, func(key string) string { return env[key] }, &output); err == nil {
		t.Fatal("missing register must fail closed")
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("verification must not create missing source: %v", statErr)
	}
	if output.Len() != 0 {
		t.Fatal("failed verification must not emit a success summary")
	}
}

func TestVerifyReceiptsCommandReportsAggregateMetadataOnly(t *testing.T) {
	_, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identifierKey := bytes.Repeat([]byte{0x42}, 32)
	receiptPrivateKey, err := tombstones.DeriveReceiptSigningKey(identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	receipt := tombstones.ReconciliationReceipt{
		Version:              1,
		BackupID:             "backup-2026-12-06",
		CheckpointSequence:   2,
		CheckpointHash:       strings.Repeat("a", 64),
		EventFrom:            3,
		EventThrough:         4,
		RegisterHeadHash:     strings.Repeat("b", 64),
		SourceKeyFingerprint: strings.Repeat("c", 64),
		PlanID:               "restore-" + strings.Repeat("d", 24),
		PlanHash:             strings.Repeat("e", 64),
		AppliedThrough:       4,
		Summary:              tombstones.ReceiptSummary{Applied: 2},
		Outcomes: []tombstones.ReceiptOutcome{
			{Sequence: 3, EventID: strings.Repeat("1", 64), Operation: "fence_account", Result: "applied"},
			{Sequence: 4, EventID: strings.Repeat("2", 64), Operation: "cleanup_recording", Result: "applied"},
		},
	}
	if _, err = tombstones.AppendReceipt(path, receipt, receiptPrivateKey); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"GHIF_TOMBSTONE_RECEIPT_PATH": path,
		"GHIF_RESTORE_IDENTIFIER_HMAC_KEY": base64.StdEncoding.EncodeToString(identifierKey),
	}
	var output bytes.Buffer
	if err = run([]string{"verify-receipts"}, func(key string) string { return env[key] }, &output); err != nil {
		t.Fatal(err)
	}
	var summary receiptVerificationSummary
	if err = json.Unmarshal(output.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if !summary.Verified || summary.Receipts != 1 || summary.LatestSequence != 1 ||
		summary.LatestPlanHash != receipt.PlanHash || summary.LatestBackupID != receipt.BackupID ||
		summary.AppliedThrough != 4 {
		t.Fatalf("unexpected receipt verification summary: %+v", summary)
	}
	for _, forbidden := range []string{"recording_id", "user_id", "object_key", "transcript"} {
		if strings.Contains(output.String(), forbidden) {
			t.Fatalf("verification output disclosed forbidden field %q", forbidden)
		}
	}
}

func TestVerifyReceiptsCommandFailsClosedForMissingSource(t *testing.T) {
	identifierKey := bytes.Repeat([]byte{0x24}, 32)
	var err error
	path := filepath.Join(t.TempDir(), "missing-receipts.jsonl")
	env := map[string]string{
		"GHIF_TOMBSTONE_RECEIPT_PATH": path,
		"GHIF_RESTORE_IDENTIFIER_HMAC_KEY": base64.StdEncoding.EncodeToString(identifierKey),
	}
	var output bytes.Buffer
	if err = run([]string{"verify-receipts"}, func(key string) string { return env[key] }, &output); err == nil {
		t.Fatal("missing receipt log must fail closed")
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("receipt verification must not create missing source: %v", statErr)
	}
	if output.Len() != 0 {
		t.Fatal("failed receipt verification must not emit a success summary")
	}
}
