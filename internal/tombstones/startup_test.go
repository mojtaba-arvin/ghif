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
		fixture.checkpoint, fixture.snapshot, target, receiptPath, fixture.identifierKey, fixture.plan.PlanHash, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyRestoreReceipt(fixture.registerPath, receiptPath, fixture.publicKey, fixture.identifierKey, "another-backup"); !errors.Is(err, ErrRestoreNotReconciled) {
		t.Fatalf("wrong backup ID must fail startup gate, got %v", err)
	}
	if _, err := VerifyRestoreReceipt(fixture.registerPath, receiptPath, fixture.publicKey, fixture.identifierKey, fixture.snapshot.BackupID); err != nil {
		t.Fatalf("matching backup and register head should pass: %v", err)
	}
	wrongIdentifierKey := strings.Repeat("x", 32)
	if _, err := VerifyRestoreReceipt(fixture.registerPath, receiptPath, fixture.publicKey, []byte(wrongIdentifierKey), fixture.snapshot.BackupID); !errors.Is(err, ErrRestoreNotReconciled) {
		t.Fatalf("wrong identifier key must fail startup gate, got %v", err)
	}
	if _, err := Append(fixture.registerPath, Event{
		EventID: strings.Repeat("d", 64), EventType: "recording_deleted",
		AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested",
	}, fixture.privateKey); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyRestoreReceipt(fixture.registerPath, receiptPath, fixture.publicKey, fixture.identifierKey, fixture.snapshot.BackupID); !errors.Is(err, ErrRestoreNotReconciled) {
		t.Fatalf("receipt that does not cover the current register head must fail, got %v", err)
	}
}

func TestVerifyRestoreReceiptRejectsMismatchedSummaryCounts(t *testing.T) {
	fixture := newApplyFixture(t,
		Event{EventID: strings.Repeat("e", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)},
	)
	target := newFakeRestoreApplyTarget()
	receipt, err := ApplyReadOnlyPlan(context.Background(), fixture.plan, fixture.events, fixture.publicKey,
		fixture.checkpoint, fixture.snapshot, target, applyFixtureReceiptPath(t), fixture.identifierKey,
		fixture.plan.PlanHash, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	receipt.ReceiptID = ""
	receipt.Sequence = 0
	receipt.PreviousHash = ""
	receipt.ReceiptHash = ""
	receipt.Signature = ""
	receipt.Summary.Applied = 0
	receipt.Summary.AlreadyApplied = 1
	invalidPath := applyFixtureReceiptPath(t)
	receiptPrivateKey, err := DeriveReceiptSigningKey(fixture.identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AppendReceipt(invalidPath, receipt, receiptPrivateKey); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyRestoreReceipt(fixture.registerPath, invalidPath, fixture.publicKey, fixture.identifierKey, fixture.snapshot.BackupID); !errors.Is(err, ErrRestoreNotReconciled) {
		t.Fatalf("mismatched signed summary must fail startup gate, got %v", err)
	}
}
