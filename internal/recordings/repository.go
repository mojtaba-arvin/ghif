package recordings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/processing"
)

type partWork struct {
	ID            string
	RecordingID   string
	OperationID   string
	ObjectKey     string
	ExpectedSize  int64
	ExpectedHash  string
	AlreadyStored bool
	InProgress    bool
	LeaseUntil    time.Time
	ETag          string
}

type finalizationWork struct {
	Session          Session
	OperationID      string
	FinalObjectKey   string
	Parts            []partWork
	AlreadyCompleted bool
	InProgress       bool
	Recording        Recording
	UserID           string
	DeviceID         string
}

func (s *Service) CreateSession(ctx context.Context, userID, deviceID, idempotencyKey string, request CreateRequest) (Session, error) {
	request.ContentType = normalizeContentType(request.ContentType)
	request.ExpectedSHA256 = strings.ToLower(request.ExpectedSHA256)
	if err := s.ValidateCreateRequest(request); err != nil {
		return Session{}, err
	}
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if idempotencyKey == "" || len(idempotencyKey) > 128 || len(idempotencyKey) < 8 {
		return Session{}, ErrInvalidInput
	}
	fingerprint := digest([]byte(fmt.Sprintf("%s|%d|%s|%d", request.ContentType, request.ExpectedSize, request.ExpectedSHA256, request.DurationMS)))
	partCount := int((request.ExpectedSize-1)/s.limits.PartBytes + 1)
	now := time.Now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, fmt.Errorf("begin upload session: %w", err)
	}
	defer tx.Rollback(ctx)

	if err = lockUserForStagedQuota(ctx, tx, userID); err != nil {
		return Session{}, err
	}
	var lockedDeviceID string
	if err = tx.QueryRow(ctx, "SELECT id::text FROM devices WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL FOR UPDATE", deviceID, userID).Scan(&lockedDeviceID); errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	} else if err != nil {
		return Session{}, fmt.Errorf("lock recording device: %w", err)
	}

	existing, loadErr := scanSession(tx.QueryRow(ctx, `SELECT id,recording_id,status,content_type,expected_size,expected_sha256,part_size,expected_parts,expires_at,created_at
		FROM upload_sessions WHERE user_id=$1 AND device_id=$2 AND idempotency_key=$3 FOR UPDATE`, userID, deviceID, idempotencyKey))
	if loadErr == nil {
		var storedFingerprint []byte
		if err = tx.QueryRow(ctx, "SELECT request_fingerprint FROM upload_sessions WHERE id=$1", existing.ID).Scan(&storedFingerprint); err != nil {
			return Session{}, fmt.Errorf("load idempotency fingerprint: %w", err)
		}
		if string(storedFingerprint) != fingerprint {
			return Session{}, ErrIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return Session{}, err
		}
		return existing, nil
	}
	if !errors.Is(loadErr, pgx.ErrNoRows) {
		return Session{}, fmt.Errorf("check upload idempotency: %w", loadErr)
	}
	if err = ensureStagedUploadQuota(ctx, tx, userID, request.ExpectedSize, s.limits.MaxStagedBytesPerUser, now); err != nil {
		return Session{}, err
	}
	var openCount int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM upload_sessions WHERE user_id=$1 AND device_id=$2 AND status IN ('open','finalizing') AND expires_at>$3", userID, deviceID, now).Scan(&openCount); err != nil {
		return Session{}, fmt.Errorf("count open upload sessions: %w", err)
	}
	if openCount >= 3 {
		return Session{}, ErrConflict
	}

	recordingID, err := newUUID()
	if err != nil {
		return Session{}, err
	}
	sessionID, err := newUUID()
	if err != nil {
		return Session{}, err
	}
	expiresAt := now.Add(s.limits.SessionTTL)
	_, err = tx.Exec(ctx, `INSERT INTO recordings(id,user_id,device_id,status,content_type,expected_size,expected_sha256,duration_ms)
		VALUES($1,$2,$3,'uploading',$4,$5,$6,$7)`, recordingID, userID, deviceID, request.ContentType, request.ExpectedSize, request.ExpectedSHA256, request.DurationMS)
	if err != nil {
		return Session{}, fmt.Errorf("create recording metadata: %w", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO upload_sessions(id,recording_id,user_id,device_id,idempotency_key,request_fingerprint,status,
		expected_size,expected_sha256,content_type,duration_ms,part_size,expected_parts,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,'open',$7,$8,$9,$10,$11,$12,$13)`,
		sessionID, recordingID, userID, deviceID, idempotencyKey, []byte(fingerprint),
		request.ExpectedSize, request.ExpectedSHA256, request.ContentType, request.DurationMS,
		s.limits.PartBytes, partCount, expiresAt)
	if err != nil {
		return Session{}, fmt.Errorf("create upload session: %w", err)
	}
	if err = insertRecordingEvent(ctx, tx, recordingID, userID, deviceID, "created", "", "uploading", "user"); err != nil {
		return Session{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Session{}, fmt.Errorf("commit upload session: %w", err)
	}
	s.crashAt("after_create_session_commit")
	return Session{ID: sessionID, RecordingID: recordingID, Status: "open", ContentType: request.ContentType,
		ExpectedSize: request.ExpectedSize, ExpectedSHA256: request.ExpectedSHA256, PartSize: s.limits.PartBytes,
		ExpectedParts: partCount, ExpiresAt: expiresAt, CreatedAt: now}, nil
}

func (s *Service) CreateSessionForRecording(
	ctx context.Context,
	userID, deviceID, recordingID, idempotencyKey string,
	request AttachUploadRequest,
) (Session, bool, error) {
	recordingID = strings.ToLower(strings.TrimSpace(recordingID))
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if !validUUID(userID) || !validUUID(deviceID) || !validUUID(recordingID) {
		return Session{}, false, ErrNotFound
	}
	if !validMetadataIdempotencyKey(idempotencyKey) {
		return Session{}, false, ErrInvalidInput
	}
	if request.ExpectedSizeBytes < 1 {
		return Session{}, false, ErrInvalidInput
	}
	if request.ExpectedSizeBytes > s.limits.MaxBytes {
		return Session{}, false, ErrTooLarge
	}
	request.ExpectedSHA256 = strings.ToLower(strings.TrimSpace(request.ExpectedSHA256))
	if !validSHA256(request.ExpectedSHA256) {
		return Session{}, false, ErrInvalidInput
	}
	normalizedMetadata, err := normalizeMetadataCreateRequest(MetadataCreateRequest{
		RecordedAt: request.RecordedAt, DurationMS: request.DurationMS, ContentTypeHint: request.ContentTypeHint,
	}, s.limits.MaxDuration)
	if err != nil {
		return Session{}, false, err
	}
	request.RecordedAt = normalizedMetadata.RecordedAt
	request.DurationMS = normalizedMetadata.DurationMS
	request.ContentTypeHint = normalizedMetadata.ContentTypeHint

	fingerprintPayload := struct {
		RecordingID       string     `json:"recording_id"`
		ExpectedSizeBytes int64      `json:"expected_size_bytes"`
		ExpectedSHA256    string     `json:"expected_sha256"`
		ContentTypeHint   string     `json:"content_type_hint,omitempty"`
		RecordedAt        *time.Time `json:"recorded_at,omitempty"`
		DurationMS        *int64     `json:"duration_ms,omitempty"`
	}{
		RecordingID: recordingID, ExpectedSizeBytes: request.ExpectedSizeBytes,
		ExpectedSHA256: request.ExpectedSHA256, ContentTypeHint: request.ContentTypeHint,
		RecordedAt: request.RecordedAt, DurationMS: request.DurationMS,
	}
	fingerprintBytes, err := json.Marshal(fingerprintPayload)
	if err != nil {
		return Session{}, false, err
	}
	fingerprint := digest(fingerprintBytes)
	partCount := int((request.ExpectedSizeBytes-1)/s.limits.PartBytes + 1)
	now := time.Now().UTC()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, false, fmt.Errorf("begin attached upload session: %w", err)
	}
	defer tx.Rollback(ctx)

	if err = lockUserForStagedQuota(ctx, tx, userID); err != nil {
		return Session{}, false, err
	}
	var lockedDeviceID string
	err = tx.QueryRow(ctx, "SELECT id::text FROM devices WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL FOR UPDATE", deviceID, userID).Scan(&lockedDeviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, false, ErrNotFound
	}
	if err != nil {
		return Session{}, false, fmt.Errorf("lock upload device: %w", err)
	}

	existing, loadErr := scanSession(tx.QueryRow(ctx, `SELECT id,recording_id,status,content_type,expected_size,expected_sha256,part_size,expected_parts,expires_at,created_at
		FROM upload_sessions WHERE user_id=$1 AND device_id=$2 AND idempotency_key=$3 FOR UPDATE`, userID, deviceID, idempotencyKey))
	if loadErr == nil {
		var storedFingerprint []byte
		if err = tx.QueryRow(ctx, "SELECT request_fingerprint FROM upload_sessions WHERE id=$1", existing.ID).Scan(&storedFingerprint); err != nil {
			return Session{}, false, fmt.Errorf("load attached upload fingerprint: %w", err)
		}
		if string(storedFingerprint) != fingerprint {
			return Session{}, false, ErrIdempotencyConflict
		}
		if existing.RecordingID != recordingID {
			return Session{}, false, ErrIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return Session{}, false, err
		}
		return existing, true, nil
	}
	if !errors.Is(loadErr, pgx.ErrNoRows) {
		return Session{}, false, fmt.Errorf("check attached upload idempotency: %w", loadErr)
	}

	var status string
	var existingHint *string
	var existingRecordedAt *time.Time
	var existingDuration *int64
	err = tx.QueryRow(ctx, `SELECT status,content_type_hint,recorded_at,duration_ms
		FROM recordings
		WHERE id=$1 AND user_id=$2 AND device_id=$3 AND deleted_at IS NULL
		FOR UPDATE`, recordingID, userID, deviceID).Scan(&status, &existingHint, &existingRecordedAt, &existingDuration)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, false, ErrNotFound
	}
	if err != nil {
		return Session{}, false, fmt.Errorf("lock metadata recording for upload: %w", err)
	}
	if status != "created" {
		return Session{}, false, ErrStateConflict
	}

	effectiveHint := request.ContentTypeHint
	if existingHint != nil {
		storedHint := normalizeContentType(*existingHint)
		if effectiveHint != "" && storedHint != "" && effectiveHint != storedHint {
			return Session{}, false, ErrStateConflict
		}
		if effectiveHint == "" {
			effectiveHint = storedHint
		}
	}
	effectiveRecordedAt := request.RecordedAt
	if existingRecordedAt != nil {
		if effectiveRecordedAt != nil && !effectiveRecordedAt.UTC().Equal(existingRecordedAt.UTC()) {
			return Session{}, false, ErrStateConflict
		}
		if effectiveRecordedAt == nil {
			value := existingRecordedAt.UTC()
			effectiveRecordedAt = &value
		}
	}
	effectiveDuration := request.DurationMS
	if existingDuration != nil {
		if effectiveDuration != nil && *effectiveDuration != *existingDuration {
			return Session{}, false, ErrStateConflict
		}
		if effectiveDuration == nil {
			value := *existingDuration
			effectiveDuration = &value
		}
	}

	var existingUploadID string
	err = tx.QueryRow(ctx, "SELECT id::text FROM upload_sessions WHERE recording_id=$1 FOR UPDATE", recordingID).Scan(&existingUploadID)
	if err == nil {
		return Session{}, false, ErrStateConflict
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Session{}, false, fmt.Errorf("check existing recording upload: %w", err)
	}

	if err = ensureStagedUploadQuota(ctx, tx, userID, request.ExpectedSizeBytes, s.limits.MaxStagedBytesPerUser, now); err != nil {
		return Session{}, false, err
	}
	var openCount int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM upload_sessions WHERE user_id=$1 AND device_id=$2 AND status IN ('open','finalizing') AND expires_at>$3", userID, deviceID, now).Scan(&openCount); err != nil {
		return Session{}, false, fmt.Errorf("count open upload sessions: %w", err)
	}
	if openCount >= 3 {
		return Session{}, false, ErrStateConflict
	}

	sessionID, err := newUUID()
	if err != nil {
		return Session{}, false, err
	}
	expiresAt := now.Add(s.limits.SessionTTL)
	var contentTypeValue any
	if effectiveHint != "" {
		contentTypeValue = effectiveHint
	}
	var recordedAtValue any
	if effectiveRecordedAt != nil {
		recordedAtValue = *effectiveRecordedAt
	}
	var durationValue any
	if effectiveDuration != nil {
		durationValue = *effectiveDuration
	}
	tag, err := tx.Exec(ctx, `UPDATE recordings
		SET status='uploading',content_type=$2,expected_size=$3,expected_sha256=$4,
			duration_ms=$5,recorded_at=$6,content_type_hint=$7
		WHERE id=$1 AND user_id=$8 AND device_id=$9 AND status='created'`,
		recordingID, contentTypeValue, request.ExpectedSizeBytes, request.ExpectedSHA256,
		durationValue, recordedAtValue, contentTypeValue, userID, deviceID)
	if err != nil {
		return Session{}, false, fmt.Errorf("attach upload metadata to recording: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return Session{}, false, ErrStateConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO upload_sessions(id,recording_id,user_id,device_id,idempotency_key,request_fingerprint,status,
		expected_size,expected_sha256,content_type,duration_ms,part_size,expected_parts,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,'open',$7,$8,$9,$10,$11,$12,$13)`,
		sessionID, recordingID, userID, deviceID, idempotencyKey, []byte(fingerprint),
		request.ExpectedSizeBytes, request.ExpectedSHA256, effectiveHint, durationValue,
		s.limits.PartBytes, partCount, expiresAt)
	if err != nil {
		return Session{}, false, fmt.Errorf("create attached upload session: %w", err)
	}
	if err = insertRecordingEvent(ctx, tx, recordingID, userID, deviceID, "upload_started", "created", "uploading", "user"); err != nil {
		return Session{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Session{}, false, fmt.Errorf("commit attached upload session: %w", err)
	}
	return Session{
		ID: sessionID, RecordingID: recordingID, Status: "open", ContentType: effectiveHint,
		ExpectedSize: request.ExpectedSizeBytes, ExpectedSHA256: request.ExpectedSHA256,
		PartSize: s.limits.PartBytes, ExpectedParts: partCount, ExpiresAt: expiresAt, CreatedAt: now,
	}, false, nil
}

func scanSession(row pgx.Row) (Session, error) {
	var session Session
	err := row.Scan(&session.ID, &session.RecordingID, &session.Status, &session.ContentType, &session.ExpectedSize,
		&session.ExpectedSHA256, &session.PartSize, &session.ExpectedParts, &session.ExpiresAt, &session.CreatedAt)
	return session, err
}

func (s *Service) GetSession(ctx context.Context, userID, deviceID, sessionID string) (Session, []PartReceipt, error) {
	if !validUUID(sessionID) {
		return Session{}, nil, ErrNotFound
	}
	session, err := scanSession(s.pool.QueryRow(ctx, `SELECT id,recording_id,status,content_type,expected_size,expected_sha256,part_size,expected_parts,expires_at,created_at
		FROM upload_sessions WHERE id=$1 AND user_id=$2 AND device_id=$3`, sessionID, userID, deviceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, nil, ErrNotFound
	}
	if err != nil {
		return Session{}, nil, fmt.Errorf("get upload session: %w", err)
	}
	rows, err := s.pool.Query(ctx, "SELECT part_number,COALESCE(actual_size,0),sha256_hex,status,updated_at FROM upload_parts WHERE session_id=$1 ORDER BY part_number", sessionID)
	if err != nil {
		return Session{}, nil, fmt.Errorf("list upload parts: %w", err)
	}
	defer rows.Close()
	parts := make([]PartReceipt, 0)
	for rows.Next() {
		var part PartReceipt
		if err = rows.Scan(&part.PartNumber, &part.Size, &part.SHA256, &part.Status, &part.ReceivedAt); err != nil {
			return Session{}, nil, err
		}
		parts = append(parts, part)
	}
	return session, parts, rows.Err()
}

func (s *Service) ClaimPart(ctx context.Context, userID, deviceID, sessionID string, partNumber int, partHash string) (Session, partWork, error) {
	if !validUUID(sessionID) {
		return Session{}, partWork{}, ErrNotFound
	}
	partHash = strings.ToLower(partHash)
	if !validSHA256(partHash) {
		return Session{}, partWork{}, ErrInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, partWork{}, err
	}
	defer tx.Rollback(ctx)
	session, err := scanSession(tx.QueryRow(ctx, `SELECT id,recording_id,status,content_type,expected_size,expected_sha256,part_size,expected_parts,expires_at,created_at
		FROM upload_sessions WHERE id=$1 AND user_id=$2 AND device_id=$3 FOR UPDATE`, sessionID, userID, deviceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, partWork{}, ErrNotFound
	}
	if err != nil {
		return Session{}, partWork{}, fmt.Errorf("lock upload session: %w", err)
	}
	if session.Status != "open" || !time.Now().Before(session.ExpiresAt) {
		return Session{}, partWork{}, ErrConflict
	}
	size, err := expectedPartSize(session, partNumber)
	if err != nil {
		return Session{}, partWork{}, err
	}
	var work partWork
	work.RecordingID = session.RecordingID
	var status string
	err = tx.QueryRow(ctx, `SELECT id,operation_id,object_key,expected_size,sha256_hex,status,COALESCE(etag,'')
		FROM upload_parts WHERE session_id=$1 AND part_number=$2 FOR UPDATE`, sessionID, partNumber).
		Scan(&work.ID, &work.OperationID, &work.ObjectKey, &work.ExpectedSize, &work.ExpectedHash, &status, &work.ETag)
	if err == nil {
		if status == "stored" {
			if work.ExpectedSize != size || work.ExpectedHash != partHash {
				return Session{}, partWork{}, ErrPartConflict
			}
			work.AlreadyStored = true
			if err = tx.Commit(ctx); err != nil {
				return Session{}, partWork{}, err
			}
			return session, work, nil
		}
		if status == "pending" {
			var leaseUntil *time.Time
			if err = tx.QueryRow(ctx, "SELECT lease_until FROM upload_parts WHERE id=$1", work.ID).Scan(&leaseUntil); err != nil {
				return Session{}, partWork{}, err
			}
			if leaseUntil != nil && time.Now().Before(*leaseUntil) {
				if work.ExpectedSize != size || work.ExpectedHash != partHash {
					return Session{}, partWork{}, ErrPartConflict
				}
				work.InProgress = true
				work.LeaseUntil = *leaseUntil
				if err = tx.Commit(ctx); err != nil {
					return Session{}, partWork{}, err
				}
				return session, work, nil
			}
			var pendingCount int
			if err = tx.QueryRow(ctx, "SELECT count(*) FROM upload_parts WHERE session_id=$1 AND status='pending'", sessionID).Scan(&pendingCount); err != nil {
				return Session{}, partWork{}, err
			}
			if pendingCount > 2 {
				return Session{}, partWork{}, ErrConflict
			}
			if err = enqueueOnePartCleanup(ctx, tx, work.ID, work.RecordingID, work.ObjectKey, "stale_part_attempt"); err != nil {
				return Session{}, partWork{}, err
			}
			work.ObjectKey, err = newObjectKey("recordings/staging")
			if err != nil {
				return Session{}, partWork{}, err
			}
		}
		if status != "pending" && status != "failed" {
			return Session{}, partWork{}, ErrConflict
		}
		if status == "failed" {
			var pendingCount int
			if err = tx.QueryRow(ctx, "SELECT count(*) FROM upload_parts WHERE session_id=$1 AND status='pending'", sessionID).Scan(&pendingCount); err != nil {
				return Session{}, partWork{}, err
			}
			if pendingCount >= 2 {
				return Session{}, partWork{}, ErrConflict
			}
			work.ObjectKey, err = newObjectKey("recordings/staging")
			if err != nil {
				return Session{}, partWork{}, err
			}
		}
		work.OperationID, err = newUUID()
		if err != nil {
			return Session{}, partWork{}, err
		}
		work.ExpectedSize, work.ExpectedHash = size, partHash
		_, err = tx.Exec(ctx, `UPDATE upload_parts SET object_key=$2,expected_size=$3,sha256_hex=$4,status='pending',
			operation_id=$5,lease_until=$6,updated_at=$7 WHERE id=$1`, work.ID, work.ObjectKey, size, partHash,
			work.OperationID, time.Now().Add(5*time.Minute), time.Now())
		if err != nil {
			return Session{}, partWork{}, err
		}
	} else if errors.Is(err, pgx.ErrNoRows) {
		var pendingCount int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM upload_parts WHERE session_id=$1 AND status='pending'", sessionID).Scan(&pendingCount); err != nil {
			return Session{}, partWork{}, err
		}
		if pendingCount >= 2 {
			return Session{}, partWork{}, ErrConflict
		}
		work.ID, err = newUUID()
		if err != nil {
			return Session{}, partWork{}, err
		}
		work.OperationID, err = newUUID()
		if err != nil {
			return Session{}, partWork{}, err
		}
		work.ObjectKey, err = newObjectKey("recordings/staging")
		if err != nil {
			return Session{}, partWork{}, err
		}
		work.ExpectedSize, work.ExpectedHash = size, partHash
		_, err = tx.Exec(ctx, `INSERT INTO upload_parts(id,session_id,part_number,object_key,expected_size,sha256_hex,status,operation_id,lease_until)
			VALUES($1,$2,$3,$4,$5,$6,'pending',$7,$8)`, work.ID, sessionID, partNumber, work.ObjectKey,
			size, partHash, work.OperationID, time.Now().Add(5*time.Minute))
		if err != nil {
			return Session{}, partWork{}, err
		}
	} else {
		return Session{}, partWork{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Session{}, partWork{}, err
	}
	return session, work, nil
}

func (s *Service) CompletePart(ctx context.Context, work partWork, info objectstore.ObjectInfo) error {
	tag, err := s.pool.Exec(ctx, `UPDATE upload_parts SET status='stored',actual_size=$2,etag=$3,lease_until=NULL,updated_at=now()
		WHERE id=$1 AND operation_id=$4 AND status='pending'`, work.ID, info.Size, info.ETag, work.OperationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Service) FailPart(ctx context.Context, work partWork, code string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, "UPDATE upload_parts SET status='failed',lease_until=NULL,updated_at=now() WHERE id=$1 AND operation_id=$2", work.ID, work.OperationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	jobID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,part_id,state,last_error_code)
		VALUES($1,$2,$3,$4,'pending',$5) ON CONFLICT(object_key) DO NOTHING`, jobID, work.ObjectKey, work.RecordingID, work.ID, code)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) ClaimFinalize(ctx context.Context, userID, deviceID, sessionID string) (finalizationWork, error) {
	if !validUUID(sessionID) {
		return finalizationWork{}, ErrNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return finalizationWork{}, err
	}
	defer tx.Rollback(ctx)
	session, err := scanSession(tx.QueryRow(ctx, `SELECT id,recording_id,status,content_type,expected_size,expected_sha256,part_size,expected_parts,expires_at,created_at
		FROM upload_sessions WHERE id=$1 AND user_id=$2 AND device_id=$3 FOR UPDATE`, sessionID, userID, deviceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return finalizationWork{}, ErrNotFound
	}
	if err != nil {
		return finalizationWork{}, err
	}
	if session.Status == "completed" {
		recording, getErr := getRecordingTx(ctx, tx, session.RecordingID, userID, deviceID)
		if getErr != nil {
			return finalizationWork{}, getErr
		}
		if err = tx.Commit(ctx); err != nil {
			return finalizationWork{}, err
		}
		return finalizationWork{Session: session, AlreadyCompleted: true, Recording: recording, UserID: userID, DeviceID: deviceID}, nil
	}
	if session.Status == "finalizing" {
		var leaseUntil *time.Time
		if err = tx.QueryRow(ctx, "SELECT finalize_lease_until FROM upload_sessions WHERE id=$1", sessionID).Scan(&leaseUntil); err != nil {
			return finalizationWork{}, err
		}
		if leaseUntil != nil && time.Now().Before(*leaseUntil) {
			recording, getErr := getRecordingTx(ctx, tx, session.RecordingID, userID, deviceID)
			if getErr != nil {
				return finalizationWork{}, getErr
			}
			if err = tx.Commit(ctx); err != nil {
				return finalizationWork{}, err
			}
			return finalizationWork{Session: session, InProgress: true, Recording: recording, UserID: userID, DeviceID: deviceID}, nil
		}
	} else if session.Status != "open" {
		return finalizationWork{}, ErrConflict
	}
	if session.Status == "open" && !time.Now().Before(session.ExpiresAt) {
		return finalizationWork{}, ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT part_number,id,operation_id,object_key,expected_size,actual_size,sha256_hex,etag
		FROM upload_parts WHERE session_id=$1 AND status='stored' ORDER BY part_number`, sessionID)
	if err != nil {
		return finalizationWork{}, err
	}
	parts := make([]partWork, 0, session.ExpectedParts)
	var total int64
	for rows.Next() {
		var part partWork
		var partNumber int
		var actualSize int64
		if err = rows.Scan(&partNumber, &part.ID, &part.OperationID, &part.ObjectKey, &part.ExpectedSize, &actualSize, &part.ExpectedHash, &part.ETag); err != nil {
			rows.Close()
			return finalizationWork{}, err
		}
		if partNumber != len(parts)+1 || actualSize != part.ExpectedSize {
			rows.Close()
			return finalizationWork{}, ErrMissingParts
		}
		total += part.ExpectedSize
		part.RecordingID = session.RecordingID
		parts = append(parts, part)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return finalizationWork{}, err
	}
	rows.Close()
	if len(parts) != session.ExpectedParts || total != session.ExpectedSize {
		return finalizationWork{}, ErrMissingParts
	}
	var finalKey string
	if err = tx.QueryRow(ctx, "SELECT COALESCE(final_object_key,'') FROM upload_sessions WHERE id=$1", sessionID).Scan(&finalKey); err != nil {
		return finalizationWork{}, err
	}
	if finalKey == "" {
		finalKey, err = newObjectKey("recordings/final")
		if err != nil {
			return finalizationWork{}, err
		}
	}
	operationID, err := newUUID()
	if err != nil {
		return finalizationWork{}, err
	}
	leaseUntil := time.Now().Add(15 * time.Minute)
	_, err = tx.Exec(ctx, `UPDATE upload_sessions SET status='finalizing',finalize_lease_until=$2,
		finalize_operation_id=$3,final_object_key=$4,updated_at=now() WHERE id=$1`, sessionID, leaseUntil, operationID, finalKey)
	if err != nil {
		return finalizationWork{}, err
	}
	_, err = tx.Exec(ctx, "UPDATE recordings SET status='finalizing',updated_at=now() WHERE id=$1", session.RecordingID)
	if err != nil {
		return finalizationWork{}, err
	}
	if session.Status == "open" {
		if err = insertRecordingEvent(ctx, tx, session.RecordingID, userID, deviceID, "finalizing", "uploading", "finalizing", "system"); err != nil {
			return finalizationWork{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return finalizationWork{}, err
	}
	return finalizationWork{Session: session, OperationID: operationID, FinalObjectKey: finalKey, Parts: parts, UserID: userID, DeviceID: deviceID}, nil
}

func (s *Service) CompleteFinalize(ctx context.Context, work finalizationWork, info objectstore.ObjectInfo) (Recording, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Recording{}, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE upload_sessions SET status='completed',finalize_lease_until=NULL,updated_at=now()
		WHERE id=$1 AND status='finalizing' AND finalize_operation_id=$2`, work.Session.ID, work.OperationID)
	if err != nil {
		return Recording{}, err
	}
	if tag.RowsAffected() != 1 {
		return Recording{}, ErrConflict
	}
	_, err = tx.Exec(ctx, `UPDATE recordings SET status='uploaded',object_key=$2,actual_size=$3,sha256_hex=$4,etag=$5,
		uploaded_at=now(),updated_at=now() WHERE id=$1`, work.Session.RecordingID, work.FinalObjectKey, info.Size,
		work.Session.ExpectedSHA256, info.ETag)
	if err != nil {
		return Recording{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO storage_objects(object_key,size_bytes,content_type,sha256_hex,etag)
		VALUES($1,$2,$3,$4,$5)`, work.FinalObjectKey, info.Size, work.Session.ContentType, work.Session.ExpectedSHA256, info.ETag)
	if err != nil {
		return Recording{}, err
	}
	processingRepository, err := processing.NewRepository(s.pool)
	if err != nil {
		return Recording{}, err
	}
	if _, err = processingRepository.EnqueueTx(ctx, tx, work.Session.RecordingID, work.UserID, work.DeviceID,
		processing.DefaultWorkflowVersion, processing.DefaultMaxAttempts); err != nil {
		return Recording{}, fmt.Errorf("enqueue finalized recording for processing: %w", err)
	}
	if err = insertRecordingEvent(ctx, tx, work.Session.RecordingID, work.UserID, work.DeviceID, "uploaded", "finalizing", "uploaded", "system"); err != nil {
		return Recording{}, err
	}
	for _, part := range work.Parts {
		jobID, idErr := newUUID()
		if idErr != nil {
			return Recording{}, idErr
		}
		_, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,part_id,state)
			VALUES($1,$2,$3,$4,'pending') ON CONFLICT(object_key) DO NOTHING`, jobID, part.ObjectKey, work.Session.RecordingID, part.ID)
		if err != nil {
			return Recording{}, err
		}
		_, err = tx.Exec(ctx, "UPDATE upload_parts SET status='cleanup_pending' WHERE id=$1", part.ID)
		if err != nil {
			return Recording{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Recording{}, err
	}
	return s.GetRecording(ctx, work.Session.RecordingID, work.UserID, work.DeviceID)
}

func (s *Service) FailFinalize(ctx context.Context, work finalizationWork, code string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, "UPDATE upload_sessions SET status='failed',finalize_lease_until=NULL,updated_at=now() WHERE id=$1 AND finalize_operation_id=$2", work.Session.ID, work.OperationID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	_, err = tx.Exec(ctx, "UPDATE recordings SET status='failed',updated_at=now() WHERE id=$1", work.Session.RecordingID)
	if err != nil {
		return err
	}
	if err = insertRecordingEvent(ctx, tx, work.Session.RecordingID, work.UserID, work.DeviceID, "failed", "finalizing", "failed", "system"); err != nil {
		return err
	}
	jobID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,state,last_error_code)
		VALUES($1,$2,$3,'pending',$4) ON CONFLICT(object_key) DO NOTHING`, jobID, work.FinalObjectKey, work.Session.RecordingID, code)
	if err != nil {
		return err
	}
	if err = enqueuePartCleanup(ctx, tx, work.Session.ID, work.Session.RecordingID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) CancelSession(ctx context.Context, userID, deviceID, sessionID string) error {
	if !validUUID(sessionID) {
		return ErrNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var recordingID string
	err = tx.QueryRow(ctx, `UPDATE upload_sessions SET status='cancelled',updated_at=now()
		WHERE id=$1 AND user_id=$2 AND device_id=$3 AND status='open' RETURNING recording_id`, sessionID, userID, deviceID).Scan(&recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE recordings SET status='cancelled',updated_at=now() WHERE id=$1", recordingID); err != nil {
		return err
	}
	if err = insertRecordingEvent(ctx, tx, recordingID, userID, deviceID, "cancelled", "uploading", "cancelled", "user"); err != nil {
		return err
	}
	if err = enqueuePartCleanup(ctx, tx, sessionID, recordingID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func enqueueOnePartCleanup(ctx context.Context, tx pgx.Tx, partID, recordingID, key, code string) error {
	jobID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,part_id,state,last_error_code)
		VALUES($1,$2,$3,$4,'pending',$5) ON CONFLICT(object_key) DO NOTHING`, jobID, key, recordingID, partID, code)
	return err
}

func enqueuePartCleanup(ctx context.Context, tx pgx.Tx, sessionID, recordingID string) error {
	rows, err := tx.Query(ctx, "SELECT id,object_key FROM upload_parts WHERE session_id=$1 AND status IN ('pending','stored','failed')", sessionID)
	if err != nil {
		return err
	}
	type cleanupPart struct{ id, key string }
	parts := make([]cleanupPart, 0)
	for rows.Next() {
		var part cleanupPart
		if err = rows.Scan(&part.id, &part.key); err != nil {
			rows.Close()
			return err
		}
		parts = append(parts, part)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	// pgx does not permit another command on this transaction connection while
	// the result rows are still open. Collect first, then enqueue cleanup jobs.
	for _, part := range parts {
		jobID, idErr := newUUID()
		if idErr != nil {
			return idErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,part_id,state)
			VALUES($1,$2,$3,$4,'pending') ON CONFLICT(object_key) DO NOTHING`, jobID, part.key, recordingID, part.id); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE upload_parts SET status='cleanup_pending' WHERE id=$1", part.id); err != nil {
			return err
		}
	}
	return nil
}

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func getRecordingTx(ctx context.Context, tx queryRower, id, userID, deviceID string) (Recording, error) {
	var recording Recording
	err := tx.QueryRow(ctx, `SELECT id,status,COALESCE(content_type,''),COALESCE(actual_size,expected_size,0),COALESCE(sha256_hex,''),
		COALESCE(duration_ms,0),created_at,uploaded_at,deleted_at FROM recordings
		WHERE id=$1 AND user_id=$2 AND device_id=$3`, id, userID, deviceID).
		Scan(&recording.ID, &recording.Status, &recording.ContentType, &recording.Size, &recording.SHA256,
			&recording.DurationMS, &recording.CreatedAt, &recording.UploadedAt, &recording.DeletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Recording{}, ErrNotFound
	}
	return recording, err
}

func (s *Service) GetRecording(ctx context.Context, id, userID, deviceID string) (Recording, error) {
	if !validUUID(id) {
		return Recording{}, ErrNotFound
	}
	return getRecordingTx(ctx, s.pool, id, userID, deviceID)
}

func (s *Service) ListRecordings(ctx context.Context, userID, deviceID string) ([]Recording, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,status,COALESCE(content_type,''),COALESCE(actual_size,expected_size,0),COALESCE(sha256_hex,''),
		COALESCE(duration_ms,0),created_at,uploaded_at,deleted_at FROM recordings
		WHERE user_id=$1 AND device_id=$2 ORDER BY created_at DESC LIMIT 100`, userID, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Recording, 0)
	for rows.Next() {
		var recording Recording
		if err = rows.Scan(&recording.ID, &recording.Status, &recording.ContentType, &recording.Size, &recording.SHA256,
			&recording.DurationMS, &recording.CreatedAt, &recording.UploadedAt, &recording.DeletedAt); err != nil {
			return nil, err
		}
		result = append(result, recording)
	}
	return result, rows.Err()
}

func (s *Service) DeleteRecording(ctx context.Context, userID, deviceID, recordingID string) error {
	if !validUUID(recordingID) {
		return ErrNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var objectKey, currentStatus string
	err = tx.QueryRow(ctx, `SELECT COALESCE(object_key,''),status FROM recordings
		WHERE id=$1 AND user_id=$2 AND device_id=$3 FOR UPDATE`, recordingID, userID, deviceID).Scan(&objectKey, &currentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if currentStatus == "deleted" {
		return tx.Commit(ctx)
	}
	if currentStatus != "created" && currentStatus != "uploaded" && currentStatus != "deletion_pending" {
		return ErrNotFound
	}
	if currentStatus == "uploaded" && objectKey == "" {
		return ErrConflict
	}
	if currentStatus == "created" && objectKey != "" {
		return ErrConflict
	}
	if s.tombstoneWriter != nil {
		if err = s.tombstoneWriter.AppendRecordingDeleted(userID, recordingID, "user_requested"); err != nil {
			return fmt.Errorf("append external recording deletion tombstone: %w", err)
		}
	}
	// Capture every provider job before fencing it. If create was in flight and
	// its response was lost, the erasure worker replays the original key.
	if _, err = tx.Exec(ctx, `INSERT INTO recording_provider_erasure_jobs(
		id,recording_id,processing_job_id,provider_session_id,erasure_idempotency_key
	)
	SELECT gen_random_uuid(),j.recording_id,j.id,j.provider_session_id,'ghif-erasure:' || j.id::text
	FROM processing_jobs j
	WHERE j.recording_id=$1 AND j.provider='voxpipe'
		AND (j.provider_session_id IS NOT NULL OR j.attempts>0)
	ON CONFLICT(processing_job_id) DO NOTHING`, recordingID); err != nil {
		return fmt.Errorf("enqueue provider erasure: %w", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE processing_jobs SET state='cancelled',lease_token=NULL,lease_until=NULL,
		completed_at=COALESCE(completed_at,now()),updated_at=now()
		WHERE recording_id=$1 AND state IN ('queued','dispatching','processing','retryable_failure')`, recordingID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE processing_outbox o SET state='completed',lease_token=NULL,lease_until=NULL,updated_at=now()
		FROM processing_jobs j WHERE o.job_id=j.id AND j.recording_id=$1 AND j.state='cancelled'`, recordingID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM processing_results WHERE recording_id=$1
		AND NOT EXISTS (
			SELECT 1 FROM recording_retention_exceptions e
			WHERE e.recording_id=$1 AND e.released_at IS NULL
				AND (e.expires_at IS NULL OR e.expires_at>now())
		)`, recordingID); err != nil {
		return err
	}
	if currentStatus == "created" {
		if err = insertRecordingEvent(ctx, tx, recordingID, userID, deviceID, "deletion_requested", "created", "deleted", "user"); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE recordings SET status='deleted',deleted_at=now(),updated_at=now() WHERE id=$1", recordingID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if currentStatus == "deletion_pending" {
		return tx.Commit(ctx)
	}
	if objectKey == "" {
		return ErrConflict
	}
	if _, err = tx.Exec(ctx, "UPDATE recordings SET status='deletion_pending',updated_at=now() WHERE id=$1", recordingID); err != nil {
		return err
	}
	if currentStatus == "uploaded" {
		if err = insertRecordingEvent(ctx, tx, recordingID, userID, deviceID, "deletion_requested", "uploaded", "deletion_pending", "user"); err != nil {
			return err
		}
	}
	jobID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,state)
		VALUES($1,$2,$3,'pending') ON CONFLICT(object_key) DO NOTHING`, jobID, objectKey, recordingID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FinalizeDeletionWithoutObject completes a deletion-pending recording when
// there is no remaining local object or cleanup job. Account deletion may
// legitimately leave provider erasure pending after local media is gone; an
// individual recording deletion remains pending until that provider reference
// is resolved.
func (s *Service) FinalizeDeletionWithoutObject(ctx context.Context, userID, deviceID, recordingID string) error {
	if !validUUID(userID) || !validUUID(deviceID) || !validUUID(recordingID) {
		return ErrNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var objectKey, status string
	err = tx.QueryRow(ctx, `SELECT COALESCE(object_key,''),status FROM recordings
		WHERE id=$1 AND user_id=$2 AND device_id=$3 FOR UPDATE`, recordingID, userID, deviceID).Scan(&objectKey, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status == "deleted" {
		return tx.Commit(ctx)
	}
	if status != "deletion_pending" {
		return nil
	}

	var pendingJobs, pendingParts int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1 AND state<>'succeeded'", recordingID).Scan(&pendingJobs); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM upload_parts p
		JOIN upload_sessions u ON u.id=p.session_id
		WHERE u.recording_id=$1 AND p.status<>'deleted'`, recordingID).Scan(&pendingParts); err != nil {
		return err
	}
	if pendingJobs > 0 || pendingParts > 0 {
		return ErrCleanupPending
	}
	var activeHold, hasAccountDeletion, providerPending bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM recording_retention_exceptions
		WHERE recording_id=$1 AND released_at IS NULL AND (expires_at IS NULL OR expires_at>now()))`,
		recordingID).Scan(&activeHold); err != nil {
		return err
	}
	if activeHold {
		return ErrCleanupPending
	}
	if _, err = tx.Exec(ctx, `UPDATE account_deletion_provider_refs p SET state='pending',updated_at=now()
		FROM processing_jobs j
		WHERE p.processing_job_id=j.id AND j.recording_id=$1 AND p.state='retention_exception'`, recordingID); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM account_deletion_requests WHERE user_id=$1)", userID).Scan(&hasAccountDeletion); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM recording_provider_erasure_jobs e
		WHERE e.recording_id=$1 AND e.state<>'completed'
			) OR EXISTS (
		SELECT 1 FROM processing_jobs j
		WHERE j.recording_id=$1 AND (j.provider_session_id IS NOT NULL OR j.attempts>0)
			AND NOT EXISTS (
				SELECT 1 FROM recording_provider_erasure_jobs e WHERE e.processing_job_id=j.id
			)
			)`, recordingID).Scan(&providerPending); err != nil {
		return err
	}
	if providerPending && !hasAccountDeletion {
		return ErrCleanupPending
	}
	if objectKey != "" {
		var cleanupSucceeded bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM recording_cleanup_jobs WHERE recording_id=$1 AND object_key=$2 AND state='succeeded')",
			recordingID, objectKey).Scan(&cleanupSucceeded); err != nil {
			return err
		}
		if !cleanupSucceeded {
			return ErrCleanupPending
		}
		if versioned, ok := s.store.(objectstore.VersionPresence); ok {
			present, versionErr := versioned.HasAnyVersion(ctx, objectKey)
			if versionErr != nil {
				return ErrStorageUnavailable
			}
			if present {
				return ErrCleanupPending
			}
		} else if _, headErr := s.store.Head(ctx, objectKey); headErr == nil {
			return ErrCleanupPending
		} else if !errors.Is(headErr, objectstore.ErrObjectNotFound) {
			return ErrStorageUnavailable
		}
		if _, err = tx.Exec(ctx, "DELETE FROM storage_objects WHERE object_key=$1", objectKey); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, "DELETE FROM processing_results WHERE recording_id=$1", recordingID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE recordings SET status='deleted',deleted_at=COALESCE(deleted_at,now()),updated_at=now()
		WHERE id=$1 AND status='deletion_pending'`, recordingID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		if err = insertRecordingEvent(ctx, tx, recordingID, userID, deviceID, "deleted", "deletion_pending", "deleted", "system"); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Service) ScheduleRetention(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id,object_key,user_id::text,device_id::text FROM recordings
		WHERE status='uploaded' AND uploaded_at < $1
		AND NOT EXISTS (
			SELECT 1 FROM recording_retention_exceptions e
			WHERE e.recording_id=recordings.id AND e.released_at IS NULL
				AND (e.expires_at IS NULL OR e.expires_at>now())
		)
		ORDER BY uploaded_at LIMIT 100 FOR UPDATE SKIP LOCKED`, time.Now().Add(-s.limits.Retention))
	if err != nil {
		return err
	}
	type expiredRecording struct{ id, key, userID, deviceID string }
	expired := make([]expiredRecording, 0)
	for rows.Next() {
		var item expiredRecording
		if err = rows.Scan(&item.id, &item.key, &item.userID, &item.deviceID); err != nil {
			rows.Close()
			return err
		}
		expired = append(expired, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range expired {
		if s.tombstoneWriter != nil {
			if err = s.tombstoneWriter.AppendRecordingDeleted(item.userID, item.id, "retention_expired"); err != nil {
				return fmt.Errorf("append external retention tombstone: %w", err)
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO recording_provider_erasure_jobs(
			id,recording_id,processing_job_id,provider_session_id,erasure_idempotency_key
		)
		SELECT gen_random_uuid(),j.recording_id,j.id,j.provider_session_id,'ghif-erasure:' || j.id::text
		FROM processing_jobs j
		WHERE j.recording_id=$1 AND j.provider='voxpipe'
			AND (j.provider_session_id IS NOT NULL OR j.attempts>0)
		ON CONFLICT(processing_job_id) DO NOTHING`, item.id); err != nil {
			return fmt.Errorf("enqueue retention provider erasure: %w", err)
		}
		if _, err = tx.Exec(ctx, `UPDATE processing_jobs SET state='cancelled',lease_token=NULL,lease_until=NULL,
			completed_at=COALESCE(completed_at,now()),updated_at=now()
			WHERE recording_id=$1 AND state IN ('queued','dispatching','processing','retryable_failure')`, item.id); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE processing_outbox o SET state='completed',lease_token=NULL,lease_until=NULL,updated_at=now()
			FROM processing_jobs j WHERE o.job_id=j.id AND j.recording_id=$1 AND j.state='cancelled'`, item.id); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "DELETE FROM processing_results WHERE recording_id=$1", item.id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE recordings SET status='deletion_pending',updated_at=now() WHERE id=$1", item.id)
		if err != nil {
			return err
		}
		if err = insertRecordingEvent(ctx, tx, item.id, item.userID, item.deviceID, "deletion_requested", "uploaded", "deletion_pending", "system"); err != nil {
			return err
		}
		jobID, idErr := newUUID()
		if idErr != nil {
			return idErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,state)
			VALUES($1,$2,$3,'pending') ON CONFLICT(object_key) DO NOTHING`, jobID, item.key, item.id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Service) ExpireSessions(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id,recording_id,user_id::text,device_id::text FROM upload_sessions WHERE status='open' AND expires_at<=now()
		ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return err
	}
	type expiredSession struct{ id, recordingID, userID, deviceID string }
	expired := make([]expiredSession, 0)
	for rows.Next() {
		var item expiredSession
		if err = rows.Scan(&item.id, &item.recordingID, &item.userID, &item.deviceID); err != nil {
			rows.Close()
			return err
		}
		expired = append(expired, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range expired {
		if _, err = tx.Exec(ctx, "UPDATE upload_sessions SET status='expired',updated_at=now() WHERE id=$1", item.id); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE recordings SET status='expired',updated_at=now() WHERE id=$1", item.recordingID); err != nil {
			return err
		}
		if err = insertRecordingEvent(ctx, tx, item.recordingID, item.userID, item.deviceID, "expired", "uploading", "expired", "system"); err != nil {
			return err
		}
		if err = enqueuePartCleanup(ctx, tx, item.id, item.recordingID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Service) ClaimCleanup(ctx context.Context) (string, string, string, string, error) {
	return s.claimCleanup(ctx, "")
}

// ClaimCleanupForRecording leases only cleanup work belonging to one recording.
// Restore replay uses this scoped form so it cannot consume unrelated tenant jobs.
func (s *Service) ClaimCleanupForRecording(ctx context.Context, recordingID string) (string, string, string, string, error) {
	if !validUUID(recordingID) {
		return "", "", "", "", ErrNotFound
	}
	return s.claimCleanup(ctx, recordingID)
}

func (s *Service) claimCleanup(ctx context.Context, onlyRecordingID string) (string, string, string, string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", "", "", "", err
	}
	defer tx.Rollback(ctx)
	var id, key string
	var recordingID string
	err = tx.QueryRow(ctx, `SELECT j.id,j.object_key,COALESCE(j.recording_id::text,'')
		FROM recording_cleanup_jobs j
		WHERE ((j.state='pending' AND j.next_attempt_at<=now()) OR (j.state='running' AND j.lease_until<=now()))
		AND (NULLIF($1,'') IS NULL OR j.recording_id=NULLIF($1,'')::uuid)
		AND (j.recording_id IS NULL OR NOT EXISTS (
			SELECT 1 FROM recording_retention_exceptions e
			WHERE e.recording_id=j.recording_id AND e.released_at IS NULL
				AND (e.expires_at IS NULL OR e.expires_at>now())
		))
		ORDER BY j.next_attempt_at LIMIT 1 FOR UPDATE OF j SKIP LOCKED`, onlyRecordingID).Scan(&id, &key, &recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", "", ErrNotFound
	}
	if err != nil {
		return "", "", "", "", err
	}
	leaseToken, err := newUUID()
	if err != nil {
		return "", "", "", "", err
	}
	_, err = tx.Exec(ctx, "UPDATE recording_cleanup_jobs SET state='running',lease_until=now()+interval '2 minutes',lease_token=$2,updated_at=now() WHERE id=$1", id, leaseToken)
	if err != nil {
		return "", "", "", "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", "", "", "", err
	}
	return id, key, recordingID, leaseToken, nil
}

func (s *Service) CompleteCleanup(ctx context.Context, jobID, objectKey, recordingID, leaseToken string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var finalObjectKey, recordingStatus, userID, deviceID string
	if recordingID != "" {
		if err = tx.QueryRow(ctx, "SELECT COALESCE(object_key,''),status,user_id::text,device_id::text FROM recordings WHERE id=$1 FOR UPDATE", recordingID).
			Scan(&finalObjectKey, &recordingStatus, &userID, &deviceID); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, "UPDATE recording_cleanup_jobs SET state='succeeded',lease_until=NULL,lease_token=NULL,updated_at=now() WHERE id=$1 AND state='running' AND lease_token=$2", jobID, leaseToken)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	if _, err = tx.Exec(ctx, "UPDATE upload_parts SET status='deleted',updated_at=now() WHERE object_key=$1", objectKey); err != nil {
		return err
	}
	if recordingID != "" {
		var pending int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1 AND state<>'succeeded'", recordingID).Scan(&pending); err != nil {
			return err
		}
		if pending == 0 && recordingStatus == "deletion_pending" {
			if _, err = tx.Exec(ctx, "DELETE FROM processing_results WHERE recording_id=$1", recordingID); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE account_deletion_provider_refs p SET state='pending',updated_at=now()
				FROM processing_jobs j
				WHERE p.processing_job_id=j.id AND j.recording_id=$1 AND p.state='retention_exception'
					AND NOT EXISTS (
						SELECT 1 FROM recording_retention_exceptions e
						WHERE e.recording_id=$1 AND e.released_at IS NULL
							AND (e.expires_at IS NULL OR e.expires_at>now())
					)`, recordingID); err != nil {
				return err
			}
			var hasAccountDeletion, providerErasurePending bool
			if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM account_deletion_requests WHERE user_id=$1)", userID).Scan(&hasAccountDeletion); err != nil {
				return err
			}
			if err = tx.QueryRow(ctx, `SELECT EXISTS (
				SELECT 1 FROM recording_provider_erasure_jobs e
				WHERE e.recording_id=$1 AND e.state<>'completed'
			) OR EXISTS (
				SELECT 1 FROM processing_jobs j
				WHERE j.recording_id=$1 AND (j.provider_session_id IS NOT NULL OR j.attempts>0)
					AND NOT EXISTS (
						SELECT 1 FROM recording_provider_erasure_jobs e WHERE e.processing_job_id=j.id
					)
			)`, recordingID).Scan(&providerErasurePending); err != nil {
				return err
			}
			// Account deletion has its own provider-reference aggregate. For an
			// individual recording deletion, retain deletion_pending until the
			// durable local VoxPipe erasure ledger reaches verified completion.
			if hasAccountDeletion || !providerErasurePending {
				tag, updateErr := tx.Exec(ctx, "UPDATE recordings SET status='deleted',deleted_at=now(),updated_at=now() WHERE id=$1 AND status='deletion_pending'", recordingID)
				if updateErr != nil {
					return updateErr
				}
				if tag.RowsAffected() == 1 {
					if err = insertRecordingEvent(ctx, tx, recordingID, userID, deviceID, "deleted", "deletion_pending", "deleted", "system"); err != nil {
						return err
					}
				}
			}
			if finalObjectKey != "" {
				if _, err = tx.Exec(ctx, "DELETE FROM storage_objects WHERE object_key=$1", finalObjectKey); err != nil {
					return err
				}
			}
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE account_deletion_requests d SET
		state=CASE
			WHEN EXISTS (
				SELECT 1 FROM recordings rec JOIN recording_retention_exceptions e ON e.recording_id=rec.id
				WHERE rec.user_id=d.user_id AND e.released_at IS NULL
					AND (e.expires_at IS NULL OR e.expires_at>now())
			) THEN 'retention_exception'
			WHEN EXISTS (
				SELECT 1 FROM account_deletion_provider_refs p
				WHERE p.request_id=d.id AND p.state='pending'
			) THEN 'provider_pending'
			ELSE 'completed' END,
		local_completed_at=COALESCE(local_completed_at,now()),
		completed_at=CASE WHEN EXISTS (
			SELECT 1 FROM recordings rec JOIN recording_retention_exceptions e ON e.recording_id=rec.id
			WHERE rec.user_id=d.user_id AND e.released_at IS NULL
				AND (e.expires_at IS NULL OR e.expires_at>now())
		) OR EXISTS (
			SELECT 1 FROM account_deletion_provider_refs p
			WHERE p.request_id=d.id AND p.state='pending'
		) THEN NULL ELSE COALESCE(completed_at,now()) END
		WHERE d.state IN ('local_cleanup_pending','retention_exception')
			AND NOT EXISTS (
				SELECT 1 FROM recordings rec WHERE rec.user_id=d.user_id AND rec.status<>'deleted'
				AND NOT EXISTS (
					SELECT 1 FROM recording_retention_exceptions e
					WHERE e.recording_id=rec.id AND e.released_at IS NULL
						AND (e.expires_at IS NULL OR e.expires_at>now())
				)
			)
			AND NOT EXISTS (
				SELECT 1 FROM recording_cleanup_jobs j JOIN recordings rec ON rec.id=j.recording_id
				WHERE rec.user_id=d.user_id AND j.state<>'succeeded'
				AND NOT EXISTS (
					SELECT 1 FROM recording_retention_exceptions e
					WHERE e.recording_id=rec.id AND e.released_at IS NULL
						AND (e.expires_at IS NULL OR e.expires_at>now())
				)
			)`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE users u SET deletion_state=d.state,phone_e164=NULL,
		deletion_completed_at=CASE WHEN d.state='completed' THEN COALESCE(u.deletion_completed_at,now()) ELSE NULL END,
		updated_at=now()
		FROM account_deletion_requests d
		WHERE d.user_id=u.id AND u.deletion_state IN ('local_cleanup_pending','retention_exception')
			AND d.state IN ('retention_exception','provider_pending','completed')`); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) RetryCleanup(ctx context.Context, jobID, leaseToken, code string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE recording_cleanup_jobs SET state='pending',attempts=attempts+1,
		next_attempt_at=now()+LEAST(power(2,LEAST(attempts,10))::integer * interval '1 minute',interval '6 hours'),
		lease_until=NULL,lease_token=NULL,last_error_code=$3,updated_at=now() WHERE id=$1 AND state='running' AND lease_token=$2`,
		jobID, leaseToken, code)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func insertRecordingEvent(ctx context.Context, tx pgx.Tx, recordingID, userID, deviceID, eventType, fromStatus, toStatus, actorType string) error {
	var lockedID string
	if err := tx.QueryRow(ctx, "SELECT id::text FROM recordings WHERE id=$1 FOR UPDATE", recordingID).Scan(&lockedID); err != nil {
		return err
	}
	var sequence int64
	if err := tx.QueryRow(ctx, "SELECT COALESCE(MAX(sequence_no),0)+1 FROM recording_events WHERE recording_id=$1", recordingID).Scan(&sequence); err != nil {
		return err
	}
	eventID, err := newUUID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO recording_events(id,recording_id,user_id,device_id,sequence_no,event_type,from_status,to_status,actor_type)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9)`, eventID, recordingID, userID, deviceID, sequence, eventType, fromStatus, toStatus, actorType)
	return err
}

func (s *Service) ListEvents(ctx context.Context, recordingID, userID, deviceID string) ([]RecordingEvent, error) {
	if !validUUID(recordingID) {
		return nil, ErrNotFound
	}
	if _, err := s.GetRecording(ctx, recordingID, userID, deviceID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT event_type,COALESCE(from_status,''),to_status,actor_type,created_at
		FROM recording_events WHERE recording_id=$1 AND user_id=$2 AND device_id=$3 ORDER BY sequence_no`,
		recordingID, userID, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]RecordingEvent, 0)
	for rows.Next() {
		var event RecordingEvent
		if err = rows.Scan(&event.EventType, &event.FromStatus, &event.ToStatus, &event.ActorType, &event.CreatedAt); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func lockUserForStagedQuota(ctx context.Context, tx pgx.Tx, userID string) error {
	var lockedUserID string
	err := tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 FOR UPDATE", userID).Scan(&lockedUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock user for staged upload quota: %w", err)
	}
	return nil
}

func ensureStagedUploadQuota(ctx context.Context, tx pgx.Tx, userID string, requestedBytes, quotaBytes int64, now time.Time) error {
	if requestedBytes <= 0 || quotaBytes <= 0 || requestedBytes > quotaBytes {
		return ErrQuotaExceeded
	}
	var reservedBytes int64
	err := tx.QueryRow(ctx, `SELECT COALESCE(sum(expected_size),0)
		FROM upload_sessions
		WHERE user_id=$1 AND status IN ('open','finalizing') AND expires_at>$2`, userID, now).Scan(&reservedBytes)
	if err != nil {
		return fmt.Errorf("read staged upload quota reservation: %w", err)
	}
	if reservedBytes > quotaBytes-requestedBytes {
		return ErrQuotaExceeded
	}
	return nil
}
