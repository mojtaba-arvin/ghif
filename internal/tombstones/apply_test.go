package tombstones

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeRestoreApplyTarget struct {
	applied         map[string]bool
	applyCalls      int
	verifyCalls     int
	failAt          int
	verifyFailure   bool
	providerPending int
	eventResults    map[uint64]ApplyActionResult
}

func newFakeRestoreApplyTarget() *fakeRestoreApplyTarget {
	return &fakeRestoreApplyTarget{
		applied:      make(map[string]bool),
		eventResults: make(map[uint64]ApplyActionResult),
	}
}

func applyActionKey(action PlanAction) string {
	return fmt.Sprintf("%d:%s:%s", action.Sequence, action.EventID, action.Operation)
}

func (f *fakeRestoreApplyTarget) ApplyAction(_ context.Context, action PlanAction, _ Event) (ApplyActionResult, error) {
	f.applyCalls++
	key := applyActionKey(action)
	if f.applied[key] {
		return ApplyActionResult{Result: "already_applied"}, nil
	}
	if f.failAt > 0 && f.applyCalls == f.failAt {
		return ApplyActionResult{}, errors.New("injected partial apply failure")
	}
	f.applied[key] = true
	return ApplyActionResult{Result: "applied"}, nil
}

func (f *fakeRestoreApplyTarget) VerifyAction(_ context.Context, action PlanAction, _ Event) error {
	f.verifyCalls++
	if f.verifyFailure {
		return errors.New("injected target verification failure")
	}
	if action.Outcome == "already_absent" || action.Outcome == "retention_exception" {
		return nil
	}
	if !f.applied[applyActionKey(action)] {
		return errors.New("action has not been applied")
	}
	return nil
}

func (f *fakeRestoreApplyTarget) VerifyEvent(_ context.Context, event Event, _ ReadOnlyPlan) (ApplyActionResult, error) {
	if result, ok := f.eventResults[event.Sequence]; ok {
		return result, nil
	}
	return ApplyActionResult{Result: "already_applied"}, nil
}

func (f *fakeRestoreApplyTarget) Summary(_ context.Context, _ ReadOnlyPlan) (ApplyTargetSummary, error) {
	return ApplyTargetSummary{ProviderReferencesPending: f.providerPending}, nil
}

type applyFixture struct {
	registerPath  string
	publicKey     ed25519.PublicKey
	privateKey    ed25519.PrivateKey
	identifierKey []byte
	events        []Event
	snapshot      RestoreSnapshot
	checkpoint    RestoreCheckpoint
	plan          ReadOnlyPlan
}

func newApplyFixture(t *testing.T, input ...Event) applyFixture {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identifierKey := make([]byte, 32)
	if _, err := rand.Read(identifierKey); err != nil {
		t.Fatal(err)
	}
	registerPath := filepath.Join(t.TempDir(), "register.jsonl")
	for _, event := range input {
		if _, err := Append(registerPath, event, privateKey); err != nil {
			t.Fatal(err)
		}
	}
	events, err := Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := baseSnapshot(0, "")
	checkpoint := checkpointForPlan(publicKey, snapshot, 0, "")
	plan, err := BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot,
		time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return applyFixture{
		registerPath: registerPath, publicKey: publicKey, privateKey: privateKey, identifierKey: identifierKey,
		events: events, snapshot: snapshot, checkpoint: checkpoint, plan: plan,
	}
}

func applyFixtureReceiptPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "receipts.jsonl")
}

func TestApplyReadOnlyPlanWritesOneOutcomePerEventAndVerifiesTarget(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{EventID: strings.Repeat("1", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)},
		Event{EventID: strings.Repeat("2", 64), EventType: "recording_deleted", AccountRef: strings.Repeat("a", 64),
			RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
	)
	target := newFakeRestoreApplyTarget()
	target.providerPending = 2
	receiptPath := applyFixtureReceiptPath(t)

	receipt, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, receiptPath, fixture.identifierKey, fixture.plan.PlanHash,
		time.Date(2026, 12, 6, 10, 5, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if target.applyCalls != 2 || target.verifyCalls != 2 {
		t.Fatalf("target actions were not independently verified: apply=%d verify=%d", target.applyCalls, target.verifyCalls)
	}
	if len(receipt.Outcomes) != 2 || receipt.Outcomes[0].Sequence != 1 || receipt.Outcomes[1].Sequence != 2 {
		t.Fatalf("receipt must contain one ordered outcome per replay event: %+v", receipt.Outcomes)
	}
	if receipt.Outcomes[0].Operation != "fence_account" || receipt.Outcomes[0].Result != "applied" ||
		receipt.Outcomes[1].Operation != "cleanup_recording" || receipt.Outcomes[1].Result != "already_applied" {
		t.Fatalf("unexpected event-level outcomes: %+v", receipt.Outcomes)
	}
	if receipt.Summary.Applied != 1 || receipt.Summary.AlreadyApplied != 1 ||
		receipt.Summary.Blocked != 0 || receipt.Summary.ProviderReferencesPending != 2 {
		t.Fatalf("unexpected receipt summary: %+v", receipt.Summary)
	}
	if _, err := VerifyRestoreReceipt(fixture.registerPath, receiptPath, fixture.publicKey, fixture.identifierKey, fixture.snapshot.BackupID); err != nil {
		t.Fatalf("current register head should be covered by receipt: %v", err)
	}
	receiptPrivateKey, err := DeriveReceiptSigningKey(fixture.identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyReceipts(receiptPath, receiptPrivateKey.Public().(ed25519.PublicKey)); err != nil {
		t.Fatalf("receipt must verify with identifier-derived key: %v", err)
	}
	if _, err := VerifyReceipts(receiptPath, fixture.publicKey); err == nil {
		t.Fatal("receipt must not require or accept the tombstone register signing key")
	}
}

func TestApplyReadOnlyPlanPreservesActiveHoldAsReceiptException(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{SchemaVersion: SchemaVersion, EventID: strings.Repeat("3", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "legal_hold", ReferenceHash: strings.Repeat("d", 64), ActorRole: "privacy-operator"},
		Event{EventID: strings.Repeat("4", 64), EventType: "recording_deleted",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
	)
	target := newFakeRestoreApplyTarget()
	receipt, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, applyFixtureReceiptPath(t), fixture.identifierKey,
		fixture.plan.PlanHash, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(receipt.Outcomes) != 2 || receipt.Outcomes[1].Operation != "preserve_held_recording" ||
		receipt.Outcomes[1].Result != "preserved" || receipt.Outcomes[1].ReasonCode != activeHoldPreservedReason {
		t.Fatalf("active hold was not recorded as preserved: %+v", receipt.Outcomes)
	}
	if receipt.Summary.Preserved != 1 || receipt.Summary.RetentionExceptions != 1 {
		t.Fatalf("retention exception was not counted: %+v", receipt.Summary)
	}
}

func TestApplyReadOnlyPlanCleansRecordingAfterHoldRelease(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{SchemaVersion: SchemaVersion, EventID: strings.Repeat("c", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("d", 64),
			ReasonCode: "legal_hold", ReferenceHash: strings.Repeat("e", 64), ActorRole: "privacy-operator"},
		Event{EventID: strings.Repeat("f", 64), EventType: "recording_deleted",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
		Event{EventID: strings.Repeat("1", 64), EventType: "retention_hold_released",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("d", 64),
			ReasonCode: "hold_lifted", ActorRole: "privacy-operator"},
	)
	var releaseCleanup bool
	for _, action := range fixture.plan.Actions {
		if action.Sequence == 3 && action.Operation == "cleanup_recording" && action.Outcome == "apply" {
			releaseCleanup = true
		}
	}
	if !releaseCleanup {
		t.Fatalf("plan must schedule cleanup after release in the same event sequence: %+v", fixture.plan.Actions)
	}
	target := newFakeRestoreApplyTarget()
	receipt, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, applyFixtureReceiptPath(t), fixture.identifierKey,
		fixture.plan.PlanHash, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if target.applyCalls != 3 || target.verifyCalls != 4 {
		t.Fatalf("hold create, release and deferred cleanup must all be applied and verified: apply=%d verify=%d", target.applyCalls, target.verifyCalls)
	}
	if len(receipt.Outcomes) != 3 || receipt.Outcomes[2].Sequence != 3 ||
		receipt.Outcomes[2].Operation != "release_hold" || receipt.Outcomes[2].Result != "applied" {
		t.Fatalf("release event must have one aggregate outcome after both actions: %+v", receipt.Outcomes)
	}
}

func TestApplyReadOnlyPlanPartialFailureIsResumableWithoutReceipt(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{EventID: strings.Repeat("5", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)},
		Event{EventID: strings.Repeat("6", 64), EventType: "recording_deleted", AccountRef: strings.Repeat("a", 64),
			RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
	)
	target := newFakeRestoreApplyTarget()
	target.failAt = 2
	receiptPath := applyFixtureReceiptPath(t)

	if _, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, receiptPath, fixture.identifierKey, fixture.plan.PlanHash, time.Time{}); err == nil {
		t.Fatal("injected partial apply failure must not produce a receipt")
	}
	if _, err := os.Stat(receiptPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial apply must not append a receipt, stat error=%v", err)
	}

	target.failAt = 0
	receipt, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, receiptPath, fixture.identifierKey, fixture.plan.PlanHash, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Summary.Applied != 1 || receipt.Summary.AlreadyApplied != 1 {
		t.Fatalf("retry did not resume idempotently: %+v", receipt.Summary)
	}
}

func TestApplyReadOnlyPlanExistingReceiptVerifiesInsteadOfReapplying(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{EventID: strings.Repeat("7", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)},
		Event{EventID: strings.Repeat("8", 64), EventType: "recording_deleted", AccountRef: strings.Repeat("a", 64),
			RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
	)
	target := newFakeRestoreApplyTarget()
	receiptPath := applyFixtureReceiptPath(t)
	first, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, receiptPath, fixture.identifierKey, fixture.plan.PlanHash, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	applyCalls := target.applyCalls
	second, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, receiptPath, fixture.identifierKey, fixture.plan.PlanHash, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if target.applyCalls != applyCalls || second.ReceiptHash != first.ReceiptHash {
		t.Fatal("replaying an already receipted plan must verify target state without reapplying or appending")
	}
}

func TestApplyReadOnlyPlanRejectsTamperedOrUnconfirmedPlanBeforeMutation(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{EventID: strings.Repeat("9", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)},
	)
	target := newFakeRestoreApplyTarget()
	tampered := fixture.plan
	tampered.Actions = append([]PlanAction(nil), fixture.plan.Actions...)
	tampered.Actions[0].Outcome = "already_absent"
	if _, err := ApplyReadOnlyPlan(context.Background(), tampered, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, applyFixtureReceiptPath(t), fixture.identifierKey,
		fixture.plan.PlanHash, time.Time{}); !errors.Is(err, ErrApplyBlocked) {
		t.Fatalf("tampered plan must fail closed, got %v", err)
	}
	if _, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, applyFixtureReceiptPath(t), fixture.identifierKey,
		strings.Repeat("0", 64), time.Time{}); !errors.Is(err, ErrPlanConfirmationRequired) {
		t.Fatalf("missing exact plan confirmation must fail closed, got %v", err)
	}
	if _, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, applyFixtureReceiptPath(t), fixture.identifierKey,
		strings.ToUpper(fixture.plan.PlanHash), time.Time{}); !errors.Is(err, ErrPlanConfirmationRequired) {
		t.Fatalf("non-exact plan hash confirmation must fail closed, got %v", err)
	}
	if target.applyCalls != 0 {
		t.Fatalf("invalid plan must not mutate target, calls=%d", target.applyCalls)
	}
}

func TestApplyReadOnlyPlanBlocksLegacyHoldManualRecovery(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{SchemaVersion: LegacySchemaVersion, EventID: strings.Repeat("a", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "legal_hold"},
		Event{EventID: strings.Repeat("b", 64), EventType: "recording_deleted",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
	)
	target := newFakeRestoreApplyTarget()
	if _, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, applyFixtureReceiptPath(t), fixture.identifierKey,
		fixture.plan.PlanHash, time.Time{}); !errors.Is(err, ErrApplyBlocked) {
		t.Fatalf("legacy hold requiring manual recovery must block apply, got %v", err)
	}
	if target.applyCalls != 0 {
		t.Fatalf("blocked plan must not mutate target, calls=%d", target.applyCalls)
	}
}

func TestApplyReadOnlyPlanBlocksLegacyHoldReleaseWithoutEvidenceBeforeMutation(t *testing.T) {
	holdRef := strings.Repeat("c", 64)
	fixture := newApplyFixture(t,
		Event{SchemaVersion: LegacySchemaVersion, EventID: strings.Repeat("a", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("1", 64), RecordingRef: strings.Repeat("2", 64),
			HoldRef: holdRef, ReasonCode: "legal_hold"},
		Event{SchemaVersion: LegacySchemaVersion, EventID: strings.Repeat("b", 64), EventType: "retention_hold_released",
			AccountRef: strings.Repeat("1", 64), RecordingRef: strings.Repeat("2", 64),
			HoldRef: holdRef, ReasonCode: "hold_lifted"},
	)
	foundManualRecovery := false
	for _, conflict := range fixture.plan.Conflicts {
		if conflict.Code == "manual_recovery_required" && conflict.Scope == holdRef {
			foundManualRecovery = true
		}
	}
	if !foundManualRecovery {
		t.Fatalf("legacy release without snapshot evidence must be a plan conflict: %+v", fixture.plan.Conflicts)
	}
	target := newFakeRestoreApplyTarget()
	receiptPath := applyFixtureReceiptPath(t)
	_, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, receiptPath, fixture.identifierKey, fixture.plan.PlanHash, time.Time{})
	if !errors.Is(err, ErrApplyBlocked) {
		t.Fatalf("legacy release without evidence must block apply: %v", err)
	}
	if target.applyCalls != 0 {
		t.Fatalf("manual recovery conflict must block before mutations, apply calls=%d", target.applyCalls)
	}
	if _, err = os.Stat(receiptPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("blocked legacy release must not write a receipt: %v", err)
	}
}
