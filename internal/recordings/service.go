package recordings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

type hashReader struct {
	source  io.Reader
	hash    hash.Hash
	size    int64
	readErr error
}

func newHashReader(source io.Reader) *hashReader {
	return &hashReader{source: source, hash: sha256.New()}
}

func (r *hashReader) Read(buffer []byte) (int, error) {
	n, err := r.source.Read(buffer)
	if n > 0 {
		_, _ = r.hash.Write(buffer[:n])
		r.size += int64(n)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		r.readErr = err
	}
	return n, err
}

func (r *hashReader) SHA256() string { return hex.EncodeToString(r.hash.Sum(nil)) }

func (s *Service) UploadPart(ctx context.Context, userID, deviceID, sessionID string, partNumber int, body io.Reader, contentLength int64, partHash string) (PartReceipt, error) {
	session, work, err := s.ClaimPart(ctx, userID, deviceID, sessionID, partNumber, partHash)
	if err != nil {
		return PartReceipt{}, err
	}
	if work.InProgress {
		if contentLength != work.ExpectedSize {
			return PartReceipt{}, ErrInvalidInput
		}
		reader := newHashReader(body)
		if _, err = io.Copy(io.Discard, reader); err != nil {
			if isRequestReadTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
				return PartReceipt{}, ErrRequestTimeout
			}
			return PartReceipt{}, ErrInvalidInput
		}
		if reader.size != work.ExpectedSize || !strings.EqualFold(reader.SHA256(), work.ExpectedHash) {
			return PartReceipt{}, ErrChecksumMismatch
		}
		return s.waitForStoredPart(ctx, userID, deviceID, sessionID, partNumber, work.ExpectedSize, work.ExpectedHash, work.LeaseUntil)
	}
	if contentLength != work.ExpectedSize {
		if !work.AlreadyStored {
			_ = s.FailPart(ctx, work, "part_size_mismatch")
		}
		return PartReceipt{}, ErrInvalidInput
	}
	if work.AlreadyStored {
		reader := newHashReader(body)
		if _, err = io.Copy(io.Discard, reader); err != nil {
			return PartReceipt{}, ErrInvalidInput
		}
		if reader.size != work.ExpectedSize || !strings.EqualFold(reader.SHA256(), work.ExpectedHash) {
			return PartReceipt{}, ErrPartConflict
		}
		return PartReceipt{PartNumber: partNumber, Size: work.ExpectedSize, SHA256: work.ExpectedHash, Status: "stored"}, nil
	}

	var source io.Reader = body
	if partNumber == 1 {
		prefix := make([]byte, 16)
		if _, err = io.ReadFull(body, prefix); err != nil || !matchesSupportedMediaHeader(prefix) {
			_ = s.FailPart(ctx, work, "invalid_audio_header")
			if isRequestReadTimeout(err) {
				return PartReceipt{}, ErrRequestTimeout
			}
			return PartReceipt{}, ErrInvalidInput
		}
		source = io.MultiReader(bytes.NewReader(prefix), body)
	}
	reader := newHashReader(source)
	info, err := s.store.Put(ctx, work.ObjectKey, reader, work.ExpectedSize, "application/octet-stream", map[string]string{
		"sha256": work.ExpectedHash, "session-id": session.ID, "part-number": fmt.Sprint(partNumber),
	})
	if err != nil {
		_ = s.FailPart(ctx, work, "object_put_failed")
		if isRequestReadTimeout(reader.readErr) {
			return PartReceipt{}, ErrRequestTimeout
		}
		return PartReceipt{}, ErrStorageUnavailable
	}
	s.crashAt("after_part_object_put")
	if reader.size != work.ExpectedSize || !strings.EqualFold(reader.SHA256(), work.ExpectedHash) {
		_ = s.FailPart(ctx, work, "part_checksum_mismatch")
		return PartReceipt{}, ErrChecksumMismatch
	}
	head, err := s.store.Head(ctx, work.ObjectKey)
	if err != nil || head.Size != work.ExpectedSize || !storageInfoHasHash(head, work.ExpectedHash) {
		_ = s.FailPart(ctx, work, "part_head_verification_failed")
		return PartReceipt{}, ErrStorageUnavailable
	}
	info = head
	if err = s.CompletePart(ctx, work, info); err != nil {
		return PartReceipt{}, err
	}
	s.crashAt("after_part_complete")
	return PartReceipt{PartNumber: partNumber, Size: work.ExpectedSize, SHA256: work.ExpectedHash, Status: "stored"}, nil
}

func isRequestReadTimeout(err error) bool {
	var networkError net.Error
	return errors.As(err, &networkError) && networkError.Timeout()
}

// waitForStoredPart makes an identical concurrent PUT observe the first
// request's durable receipt instead of returning a transient state conflict.
func (s *Service) waitForStoredPart(
	ctx context.Context,
	userID, deviceID, sessionID string,
	partNumber int,
	expectedSize int64,
	expectedHash string,
	leaseUntil time.Time,
) (PartReceipt, error) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		_, parts, err := s.GetSession(ctx, userID, deviceID, sessionID)
		if err != nil {
			return PartReceipt{}, err
		}
		found := false
		for _, part := range parts {
			if part.PartNumber != partNumber {
				continue
			}
			found = true
			switch part.Status {
			case "stored":
				if part.Size != expectedSize || !strings.EqualFold(part.SHA256, expectedHash) {
					return PartReceipt{}, ErrPartConflict
				}
				return part, nil
			case "failed", "cleanup_pending":
				return PartReceipt{}, ErrStorageUnavailable
			}
		}
		if !found {
			return PartReceipt{}, ErrConflict
		}
		if !leaseUntil.IsZero() && !time.Now().Before(leaseUntil) {
			return PartReceipt{}, ErrStorageUnavailable
		}

		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return PartReceipt{}, ErrRequestTimeout
			}
			return PartReceipt{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func matchesSupportedMediaHeader(header []byte) bool {
	return len(header) >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WAVE"
}

func matchesAudioHeader(header []byte, contentType string) bool {
	switch contentType {
	case "audio/wav":
		return len(header) >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WAVE"
	case "audio/mpeg":
		return len(header) >= 3 && (string(header[:3]) == "ID3" || (header[0] == 0xff && header[1]&0xe0 == 0xe0))
	case "audio/flac":
		return len(header) >= 4 && string(header[:4]) == "fLaC"
	case "audio/ogg":
		return len(header) >= 4 && string(header[:4]) == "OggS"
	case "audio/aac":
		return len(header) >= 2 && header[0] == 0xff && header[1]&0xf6 == 0xf0
	case "audio/mp4":
		return len(header) >= 8 && string(header[4:8]) == "ftyp"
	case "audio/webm":
		return len(header) >= 4 && bytes.Equal(header[:4], []byte{0x1a, 0x45, 0xdf, 0xa3})
	case "audio/amr":
		return bytes.HasPrefix(header, []byte("#!AMR\n")) || bytes.HasPrefix(header, []byte("#!AMR-WB\n"))
	default:
		return false
	}
}

func (s *Service) Finalize(ctx context.Context, userID, deviceID, sessionID string) (Recording, error) {
	work, err := s.ClaimFinalize(ctx, userID, deviceID, sessionID)
	if err != nil {
		return Recording{}, err
	}
	s.crashAt("after_finalize_claim")
	if work.AlreadyCompleted || work.InProgress {
		return work.Recording, nil
	}
	head, headErr := s.store.Head(ctx, work.FinalObjectKey)
	if headErr == nil && head.Size == work.Session.ExpectedSize && storageInfoHasHash(head, work.Session.ExpectedSHA256) {
		if validationErr := s.validateFinalObject(ctx, work); validationErr != nil {
			if errors.Is(validationErr, ErrInvalidMedia) {
				if failErr := s.FailFinalize(ctx, work, "media_validation_rejected"); failErr != nil {
					return Recording{}, fmt.Errorf("persist rejected media finalization: %w", failErr)
				}
			}
			return Recording{}, validationErr
		}
		recording, completeErr := s.CompleteFinalize(ctx, work, head)
		if completeErr != nil {
			return Recording{}, completeErr
		}
		s.crashAt("after_finalize_complete")
		return recording, nil
	}
	if headErr != nil && !errors.Is(headErr, objectstore.ErrObjectNotFound) {
		return Recording{}, ErrStorageUnavailable
	}
	if headErr == nil {
		if deleteErr := deleteObject(ctx, s.store, work.FinalObjectKey); deleteErr != nil && !errors.Is(deleteErr, objectstore.ErrObjectNotFound) {
			return Recording{}, ErrStorageUnavailable
		}
	}

	readers := make([]io.ReadCloser, 0, len(work.Parts))
	inputs := make([]io.Reader, 0, len(work.Parts))
	for _, part := range work.Parts {
		reader, getErr := s.store.Get(ctx, part.ObjectKey)
		if getErr != nil {
			for _, opened := range readers {
				_ = opened.Close()
			}
			if errors.Is(getErr, objectstore.ErrObjectNotFound) {
				_ = s.FailFinalize(ctx, work, "staging_part_missing")
				return Recording{}, ErrMissingParts
			}
			return Recording{}, ErrStorageUnavailable
		}
		readers = append(readers, reader)
		inputs = append(inputs, reader)
	}
	defer func() {
		for _, reader := range readers {
			_ = reader.Close()
		}
	}()
	reader := newHashReader(io.MultiReader(inputs...))
	info, err := s.store.Put(ctx, work.FinalObjectKey, reader, work.Session.ExpectedSize, work.Session.ContentType, map[string]string{
		"sha256": work.Session.ExpectedSHA256, "recording-id": work.Session.RecordingID,
	})
	if err != nil {
		return Recording{}, ErrStorageUnavailable
	}
	s.crashAt("after_final_object_put")
	if reader.size != work.Session.ExpectedSize || !strings.EqualFold(reader.SHA256(), work.Session.ExpectedSHA256) {
		_ = s.FailFinalize(ctx, work, "recording_checksum_mismatch")
		return Recording{}, ErrChecksumMismatch
	}
	head, err = s.store.Head(ctx, work.FinalObjectKey)
	if err != nil {
		return Recording{}, ErrStorageUnavailable
	}
	if head.Size != work.Session.ExpectedSize || !storageInfoHasHash(head, work.Session.ExpectedSHA256) {
		_ = s.FailFinalize(ctx, work, "recording_head_verification_failed")
		return Recording{}, ErrChecksumMismatch
	}
	info = head
	if validationErr := s.validateFinalObject(ctx, work); validationErr != nil {
		if errors.Is(validationErr, ErrInvalidMedia) {
			if failErr := s.FailFinalize(ctx, work, "media_validation_rejected"); failErr != nil {
				return Recording{}, fmt.Errorf("persist rejected media finalization: %w", failErr)
			}
		}
		return Recording{}, validationErr
	}
	recording, completeErr := s.CompleteFinalize(ctx, work, info)
	if completeErr != nil {
		return Recording{}, completeErr
	}
	s.crashAt("after_finalize_complete")
	return recording, nil
}

func (s *Service) ProcessCleanup(ctx context.Context) error {
	return s.processCleanup(ctx, "")
}

// ProcessCleanupForRecording drains only one recording's cleanup jobs and
// refuses success if any job remains leased, delayed or otherwise incomplete.
func (s *Service) ProcessCleanupForRecording(ctx context.Context, recordingID string) error {
	if !validUUID(recordingID) {
		return ErrNotFound
	}
	for {
		err := s.processCleanup(ctx, recordingID)
		if !errors.Is(err, ErrNotFound) {
			if err != nil {
				return err
			}
			continue
		}
		var pending bool
		if err = s.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM recording_cleanup_jobs WHERE recording_id=$1 AND state<>'succeeded')", recordingID).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return ErrCleanupPending
		}
		return nil
	}
}

func (s *Service) processCleanup(ctx context.Context, onlyRecordingID string) error {
	var jobID, key, recordingID, leaseToken string
	var err error
	if onlyRecordingID == "" {
		jobID, key, recordingID, leaseToken, err = s.ClaimCleanup(ctx)
	} else {
		jobID, key, recordingID, leaseToken, err = s.ClaimCleanupForRecording(ctx, onlyRecordingID)
	}
	if err != nil {
		return err
	}
	s.crashAt("after_cleanup_claim")
	if err = deleteObject(ctx, s.store, key); err != nil && !errors.Is(err, objectstore.ErrObjectNotFound) {
		_ = s.RetryCleanup(ctx, jobID, leaseToken, "storage_delete_failed")
		return ErrStorageUnavailable
	}
	s.crashAt("after_cleanup_object_delete")
	_, err = s.store.Head(ctx, key)
	if err == nil {
		_ = s.RetryCleanup(ctx, jobID, leaseToken, "object_still_present")
		return ErrStorageUnavailable
	}
	if !errors.Is(err, objectstore.ErrObjectNotFound) {
		_ = s.RetryCleanup(ctx, jobID, leaseToken, "storage_head_failed")
		return ErrStorageUnavailable
	}
	if err = s.CompleteCleanup(ctx, jobID, key, recordingID, leaseToken); err != nil {
		return err
	}
	s.crashAt("after_cleanup_complete")
	return nil
}

// ReconcileDeletionFinalization completes recordings whose GHif media cleanup
// succeeded earlier but whose local VoxPipe erasure receipt arrived afterward.
func (s *Service) ReconcileDeletionFinalization(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT rec.user_id::text,rec.device_id::text,rec.id::text
		FROM recordings rec
		WHERE rec.status='deletion_pending'
			AND NOT EXISTS (
				SELECT 1 FROM recording_cleanup_jobs j
				WHERE j.recording_id=rec.id AND j.state<>'succeeded'
			)
		ORDER BY rec.updated_at
		LIMIT 100`)
	if err != nil {
		return err
	}
	type candidate struct{ userID, deviceID, recordingID string }
	candidates := make([]candidate, 0)
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.userID, &item.deviceID, &item.recordingID); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range candidates {
		if err = s.FinalizeDeletionWithoutObject(ctx, item.userID, item.deviceID, item.recordingID); err != nil &&
			!errors.Is(err, ErrCleanupPending) && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	if _, err = s.pool.Exec(ctx, `UPDATE account_deletion_requests d SET
		state=CASE
			WHEN EXISTS (
				SELECT 1 FROM recordings rec JOIN recording_retention_exceptions e ON e.recording_id=rec.id
				WHERE rec.user_id=d.user_id AND e.released_at IS NULL
					AND (e.expires_at IS NULL OR e.expires_at>now())
			) THEN 'retention_exception'
			WHEN EXISTS (
				SELECT 1 FROM account_deletion_provider_refs p
				WHERE p.request_id=d.id AND p.state='retention_exception'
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
			WHERE p.request_id=d.id AND p.state IN ('pending','retention_exception')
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
	if _, err = s.pool.Exec(ctx, `UPDATE users u SET deletion_state=d.state,phone_e164=NULL,
		deletion_completed_at=CASE WHEN d.state='completed' THEN COALESCE(u.deletion_completed_at,now()) ELSE NULL END,
		updated_at=now()
		FROM account_deletion_requests d
		WHERE d.user_id=u.id AND u.deletion_state IN ('local_cleanup_pending','retention_exception')
			AND d.state IN ('retention_exception','provider_pending','completed')`); err != nil {
		return err
	}
	return nil
}

func (s *Service) RecoverFinalizations(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT user_id::text,device_id::text,id::text FROM upload_sessions
		WHERE status='finalizing' AND finalize_lease_until<=now() ORDER BY updated_at LIMIT 10`)
	if err != nil {
		return err
	}
	type candidate struct{ userID, deviceID, sessionID string }
	candidates := make([]candidate, 0)
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.userID, &item.deviceID, &item.sessionID); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range candidates {
		_, _ = s.Finalize(ctx, item.userID, item.deviceID, item.sessionID)
	}
	return nil
}

func (s *Service) RunWorkers(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	lastRetention := time.Time{}
	for {
		if err := s.ExpireSessions(ctx); err != nil && logger != nil {
			logger.Warn("recording session expiry cycle failed")
		}
		if time.Since(lastRetention) >= time.Hour {
			if err := s.ScheduleRetention(ctx); err != nil {
				if logger != nil {
					logger.Warn("recording retention cycle failed")
				}
			} else {
				lastRetention = time.Now()
			}
		}
		if err := s.RecoverFinalizations(ctx); err != nil && logger != nil {
			logger.Warn("recording finalization recovery failed")
		}
		for i := 0; i < 20; i++ {
			if err := s.ProcessCleanup(ctx); errors.Is(err, ErrNotFound) {
				break
			} else if err != nil {
				if logger != nil {
					logger.Warn("recording cleanup cycle failed")
				}
				break
			}
		}
		if err := s.ReconcileDeletionFinalization(ctx); err != nil && logger != nil {
			logger.Warn("recording deletion finalization recovery failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func deleteObject(ctx context.Context, store objectstore.Store, key string) error {
	if versioned, ok := store.(objectstore.VersionedDeleter); ok {
		return versioned.DeleteAllVersions(ctx, key)
	}
	return store.Delete(ctx, key)
}
