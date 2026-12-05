package tombstones

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriterAppendsOpaqueAccountAndRecordingEventsIdempotently(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "register.jsonl")
	identifierKey := bytes.Repeat([]byte{0x4a}, 32)
	writer, err := NewWriter(path, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendAccountDeleted("user-123"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendAccountDeleted("user-123"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRecordingDeleted("user-123", "recording-456", "user_requested"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRecordingDeleted("user-123", "recording-456", "user_requested"); err != nil {
		t.Fatal(err)
	}

	events, err := Verify(path, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].EventType != "account_deleted" ||
		events[1].EventType != "recording_deleted" || events[1].ReasonCode != "user_requested" {
		t.Fatalf("unexpected idempotent event stream: %+v", events)
	}
	if events[0].AccountRef == "user-123" || events[1].AccountRef == "user-123" ||
		events[1].RecordingRef == "recording-456" {
		t.Fatal("tombstone register exposed canonical account or recording identifiers")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "user-123") || strings.Contains(string(raw), "recording-456") {
		t.Fatal("tombstone register contains a raw canonical identifier")
	}
}

func TestWriterRejectsInvalidConfigurationAndReason(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = NewWriter(filepath.Join(t.TempDir(), "invalid-key.jsonl"), []byte("short"), bytes.Repeat([]byte{1}, 32)); err == nil {
		t.Fatal("invalid signing key must be rejected")
	}
	if _, err = NewWriter("relative-register.jsonl", privateKey, bytes.Repeat([]byte{1}, 32)); err == nil {
		t.Fatal("relative register path must be rejected")
	}
	writer, err := NewWriter(filepath.Join(t.TempDir(), "register.jsonl"), privateKey, bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRecordingDeleted("user-123", "recording-456", "free-form-personal-data"); err == nil {
		t.Fatal("unbounded deletion reason must be rejected")
	}
}

func TestWriterAppendsRetentionHoldLifecycleWithoutContent(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "register.jsonl")
	identifierKey := bytes.Repeat([]byte{0x5c}, 32)
	writer, err := NewWriter(path, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Date(2030, 1, 2, 3, 4, 5, 0, time.FixedZone("test", 3600))
	if err = writer.AppendRetentionHoldCreated("user-1", "recording-1", "hold-1", "legal_hold", strings.Repeat("a", 64), "privacy-operator", &expiry); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldCreated("user-1", "recording-1", "hold-1", "legal_hold", strings.Repeat("a", 64), "privacy-operator", &expiry); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldReleased("user-1", "recording-1", "hold-1", "hold_lifted", "security-operator"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldReleased("user-1", "recording-1", "hold-1", "hold_lifted", "security-operator"); err != nil {
		t.Fatal(err)
	}

	events, err := Verify(path, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].EventType != "retention_hold_created" ||
		events[1].EventType != "retention_hold_released" {
		t.Fatalf("unexpected hold lifecycle events: %+v", events)
	}
	if events[0].AccountRef == "" || events[0].RecordingRef == "" ||
		events[0].HoldRef == "" || events[0].ExpiresAt == nil ||
		events[0].ExpiresAt.Location() != time.UTC {
		t.Fatalf("hold event lacks normalized opaque references or UTC expiry: %+v", events[0])
	}
	if events[0].SchemaVersion != SchemaVersion || events[0].ReferenceHash != strings.Repeat("a", 64) ||
		events[0].ActorRole != "privacy-operator" || events[1].ActorRole != "security-operator" {
		t.Fatalf("schema v2 did not preserve non-sensitive hold evidence metadata: %+v", events)
	}
	if events[0].HoldRef != events[1].HoldRef || events[0].RecordingRef != events[1].RecordingRef {
		t.Fatal("hold release must reference the same opaque hold and recording")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"user-1", "recording-1", "hold-1"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("tombstone register disclosed canonical identifier %q", secret)
		}
	}
}

func TestWriterRejectsInvalidRetentionHoldEvents(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := NewWriter(filepath.Join(t.TempDir(), "register.jsonl"), privateKey, bytes.Repeat([]byte{0x6d}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldCreated("user-1", "recording-1", "hold-1", "free-form", strings.Repeat("a", 64), "privacy-operator", nil); err == nil {
		t.Fatal("unknown hold reason must be rejected")
	}
	if err = writer.AppendRetentionHoldReleased("user-1", "recording-1", "hold-1", "free-form", "privacy-operator"); err == nil {
		t.Fatal("unknown release reason must be rejected")
	}
	if err = writer.AppendRetentionHoldCreated("user-1", "recording-1", "hold-1", "legal_hold", strings.Repeat("a", 64), "privacy-operator", nil); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldCreated("user-1", "recording-1", "hold-1", "investigation", strings.Repeat("a", 64), "privacy-operator", nil); err == nil {
		t.Fatal("reusing a hold event ID with different intent must fail closed")
	}
}

func TestWriterRejectsRetentionHoldReplayWithChangedExpiry(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := NewWriter(filepath.Join(t.TempDir(), "register.jsonl"), privateKey, bytes.Repeat([]byte{0x7e}, 32))
	if err != nil {
		t.Fatal(err)
	}
	firstExpiry := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	secondExpiry := firstExpiry.Add(24 * time.Hour)
	if err = writer.AppendRetentionHoldCreated("user-2", "recording-2", "hold-2", "legal_hold", strings.Repeat("b", 64), "compliance-operator", &firstExpiry); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldCreated("user-2", "recording-2", "hold-2", "legal_hold", strings.Repeat("b", 64), "compliance-operator", &secondExpiry); err == nil {
		t.Fatal("replaying a hold with a changed expiry must fail closed")
	}
}

func TestWriterRejectsHoldReleaseWithoutMatchingPriorCreate(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := NewWriter(filepath.Join(t.TempDir(), "register.jsonl"), privateKey, bytes.Repeat([]byte{0x2a}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldReleased("user-3", "recording-3", "hold-3", "hold_lifted", "security-operator"); err == nil {
		t.Fatal("release without a prior create must fail closed")
	}
	if err = writer.AppendRetentionHoldCreated("user-3", "recording-3", "hold-3", "legal_hold", strings.Repeat("c", 64), "privacy-operator", nil); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldReleased("another-user", "recording-3", "hold-3", "hold_lifted", "security-operator"); err == nil {
		t.Fatal("hold release by a different account must fail closed")
	}
	if err = writer.AppendRetentionHoldReleased("user-3", "another-recording", "hold-3", "hold_lifted", "security-operator"); err == nil {
		t.Fatal("hold release for a different recording must fail closed")
	}
	if err = writer.AppendRetentionHoldReleased("user-3", "recording-3", "hold-3", "hold_lifted", "security-operator"); err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldReleased("user-3", "recording-3", "hold-3", "hold_lifted", "security-operator"); err != nil {
		t.Fatal("identical release replay must be idempotent:", err)
	}
}


func TestVerifySupportsLegacyV1AndCurrentV2HoldEvents(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mixed-register.jsonl")
	identifierKey := bytes.Repeat([]byte{0x31}, 32)
	accountRef, err := OpaqueRef(identifierKey, "account", "user-legacy")
	if err != nil {
		t.Fatal(err)
	}
	recordingRef, err := OpaqueRef(identifierKey, "recording", "recording-legacy")
	if err != nil {
		t.Fatal(err)
	}
	holdRef, err := OpaqueRef(identifierKey, "hold", "recording-legacy\x00hold-legacy")
	if err != nil {
		t.Fatal(err)
	}
	eventID, err := OpaqueRef(identifierKey, "event:retention_hold_created", "hold-legacy")
	if err != nil {
		t.Fatal(err)
	}
	legacy := Event{
		SchemaVersion: LegacySchemaVersion, EventID: eventID, EventType: "retention_hold_created",
		AccountRef: accountRef, RecordingRef: recordingRef, HoldRef: holdRef, ReasonCode: "legal_hold",
	}
	if _, err = Append(path, legacy, privateKey); err != nil {
		t.Fatalf("append legacy v1 hold event: %v", err)
	}
	writer, err := NewWriter(path, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldCreated("user-legacy", "recording-legacy", "hold-legacy",
		"legal_hold", strings.Repeat("c", 64), "privacy-operator", nil); err != nil {
		t.Fatalf("identical retry of a legacy v1 create must remain idempotent: %v", err)
	}
	legacyRetryEvents, err := Verify(path, publicKey)
	if err != nil || len(legacyRetryEvents) != 1 || legacyRetryEvents[0].SchemaVersion != LegacySchemaVersion ||
		legacyRetryEvents[0].ReferenceHash != "" || legacyRetryEvents[0].ActorRole != "" {
		t.Fatalf("legacy v1 event was rewritten or duplicated: %+v err=%v", legacyRetryEvents, err)
	}
	if err = writer.AppendRetentionHoldReleased("user-legacy", "recording-legacy", "hold-legacy", "hold_lifted", "security-operator"); err != nil {
		t.Fatalf("append current v2 release event after legacy v1 create: %v", err)
	}
	events, err := Verify(path, publicKey)
	if err != nil {
		t.Fatalf("verify mixed v1/v2 register: %v", err)
	}
	if len(events) != 2 || events[0].SchemaVersion != LegacySchemaVersion ||
		events[1].SchemaVersion != SchemaVersion || events[0].ReferenceHash != "" ||
		events[0].ActorRole != "" || events[1].ActorRole != "security-operator" {
		t.Fatalf("mixed schema register did not preserve legacy and v2 semantics: %+v", events)
	}
}

func TestV2HoldEventsRejectInvalidEvidenceMetadata(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "invalid-v2.jsonl")
	for _, event := range []Event{
		{SchemaVersion: SchemaVersion, EventID: strings.Repeat("1", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "legal_hold", ReferenceHash: "not-a-hash", ActorRole: "privacy-operator"},
		{SchemaVersion: SchemaVersion, EventID: strings.Repeat("2", 64), EventType: "retention_hold_created",
			AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), HoldRef: strings.Repeat("c", 64),
			ReasonCode: "legal_hold", ReferenceHash: strings.Repeat("a", 64), ActorRole: "root"},
	} {
		if _, err = Append(path, event, privateKey); err == nil {
			t.Fatal("schema v2 hold event with invalid evidence metadata must be rejected")
		}
	}
}


func TestV2ReleaseRetryRecognizesLegacyV1Release(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "legacy-release.jsonl")
	identifierKey := bytes.Repeat([]byte{0x41}, 32)
	accountRef, err := OpaqueRef(identifierKey, "account", "user-legacy")
	if err != nil {
		t.Fatal(err)
	}
	recordingRef, err := OpaqueRef(identifierKey, "recording", "recording-legacy")
	if err != nil {
		t.Fatal(err)
	}
	holdRef, err := OpaqueRef(identifierKey, "hold", "recording-legacy\x00hold-legacy")
	if err != nil {
		t.Fatal(err)
	}
	createID, err := OpaqueRef(identifierKey, "event:retention_hold_created", "hold-legacy")
	if err != nil {
		t.Fatal(err)
	}
	releaseID, err := OpaqueRef(identifierKey, "event:retention_hold_released", "hold-legacy")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []Event{
		{SchemaVersion: LegacySchemaVersion, EventID: createID, EventType: "retention_hold_created",
			AccountRef: accountRef, RecordingRef: recordingRef, HoldRef: holdRef, ReasonCode: "legal_hold"},
		{SchemaVersion: LegacySchemaVersion, EventID: releaseID, EventType: "retention_hold_released",
			AccountRef: accountRef, RecordingRef: recordingRef, HoldRef: holdRef, ReasonCode: "hold_lifted"},
	} {
		if _, err = Append(path, event, privateKey); err != nil {
			t.Fatalf("append legacy event: %v", err)
		}
	}
	writer, err := NewWriter(path, privateKey, identifierKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.AppendRetentionHoldReleasedWithRef("user-legacy", "recording-legacy", holdRef,
		"hold_lifted", "security-operator"); err != nil {
		t.Fatalf("v2 retry of an identical v1 release must be idempotent: %v", err)
	}
	events, err := Verify(path, publicKey)
	if err != nil || len(events) != 2 || events[1].SchemaVersion != LegacySchemaVersion ||
		events[1].ActorRole != "" {
		t.Fatalf("legacy release was rewritten or duplicated: %+v err=%v", events, err)
	}
}
