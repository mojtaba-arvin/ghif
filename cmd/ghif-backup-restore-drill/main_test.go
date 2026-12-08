package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func TestVerifyRestorePlanDescribesPostBackupDeletion(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := filepath.Join(t.TempDir(), "tombstones.jsonl")
	identifierKey := []byte(strings.Repeat("k", 32))
	writer, err := tombstones.NewWriter(registerPath, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	accountID := "11111111-1111-4111-8111-111111111111"
	recordingID := "22222222-2222-4222-8222-222222222222"
	if err = writer.AppendRecordingDeleted(accountID, recordingID, "user_requested"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendAccountDeleted(accountID); err != nil {
		t.Fatal(err)
	}
	publicKey := privateKey.Public().(ed25519.PublicKey)
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := verifyRestorePlan(events, publicKey, "backup-fixture-1",
		events[0].AccountRef, events[0].RecordingRef, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.EventsToReplay != 2 || plan.Summary.Actions != 2 ||
		plan.Actions[0].Operation != "cleanup_recording" || plan.Actions[1].Operation != "fence_account" {
		t.Fatalf("unexpected restore plan: %+v", plan)
	}
}

func TestVerifyRestorePlanRejectsMissingSnapshotTargets(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := filepath.Join(t.TempDir(), "tombstones.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRecordingDeleted("11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "user_requested"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendAccountDeleted("11111111-1111-4111-8111-111111111111"); err != nil {
		t.Fatal(err)
	}
	publicKey := privateKey.Public().(ed25519.PublicKey)
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	_, err = verifyRestorePlan(events, publicKey, "backup-fixture-1",
		strings.Repeat("a", 64), strings.Repeat("b", 64),
		time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	if err == nil {
		t.Fatal("expected a plan that cannot find deleted snapshot targets to be rejected")
	}
}

func TestVerifyRestorePlanRejectsInvalidEventSequences(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := filepath.Join(t.TempDir(), "tombstones.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	accountID := "11111111-1111-4111-8111-111111111111"
	recordingID := "22222222-2222-4222-8222-222222222222"
	if err = writer.AppendRecordingDeleted(accountID, recordingID, "user_requested"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendAccountDeleted(accountID); err != nil {
		t.Fatal(err)
	}
	publicKey := privateKey.Public().(ed25519.PublicKey)
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		events []tombstones.Event
	}{
		{name: "reversed-deletion-order", events: []tombstones.Event{events[1], events[0]}},
		{name: "missing-account-deletion", events: events[:1]},
		{name: "unexpected-extra-event", events: append(append([]tombstones.Event(nil), events...), events[0])},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := verifyRestorePlan(tc.events, publicKey, "backup-fixture-1",
				events[0].AccountRef, events[0].RecordingRef,
				time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
			if err == nil {
				t.Fatal("expected invalid deletion event sequence to be rejected")
			}
		})
	}
}

func TestVerifyRestorePlanIsDeterministicAndReadOnly(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := filepath.Join(t.TempDir(), "tombstones.jsonl")
	writer, err := tombstones.NewWriter(registerPath, privateKey, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRecordingDeleted("11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "user_requested"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendAccountDeleted("11111111-1111-4111-8111-111111111111"); err != nil {
		t.Fatal(err)
	}
	publicKey := privateKey.Public().(ed25519.PublicKey)
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	before := append([]tombstones.Event(nil), events...)
	evaluatedAt := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)

	first, err := verifyRestorePlan(events, publicKey, "backup-fixture-1",
		events[0].AccountRef, events[0].RecordingRef, evaluatedAt)
	if err != nil {
		t.Fatal(err)
	}
	second, err := verifyRestorePlan(events, publicKey, "backup-fixture-1",
		events[0].AccountRef, events[0].RecordingRef, evaluatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("read-only restore plan changed between identical evaluations: first=%+v second=%+v", first, second)
	}
	if !reflect.DeepEqual(events, before) {
		t.Fatal("read-only restore plan mutated the verified tombstone events")
	}
}
