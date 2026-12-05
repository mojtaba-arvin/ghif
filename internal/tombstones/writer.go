package tombstones

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

var ErrInvalidWriter = errors.New("deletion tombstone writer configuration is invalid")

// Writer appends content-free deletion intent to the independent signed register.
// It is deliberately separate from PostgreSQL so a database restore cannot roll
// back deletion intent.
type Writer struct {
	path          string
	privateKey    ed25519.PrivateKey
	identifierKey []byte
}

func NewWriter(path string, privateKey, identifierKey []byte) (*Writer, error) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) || len(identifierKey) < 32 {
		return nil, ErrInvalidWriter
	}
	var signingKey ed25519.PrivateKey
	switch len(privateKey) {
	case ed25519.SeedSize:
		signingKey = ed25519.NewKeyFromSeed(privateKey)
	case ed25519.PrivateKeySize:
		signingKey = ed25519.NewKeyFromSeed(privateKey[:ed25519.SeedSize])
		if !bytes.Equal(signingKey, privateKey) {
			return nil, ErrInvalidWriter
		}
	default:
		return nil, ErrInvalidWriter
	}
	return &Writer{
		path:          path,
		privateKey:    signingKey,
		identifierKey: append([]byte(nil), identifierKey...),
	}, nil
}

func (w *Writer) AppendAccountDeleted(userID string) error {
	if w == nil || userID == "" {
		return ErrInvalidWriter
	}
	accountRef, err := OpaqueRef(w.identifierKey, "account", userID)
	if err != nil {
		return err
	}
	eventID, err := OpaqueRef(w.identifierKey, "event:account_deleted", userID)
	if err != nil {
		return err
	}
	_, err = Append(w.path, Event{
		EventID:    eventID,
		EventType:  "account_deleted",
		AccountRef: accountRef,
	}, w.privateKey)
	return err
}

func (w *Writer) AppendRecordingDeleted(userID, recordingID, reasonCode string) error {
	if w == nil || userID == "" || recordingID == "" ||
		(reasonCode != "user_requested" && reasonCode != "retention_expired") {
		return ErrInvalidWriter
	}
	accountRef, err := OpaqueRef(w.identifierKey, "account", userID)
	if err != nil {
		return err
	}
	recordingRef, err := OpaqueRef(w.identifierKey, "recording", recordingID)
	if err != nil {
		return err
	}
	eventID, err := OpaqueRef(w.identifierKey, "event:recording_deleted", recordingID+"\x00"+reasonCode)
	if err != nil {
		return err
	}
	_, err = Append(w.path, Event{
		EventID:      eventID,
		EventType:    "recording_deleted",
		AccountRef:   accountRef,
		RecordingRef: recordingRef,
		ReasonCode:   reasonCode,
	}, w.privateKey)
	return err
}

// AppendRetentionHoldCreated records a content-free, independently verifiable
// hold event before the corresponding database transaction commits.
func (w *Writer) AppendRetentionHoldCreated(userID, recordingID, holdID, reasonCode, referenceHash, actorRole string, expiresAt *time.Time) error {
	if w == nil || userID == "" || recordingID == "" || holdID == "" ||
		(reasonCode != "legal_hold" && reasonCode != "regulatory_retention" && reasonCode != "investigation") ||
		!validReferenceHash(referenceHash) || !validActorRole(actorRole) {
		return ErrInvalidWriter
	}
	accountRef, err := OpaqueRef(w.identifierKey, "account", userID)
	if err != nil {
		return err
	}
	recordingRef, err := OpaqueRef(w.identifierKey, "recording", recordingID)
	if err != nil {
		return err
	}
	holdRef, err := OpaqueRef(w.identifierKey, "hold", recordingID+"\x00"+holdID)
	if err != nil {
		return err
	}
	eventID, err := OpaqueRef(w.identifierKey, "event:retention_hold_created", holdID)
	if err != nil {
		return err
	}
	var expiry *time.Time
	if expiresAt != nil {
		value := expiresAt.UTC()
		expiry = &value
	}
	_, err = Append(w.path, Event{
		EventID: eventID, EventType: "retention_hold_created",
		AccountRef: accountRef, RecordingRef: recordingRef, HoldRef: holdRef,
		ReasonCode: reasonCode, ExpiresAt: expiry, ReferenceHash: referenceHash, ActorRole: actorRole,
	}, w.privateKey)
	return err
}

// AppendRetentionHoldReleased appends a separate release event; the original
// hold event remains immutable in the signed register.
func (w *Writer) AppendRetentionHoldReleased(userID, recordingID, holdID, releaseReasonCode, actorRole string) error {
	if w == nil || userID == "" || recordingID == "" || holdID == "" ||
		(releaseReasonCode != "hold_lifted" && releaseReasonCode != "expiry_confirmed" &&
			releaseReasonCode != "superseded" && releaseReasonCode != "other") || !validActorRole(actorRole) {
		return ErrInvalidWriter
	}
	accountRef, err := OpaqueRef(w.identifierKey, "account", userID)
	if err != nil {
		return err
	}
	recordingRef, err := OpaqueRef(w.identifierKey, "recording", recordingID)
	if err != nil {
		return err
	}
	holdRef, err := OpaqueRef(w.identifierKey, "hold", recordingID+"\x00"+holdID)
	if err != nil {
		return err
	}
	eventID, err := OpaqueRef(w.identifierKey, "event:retention_hold_released", holdID)
	if err != nil {
		return err
	}
	_, err = Append(w.path, Event{
		EventID: eventID, EventType: "retention_hold_released",
		AccountRef: accountRef, RecordingRef: recordingRef, HoldRef: holdRef,
		ReasonCode: releaseReasonCode, ActorRole: actorRole,
	}, w.privateKey)
	return err
}
