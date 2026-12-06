package tombstones

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestVerifyRestoreReceiptRejectsWrongBackupAndStaleRegisterHead(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{EventID: strings.Repeat("c", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)},
	)
	receiptPath := applyFixtureReceiptPath(t)
	target := newFakeRestoreApplyTarget()
	if _, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, receiptPath, fixture.privateKey, fixture.plan.PlanHash, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyRestoreReceipt(fixture.registerPath, receiptPath, fixture.publicKey, "another-backup"); !errors.Is(err, ErrRestoreNotReconciled) {
		t.Fatalf("wrong backup ID must fail startup gate, got %v", err)
	}
	if _, err := VerifyRestoreReceipt(fixture.registerPath, receiptPath, fixture.publicKey, fixture.snapshot.BackupID); err != nil {
		t.Fatalf("matching backup and register head should pass: %v", err)
	}
	if _, err := Append(fixture.registerPath, Event{
		EventID: strings.Repeat("d", 64), EventType: "recording_deleted",
		AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested",
	}, fixture.privateKey); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyRestoreReceipt(fixture.registerPath, receiptPath, fixture.publicKey, fixture.snapshot.BackupID); !errors.Is(err, ErrRestoreNotReconciled) {
		t.Fatalf("receipt that does not cover the current register head must fail, got %v", err)
	}
}
