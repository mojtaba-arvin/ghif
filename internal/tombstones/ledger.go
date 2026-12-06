package tombstones

import (
	"bufio"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
)

const (
	SchemaVersion       = 2
	LegacySchemaVersion = 1
	maxLineBytes        = 1 << 20
)

var ErrInvalidRegister = errors.New("deletion tombstone register is invalid")

type Event struct {
	SchemaVersion int        `json:"schema_version"`
	Sequence      uint64     `json:"sequence"`
	EventID       string     `json:"event_id"`
	PreviousHash  string     `json:"previous_event_hash"`
	EventHash     string     `json:"event_hash"`
	CreatedAt     time.Time  `json:"created_at"`
	EventType     string     `json:"event_type"`
	AccountRef    string     `json:"account_ref,omitempty"`
	RecordingRef  string     `json:"recording_ref,omitempty"`
	HoldRef       string     `json:"hold_ref,omitempty"`
	ReasonCode    string     `json:"reason_code,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	ReferenceHash string     `json:"reference_hash,omitempty"`
	ActorRole     string     `json:"actor_role,omitempty"`
	Signature     string     `json:"signature"`
}

type unsignedEvent struct {
	SchemaVersion int        `json:"schema_version"`
	Sequence      uint64     `json:"sequence"`
	EventID       string     `json:"event_id"`
	PreviousHash  string     `json:"previous_event_hash"`
	CreatedAt     time.Time  `json:"created_at"`
	EventType     string     `json:"event_type"`
	AccountRef    string     `json:"account_ref,omitempty"`
	RecordingRef  string     `json:"recording_ref,omitempty"`
	HoldRef       string     `json:"hold_ref,omitempty"`
	ReasonCode    string     `json:"reason_code,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	ReferenceHash string     `json:"reference_hash,omitempty"`
	ActorRole     string     `json:"actor_role,omitempty"`
}

func OpaqueRef(key []byte, kind, canonicalID string) (string, error) {
	if len(key) < 32 || kind == "" || canonicalID == "" {
		return "", ErrInvalidRegister
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("ghif-tombstone-v1\x00" + kind + "\x00" + canonicalID))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func Append(path string, event Event, privateKey ed25519.PrivateKey) (Event, error) {
	if event.SchemaVersion == 0 {
		event.SchemaVersion = SchemaVersion
	}
	if len(privateKey) != ed25519.PrivateKeySize || !supportedSchemaVersion(event.SchemaVersion) || !validEvent(event) {
		return Event{}, ErrInvalidRegister
	}
	file, err := openRegister(path, true)
	if err != nil {
		return Event{}, err
	}
	defer file.Close()
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return Event{}, fmt.Errorf("lock tombstone register: %w", err)
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)

	events, err := readAndVerify(file, privateKey.Public().(ed25519.PublicKey))
	if err != nil {
		return Event{}, err
	}
	for _, existing := range events {
		if existing.EventID == event.EventID {
			if sameIntent(existing, event) {
				return existing, nil
			}
			return Event{}, ErrInvalidRegister
		}
	}
	holdState := make(map[string]holdLifecycle)
	for _, existing := range events {
		if err = applyHoldLifecycle(holdState, existing); err != nil {
			return Event{}, err
		}
	}
	if err = applyHoldLifecycle(holdState, event); err != nil {
		return Event{}, err
	}
	event.Sequence = uint64(len(events) + 1)
	event.PreviousHash = ""
	if len(events) > 0 {
		event.PreviousHash = events[len(events)-1].EventHash
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	} else {
		event.CreatedAt = event.CreatedAt.UTC()
	}
	unsigned := toUnsigned(event)
	payload, err := json.Marshal(unsigned)
	if err != nil {
		return Event{}, err
	}
	sum := sha256.Sum256(payload)
	event.EventHash = hex.EncodeToString(sum[:])
	signatureInput := append(append([]byte(nil), payload...), sum[:]...)
	event.Signature = hex.EncodeToString(ed25519.Sign(privateKey, signatureInput))
	encoded, err := json.Marshal(event)
	if err != nil {
		return Event{}, err
	}
	if _, err = file.Seek(0, 2); err != nil {
		return Event{}, err
	}
	if _, err = file.Write(append(encoded, '\n')); err != nil {
		return Event{}, fmt.Errorf("append tombstone event: %w", err)
	}
	if err = file.Sync(); err != nil {
		return Event{}, fmt.Errorf("sync tombstone register: %w", err)
	}
	return event, nil
}

func Verify(path string, publicKey ed25519.PublicKey) ([]Event, error) {
	if len(publicKey) != ed25519.PublicKeySize {
		return nil, ErrInvalidRegister
	}
	file, err := openRegister(path, false)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_SH); err != nil {
		return nil, fmt.Errorf("lock tombstone register for verification: %w", err)
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return readAndVerify(file, publicKey)
}

func openRegister(path string, create bool) (*os.File, error) {
	// O_NOFOLLOW closes the Lstat/OpenFile symlink race for the final path
	// component. The parent directory must still be operator-controlled.
	flags := syscall.O_NOFOLLOW
	if create {
		flags |= syscall.O_RDWR | syscall.O_CREAT
	} else {
		flags |= syscall.O_RDONLY
	}
	fd, err := syscall.Open(path, flags, 0600)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, ErrInvalidRegister
		}
		return nil, fmt.Errorf("open tombstone register: %w", err)
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, ErrInvalidRegister
	}
	if create {
		if err = file.Chmod(0600); err != nil {
			file.Close()
			return nil, err
		}
	}
	return file, nil
}

func readAndVerify(file *os.File, publicKey ed25519.PublicKey) ([]Event, error) {
	if _, err := file.Seek(0, 0); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), maxLineBytes)
	events := make([]Event, 0)
	seen := make(map[string]struct{})
	holdState := make(map[string]holdLifecycle)
	var previous string
	for scanner.Scan() {
		var event Event
		decoder := json.NewDecoder(strings.NewReader(scanner.Text()))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&event); err != nil || !validEvent(event) {
			return nil, ErrInvalidRegister
		}
		var trailing any
		if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
			return nil, ErrInvalidRegister
		}
		if !supportedSchemaVersion(event.SchemaVersion) || event.Sequence != uint64(len(events)+1) ||
			event.PreviousHash != previous || event.EventID == "" {
			return nil, ErrInvalidRegister
		}
		if _, exists := seen[event.EventID]; exists {
			return nil, ErrInvalidRegister
		}
		unsigned, err := json.Marshal(toUnsigned(event))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(unsigned)
		if !hmac.Equal([]byte(event.EventHash), []byte(hex.EncodeToString(sum[:]))) {
			return nil, ErrInvalidRegister
		}
		signature, err := hex.DecodeString(event.Signature)
		if err != nil || !ed25519.Verify(publicKey, append(unsigned, sum[:]...), signature) {
			return nil, ErrInvalidRegister
		}
		if err = applyHoldLifecycle(holdState, event); err != nil {
			return nil, err
		}
		previous = event.EventHash
		seen[event.EventID] = struct{}{}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read tombstone register: %w", err)
	}
	return events, nil
}

func supportedSchemaVersion(version int) bool {
	return version == LegacySchemaVersion || version == SchemaVersion
}

func validEvent(event Event) bool {
	if !validReferenceHash(event.EventID) || !supportedSchemaVersion(event.SchemaVersion) {
		return false
	}
	switch event.EventType {
	case "account_deleted":
		return validReferenceHash(event.AccountRef) && event.RecordingRef == "" && event.HoldRef == "" &&
			event.ReferenceHash == "" && event.ActorRole == ""
	case "recording_deleted":
		return validReferenceHash(event.AccountRef) && validReferenceHash(event.RecordingRef) && event.HoldRef == "" &&
			event.ReferenceHash == "" && event.ActorRole == "" &&
			(event.ReasonCode == "user_requested" || event.ReasonCode == "retention_expired")
	case "retention_hold_created":
		if !validReferenceHash(event.AccountRef) || !validReferenceHash(event.RecordingRef) || !validReferenceHash(event.HoldRef) ||
			(event.ReasonCode != "legal_hold" && event.ReasonCode != "regulatory_retention" && event.ReasonCode != "investigation") {
			return false
		}
		if event.SchemaVersion == LegacySchemaVersion {
			return event.ReferenceHash == "" && event.ActorRole == ""
		}
		return validReferenceHash(event.ReferenceHash) && validActorRole(event.ActorRole)
	case "retention_hold_released":
		if event.AccountRef == "" || event.RecordingRef == "" || event.HoldRef == "" ||
			(event.ReasonCode != "hold_lifted" && event.ReasonCode != "expiry_confirmed" &&
				event.ReasonCode != "superseded" && event.ReasonCode != "other") {
			return false
		}
		if event.SchemaVersion == LegacySchemaVersion {
			return event.ReferenceHash == "" && event.ActorRole == ""
		}
		return event.ReferenceHash == "" && validActorRole(event.ActorRole)
	default:
		return false
	}
}

func validReferenceHash(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validActorRole(value string) bool {
	switch value {
	case "privacy-operator", "security-operator", "compliance-operator", "system-operator":
		return true
	default:
		return false
	}
}

func toUnsigned(event Event) unsignedEvent {
	return unsignedEvent{
		SchemaVersion: event.SchemaVersion, Sequence: event.Sequence, EventID: event.EventID,
		PreviousHash: event.PreviousHash, CreatedAt: event.CreatedAt, EventType: event.EventType,
		AccountRef: event.AccountRef, RecordingRef: event.RecordingRef, HoldRef: event.HoldRef,
		ReasonCode: event.ReasonCode, ExpiresAt: event.ExpiresAt, ReferenceHash: event.ReferenceHash, ActorRole: event.ActorRole,
	}
}

func sameIntent(a, b Event) bool {
	if a.EventType != b.EventType || a.AccountRef != b.AccountRef ||
		a.RecordingRef != b.RecordingRef || a.HoldRef != b.HoldRef ||
		a.ReasonCode != b.ReasonCode {
		return false
	}
	if a.ExpiresAt == nil || b.ExpiresAt == nil {
		if a.ExpiresAt != nil || b.ExpiresAt != nil {
			return false
		}
	} else if !a.ExpiresAt.Equal(*b.ExpiresAt) {
		return false
	}
	// A legacy v1 event cannot contain the v2 evidence metadata. An identical
	// retry must remain idempotent without rewriting or re-signing that event.
	if a.SchemaVersion == LegacySchemaVersion && b.SchemaVersion == SchemaVersion &&
		a.ReferenceHash == "" && a.ActorRole == "" {
		return true
	}
	if b.SchemaVersion == LegacySchemaVersion && a.SchemaVersion == SchemaVersion &&
		b.ReferenceHash == "" && b.ActorRole == "" {
		return true
	}
	return a.ReferenceHash == b.ReferenceHash && a.ActorRole == b.ActorRole
}

type holdLifecycle struct {
	accountRef   string
	recordingRef string
	released     bool
}

func applyHoldLifecycle(state map[string]holdLifecycle, event Event) error {
	switch event.EventType {
	case "retention_hold_created":
		if _, exists := state[event.HoldRef]; exists {
			return ErrInvalidRegister
		}
		state[event.HoldRef] = holdLifecycle{
			accountRef: event.AccountRef, recordingRef: event.RecordingRef,
		}
	case "retention_hold_released":
		hold, exists := state[event.HoldRef]
		if !exists || hold.released || hold.accountRef != event.AccountRef ||
			hold.recordingRef != event.RecordingRef {
			return ErrInvalidRegister
		}
		hold.released = true
		state[event.HoldRef] = hold
	}
	return nil
}
