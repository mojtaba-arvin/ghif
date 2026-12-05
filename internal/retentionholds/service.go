package retentionholds

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

var (
	ErrInvalidRequest = errors.New("retention hold request is invalid")
	ErrNotFound       = errors.New("retention hold or recording was not found")
	ErrConflict       = errors.New("retention hold conflicts with current recording state")
)

var referenceHashPattern = regexp.MustCompile("^[0-9a-f]{64}$")

type Service struct {
	pool   *pgxpool.Pool
	writer *tombstones.Writer
}

type CreateRequest struct {
	HoldID        string
	RecordingID   string
	ReasonCode    string
	ReferenceHash string
	CreatedBy     string
	ExpiresAt     *time.Time
}

type ReleaseRequest struct {
	HoldID            string
	ReleasedBy        string
	ReleaseReasonCode string
}

func New(pool *pgxpool.Pool, writer *tombstones.Writer) (*Service, error) {
	if pool == nil || writer == nil {
		return nil, ErrInvalidRequest
	}
	return &Service{pool: pool, writer: writer}, nil
}

// Create appends the independent signed event before committing the database row.
// A crash after append but before commit leaves a durable intent; retrying the same
// request reuses the event idempotently and completes the database transaction.
func (s *Service) Create(ctx context.Context, request CreateRequest) error {
	if request.ExpiresAt != nil {
		normalized := request.ExpiresAt.UTC().Truncate(time.Microsecond)
		request.ExpiresAt = &normalized
	}
	if s == nil || s.pool == nil || s.writer == nil ||
		request.HoldID == "" || request.RecordingID == "" ||
		!validReasonCode(request.ReasonCode) ||
		!referenceHashPattern.MatchString(request.ReferenceHash) ||
		!validOperatorRole(request.CreatedBy) {
		return ErrInvalidRequest
	}
	holdRef, err := s.writer.RetentionHoldRef(request.RecordingID, request.HoldID)
	if err != nil {
		return ErrInvalidRequest
	}

	// Keep the same user -> recording -> hold lock order as account deletion.
	var userID string
	if err := s.pool.QueryRow(ctx, "SELECT user_id::text FROM recordings WHERE id=$1", request.RecordingID).Scan(&userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return errors.New("recording ownership could not be loaded")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errors.New("retention hold transaction could not start")
	}
	defer tx.Rollback(ctx)

	var lockedUser string
	if err = tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 FOR UPDATE", userID).Scan(&lockedUser); err != nil {
		return ErrNotFound
	}
	var status, objectKey string
	if err = tx.QueryRow(ctx, "SELECT status,COALESCE(object_key,'') FROM recordings WHERE id=$1 AND user_id=$2 FOR UPDATE",
		request.RecordingID, userID).Scan(&status, &objectKey); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return errors.New("recording state could not be loaded")
	}

	var existingRecording, existingReason, existingHash, existingCreator, existingRegisterHoldRef string
	var existingExpiry *time.Time
	err = tx.QueryRow(ctx, "SELECT recording_id::text,reason_code,reference_hash,created_by,expires_at,COALESCE(register_hold_ref,'') FROM recording_retention_exceptions WHERE id=$1 FOR UPDATE",
		request.HoldID).Scan(&existingRecording, &existingReason, &existingHash, &existingCreator, &existingExpiry, &existingRegisterHoldRef)
	if err == nil {
		if existingRecording != request.RecordingID || existingReason != request.ReasonCode || existingHash != request.ReferenceHash ||
			existingCreator != request.CreatedBy || !sameExpiry(existingExpiry, request.ExpiresAt) ||
			(existingRegisterHoldRef != "" && existingRegisterHoldRef != holdRef) {
			return ErrConflict
		}
		if existingRegisterHoldRef == "" {
			if _, err = tx.Exec(ctx, "UPDATE recording_retention_exceptions SET register_hold_ref=$2 WHERE id=$1 AND register_hold_ref IS NULL",
				request.HoldID, holdRef); err != nil {
				return ErrConflict
			}
		}
		if err = s.writer.AppendRetentionHoldCreated(userID, request.RecordingID, request.HoldID,
			request.ReasonCode, request.ReferenceHash, request.CreatedBy, request.ExpiresAt); err != nil {
			return errors.New("independent retention register rejected hold creation")
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return errors.New("existing retention hold could not be checked")
	}

	if status != "uploaded" || objectKey == "" {
		return ErrConflict
	}
	if request.ExpiresAt != nil && !request.ExpiresAt.After(time.Now().UTC()) {
		return ErrInvalidRequest
	}
	var accountDeletionExists, cleanupStarted bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM account_deletion_requests WHERE user_id=$1)", userID).
		Scan(&accountDeletionExists); err != nil {
		return errors.New("account deletion state could not be checked")
	}
	if accountDeletionExists {
		return ErrConflict
	}
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM recording_cleanup_jobs WHERE recording_id=$1 AND state IN ('running','succeeded'))",
		request.RecordingID).Scan(&cleanupStarted); err != nil {
		return errors.New("recording cleanup state could not be checked")
	}
	if cleanupStarted {
		return ErrConflict
	}

	if err = s.writer.AppendRetentionHoldCreated(userID, request.RecordingID, request.HoldID,
		request.ReasonCode, request.ReferenceHash, request.CreatedBy, request.ExpiresAt); err != nil {
		return errors.New("independent retention register rejected hold creation")
	}
	_, err = tx.Exec(ctx, "INSERT INTO recording_retention_exceptions (id,recording_id,reason_code,reference_hash,created_by,expires_at,register_hold_ref) VALUES($1,$2,$3,$4,$5,$6,$7)",
		request.HoldID, request.RecordingID, request.ReasonCode, request.ReferenceHash,
		request.CreatedBy, request.ExpiresAt, holdRef)
	if err != nil {
		return ErrConflict
	}
	if err = tx.Commit(ctx); err != nil {
		return errors.New("retention hold database commit failed after durable register append; retry the identical request")
	}
	return nil
}

// Release appends an immutable release event before the one-time database update.
// Repeating the same release is idempotent; a conflicting second release is rejected.
func (s *Service) Release(ctx context.Context, request ReleaseRequest) error {
	if s == nil || s.pool == nil || s.writer == nil ||
		request.HoldID == "" || !validOperatorRole(request.ReleasedBy) ||
		!validReleaseReason(request.ReleaseReasonCode, request.ReleasedBy) {
		return ErrInvalidRequest
	}

	var recordingID, userID, registerHoldRef string
	if err := s.pool.QueryRow(ctx, "SELECT h.recording_id::text,r.user_id::text,COALESCE(h.register_hold_ref,'') FROM recording_retention_exceptions h JOIN recordings r ON r.id=h.recording_id WHERE h.id=$1",
		request.HoldID).Scan(&recordingID, &userID, &registerHoldRef); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return errors.New("retention hold ownership could not be loaded")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errors.New("retention hold release transaction could not start")
	}
	defer tx.Rollback(ctx)

	var lockedUser string
	if err = tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 FOR UPDATE", userID).Scan(&lockedUser); err != nil {
		return ErrNotFound
	}
	var lockedRecording string
	if err = tx.QueryRow(ctx, "SELECT id::text FROM recordings WHERE id=$1 AND user_id=$2 FOR UPDATE",
		recordingID, userID).Scan(&lockedRecording); err != nil {
		return ErrNotFound
	}

	var releasedAt, expiresAt *time.Time
	var releasedBy, releaseReason, lockedRegisterHoldRef string
	if err = tx.QueryRow(ctx, "SELECT released_at,COALESCE(released_by,''),COALESCE(release_reason_code,''),expires_at,COALESCE(register_hold_ref,'') FROM recording_retention_exceptions WHERE id=$1 AND recording_id=$2 FOR UPDATE",
		request.HoldID, recordingID).Scan(&releasedAt, &releasedBy, &releaseReason, &expiresAt, &lockedRegisterHoldRef); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return errors.New("retention hold state could not be loaded")
	}
	if request.ReleaseReasonCode == "expiry_confirmed" && (expiresAt == nil || expiresAt.After(time.Now().UTC())) {
		return ErrConflict
	}
	if lockedRegisterHoldRef != "" {
		if registerHoldRef != "" && registerHoldRef != lockedRegisterHoldRef {
			return ErrConflict
		}
		registerHoldRef = lockedRegisterHoldRef
	}
	registerHoldRefMissing := registerHoldRef == ""
	if registerHoldRefMissing {
		registerHoldRef, err = s.writer.RetentionHoldRef(recordingID, request.HoldID)
		if err != nil {
			return ErrInvalidRequest
		}
	}
	if releasedAt != nil {
		if releasedBy != request.ReleasedBy || releaseReason != request.ReleaseReasonCode {
			return ErrConflict
		}
		if err = s.writer.AppendRetentionHoldReleasedWithRef(userID, recordingID, registerHoldRef, request.ReleaseReasonCode, request.ReleasedBy); err != nil {
			return errors.New("independent retention register rejected hold release")
		}
		if registerHoldRefMissing {
			if _, err = tx.Exec(ctx, "UPDATE recording_retention_exceptions SET register_hold_ref=$2 WHERE id=$1 AND register_hold_ref IS NULL",
				request.HoldID, registerHoldRef); err != nil {
				return ErrConflict
			}
		}
		return tx.Commit(ctx)
	}

	if err = s.writer.AppendRetentionHoldReleasedWithRef(userID, recordingID, registerHoldRef, request.ReleaseReasonCode, request.ReleasedBy); err != nil {
		return errors.New("independent retention register rejected hold release")
	}
	_, err = tx.Exec(ctx, "UPDATE recording_retention_exceptions SET released_at=now(),released_by=$2,release_reason_code=$3,register_hold_ref=$4 WHERE id=$1 AND released_at IS NULL",
		request.HoldID, request.ReleasedBy, request.ReleaseReasonCode, registerHoldRef)
	if err != nil {
		return ErrConflict
	}
	if err = tx.Commit(ctx); err != nil {
		return errors.New("retention hold release commit failed after durable register append; retry the identical request")
	}
	return nil
}

func validReasonCode(value string) bool {
	return value == "legal_hold" || value == "regulatory_retention" || value == "investigation"
}

func validReleaseReason(value string) bool {
	return value == "hold_lifted" || value == "expiry_confirmed" || value == "superseded" || value == "other"
}

func validOperatorRole(value string) bool {
	return value == "privacy-operator" || value == "security-operator" ||
		value == "compliance-operator" || value == "system-operator"
}

func sameExpiry(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
