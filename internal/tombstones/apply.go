package tombstones

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

var (
	ErrApplyBlocked             = errors.New("restore replay is blocked")
	ErrPlanConfirmationRequired = errors.New("exact restore plan hash confirmation is required")
	ErrReceiptAlreadyAdvanced   = errors.New("restore receipt log has already advanced beyond this plan")
	ErrRestoreNotReconciled     = errors.New("restored instance has no receipt covering the current tombstone register")
	ErrApplyTargetMismatch      = errors.New("restore target does not match the recorded apply result")
)

const activeHoldPreservedReason = "ACTIVE_HOLD_PRESERVED"

type ApplyActionResult struct {
	Result     string
	ReasonCode string
}

type ApplyTargetSummary struct {
	ProviderReferencesPending int
}

// RestoreApplyTarget performs one idempotent action at a time. ApplyAction must
// never claim success until the local mutation is durable. VerifyAction must
// independently read the target state after the mutation. VerifyEvent covers
// replay events which the deterministic plan deduplicated into an earlier
// action. Summary reports the remaining external provider references.
type RestoreApplyTarget interface {
	ApplyAction(ctx context.Context, action PlanAction, event Event) (ApplyActionResult, error)
	VerifyAction(ctx context.Context, action PlanAction, event Event) error
	VerifyEvent(ctx context.Context, event Event, plan ReadOnlyPlan) (ApplyActionResult, error)
	Summary(ctx context.Context, plan ReadOnlyPlan) (ApplyTargetSummary, error)
}

// ApplyReadOnlyPlan revalidates the signed register, backup checkpoint and
// complete plan before performing any mutation. Actions are applied and
// verified sequentially; a failure leaves no receipt, so a retry can safely
// resume through the target's idempotent operations. Receipts contain one
// outcome per replay event, even when the plan deduplicates several actions
// into an earlier event.
func ApplyReadOnlyPlan(
	ctx context.Context,
	plan ReadOnlyPlan,
	events []Event,
	publicKey ed25519.PublicKey,
	checkpoint RestoreCheckpoint,
	snapshot RestoreSnapshot,
	target RestoreApplyTarget,
	receiptPath string,
	identifierKey []byte,
	confirmedPlanHash string,
	appliedAt time.Time,
) (ReconciliationReceipt, error) {
	if ctx == nil || target == nil || !filepath.IsAbs(receiptPath) ||
		len(publicKey) != ed25519.PublicKeySize || len(identifierKey) < 32 {
		return ReconciliationReceipt{}, ErrInvalidReceipt
	}
	if confirmedPlanHash != plan.PlanHash ||
		!validReferenceHash(plan.PlanHash) {
		return ReconciliationReceipt{}, ErrPlanConfirmationRequired
	}
	receiptPrivateKey, err := DeriveReceiptSigningKey(identifierKey)
	if err != nil {
		return ReconciliationReceipt{}, err
	}
	receiptPublicKey := receiptPrivateKey.Public().(ed25519.PublicKey)
	if plan.EvaluatedAt.IsZero() {
		return ReconciliationReceipt{}, ErrApplyBlocked
	}

	rebuilt, err := BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot, plan.EvaluatedAt)
	if err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("%w: revalidate restore plan: %v", ErrApplyBlocked, err)
	}
	if !reflect.DeepEqual(rebuilt, plan) {
		return ReconciliationReceipt{}, fmt.Errorf("%w: supplied plan differs from the signed register and backup checkpoint", ErrApplyBlocked)
	}
	if plan.EventThrough != uint64(len(events)) ||
		plan.EventFrom != plan.CheckpointSequence+1 ||
		plan.Summary.EventsToReplay != int(plan.EventThrough-plan.CheckpointSequence) ||
		plan.Summary.Actions != len(plan.Actions) ||
		plan.Summary.Conflicts != len(plan.Conflicts) ||
		plan.SourceKeyFingerprint != PublicKeyFingerprint(publicKey) {
		return ReconciliationReceipt{}, ErrApplyBlocked
	}

	for _, conflict := range plan.Conflicts {
		if conflict.Code != "active_hold_preserved" {
			return ReconciliationReceipt{}, fmt.Errorf("%w: conflict %q at sequence %d", ErrApplyBlocked, conflict.Code, conflict.Sequence)
		}
	}

	actionsBySequence := make(map[uint64][]PlanAction)
	for _, action := range plan.Actions {
		if action.Sequence <= checkpoint.Sequence || action.Sequence > plan.EventThrough ||
			action.Sequence == 0 || !validReferenceHash(action.EventID) ||
			!validReceiptOperation(action.Operation) {
			return ReconciliationReceipt{}, ErrApplyBlocked
		}
		event := events[action.Sequence-1]
		if event.Sequence != action.Sequence || event.EventID != action.EventID ||
			!actionOperationAllowed(event.EventType, action.Operation) {
			return ReconciliationReceipt{}, ErrApplyBlocked
		}
		switch action.Outcome {
		case "apply":
			if action.Operation == "preserve_held_recording" {
				return ReconciliationReceipt{}, ErrApplyBlocked
			}
		case "already_absent":
			if action.Operation == "restore_hold" || action.Operation == "release_hold" ||
				action.Operation == "preserve_held_recording" {
				return ReconciliationReceipt{}, ErrApplyBlocked
			}
		case "retention_exception":
			if action.Operation != "preserve_held_recording" || action.RecordingRef == "" {
				return ReconciliationReceipt{}, ErrApplyBlocked
			}
		case "manual_recovery_required":
			return ReconciliationReceipt{}, fmt.Errorf("%w: manual recovery is required at sequence %d", ErrApplyBlocked, action.Sequence)
		default:
			return ReconciliationReceipt{}, ErrApplyBlocked
		}
		actionsBySequence[action.Sequence] = append(actionsBySequence[action.Sequence], action)
	}

	existing, err := VerifyReceipts(receiptPath, receiptPublicKey)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ReconciliationReceipt{}, err
	}
	if len(existing) > 0 {
		for index, receipt := range existing {
			if receipt.PlanHash != plan.PlanHash {
				continue
			}
			if index != len(existing)-1 || !receiptMatchesPlan(receipt, plan, checkpoint) {
				return ReconciliationReceipt{}, ErrReceiptAlreadyAdvanced
			}
			if err := validateReceiptOutcomesAgainstEvents(receipt, events); err != nil {
				return ReconciliationReceipt{}, ErrApplyTargetMismatch
			}
			if err := verifyTargetForExistingReceipt(ctx, target, plan, events, actionsBySequence, receipt); err != nil {
				return ReconciliationReceipt{}, err
			}
			return receipt, nil
		}
		if plan.CheckpointSequence < existing[len(existing)-1].AppliedThrough {
			return ReconciliationReceipt{}, ErrReceiptAlreadyAdvanced
		}
	}
	if err = validateLegacyHoldReleaseEvidence(events, checkpoint.Sequence, snapshot); err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("%w: %v", ErrApplyBlocked, err)
	}

	outcomes := make([]ReceiptOutcome, 0, plan.Summary.EventsToReplay)
	preservedRecordings := make(map[string]struct{})
	var appliedCount, alreadyCount, preservedCount int

	for sequence := checkpoint.Sequence + 1; sequence <= plan.EventThrough; sequence++ {
		event := events[sequence-1]
		actions := actionsBySequence[sequence]
		results := make([]ApplyActionResult, 0, len(actions)+1)

		if len(actions) == 0 {
			result, verifyErr := target.VerifyEvent(ctx, event, plan)
			if verifyErr != nil {
				return ReconciliationReceipt{}, fmt.Errorf("verify deduplicated event %d: %w", sequence, verifyErr)
			}
			if err := validateVerifiedEventResult(result); err != nil {
				return ReconciliationReceipt{}, fmt.Errorf("invalid deduplicated event result at sequence %d: %w", sequence, err)
			}
			if result.Result == "preserved" && event.RecordingRef == "" {
				return ReconciliationReceipt{}, ErrApplyBlocked
			}
			results = append(results, result)
			if result.Result == "preserved" {
				preservedRecordings[event.RecordingRef] = struct{}{}
			}
		} else {
			for _, action := range actions {
				var result ApplyActionResult
				switch action.Outcome {
				case "already_absent":
					result = ApplyActionResult{Result: "already_applied"}
				case "retention_exception":
					result = ApplyActionResult{Result: "preserved", ReasonCode: activeHoldPreservedReason}
				case "apply":
					result, err = target.ApplyAction(ctx, action, event)
					if err != nil {
						return ReconciliationReceipt{}, fmt.Errorf("apply %s at sequence %d: %w", action.Operation, sequence, err)
					}
					if err := validateApplyResult(result, false); err != nil {
						return ReconciliationReceipt{}, fmt.Errorf("invalid apply result for %s at sequence %d: %w", action.Operation, sequence, err)
					}
				default:
					return ReconciliationReceipt{}, ErrApplyBlocked
				}
				if err := target.VerifyAction(ctx, action, event); err != nil {
					return ReconciliationReceipt{}, fmt.Errorf("verify %s at sequence %d: %w", action.Operation, sequence, err)
				}
				if result.Result == "preserved" {
					preservedRecordings[action.RecordingRef] = struct{}{}
				}
				results = append(results, result)
			}
		}

		result, reasonCode := aggregateEventResults(results)
		operation, operationErr := receiptOperationForEvent(event.EventType, result)
		if operationErr != nil {
			return ReconciliationReceipt{}, operationErr
		}
		outcome := ReceiptOutcome{
			Sequence: sequence, EventID: event.EventID, Operation: operation,
			Result: result, ReasonCode: reasonCode,
		}
		outcomes = append(outcomes, outcome)
		switch result {
		case "applied":
			appliedCount++
		case "already_applied":
			alreadyCount++
		case "preserved":
			preservedCount++
		default:
			return ReconciliationReceipt{}, ErrApplyBlocked
		}
	}

	targetSummary, err := target.Summary(ctx, plan)
	if err != nil {
		return ReconciliationReceipt{}, fmt.Errorf("summarize restore target: %w", err)
	}
	if targetSummary.ProviderReferencesPending < 0 {
		return ReconciliationReceipt{}, ErrApplyBlocked
	}
	if appliedAt.IsZero() {
		appliedAt = time.Now().UTC()
	}

	receipt := ReconciliationReceipt{
		Version:              reconciliationReceiptVersion,
		BackupID:             plan.BackupID,
		CheckpointSequence:   plan.CheckpointSequence,
		CheckpointHash:       checkpoint.EventHash,
		EventFrom:            plan.EventFrom,
		EventThrough:         plan.EventThrough,
		RegisterHeadHash:     plan.RegisterHeadHash,
		SourceKeyFingerprint: plan.SourceKeyFingerprint,
		PlanID:               plan.PlanID,
		PlanHash:             plan.PlanHash,
		AppliedThrough:       plan.EventThrough,
		AppliedAt:            appliedAt.UTC(),
		Summary: ReceiptSummary{
			Applied:                   appliedCount,
			AlreadyApplied:            alreadyCount,
			Preserved:                 preservedCount,
			Blocked:                   0,
			ProviderReferencesPending: targetSummary.ProviderReferencesPending,
			RetentionExceptions:       len(preservedRecordings),
		},
		Outcomes: outcomes,
	}
	return AppendReceipt(receiptPath, receipt, receiptPrivateKey)
}

func actionOperationAllowed(eventType, operation string) bool {
	switch eventType {
	case "account_deleted":
		return operation == "fence_account" || operation == "cleanup_recording" || operation == "preserve_held_recording"
	case "recording_deleted":
		return operation == "cleanup_recording" || operation == "preserve_held_recording"
	case "retention_hold_created":
		return operation == "restore_hold"
	case "retention_hold_released":
		return operation == "release_hold" || operation == "cleanup_recording"
	default:
		return false
	}
}

func validateApplyResult(result ApplyActionResult, allowPreserved bool) error {
	switch result.Result {
	case "applied", "already_applied":
		if result.ReasonCode != "" {
			return ErrApplyBlocked
		}
	case "preserved":
		if !allowPreserved || result.ReasonCode != activeHoldPreservedReason {
			return ErrApplyBlocked
		}
	default:
		return ErrApplyBlocked
	}
	if !validReceiptReasonCode(result.ReasonCode) {
		return ErrApplyBlocked
	}
	return nil
}

func validateVerifiedEventResult(result ApplyActionResult) error {
	if result.Result != "already_applied" && result.Result != "preserved" {
		return ErrApplyBlocked
	}
	return validateApplyResult(result, true)
}

func aggregateEventResults(results []ApplyActionResult) (string, string) {
	allAlready := len(results) > 0
	for _, result := range results {
		if result.Result == "preserved" {
			return "preserved", activeHoldPreservedReason
		}
		if result.Result != "already_applied" {
			allAlready = false
		}
	}
	if allAlready {
		return "already_applied", ""
	}
	return "applied", ""
}

func receiptOperationForEvent(eventType, result string) (string, error) {
	switch eventType {
	case "account_deleted":
		return "fence_account", nil
	case "recording_deleted":
		if result == "preserved" {
			return "preserve_held_recording", nil
		}
		return "cleanup_recording", nil
	case "retention_hold_created":
		return "restore_hold", nil
	case "retention_hold_released":
		return "release_hold", nil
	default:
		return "", ErrApplyBlocked
	}
}

func receiptMatchesPlan(receipt ReconciliationReceipt, plan ReadOnlyPlan, checkpoint RestoreCheckpoint) bool {
	return receipt.BackupID == plan.BackupID &&
		receipt.CheckpointSequence == checkpoint.Sequence &&
		receipt.CheckpointHash == checkpoint.EventHash &&
		receipt.EventFrom == plan.EventFrom &&
		receipt.EventThrough == plan.EventThrough &&
		receipt.AppliedThrough == plan.EventThrough &&
		receipt.RegisterHeadHash == plan.RegisterHeadHash &&
		receipt.SourceKeyFingerprint == plan.SourceKeyFingerprint &&
		receipt.PlanID == plan.PlanID &&
		receipt.PlanHash == plan.PlanHash
}

func verifyTargetForExistingReceipt(
	ctx context.Context,
	target RestoreApplyTarget,
	plan ReadOnlyPlan,
	events []Event,
	actionsBySequence map[uint64][]PlanAction,
	receipt ReconciliationReceipt,
) error {
	outcomes := make(map[uint64]ReceiptOutcome, len(receipt.Outcomes))
	for _, outcome := range receipt.Outcomes {
		outcomes[outcome.Sequence] = outcome
	}
	for sequence := plan.CheckpointSequence + 1; sequence <= plan.EventThrough; sequence++ {
		event := events[sequence-1]
		outcome, exists := outcomes[sequence]
		if !exists || outcome.EventID != event.EventID {
			return ErrApplyTargetMismatch
		}
		actions := actionsBySequence[sequence]
		if len(actions) == 0 {
			result, err := target.VerifyEvent(ctx, event, plan)
			if err != nil {
				return err
			}
			if err := validateVerifiedEventResult(result); err != nil {
				return err
			}
			if result.Result != outcome.Result || result.ReasonCode != outcome.ReasonCode {
				return ErrApplyTargetMismatch
			}
			continue
		}
		hasPreservedAction := false
		for _, action := range actions {
			if err := target.VerifyAction(ctx, action, event); err != nil {
				return err
			}
			if action.Outcome == "retention_exception" {
				hasPreservedAction = true
			}
		}
		if hasPreservedAction != (outcome.Result == "preserved") {
			return ErrApplyTargetMismatch
		}
	}
	return nil
}

func validateLegacyHoldReleaseEvidence(events []Event, checkpointSequence uint64, snapshot RestoreSnapshot) error {
	holds := make(map[string]SnapshotHold)
	for _, recording := range snapshot.Recordings {
		for _, hold := range recording.Holds {
			holds[hold.Ref] = hold
		}
	}
	for _, event := range events {
		if event.Sequence <= checkpointSequence || event.EventType != "retention_hold_released" ||
			event.SchemaVersion != LegacySchemaVersion {
			continue
		}
		hold, ok := holds[event.HoldRef]
		if !ok || hold.ReleasedAt == nil || hold.ReleasedBy == "" ||
			hold.ReleaseReasonCode != event.ReasonCode {
			return errors.New("legacy v1 retention hold release lacks reconstructable release evidence; manual recovery is required")
		}
	}
	return nil
}
