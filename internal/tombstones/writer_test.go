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
	if err = writer.AppendRetentionHoldCreated("user-1", "recording-1", "hold-1", "legal_hold", nil); err != nil {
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
	if err = writer.AppendRetentionHoldCreated("user-3", "recording-3", "hold-3", "legal_hold", nil); err != nil {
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
