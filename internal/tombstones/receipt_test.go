package tombstones

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleReceiptIntent() ReconciliationReceipt {
	return ReconciliationReceipt{
		Version:              reconciliationReceiptVersion,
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
		Summary:              ReceiptSummary{Applied: 1, Preserved: 1, RetentionExceptions: 1},
		Outcomes: []ReceiptOutcome{
			{Sequence: 3, EventID: strings.Repeat("1", 64), Operation: "fence_account", Result: "applied"},
			{Sequence: 4, EventID: strings.Repeat("2", 64), Operation: "cleanup_recording", Result: "preserved", ReasonCode: "ACTIVE_HOLD"},
		},
	}
}

func TestAppendReceiptAndVerifySignedContentFreeChain(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	receipt, err := AppendReceipt(path, sampleReceiptIntent(), privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Sequence != 1 || receipt.ReceiptHash == "" || receipt.Signature == "" {
		t.Fatalf("receipt was not signed and sequenced: %+v", receipt)
	}
	verified, err := VerifyReceipts(path, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(verified) != 1 || verified[0].PlanHash != receipt.PlanHash {
		t.Fatalf("unexpected verified receipt chain: %+v", verified)
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"user_id", "recording_id", "object_key", "transcript", "provider_request_id", "account_ref"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("receipt contains forbidden field %q", forbidden)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("receipt log permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestAppendReceiptIsIdempotentByPlanHash(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	intent := sampleReceiptIntent()
	first, err := AppendReceipt(path, intent, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	second, err := AppendReceipt(path, intent, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if first.Sequence != second.Sequence || first.ReceiptHash != second.ReceiptHash {
		t.Fatalf("idempotent append returned different receipt")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(content), "\n") != 1 {
		t.Fatalf("duplicate receipt appended: %s", content)
	}
}

func TestAppendReceiptRejectsDifferentIntentForSamePlanHash(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	if _, err = AppendReceipt(path, sampleReceiptIntent(), privateKey); err != nil {
		t.Fatal(err)
	}
	conflict := sampleReceiptIntent()
	conflict.Outcomes[0].Result = "preserved"
	conflict.Outcomes[0].ReasonCode = "ACTIVE_HOLD"
	conflict.Summary.Applied = 0
	conflict.Summary.Preserved = 2
	if _, err = AppendReceipt(path, conflict, privateKey); err == nil {
		t.Fatal("same plan hash with different outcomes must be rejected")
	}
}

func TestAppendReceiptRejectsBlockedOrIncompleteApply(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blocked := sampleReceiptIntent()
	blocked.Outcomes[1].Result = "blocked"
	blocked.Outcomes[1].ReasonCode = "OBJECT_DELETE_FAILED"
	blocked.Summary.Preserved = 0
	blocked.Summary.Blocked = 1
	if _, err = AppendReceipt(filepath.Join(t.TempDir(), "blocked.jsonl"), blocked, privateKey); err == nil {
		t.Fatal("blocked apply must not produce a reconciliation receipt")
	}
	incomplete := sampleReceiptIntent()
	incomplete.AppliedThrough = 3
	if _, err = AppendReceipt(filepath.Join(t.TempDir(), "incomplete.jsonl"), incomplete, privateKey); err == nil {
		t.Fatal("partial event range must not produce a reconciliation receipt")
	}
}

func TestVerifyReceiptsRejectsTamperedHashAndWrongKey(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	if _, err = AppendReceipt(path, sampleReceiptIntent(), privateKey); err != nil {
		t.Fatal(err)
	}
	wrongPublicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = VerifyReceipts(path, wrongPublicKey); err == nil {
		t.Fatal("wrong public key must fail verification")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(content), "ACTIVE_HOLD", "OTHER_HOLD", 1)
	if tampered == string(content) {
		t.Fatal("fixture missing expected reason code")
	}
	if err = os.WriteFile(path, []byte(tampered), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = VerifyReceipts(path, publicKey); err == nil {
		t.Fatal("tampered receipt must fail verification")
	}
}

func TestVerifyReceiptsRejectsSymlinkAndDoesNotCreateMissingFile(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "target.jsonl")
	if _, err = AppendReceipt(target, sampleReceiptIntent(), privateKey); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.jsonl")
	if err = os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err = VerifyReceipts(link, publicKey); err == nil {
		t.Fatal("symlink receipt path must be rejected")
	}
	missing := filepath.Join(dir, "missing.jsonl")
	if _, err = VerifyReceipts(missing, publicKey); err == nil {
		t.Fatal("missing receipt path must fail closed")
	}
	if _, err = os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("verification created missing path: %v", err)
	}
}

func TestReceiptChainLinksMultiplePlans(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	first, err := AppendReceipt(path, sampleReceiptIntent(), privateKey)
	if err != nil {
		t.Fatal(err)
	}
	secondIntent := sampleReceiptIntent()
	secondIntent.BackupID = "backup-2026-12-07"
	secondIntent.PlanID = "restore-" + strings.Repeat("f", 24)
	secondIntent.PlanHash = strings.Repeat("9", 64)
	secondIntent.Outcomes[0].EventID = strings.Repeat("3", 64)
	secondIntent.Outcomes[1].EventID = strings.Repeat("4", 64)
	second, err := AppendReceipt(path, secondIntent, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if second.Sequence != 2 || second.PreviousHash != first.ReceiptHash {
		t.Fatalf("receipt chain did not link")
	}
	verified, err := VerifyReceipts(path, publicKey)
	if err != nil || len(verified) != 2 {
		t.Fatalf("verify receipt chain: %v, count=%d", err, len(verified))
	}
}

func TestDeriveReceiptSigningKeyUsesDomainSeparatedIdentifierSecret(t *testing.T) {
	identifierKey := bytes.Repeat([]byte{0x5a}, 32)
	first, err := DeriveReceiptSigningKey(identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	second, err := DeriveReceiptSigningKey(identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("same identifier key must derive the same restore receipt key")
	}
	other, err := DeriveReceiptSigningKey(bytes.Repeat([]byte{0x6b}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, other) {
		t.Fatal("different identifier keys must derive different receipt keys")
	}
	if _, err := DeriveReceiptSigningKey([]byte("short")); err == nil {
		t.Fatal("short identifier key must be rejected")
	}
}
