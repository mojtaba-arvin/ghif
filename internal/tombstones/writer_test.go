package tombstones

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
