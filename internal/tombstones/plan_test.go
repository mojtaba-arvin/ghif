package tombstones

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func signedPlanEvents(t *testing.T, input ...Event) (ed25519.PublicKey, []Event) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "register.jsonl")
	for _, event := range input {
		if _, err = Append(path, event, privateKey); err != nil {
			t.Fatal(err)
		}
	}
	events, err := Verify(path, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	return publicKey, events
}


func checkpointForPlan(publicKey ed25519.PublicKey, snapshot RestoreSnapshot, sequence uint64, eventHash string) RestoreCheckpoint {
	return RestoreCheckpoint{
		BackupID: snapshot.BackupID, Sequence: sequence, EventHash: eventHash,
		SourceKeyFingerprint: PublicKeyFingerprint(publicKey),
	}
}

func baseSnapshot(sequence uint64, hash string) RestoreSnapshot {
	return RestoreSnapshot{
		BackupID: "backup-2026-12-05", RegisterSequence: sequence, RegisterHash: hash,
		Accounts: []SnapshotAccount{{Ref: strings.Repeat("a", 64)}},
		Recordings: []SnapshotRecording{{
			Ref: strings.Repeat("b", 64), AccountRef: strings.Repeat("a", 64),
			ObjectPresent: true, ResultRows: 2, ProviderReferences: 1,
		}},
	}
}

func TestBuildReadOnlyPlanIsDeterministicAndFencesDeletedAccount(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("1", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64),
	})
	snapshot := baseSnapshot(0, "")
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	first, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""), snapshot, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""), snapshot, now)
	if err != nil {
		t.Fatal(err)
	}
	if first.PlanHash == "" || first.PlanHash != second.PlanHash || first.PlanID != second.PlanID ||
		first.SourceKeyFingerprint != PublicKeyFingerprint(publicKey) {
		t.Fatalf("plan is not deterministic: first=%+v second=%+v", first, second)
	}
	if len(first.Actions) != 2 || first.Actions[0].Operation != "fence_account" ||
		first.Actions[1].Operation != "cleanup_recording" || first.Summary.RecordingsToClean != 1 {
		t.Fatalf("unexpected account replay plan: %+v", first)
	}
}

func TestBuildReadOnlyPlanPreservesActiveHold(t *testing.T) {
	expiry := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	publicKey, events := signedPlanEvents(t,
		Event{SchemaVersion: SchemaVersion, EventID: strings.Repeat("2", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "legal_hold", ExpiresAt: &expiry, ReferenceHash: strings.Repeat("d", 64), ActorRole: "privacy-operator"},
		Event{EventID: strings.Repeat("3", 64), EventType: "recording_deleted",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
	)
	snapshot := baseSnapshot(0, "")
	plan, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""), snapshot,
		time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 2 || plan.Actions[0].Operation != "restore_hold" ||
		plan.Actions[1].Operation != "preserve_held_recording" {
		t.Fatalf("active hold did not fence deletion: %+v", plan.Actions)
	}
	if plan.Summary.RetentionExceptions != 1 || len(plan.Conflicts) != 1 ||
		plan.Conflicts[0].Code != "active_hold_preserved" {
		t.Fatalf("active hold exception was not surfaced: %+v", plan)
	}
}

func TestBuildReadOnlyPlanAllowsCleanupAfterSignedHoldRelease(t *testing.T) {
	publicKey, events := signedPlanEvents(t,
		Event{SchemaVersion: SchemaVersion, EventID: strings.Repeat("4", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "legal_hold", ReferenceHash: strings.Repeat("d", 64), ActorRole: "privacy-operator"},
		Event{
			SchemaVersion: SchemaVersion,
			EventID:       strings.Repeat("5", 64),
			EventType:     "retention_hold_released",
			AccountRef:    strings.Repeat("a", 64),
			RecordingRef:  strings.Repeat("b", 64),
			HoldRef:       strings.Repeat("c", 64),
			ReasonCode:    "hold_lifted",
			ActorRole:     "security-operator",
		},
		Event{EventID: strings.Repeat("6", 64), EventType: "recording_deleted",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
	)
	snapshot := baseSnapshot(0, "")
	plan, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""), snapshot,
		time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 3 || plan.Actions[0].Operation != "restore_hold" ||
		plan.Actions[1].Operation != "release_hold" || plan.Actions[2].Operation != "cleanup_recording" {
		t.Fatalf("released hold did not allow cleanup: %+v", plan.Actions)
	}
}

func TestBuildReadOnlyPlanRequiresExactSnapshotCheckpoint(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("7", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64),
	})
	snapshot := baseSnapshot(0, "")
	checkpoint := checkpointForPlan(publicKey, snapshot, 1, events[0].EventHash)
	if _, err := BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot, time.Now().UTC()); err == nil {
		t.Fatal("snapshot/register checkpoint mismatch must fail closed")
	}
}

func TestBuildReadOnlyPlanRejectsInvalidSignature(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("8", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64),
	})
	events[0].Signature = strings.Repeat("0", 128)
	snapshot := baseSnapshot(0, "")
	if _, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""), snapshot,
		time.Now().UTC()); err == nil {
		t.Fatal("invalid register signature must fail closed")
	}
}

func TestBuildReadOnlyPlanRequiresManualRecoveryForLegacyActiveHold(t *testing.T) {
	publicKey, events := signedPlanEvents(t,
		Event{SchemaVersion: LegacySchemaVersion, EventID: strings.Repeat("9", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "legal_hold"},
		Event{EventID: strings.Repeat("e", 64), EventType: "recording_deleted",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"},
	)
	snapshot := baseSnapshot(0, "")
	plan, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""), snapshot,
		time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Conflicts) < 1 {
		t.Fatalf("legacy active hold must require manual recovery: %+v", plan)
	}
	found := false
	for _, conflict := range plan.Conflicts {
		if conflict.Code == "manual_recovery_required" {
			found = true
		}
	}
	if !found {
		t.Fatalf("manual recovery conflict missing: %+v", plan.Conflicts)
	}
}

func TestBuildReadOnlyPlanAllowsCleanupAfterHoldExpiry(t *testing.T) {
	expiresAt := time.Now().UTC().Add(time.Hour)
	evaluatedAt := expiresAt.Add(time.Second)
	publicKey, events := signedPlanEvents(t,
		Event{
			SchemaVersion: SchemaVersion, EventID: strings.Repeat("f", 64),
			EventType: "retention_hold_created", AccountRef: strings.Repeat("a", 64),
			RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "legal_hold", ExpiresAt: &expiresAt,
			ReferenceHash: strings.Repeat("d", 64), ActorRole: "privacy-operator",
		},
		Event{
			EventID: strings.Repeat("e", 64), EventType: "recording_deleted",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64),
			ReasonCode: "user_requested",
		},
	)
	snapshot := baseSnapshot(0, "")
	plan, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""), snapshot, evaluatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 2 || plan.Actions[0].Operation != "restore_hold" ||
		plan.Actions[1].Operation != "cleanup_recording" {
		t.Fatalf("expired hold must not block cleanup: %+v", plan.Actions)
	}
	if plan.Summary.RecordingsToClean != 1 || plan.Summary.RetentionExceptions != 0 || len(plan.Conflicts) != 0 {
		t.Fatalf("expired hold must not be reported as an active retention exception: %+v", plan)
	}
}

func TestBuildReadOnlyPlanRejectsSnapshotHoldOnWrongRecording(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		SchemaVersion: SchemaVersion, EventID: strings.Repeat("a", 64),
		EventType: "retention_hold_created", AccountRef: strings.Repeat("a", 64),
		RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
		ReasonCode: "legal_hold", ReferenceHash: strings.Repeat("d", 64), ActorRole: "privacy-operator",
	})
	snapshot := baseSnapshot(1, events[0].EventHash)
	snapshot.Recordings = append(snapshot.Recordings, SnapshotRecording{
		Ref:                strings.Repeat("e", 64),
		AccountRef:         strings.Repeat("a", 64),
		Holds: []SnapshotHold{{
			Ref:               strings.Repeat("c", 64),
			ReasonCode:        "legal_hold",
			ReferenceHash:     strings.Repeat("d", 64),
			ActorRole:         "privacy-operator",
		}},
	})
	plan, err := BuildReadOnlyPlan(events, publicKey,
		checkpointForPlan(publicKey, snapshot, 1, events[0].EventHash),
		snapshot, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, conflict := range plan.Conflicts {
		if conflict.Code == "snapshot_hold_scope_mismatch" {
			found = true
		}
	}
	if !found {
		t.Fatalf("snapshot hold attached to the wrong recording must fail closed: %+v", plan.Conflicts)
	}
}

func TestBuildReadOnlyPlanDeduplicatesAccountAndRecordingDeletion(t *testing.T) {
	publicKey, events := signedPlanEvents(t,
		Event{
			EventID:     strings.Repeat("1", 64),
			EventType:   "account_deleted",
			AccountRef:  strings.Repeat("a", 64),
		},
		Event{
			EventID:      strings.Repeat("2", 64),
			EventType:    "recording_deleted",
			AccountRef:   strings.Repeat("a", 64),
			RecordingRef: strings.Repeat("b", 64),
			ReasonCode:   "user_requested",
		},
	)
	snapshot := baseSnapshot(0, "")
	plan, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""),
		snapshot, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 2 || plan.Actions[0].Operation != "fence_account" ||
		plan.Actions[1].Operation != "cleanup_recording" || plan.Summary.RecordingsToClean != 1 {
		t.Fatalf("account and recording deletion must produce one cleanup action: %+v", plan)
	}
}

func TestBuildReadOnlyPlanSchedulesCleanupAfterHoldRelease(t *testing.T) {
	publicKey, events := signedPlanEvents(t,
		Event{
			SchemaVersion:  SchemaVersion,
			EventID:        strings.Repeat("3", 64),
			EventType:      "retention_hold_created",
			AccountRef:     strings.Repeat("a", 64),
			RecordingRef:   strings.Repeat("b", 64),
			HoldRef:        strings.Repeat("c", 64),
			ReasonCode:     "legal_hold",
			ReferenceHash:  strings.Repeat("d", 64),
			ActorRole:      "privacy-operator",
		},
		Event{
			EventID:      strings.Repeat("4", 64),
			EventType:    "recording_deleted",
			AccountRef:   strings.Repeat("a", 64),
			RecordingRef: strings.Repeat("b", 64),
			ReasonCode:   "user_requested",
		},
		Event{SchemaVersion: SchemaVersion, EventID: strings.Repeat("5", 64), EventType: "retention_hold_released",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "hold_lifted", ActorRole: "security-operator"},
	)
	snapshot := baseSnapshot(0, "")
	plan, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""),
		snapshot, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 4 ||
		plan.Actions[0].Operation != "restore_hold" ||
		plan.Actions[1].Operation != "preserve_held_recording" ||
		plan.Actions[2].Operation != "release_hold" ||
		plan.Actions[3].Operation != "cleanup_recording" ||
		plan.Actions[3].Outcome != "apply_after_hold_release" {
		t.Fatalf("release must make the previously held deletion claimable: %+v", plan.Actions)
	}
	if plan.Summary.RecordingsToClean != 1 {
		t.Fatalf("expected one cleanup after release, got %+v", plan.Summary)
	}
}

func TestBuildReadOnlyPlanRejectsWrongRegisterSourceIdentity(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("a", 64), EventType: "account_deleted", AccountRef: strings.Repeat("b", 64),
	})
	otherKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := baseSnapshot(0, "")
	checkpoint := checkpointForPlan(otherKey, snapshot, 0, "")
	if _, err := BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot, time.Now().UTC()); err == nil {
		t.Fatal("checkpoint from another register source must fail closed")
	}
}

func TestBuildReadOnlyPlanRejectsSequenceGap(t *testing.T) {
	publicKey, events := signedPlanEvents(t,
		Event{EventID: strings.Repeat("b", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)},
		Event{EventID: strings.Repeat("c", 64), EventType: "recording_deleted",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("d", 64), ReasonCode: "user_requested"},
	)
	events[1].Sequence = 3
	snapshot := baseSnapshot(0, "")
	if _, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""),
		snapshot, time.Now().UTC()); err == nil {
		t.Fatal("register sequence gap must fail closed")
	}
}

func TestBuildReadOnlyPlanDoesNotCrossAccountBoundary(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("d", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64),
	})
	snapshot := baseSnapshot(0, "")
	snapshot.Recordings[0].AccountRef = strings.Repeat("e", 64)
	plan, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""),
		snapshot, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 1 || plan.Actions[0].Operation != "fence_account" ||
		plan.Summary.RecordingsToClean != 0 {
		t.Fatalf("account deletion crossed into another account's recording: %+v", plan)
	}
}

func TestBuildReadOnlyPlanDoesNotMutateSnapshotInput(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("e", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64),
	})
	snapshot := baseSnapshot(0, "")
	snapshot.Recordings[0].Holds = []SnapshotHold{
		{Ref: strings.Repeat("f", 64), ReasonCode: "legal_hold"},
		{Ref: strings.Repeat("c", 64), ReasonCode: "investigation"},
	}
	before := append([]SnapshotHold(nil), snapshot.Recordings[0].Holds...)
	if _, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""),
		snapshot, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	for i := range before {
		if snapshot.Recordings[0].Holds[i] != before[i] {
			t.Fatalf("planner mutated caller snapshot at index %d", i)
		}
	}
}

func TestBuildReadOnlyPlanRejectsMissingSourceFingerprint(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("f", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64),
	})
	snapshot := baseSnapshot(0, "")
	checkpoint := checkpointForPlan(publicKey, snapshot, 0, "")
	checkpoint.SourceKeyFingerprint = ""
	if _, err := BuildReadOnlyPlan(events, publicKey, checkpoint, snapshot, time.Now().UTC()); err == nil {
		t.Fatal("missing register source identity must fail closed")
	}
}

func TestBuildReadOnlyPlanRejectsUnknownEventType(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("f", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64),
	})
	events[0].EventType = "unknown_event"
	snapshot := baseSnapshot(0, "")
	if _, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""),
		snapshot, time.Now().UTC()); err == nil {
		t.Fatal("unknown event type must fail closed")
	}
}

func TestBuildReadOnlyPlanRequiresManualRecoveryForLegacyHoldAtCheckpoint(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		SchemaVersion: LegacySchemaVersion, EventID: strings.Repeat("a", 64),
		EventType: "retention_hold_created", AccountRef: strings.Repeat("a", 64),
		RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
		ReasonCode: "legal_hold",
	})
	snapshot := baseSnapshot(1, events[0].EventHash)
	snapshot.Recordings[0].Holds = []SnapshotHold{{
		Ref: strings.Repeat("c", 64), ReasonCode: "legal_hold",
	}}
	plan, err := BuildReadOnlyPlan(events, publicKey,
		checkpointForPlan(publicKey, snapshot, 1, events[0].EventHash), snapshot, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, conflict := range plan.Conflicts {
		if conflict.Code == "manual_recovery_required" {
			found = true
		}
	}
	if !found {
		t.Fatalf("legacy active hold present at restore checkpoint must require manual recovery: %+v", plan.Conflicts)
	}
}

func TestBuildReadOnlyPlanRejectsTamperedEventHash(t *testing.T) {
	publicKey, events := signedPlanEvents(t, Event{
		EventID: strings.Repeat("a", 64), EventType: "account_deleted", AccountRef: strings.Repeat("b", 64),
	})
	events[0].EventHash = strings.Repeat("0", 64)
	snapshot := baseSnapshot(0, "")
	if _, err := BuildReadOnlyPlan(events, publicKey, checkpointForPlan(publicKey, snapshot, 0, ""),
		snapshot, time.Now().UTC()); err == nil {
		t.Fatal("tampered event hash must fail closed")
	}
}
