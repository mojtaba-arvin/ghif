package tombstones

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"path/filepath"
	"strings"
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
