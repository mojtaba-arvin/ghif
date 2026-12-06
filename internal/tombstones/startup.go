package tombstones

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
)

// VerifyRestoreReceipt is the fail-closed startup gate for a restored instance.
// It requires the latest signed receipt to cover the current signed register
// head, not merely to be a valid entry somewhere in the receipt chain.
func VerifyRestoreReceipt(registerPath, receiptPath string, publicKey ed25519.PublicKey, identifierKey []byte, expectedBackupID string) (ReconciliationReceipt, error) {
	if registerPath == "" || receiptPath == "" || len(publicKey) != ed25519.PublicKeySize || len(identifierKey) < 32 {
		return ReconciliationReceipt{}, ErrRestoreNotReconciled
	}
	events, err := Verify(registerPath, publicKey)
	if err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("%w: verify tombstone register: %v", ErrRestoreNotReconciled, err)
	}
	receiptPrivateKey, err := DeriveReceiptSigningKey(identifierKey)
	if err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("%w: derive receipt verification key: %v", ErrRestoreNotReconciled, err)
	}
	receipts, err := VerifyReceipts(receiptPath, receiptPrivateKey.Public().(ed25519.PublicKey))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ReconciliationReceipt{}, ErrRestoreNotReconciled
		}
		return ReconciliationReceipt{}, fmt.Errorf("%w: verify receipt chain: %v", ErrRestoreNotReconciled, err)
	}
	if len(receipts) == 0 {
		return ReconciliationReceipt{}, ErrRestoreNotReconciled
	}

	latest := receipts[len(receipts)-1]
	if expectedBackupID != "" && latest.BackupID != expectedBackupID {
		return ReconciliationReceipt{}, ErrRestoreNotReconciled
	}
	if latest.EventThrough != uint64(len(events)) ||
		latest.AppliedThrough != uint64(len(events)) ||
		latest.SourceKeyFingerprint != PublicKeyFingerprint(publicKey) ||
		latest.EventFrom != latest.CheckpointSequence+1 ||
		latest.CheckpointSequence > uint64(len(events)) ||
		latest.Summary.Blocked != 0 {
		return ReconciliationReceipt{}, ErrRestoreNotReconciled
	}

	headHash := ""
	if len(events) > 0 {
		headHash = events[len(events)-1].EventHash
	}
	if latest.RegisterHeadHash != headHash {
		return ReconciliationReceipt{}, ErrRestoreNotReconciled
	}

	checkpointHash := ""
	if latest.CheckpointSequence > 0 {
		checkpointHash = events[latest.CheckpointSequence-1].EventHash
	}
	if latest.CheckpointHash != checkpointHash {
		return ReconciliationReceipt{}, ErrRestoreNotReconciled
	}
	if err := validateReceiptOutcomesAgainstEvents(latest, events); err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("%w: %v", ErrRestoreNotReconciled, err)
	}
	return latest, nil
}

func validateReceiptOutcomesAgainstEvents(receipt ReconciliationReceipt, events []Event) error {
	if receipt.CheckpointSequence > uint64(len(events)) {
		return ErrInvalidReceipt
	}
	expectedCount := len(events) - int(receipt.CheckpointSequence)
	if len(receipt.Outcomes) != expectedCount {
		return fmt.Errorf("%w: receipt does not contain one outcome for every replay event", ErrInvalidReceipt)
	}
	var appliedCount, alreadyCount, preservedCount int
	for index, outcome := range receipt.Outcomes {
		event := events[int(receipt.CheckpointSequence)+index]
		if outcome.Sequence != event.Sequence || outcome.EventID != event.EventID {
			return fmt.Errorf("%w: receipt event outcome does not match register sequence %d", ErrInvalidReceipt, event.Sequence)
		}
		if outcome.Result == "preserved" && event.EventType != "account_deleted" && event.EventType != "recording_deleted" {
			return fmt.Errorf("%w: only deletion events may report a retention-preserved outcome", ErrInvalidReceipt)
		}
		expectedOperation, err := receiptOperationForEvent(event.EventType, outcome.Result)
		if err != nil || outcome.Operation != expectedOperation {
			return fmt.Errorf("%w: receipt operation does not match register event %d", ErrInvalidReceipt, event.Sequence)
		}
		if outcome.Result == "preserved" {
			if outcome.ReasonCode != activeHoldPreservedReason {
				return fmt.Errorf("%w: preserved outcome is missing its active-hold reason", ErrInvalidReceipt)
			}
		} else if outcome.ReasonCode != "" {
			return fmt.Errorf("%w: non-preserved outcome must not contain a reason code", ErrInvalidReceipt)
		}
		switch outcome.Result {
		case "applied":
			appliedCount++
		case "already_applied":
			alreadyCount++
		case "preserved":
			preservedCount++
		}
	}
	if receipt.Summary.Applied != appliedCount ||
		receipt.Summary.AlreadyApplied != alreadyCount ||
		receipt.Summary.Preserved != preservedCount ||
		receipt.Summary.RetentionExceptions < preservedCount {
		return fmt.Errorf("%w: receipt summary counts do not match per-event outcomes", ErrInvalidReceipt)
	}
	return nil
}
