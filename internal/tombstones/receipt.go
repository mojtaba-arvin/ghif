package tombstones

import (
	"bufio"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"syscall"
	"time"
)

const reconciliationReceiptVersion = 1

var ErrInvalidReceipt = errors.New("restore reconciliation receipt log is invalid")

const receiptSigningKeyContext = "ghif:restore-reconciliation:receipt-signing:ed25519:v1"

// DeriveReceiptSigningKey creates a domain-separated, restore-only Ed25519
// receipt key from the operator-managed identifier HMAC key. The tombstone
// register private key never enters the restore environment.
func DeriveReceiptSigningKey(identifierKey []byte) (ed25519.PrivateKey, error) {
	if len(identifierKey) < 32 {
		return nil, ErrInvalidReceipt
	}
	mac := hmac.New(sha256.New, identifierKey)
	_, _ = mac.Write([]byte(receiptSigningKeyContext))
	return ed25519.NewKeyFromSeed(mac.Sum(nil)), nil
}

type ReceiptOutcome struct {
	Sequence   uint64 `json:"sequence"`
	EventID    string `json:"event_id"`
	Operation  string `json:"operation"`
	Result     string `json:"result"`
	ReasonCode string `json:"reason_code,omitempty"`
}

type ReceiptSummary struct {
	Applied                   int `json:"applied"`
	AlreadyApplied            int `json:"already_applied"`
	Preserved                 int `json:"preserved"`
	Blocked                   int `json:"blocked"`
	ProviderReferencesPending int `json:"provider_references_pending"`
	RetentionExceptions       int `json:"retention_exceptions"`
}

// ReconciliationReceipt contains only opaque event IDs, hashes and aggregate
// outcomes. It is stored in a separate append-only log, never in the event log.
type ReconciliationReceipt struct {
	Version              int              `json:"version"`
	ReceiptID            string           `json:"receipt_id"`
	Sequence             uint64           `json:"sequence"`
	PreviousHash         string           `json:"previous_hash,omitempty"`
	ReceiptHash          string           `json:"receipt_hash"`
	Signature            string           `json:"signature"`
	BackupID             string           `json:"backup_id"`
	CheckpointSequence   uint64           `json:"checkpoint_sequence"`
	CheckpointHash       string           `json:"checkpoint_hash,omitempty"`
	EventFrom            uint64           `json:"event_from_sequence"`
	EventThrough         uint64           `json:"event_through_sequence"`
	RegisterHeadHash     string           `json:"register_head_hash,omitempty"`
	SourceKeyFingerprint string           `json:"source_key_fingerprint"`
	PlanID               string           `json:"plan_id"`
	PlanHash             string           `json:"plan_hash"`
	AppliedThrough       uint64           `json:"applied_through_sequence"`
	AppliedAt            time.Time        `json:"applied_at"`
	Summary              ReceiptSummary   `json:"summary"`
	Outcomes             []ReceiptOutcome `json:"outcomes"`
}

type unsignedReceipt struct {
	Version              int              `json:"version"`
	ReceiptID            string           `json:"receipt_id"`
	Sequence             uint64           `json:"sequence"`
	PreviousHash         string           `json:"previous_hash,omitempty"`
	BackupID             string           `json:"backup_id"`
	CheckpointSequence   uint64           `json:"checkpoint_sequence"`
	CheckpointHash       string           `json:"checkpoint_hash,omitempty"`
	EventFrom            uint64           `json:"event_from_sequence"`
	EventThrough         uint64           `json:"event_through_sequence"`
	RegisterHeadHash     string           `json:"register_head_hash,omitempty"`
	SourceKeyFingerprint string           `json:"source_key_fingerprint"`
	PlanID               string           `json:"plan_id"`
	PlanHash             string           `json:"plan_hash"`
	AppliedThrough       uint64           `json:"applied_through_sequence"`
	AppliedAt            time.Time        `json:"applied_at"`
	Summary              ReceiptSummary   `json:"summary"`
	Outcomes             []ReceiptOutcome `json:"outcomes"`
}

func toUnsignedReceipt(receipt ReconciliationReceipt) unsignedReceipt {
	return unsignedReceipt{
		Version: receipt.Version, ReceiptID: receipt.ReceiptID, Sequence: receipt.Sequence,
		PreviousHash: receipt.PreviousHash, BackupID: receipt.BackupID,
		CheckpointSequence: receipt.CheckpointSequence, CheckpointHash: receipt.CheckpointHash,
		EventFrom: receipt.EventFrom, EventThrough: receipt.EventThrough,
		RegisterHeadHash: receipt.RegisterHeadHash, SourceKeyFingerprint: receipt.SourceKeyFingerprint,
		PlanID: receipt.PlanID, PlanHash: receipt.PlanHash, AppliedThrough: receipt.AppliedThrough,
		AppliedAt: receipt.AppliedAt, Summary: receipt.Summary, Outcomes: receipt.Outcomes,
	}
}

func receiptIDForPlanHash(planHash string) string {
	sum := sha256.Sum256([]byte("ghif-restore-reconciliation-receipt-v1:" + planHash))
	return hex.EncodeToString(sum[:16])
}

func validRestorePlanID(value string) bool {
	if !strings.HasPrefix(value, "restore-") || len(value) != len("restore-")+24 {
		return false
	}
	decoded, err := hex.DecodeString(strings.TrimPrefix(value, "restore-"))
	return err == nil && len(decoded) == 12
}

func validReceiptOperation(value string) bool {
	switch value {
	case "fence_account", "cleanup_recording", "restore_hold", "release_hold", "preserve_held_recording":
		return true
	default:
		return false
	}
}

func validReceiptResult(value string) bool {
	switch value {
	case "applied", "already_applied", "preserved":
		return true
	default:
		return false
	}
}

func validReceiptReasonCode(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 96 {
		return false
	}
	for _, char := range value {
		if (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' {
			return false
		}
	}
	return true
}

func validateReceiptContent(receipt ReconciliationReceipt) error {
	if receipt.Version != reconciliationReceiptVersion {
		return errors.New("unsupported receipt version")
	}
	if receipt.ReceiptID != receiptIDForPlanHash(receipt.PlanHash) {
		return errors.New("receipt ID does not match plan hash")
	}
	if !validBackupID(receipt.BackupID) {
		return errors.New("invalid backup ID")
	}
	if !validRestorePlanID(receipt.PlanID) {
		return errors.New("invalid restore plan ID")
	}
	if !validReferenceHash(receipt.PlanHash) || !validReferenceHash(receipt.SourceKeyFingerprint) {
		return errors.New("invalid plan hash or source key fingerprint")
	}
	if receipt.EventFrom != receipt.CheckpointSequence+1 || receipt.EventThrough < receipt.CheckpointSequence ||
		receipt.AppliedThrough != receipt.EventThrough {
		return errors.New("receipt does not cover the complete checkpoint-to-head event range")
	}
	if receipt.CheckpointSequence == 0 {
		if receipt.CheckpointHash != "" {
			return errors.New("zero checkpoint sequence must not have a checkpoint hash")
		}
	} else if !validReferenceHash(receipt.CheckpointHash) {
		return errors.New("invalid checkpoint hash")
	}
	if receipt.EventThrough == 0 {
		if receipt.RegisterHeadHash != "" {
			return errors.New("empty register head must not have a head hash")
		}
	} else if !validReferenceHash(receipt.RegisterHeadHash) {
		return errors.New("invalid register head hash")
	}
	if receipt.Summary.Blocked != 0 || receipt.Summary.ProviderReferencesPending < 0 ||
		receipt.Summary.RetentionExceptions < 0 || receipt.Summary.Applied < 0 ||
		receipt.Summary.AlreadyApplied < 0 || receipt.Summary.Preserved < 0 {
		return errors.New("invalid receipt summary counts")
	}
	if receipt.Summary.Applied+receipt.Summary.AlreadyApplied+receipt.Summary.Preserved != len(receipt.Outcomes) {
		return errors.New("receipt summary does not match event outcomes")
	}
	var previousSequence uint64
	for _, outcome := range receipt.Outcomes {
		if !validReferenceHash(outcome.EventID) {
			return errors.New("invalid opaque event ID")
		}
		if !validReceiptOperation(outcome.Operation) {
			return errors.New("unsupported receipt operation")
		}
		if !validReceiptResult(outcome.Result) || !validReceiptReasonCode(outcome.ReasonCode) {
			return errors.New("invalid receipt result or reason code")
		}
		if outcome.Sequence <= receipt.CheckpointSequence || outcome.Sequence > receipt.EventThrough ||
			outcome.Sequence <= previousSequence {
			return errors.New("event outcomes are outside the replay range or not strictly ordered")
		}
		if outcome.Result == "preserved" && outcome.ReasonCode == "" {
			return errors.New("preserved outcome requires a reason code")
		}
		previousSequence = outcome.Sequence
	}
	if receipt.EventThrough == receipt.CheckpointSequence && len(receipt.Outcomes) != 0 {
		return errors.New("empty replay range must not contain outcomes")
	}
	return nil
}

func validReceiptContent(receipt ReconciliationReceipt) bool {
	return validateReceiptContent(receipt) == nil
}

func validReceipt(receipt ReconciliationReceipt) bool {
	if !validReceiptContent(receipt) || receipt.Sequence == 0 || receipt.AppliedAt.IsZero() ||
		!validReferenceHash(receipt.ReceiptHash) {
		return false
	}
	if receipt.Sequence == 1 {
		if receipt.PreviousHash != "" {
			return false
		}
	} else if !validReferenceHash(receipt.PreviousHash) {
		return false
	}
	signature, err := hex.DecodeString(receipt.Signature)
	return err == nil && len(signature) == ed25519.SignatureSize
}

func readAndVerifyReceipts(file *os.File, publicKey ed25519.PublicKey) ([]ReconciliationReceipt, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), maxLineBytes)
	receipts := make([]ReconciliationReceipt, 0)
	seenIDs := make(map[string]struct{})
	seenPlans := make(map[string]struct{})
	var previous string
	for scanner.Scan() {
		var receipt ReconciliationReceipt
		decoder := json.NewDecoder(strings.NewReader(scanner.Text()))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&receipt); err != nil || !validReceipt(receipt) {
			return nil, ErrInvalidReceipt
		}
		var trailing any
		if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
			return nil, ErrInvalidReceipt
		}
		if receipt.Sequence != uint64(len(receipts)+1) || receipt.PreviousHash != previous {
			return nil, ErrInvalidReceipt
		}
		if _, exists := seenIDs[receipt.ReceiptID]; exists {
			return nil, ErrInvalidReceipt
		}
		if _, exists := seenPlans[receipt.PlanHash]; exists {
			return nil, ErrInvalidReceipt
		}
		unsigned, err := json.Marshal(toUnsignedReceipt(receipt))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(unsigned)
		if !hmac.Equal([]byte(receipt.ReceiptHash), []byte(hex.EncodeToString(sum[:]))) {
			return nil, ErrInvalidReceipt
		}
		signature, _ := hex.DecodeString(receipt.Signature)
		signatureInput := append(append([]byte(nil), unsigned...), sum[:]...)
		if !ed25519.Verify(publicKey, signatureInput, signature) {
			return nil, ErrInvalidReceipt
		}
		previous = receipt.ReceiptHash
		seenIDs[receipt.ReceiptID] = struct{}{}
		seenPlans[receipt.PlanHash] = struct{}{}
		receipts = append(receipts, receipt)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read reconciliation receipt log: %w", err)
	}
	return receipts, nil
}

func sameReceiptIntent(existing, candidate ReconciliationReceipt) bool {
	candidate.Version = existing.Version
	candidate.ReceiptID = existing.ReceiptID
	candidate.Sequence = existing.Sequence
	candidate.PreviousHash = existing.PreviousHash
	if candidate.AppliedAt.IsZero() {
		candidate.AppliedAt = existing.AppliedAt
	}
	return reflect.DeepEqual(toUnsignedReceipt(existing), toUnsignedReceipt(candidate))
}

// AppendReceipt appends one complete receipt. Re-appending the same plan intent
// is idempotent; a different result for an already-receipted plan is rejected.
func AppendReceipt(path string, receipt ReconciliationReceipt, privateKey ed25519.PrivateKey) (ReconciliationReceipt, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return ReconciliationReceipt{}, ErrInvalidReceipt
	}
	if receipt.Version == 0 {
		receipt.Version = reconciliationReceiptVersion
	}
	if receipt.ReceiptID == "" {
		receipt.ReceiptID = receiptIDForPlanHash(receipt.PlanHash)
	}
	if receipt.Sequence != 0 || receipt.PreviousHash != "" || receipt.ReceiptHash != "" || receipt.Signature != "" {
		return ReconciliationReceipt{}, ErrInvalidReceipt
	}
	if err := validateReceiptContent(receipt); err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("%w: %v", ErrInvalidReceipt, err)
	}
	file, err := openRegister(path, true)
	if err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("open reconciliation receipt log: %w", err)
	}
	defer file.Close()
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("lock reconciliation receipt log: %w", err)
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)

	receipts, err := readAndVerifyReceipts(file, privateKey.Public().(ed25519.PublicKey))
	if err != nil {
		return ReconciliationReceipt{}, err
	}
	for _, existing := range receipts {
		if existing.PlanHash == receipt.PlanHash {
			if sameReceiptIntent(existing, receipt) {
				return existing, nil
			}
			return ReconciliationReceipt{}, ErrInvalidReceipt
		}
	}
	receipt.Sequence = uint64(len(receipts) + 1)
	if len(receipts) > 0 {
		receipt.PreviousHash = receipts[len(receipts)-1].ReceiptHash
	}
	if receipt.AppliedAt.IsZero() {
		receipt.AppliedAt = time.Now().UTC()
	} else {
		receipt.AppliedAt = receipt.AppliedAt.UTC()
	}
	unsigned, err := json.Marshal(toUnsignedReceipt(receipt))
	if err != nil {
		return ReconciliationReceipt{}, err
	}
	sum := sha256.Sum256(unsigned)
	receipt.ReceiptHash = hex.EncodeToString(sum[:])
	signatureInput := append(append([]byte(nil), unsigned...), sum[:]...)
	receipt.Signature = hex.EncodeToString(ed25519.Sign(privateKey, signatureInput))
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return ReconciliationReceipt{}, err
	}
	if _, err = file.Seek(0, io.SeekEnd); err != nil {
		return ReconciliationReceipt{}, err
	}
	line := append(encoded, '\n')
	for len(line) > 0 {
		written, writeErr := file.Write(line)
		if writeErr != nil {
			return ReconciliationReceipt{}, fmt.Errorf("append reconciliation receipt: %w", writeErr)
		}
		if written == 0 {
			return ReconciliationReceipt{}, io.ErrShortWrite
		}
		line = line[written:]
	}
	if err = file.Sync(); err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("sync reconciliation receipt log: %w", err)
	}
	return receipt, nil
}

// VerifyReceipts verifies the append-only receipt chain without creating or
// modifying the receipt file.
func VerifyReceipts(path string, publicKey ed25519.PublicKey) ([]ReconciliationReceipt, error) {
	if len(publicKey) != ed25519.PublicKeySize {
		return nil, ErrInvalidReceipt
	}
	file, err := openRegister(path, false)
	if err != nil {
		return nil, fmt.Errorf("open reconciliation receipt log: %w", err)
	}
	defer file.Close()
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_SH); err != nil {
		return nil, fmt.Errorf("lock reconciliation receipt log for verification: %w", err)
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return readAndVerifyReceipts(file, publicKey)
}
