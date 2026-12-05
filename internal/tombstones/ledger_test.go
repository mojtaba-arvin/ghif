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

func TestAppendVerifyAndIdempotentRetry(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "register.jsonl")
	event := Event{EventID: strings.Repeat("1", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)}
	first, err := Append(path, event, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := Append(path, event, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if first.EventHash != retry.EventHash || first.Sequence != 1 {
		t.Fatalf("retry was not idempotent: first=%+v retry=%+v", first, retry)
	}
	events, err := Verify(path, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].EventID != event.EventID {
		t.Fatalf("unexpected verified events: %+v", events)
	}
}

func TestAppendBuildsVerifiableHashChain(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "register.jsonl")
	first, err := Append(path, Event{EventID: strings.Repeat("1", 64), EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)}, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Append(path, Event{EventID: strings.Repeat("2", 64), EventType: "recording_deleted", AccountRef: strings.Repeat("a", 64), RecordingRef: strings.Repeat("b", 64), ReasonCode: "user_requested"}, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if second.Sequence != 2 || second.PreviousHash != first.EventHash {
		t.Fatalf("invalid chain link: %+v", second)
	}
	if _, err = Verify(path, publicKey); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRejectsTamperingAndWrongKey(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPublic, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "register.jsonl")
	eventID := strings.Repeat("1", 64)
	if _, err = Append(path, Event{EventID: eventID, EventType: "account_deleted", AccountRef: strings.Repeat("a", 64)}, privateKey); err != nil {
		t.Fatal(err)
	}
	if _, err = Verify(path, otherPublic); err == nil {
		t.Fatal("expected wrong signing key to fail")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"event_id":"`+eventID+`"`)) {
		t.Fatal("expected serialized event ID in register")
	}
	data = bytes.Replace(data, []byte(`"event_id":"`+eventID+`"`), []byte(`"event_id":"`+strings.Repeat("2", 64)+`"`), 1)
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Verify(path, publicKey); err == nil {
		t.Fatal("expected tampered register to fail")
	}
}

func TestOpaqueRefIsDomainSeparated(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	account, err := OpaqueRef(key, "account", "00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	recording, err := OpaqueRef(key, "recording", "00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if account == recording {
		t.Fatal("identifier domains must not collide")
	}
}

func TestVerifyRejectsMissingRegister(t *testing.T) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "missing-register.jsonl")
	if _, err = Verify(path, publicKey); err == nil {
		t.Fatal("missing external tombstone source must fail closed")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("verification must not create a missing register: %v", err)
	}
}

func TestVerifyRejectsSymlink(t *testing.T) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err = os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "register")
	if err = os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err = Verify(link, publicKey); err == nil {
		t.Fatal("expected symlink register to fail")
	}
}
