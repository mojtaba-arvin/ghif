package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrDeletionReceiptInvalid = errors.New("account deletion receipt is invalid")
	ErrDeletionConflict       = errors.New("account deletion request conflicts with an existing request")
)

type AccountDeletionStatus struct {
	DeletionID               string     `json:"-"`
	State                    string     `json:"state"`
	RequestedAt              time.Time  `json:"requested_at"`
	LocalRecordingsRemaining int        `json:"local_recordings_remaining"`
	PendingStorageCleanup    int        `json:"pending_storage_cleanup"`
	ProviderErasurePending   int        `json:"provider_erasure_pending"`
	RetentionExceptions      int        `json:"retention_exceptions"`
	CompletedAt              *time.Time `json:"completed_at,omitempty"`
}

func (s *Service) RequestAccountDeletion(ctx context.Context, userID, receipt string) (AccountDeletionStatus, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(receipt)
	if err != nil || len(decoded) != 32 {
		return AccountDeletionStatus{}, ErrInvalidInput
	}
	legacyHash := sha256.Sum256(decoded)
	if len(s.remoteVaultReceiptKeys) > 0 && validRemoteVaultReceiptKeyID(s.remoteVaultReceiptKeyID) {
		candidates := s.receiptDigestCandidates(decoded)
		if err = s.repository.RequestAccountDeletionWithReceiptCandidates(ctx, userID, candidates, legacyHash[:], nil, s.remoteVaultReceiptKeyID); err != nil {
			return AccountDeletionStatus{}, err
		}
		return s.repository.AccountDeletionStatusByReceiptCandidates(ctx, candidates, legacyHash[:])
	}
	if err = s.repository.RequestAccountDeletionWithIdempotency(ctx, userID, legacyHash[:], nil); err != nil {
		return AccountDeletionStatus{}, err
	}
	return s.repository.AccountDeletionStatus(ctx, legacyHash[:])
}

// RequestRemoteVaultAccountDeletion binds the receipt to the contract idempotency key.
func (s *Service) RequestRemoteVaultAccountDeletion(ctx context.Context, userID, receipt, idempotencyKey string) (AccountDeletionStatus, error) {
	if !validRemoteVaultIdempotencyKey(idempotencyKey) {
		return AccountDeletionStatus{}, ErrInvalidInput
	}
	return s.requestAccountDeletion(ctx, userID, receipt, idempotencyKey)
}

func (s *Service) requestAccountDeletion(ctx context.Context, userID, receipt, idempotencyKey string) (AccountDeletionStatus, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(receipt)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != receipt {
		return AccountDeletionStatus{}, ErrDeletionReceiptInvalid
	}
	if len(s.remoteVaultReceiptKey) < 32 || !validRemoteVaultReceiptKeyID(s.remoteVaultReceiptKeyID) {
		return AccountDeletionStatus{}, ErrDeletionReceiptInvalid
	}
	receiptHashes := s.receiptDigestCandidates(decoded)
	legacyReceiptHash := sha256.Sum256(decoded)
	var idempotencyHash []byte
	if idempotencyKey != "" {
		sum := sha256.Sum256([]byte(idempotencyKey))
		idempotencyHash = sum[:]
	}
	if err := s.repository.RequestAccountDeletionWithReceiptCandidates(ctx, userID, receiptHashes, legacyReceiptHash[:], idempotencyHash, s.remoteVaultReceiptKeyID); err != nil {
		return AccountDeletionStatus{}, err
	}
	return s.repository.AccountDeletionStatusByReceiptCandidates(ctx, receiptHashes, legacyReceiptHash[:])
}

// ReplayRemoteVaultAccountDeletion authorizes a lost-response retry with the high-entropy receipt.
func (s *Service) ReplayRemoteVaultAccountDeletion(ctx context.Context, receipt, idempotencyKey string) (AccountDeletionStatus, error) {
	if !validRemoteVaultIdempotencyKey(idempotencyKey) {
		return AccountDeletionStatus{}, ErrInvalidInput
	}
	decoded, err := base64.RawURLEncoding.DecodeString(receipt)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != receipt {
		return AccountDeletionStatus{}, ErrDeletionReceiptInvalid
	}
	if len(s.remoteVaultReceiptKey) < 32 || !validRemoteVaultReceiptKeyID(s.remoteVaultReceiptKeyID) {
		return AccountDeletionStatus{}, ErrDeletionReceiptInvalid
	}
	receiptHashes := s.receiptDigestCandidates(decoded)
	legacyReceiptHash := sha256.Sum256(decoded)
	idempotencyHash := sha256.Sum256([]byte(idempotencyKey))
	if err = s.repository.VerifyAccountDeletionIdempotencyWithReceiptKeys(ctx, receiptHashes, legacyReceiptHash[:], idempotencyHash[:]); err != nil {
		return AccountDeletionStatus{}, err
	}
	return s.repository.AccountDeletionStatusByReceiptCandidates(ctx, receiptHashes, legacyReceiptHash[:])
}

func (r *Repository) VerifyAccountDeletionIdempotency(ctx context.Context, receiptHash, idempotencyHash []byte) error {
	return r.VerifyAccountDeletionIdempotencyCandidates(ctx, receiptHash, nil, idempotencyHash)
}

func (r *Repository) VerifyAccountDeletionIdempotencyCandidates(ctx context.Context, receiptHash, legacyReceiptHash, idempotencyHash []byte) error {
	if len(receiptHash) != sha256.Size || (len(legacyReceiptHash) != 0 && len(legacyReceiptHash) != sha256.Size) || len(idempotencyHash) != sha256.Size {
		return ErrDeletionReceiptInvalid
	}
	var storedHash []byte
	err := r.pool.QueryRow(ctx, "SELECT idempotency_key_hash FROM account_deletion_requests WHERE receipt_hash=$1 OR ($2::bytea IS NOT NULL AND receipt_hash=$2) LIMIT 1", receiptHash, nullableBytea(legacyReceiptHash)).Scan(&storedHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDeletionReceiptInvalid
	}
	if err != nil {
		return fmt.Errorf("verify account deletion replay: %w", err)
	}
	if len(storedHash) != sha256.Size || subtle.ConstantTimeCompare(storedHash, idempotencyHash) != 1 {
		return ErrDeletionConflict
	}
	return nil
}

func (s *Service) GetAccountDeletionStatus(ctx context.Context, receipt string) (AccountDeletionStatus, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(receipt)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != receipt {
		return AccountDeletionStatus{}, ErrDeletionReceiptInvalid
	}
	hash := sha256.Sum256(decoded)
	if len(s.remoteVaultReceiptKeys) > 0 {
		return s.repository.AccountDeletionStatusByReceiptCandidates(ctx, s.receiptDigestCandidates(decoded), hash[:])
	}
	return s.repository.AccountDeletionStatus(ctx, hash[:])
}

func remoteVaultReceiptDigest(key, decoded []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("ghif:remote-vault:account-deletion:receipt:v1:"))
	_, _ = mac.Write(decoded)
	return mac.Sum(nil)
}

func (s *Service) receiptDigestCandidates(decoded []byte) map[string][]byte {
	candidates := make(map[string][]byte, len(s.remoteVaultReceiptKeys))
	for keyID, key := range s.remoteVaultReceiptKeys {
		candidates[keyID] = remoteVaultReceiptDigest(key, decoded)
	}
	return candidates
}

func (s *Service) CheckRemoteVaultReceiptStatusRateLimit(ctx context.Context, remoteAddr, receipt string) error {
	requestID, err := newID()
	if err != nil {
		requestID = "request-id-unavailable"
	}
	return s.CheckRemoteVaultReceiptStatusRateLimitWithRequestID(ctx, remoteAddr, receipt, requestID)
}

func (s *Service) CheckRemoteVaultReceiptStatusRateLimitWithRequestID(ctx context.Context, remoteAddr, receipt, requestID string) error {
	ipKey := keyedDigest(s.otpPepper, "remote-vault:receipt-status:ip:"+remoteIP(remoteAddr))
	networkKey := keyedDigest(s.otpPepper, "remote-vault:receipt-status:network:"+remoteNetwork(remoteAddr))
	globalKey := keyedDigest(s.otpPepper, "remote-vault:receipt-status:global")
	adaptiveIPKey := keyedDigest(s.otpPepper, "remote-vault:invalid-receipt:ip:"+remoteIP(remoteAddr))
	adaptiveNetworkKey := keyedDigest(s.otpPepper, "remote-vault:invalid-receipt:network:"+remoteNetwork(remoteAddr))
	var receiptKey []byte
	decoded, err := base64.RawURLEncoding.DecodeString(receipt)
	if err == nil && len(decoded) == 32 && base64.RawURLEncoding.EncodeToString(decoded) == receipt {
		receiptKey = keyedDigest(s.otpPepper, "remote-vault:receipt-status:receipt:"+string(decoded))
	}
	return s.repository.ConsumeRemoteVaultReceiptStatusRateLimitWithBuckets(ctx, ipKey, networkKey, receiptKey, globalKey, adaptiveIPKey, adaptiveNetworkKey, requestID, time.Now().UTC())
}

func (s *Service) RecordRemoteVaultInvalidReceiptAttempt(ctx context.Context, remoteAddr string) error {
	requestID, err := newID()
	if err != nil {
		requestID = "request-id-unavailable"
	}
	return s.RecordRemoteVaultInvalidReceiptAttemptWithRequestID(ctx, remoteAddr, requestID)
}

func (s *Service) RecordRemoteVaultInvalidReceiptAttemptWithRequestID(ctx context.Context, remoteAddr, requestID string) error {
	ipKey := keyedDigest(s.otpPepper, "remote-vault:invalid-receipt:ip:"+remoteIP(remoteAddr))
	networkKey := keyedDigest(s.otpPepper, "remote-vault:invalid-receipt:network:"+remoteNetwork(remoteAddr))
	globalKey := keyedDigest(s.otpPepper, "remote-vault:invalid-receipt:global")
	return s.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(ctx, ipKey, networkKey, globalKey, requestID, time.Now().UTC())
}

func (s *Service) RecordRemoteVaultReceiptStatusOutcome(ctx context.Context, requestID, outcome string) error {
	return s.repository.RecordRemoteVaultSecurityEvent(ctx, requestID, "receipt_status", outcome, "none", time.Now().UTC())
}

func (s *Service) ResetRemoteVaultAdaptiveRateLimit(ctx context.Context, remoteAddr string) error {
	ipKey := keyedDigest(s.otpPepper, "remote-vault:invalid-receipt:ip:"+remoteIP(remoteAddr))
	networkKey := keyedDigest(s.otpPepper, "remote-vault:invalid-receipt:network:"+remoteNetwork(remoteAddr))
	return s.repository.ResetRemoteVaultAdaptiveRateLimit(ctx, ipKey, networkKey)
}

func nullableBytea(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return value
}

func nullableIdempotencyHash(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return value
}

func (r *Repository) RequestAccountDeletion(ctx context.Context, userID string, receiptHash []byte) error {
	return r.RequestAccountDeletionWithIdempotency(ctx, userID, receiptHash, nil)
}

func (r *Repository) RequestAccountDeletionWithIdempotency(ctx context.Context, userID string, receiptHash, idempotencyKeyHash []byte) error {
	return r.requestAccountDeletionWithReceipt(ctx, userID, receiptHash, nil, nil, idempotencyKeyHash, "sha256-v0", "")
}

func (r *Repository) RequestAccountDeletionWithReceipt(ctx context.Context, userID string, receiptHash, legacyReceiptHash, idempotencyKeyHash []byte, keyID string) error {
	return r.RequestAccountDeletionWithReceiptCandidates(ctx, userID, map[string][]byte{keyID: receiptHash}, legacyReceiptHash, idempotencyKeyHash, keyID)
}

func (r *Repository) RequestAccountDeletionWithReceiptCandidates(ctx context.Context, userID string, candidates map[string][]byte, legacyReceiptHash, idempotencyKeyHash []byte, activeKeyID string) error {
	activeHash, ok := candidates[activeKeyID]
	if !ok || !validRemoteVaultReceiptKeyID(activeKeyID) || len(candidates) == 0 || len(candidates) > 4 {
		return ErrInvalidInput
	}
	for keyID, digest := range candidates {
		if !validRemoteVaultReceiptKeyID(keyID) || len(digest) != sha256.Size {
			return ErrInvalidInput
		}
	}
	return r.requestAccountDeletionWithReceipt(ctx, userID, activeHash, candidates, legacyReceiptHash, idempotencyKeyHash, "hmac-sha256-v1", activeKeyID)
}

func (r *Repository) requestAccountDeletionWithReceipt(ctx context.Context, userID string, receiptHash []byte, candidates map[string][]byte, legacyReceiptHash, idempotencyKeyHash []byte, hashVersion, keyID string) error {
	if !validID(userID) || len(receiptHash) != sha256.Size || (len(legacyReceiptHash) != 0 && len(legacyReceiptHash) != sha256.Size) || (len(idempotencyKeyHash) != 0 && len(idempotencyKeyHash) != sha256.Size) {
		return ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin account deletion: %w", err)
	}
	defer tx.Rollback(ctx)

	var phone sql.NullString
	var deletionState string
	err = tx.QueryRow(ctx, "SELECT phone_e164,deletion_state FROM users WHERE id=$1 FOR UPDATE", userID).Scan(&phone, &deletionState)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load account for deletion: %w", err)
	}

	// Serialize reuse of the same raw receipt across subjects and key versions.
	// legacyReceiptHash is SHA-256(receipt_bytes), used only as a transaction lock
	// key; it is never persisted for new HMAC-backed rows.
	receiptLockHash := legacyReceiptHash
	if len(receiptLockHash) == 0 {
		receiptLockHash = receiptHash
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(encode($1::bytea,'hex'),0))", receiptLockHash); err != nil {
		return fmt.Errorf("lock account deletion receipt ownership: %w", err)
	}
	receiptCandidates := byteaCandidates(candidates)
	if len(receiptCandidates) == 0 {
		receiptCandidates = [][]byte{receiptHash}
	}
	if len(legacyReceiptHash) == sha256.Size {
		receiptCandidates = append(receiptCandidates, legacyReceiptHash)
	}
	var receiptOwnedByAnotherSubject bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM account_deletion_requests WHERE receipt_hash = ANY($1::bytea[]) AND user_id <> $2)", receiptCandidates, userID).Scan(&receiptOwnedByAnotherSubject); err != nil {
		return fmt.Errorf("check account deletion receipt ownership: %w", err)
	}
	if receiptOwnedByAnotherSubject {
		return ErrDeletionReceiptInvalid
	}
	var requestID, storedVersion string
	var storedKeyID *string
	var storedHash, storedIdempotencyHash []byte
	err = tx.QueryRow(ctx, "SELECT id::text,receipt_hash,receipt_hash_version,receipt_hash_key_id,idempotency_key_hash FROM account_deletion_requests WHERE user_id=$1 FOR UPDATE", userID).Scan(&requestID, &storedHash, &storedVersion, &storedKeyID, &storedIdempotencyHash)
	if err == nil {
		matches := false
		if storedVersion == "hmac-sha256-v1" && storedKeyID != nil {
			if candidate, ok := candidates[*storedKeyID]; ok {
				matches = subtle.ConstantTimeCompare(storedHash, candidate) == 1
			}
		} else if storedVersion == "sha256-v0" && len(legacyReceiptHash) == sha256.Size {
			matches = subtle.ConstantTimeCompare(storedHash, legacyReceiptHash) == 1
		}
		if !matches {
			return ErrDeletionConflict
		}
		if len(idempotencyKeyHash) > 0 {
			if len(storedIdempotencyHash) == 0 {
				if _, err = tx.Exec(ctx, "UPDATE account_deletion_requests SET idempotency_key_hash=$2 WHERE id=$1", requestID, idempotencyKeyHash); err != nil {
					return fmt.Errorf("bind account deletion idempotency key: %w", err)
				}
			} else if subtle.ConstantTimeCompare(storedIdempotencyHash, idempotencyKeyHash) != 1 {
				return ErrDeletionConflict
			}
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("load existing deletion request: %w", err)
	}
	if deletionState != "active" {
		return ErrDeletionConflict
	}
	if r.tombstoneWriter != nil {
		if err = r.tombstoneWriter.AppendAccountDeleted(userID); err != nil {
			return fmt.Errorf("append external account deletion tombstone: %w", err)
		}
	}

	requestID, err = newID()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO account_deletion_requests(id,user_id,receipt_hash,idempotency_key_hash,receipt_hash_version,receipt_hash_key_id,state)
		VALUES($1,$2,$3,$4,$5,NULLIF($6,''),'local_cleanup_pending')`, requestID, userID, receiptHash, nullableIdempotencyHash(idempotencyKeyHash), hashVersion, keyID); err != nil {
		return fmt.Errorf("create deletion request: %w", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET deletion_state='local_cleanup_pending',
		deletion_requested_at=now(),updated_at=now() WHERE id=$1`, userID); err != nil {
		return fmt.Errorf("mark account deletion pending: %w", err)
	}

	if phone.Valid {
		if _, err = tx.Exec(ctx, "DELETE FROM otp_challenges WHERE phone_e164=$1", phone.String); err != nil {
			return fmt.Errorf("remove account otp challenges: %w", err)
		}
	}
	if _, err = tx.Exec(ctx, "UPDATE sessions SET revoked_at=COALESCE(revoked_at,now()),replaced_by_session_id=NULL WHERE user_id=$1", userID); err != nil {
		return fmt.Errorf("revoke account sessions: %w", err)
	}
	if _, err = tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", userID); err != nil {
		return fmt.Errorf("purge revoked account sessions: %w", err)
	}
	if _, err = tx.Exec(ctx, "DELETE FROM mobile_telemetry_events WHERE user_id=$1", userID); err != nil {
		return fmt.Errorf("purge account telemetry: %w", err)
	}
	if _, err = tx.Exec(ctx, "DELETE FROM mobile_telemetry_recording_operations WHERE user_id=$1", userID); err != nil {
		return fmt.Errorf("purge account telemetry operation correlations: %w", err)
	}
	if _, err = tx.Exec(ctx, "DELETE FROM mobile_telemetry_daily_contributions WHERE user_id=$1", userID); err != nil {
		return fmt.Errorf("purge account telemetry KPI contributions: %w", err)
	}
	if _, err = tx.Exec(ctx, "DELETE FROM mobile_telemetry_account_activations WHERE user_id=$1", userID); err != nil {
		return fmt.Errorf("purge account telemetry activation watermark: %w", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE devices SET revoked_at=COALESCE(revoked_at,now()),
		client_device_id='deleted:'||id::text,display_name='',platform='other'
		WHERE user_id=$1`, userID); err != nil {
		return fmt.Errorf("revoke and anonymize account devices: %w", err)
	}

	rows, err := tx.Query(ctx, `SELECT id::text,device_id::text,COALESCE(object_key,''),status
		FROM recordings WHERE user_id=$1 AND status<>'deleted' ORDER BY created_at FOR UPDATE`, userID)
	if err != nil {
		return fmt.Errorf("list account recordings: %w", err)
	}
	type recordingCleanup struct{ id, deviceID, objectKey, state string }
	recordings := make([]recordingCleanup, 0)
	for rows.Next() {
		var item recordingCleanup
		if err = rows.Scan(&item.id, &item.deviceID, &item.objectKey, &item.state); err != nil {
			rows.Close()
			return err
		}
		recordings = append(recordings, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	// Lock recording rows before processing jobs, matching the worker's result
	// commit order. This serializes provider-session persistence with deletion.
	providerRows, err := tx.Query(ctx, `SELECT j.id::text,rec.id::text,COALESCE(j.provider_session_id::text,''),
		EXISTS (SELECT 1 FROM recording_retention_exceptions e
			WHERE e.recording_id=rec.id AND e.released_at IS NULL
				AND (e.expires_at IS NULL OR e.expires_at>now()))
		FROM processing_jobs j JOIN recordings rec ON rec.id=j.recording_id
		WHERE rec.user_id=$1 AND j.provider='voxpipe'
			AND (j.provider_session_id IS NOT NULL OR j.attempts > 0)
		ORDER BY j.id FOR UPDATE OF j`, userID)
	if err != nil {
		return fmt.Errorf("lock provider references: %w", err)
	}
	type providerReference struct {
		jobID              string
		recordingID        string
		sessionID          string
		retentionException bool
	}
	providerRefs := make([]providerReference, 0)
	for providerRows.Next() {
		var ref providerReference
		if err = providerRows.Scan(&ref.jobID, &ref.recordingID, &ref.sessionID, &ref.retentionException); err != nil {
			providerRows.Close()
			return err
		}
		providerRefs = append(providerRefs, ref)
	}
	if err = providerRows.Err(); err != nil {
		providerRows.Close()
		return err
	}
	providerRows.Close()
	for _, ref := range providerRefs {
		erasureRefID, idErr := newID()
		if idErr != nil {
			return idErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO recording_provider_erasure_jobs(
			id,recording_id,processing_job_id,provider_session_id,erasure_idempotency_key
		) VALUES($1,$2,$3::uuid,NULLIF($4,'')::uuid,'ghif-erasure:' || $3::uuid::text)
		ON CONFLICT(processing_job_id) DO NOTHING`, erasureRefID, ref.recordingID, ref.jobID, ref.sessionID); err != nil {
			return fmt.Errorf("record local provider erasure dependency: %w", err)
		}
		refID, idErr := newID()
		if idErr != nil {
			return idErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO account_deletion_provider_refs(
			id,request_id,provider_session_id,processing_job_id,state
		) VALUES($1,$2,NULLIF($3,'')::uuid,$4,CASE WHEN $5 THEN 'retention_exception' ELSE 'pending' END)
		ON CONFLICT(request_id,processing_job_id) DO UPDATE SET
			provider_session_id=COALESCE(account_deletion_provider_refs.provider_session_id,EXCLUDED.provider_session_id),
			state=CASE WHEN EXCLUDED.state='retention_exception' THEN 'retention_exception' ELSE account_deletion_provider_refs.state END,
			updated_at=now()`, refID, requestID, ref.sessionID, ref.jobID, ref.retentionException); err != nil {
			return fmt.Errorf("record provider erasure dependency: %w", err)
		}
	}

	if _, err = tx.Exec(ctx, `UPDATE processing_jobs j SET state='cancelled',lease_token=NULL,lease_until=NULL,
		completed_at=COALESCE(completed_at,now()),updated_at=now()
		FROM recordings rec
		WHERE rec.id=j.recording_id AND rec.user_id=$1
			AND j.state IN ('queued','dispatching','processing','retryable_failure')`, userID); err != nil {
		return fmt.Errorf("cancel local processing jobs: %w", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE processing_outbox o SET state='completed',lease_token=NULL,lease_until=NULL,updated_at=now()
		FROM processing_jobs j JOIN recordings rec ON rec.id=j.recording_id
		WHERE o.job_id=j.id AND rec.user_id=$1 AND j.state='cancelled'`, userID); err != nil {
		return fmt.Errorf("close processing outbox entries: %w", err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM processing_results pr WHERE pr.user_id=$1
		AND NOT EXISTS (
			SELECT 1 FROM recording_retention_exceptions e
			WHERE e.recording_id=pr.recording_id AND e.released_at IS NULL
				AND (e.expires_at IS NULL OR e.expires_at>now())
		)`, userID); err != nil {
		return fmt.Errorf("purge local transcript results: %w", err)
	}

	for _, rec := range recordings {
		if rec.state != "deletion_pending" {
			if _, err = tx.Exec(ctx, "UPDATE recordings SET status='deletion_pending',updated_at=now() WHERE id=$1", rec.id); err != nil {
				return err
			}
			if err = insertAccountDeletionEvent(ctx, tx, rec.id, userID, rec.deviceID, "deletion_requested", rec.state, "deletion_pending"); err != nil {
				return fmt.Errorf("record account recording deletion event: %w", err)
			}
		}
		if rec.objectKey != "" {
			jobID, idErr := newID()
			if idErr != nil {
				return idErr
			}
			if _, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,state)
				VALUES($1,$2,$3,'pending') ON CONFLICT(object_key) DO NOTHING`, jobID, rec.objectKey, rec.id); err != nil {
				return err
			}
		}

		sessions, queryErr := tx.Query(ctx, "SELECT id::text FROM upload_sessions WHERE recording_id=$1 FOR UPDATE", rec.id)
		if queryErr != nil {
			return queryErr
		}
		sessionIDs := make([]string, 0)
		for sessions.Next() {
			var sessionID string
			if queryErr = sessions.Scan(&sessionID); queryErr != nil {
				sessions.Close()
				return queryErr
			}
			sessionIDs = append(sessionIDs, sessionID)
		}
		if queryErr = sessions.Err(); queryErr != nil {
			sessions.Close()
			return queryErr
		}
		sessions.Close()
		for _, sessionID := range sessionIDs {
			if _, err = tx.Exec(ctx, "UPDATE upload_sessions SET status='cancelled',finalize_lease_until=NULL,finalize_operation_id=NULL,updated_at=now() WHERE id=$1 AND status IN ('open','finalizing')", sessionID); err != nil {
				return err
			}
			parts, partErr := tx.Query(ctx, "SELECT id::text,object_key FROM upload_parts WHERE session_id=$1 AND status IN ('pending','stored','failed') FOR UPDATE", sessionID)
			if partErr != nil {
				return partErr
			}
			type cleanupPart struct{ id, key string }
			cleanupParts := make([]cleanupPart, 0)
			for parts.Next() {
				var part cleanupPart
				if partErr = parts.Scan(&part.id, &part.key); partErr != nil {
					parts.Close()
					return partErr
				}
				cleanupParts = append(cleanupParts, part)
			}
			if partErr = parts.Err(); partErr != nil {
				parts.Close()
				return partErr
			}
			parts.Close()
			for _, part := range cleanupParts {
				jobID, idErr := newID()
				if idErr != nil {
					return idErr
				}
				if _, err = tx.Exec(ctx, `INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,part_id,state)
					VALUES($1,$2,$3,$4,'pending') ON CONFLICT(object_key) DO NOTHING`, jobID, part.key, rec.id, part.id); err != nil {
					return err
				}
				if _, err = tx.Exec(ctx, "UPDATE upload_parts SET status='cleanup_pending',updated_at=now() WHERE id=$1", part.id); err != nil {
					return err
				}
			}
		}

		var pending int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM recording_cleanup_jobs WHERE recording_id=$1 AND state<>'succeeded'", rec.id).Scan(&pending); err != nil {
			return err
		}
		if pending == 0 {
			if _, err = tx.Exec(ctx, "UPDATE recordings SET status='deleted',deleted_at=now(),updated_at=now() WHERE id=$1", rec.id); err != nil {
				return err
			}
			if err = insertAccountDeletionEvent(ctx, tx, rec.id, userID, rec.deviceID, "deleted", "deletion_pending", "deleted"); err != nil {
				return err
			}
		}
	}

	if err = refreshAccountDeletionState(ctx, tx, userID, requestID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func insertAccountDeletionEvent(ctx context.Context, tx pgx.Tx, recordingID, userID, deviceID, eventType, fromStatus, toStatus string) error {
	id, err := newID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO recording_events(id,recording_id,user_id,device_id,sequence_no,event_type,from_status,to_status,actor_type)
		SELECT $1,$2,$3,$4,COALESCE(max(sequence_no),0)+1,$5,$6,$7,'system'
		FROM recording_events WHERE recording_id=$2`, id, recordingID, userID, deviceID, eventType, fromStatus, toStatus)
	return err
}

// RefreshAccountDeletionState recalculates the local/provider deletion
// projection after restore replay finalizes recordings that had no object jobs.
func (r *Repository) RefreshAccountDeletionState(ctx context.Context, userID string) error {
	if r == nil || r.pool == nil || !validID(userID) {
		return ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var requestID string
	err = tx.QueryRow(ctx, "SELECT id::text FROM account_deletion_requests WHERE user_id=$1 FOR UPDATE", userID).Scan(&requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return tx.Commit(ctx)
	}
	if err != nil {
		return err
	}
	if err = refreshAccountDeletionState(ctx, tx, userID, requestID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func refreshAccountDeletionState(ctx context.Context, tx pgx.Tx, userID, requestID string) error {
	var localPending, providerPending, retentionExceptions int
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM recordings rec WHERE rec.user_id=$1 AND rec.status<>'deleted'
			AND NOT EXISTS (
				SELECT 1 FROM recording_retention_exceptions e
				WHERE e.recording_id=rec.id AND e.released_at IS NULL
					AND (e.expires_at IS NULL OR e.expires_at>now())
			))
		+
		(SELECT count(*) FROM recording_cleanup_jobs j JOIN recordings rec ON rec.id=j.recording_id
			WHERE rec.user_id=$1 AND j.state<>'succeeded'
			AND NOT EXISTS (
				SELECT 1 FROM recording_retention_exceptions e
				WHERE e.recording_id=rec.id AND e.released_at IS NULL
					AND (e.expires_at IS NULL OR e.expires_at>now())
			)),
		(SELECT count(*) FROM account_deletion_provider_refs WHERE request_id=$2 AND state='pending'),
		(SELECT count(*) FROM (
			SELECT DISTINCT rec.id FROM recordings rec JOIN recording_retention_exceptions e ON e.recording_id=rec.id
			WHERE rec.user_id=$1 AND e.released_at IS NULL AND (e.expires_at IS NULL OR e.expires_at>now())
			UNION
			SELECT DISTINCT rec.id FROM account_deletion_provider_refs p
				JOIN processing_jobs j ON j.id=p.processing_job_id
				JOIN recordings rec ON rec.id=j.recording_id
			WHERE p.request_id=$2 AND p.state='retention_exception'
		) held)`,
		userID, requestID).Scan(&localPending, &providerPending, &retentionExceptions); err != nil {
		return err
	}
	state := "local_cleanup_pending"
	if localPending == 0 {
		state = "completed"
		if providerPending > 0 {
			state = "provider_pending"
		}
		if retentionExceptions > 0 {
			state = "retention_exception"
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE account_deletion_requests SET state=$2,
		local_completed_at=CASE WHEN $3=0 THEN COALESCE(local_completed_at,now()) ELSE local_completed_at END,
		completed_at=CASE WHEN $2='completed' THEN COALESCE(completed_at,now()) ELSE NULL END
		WHERE id=$1`, requestID, state, localPending); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE users SET deletion_state=$2,
		phone_e164=CASE WHEN $3=0 THEN NULL ELSE phone_e164 END,
		deletion_completed_at=CASE WHEN $2='completed' THEN COALESCE(deletion_completed_at,now()) ELSE NULL END,
		updated_at=now() WHERE id=$1`, userID, state, localPending)
	return err
}

func (r *Repository) AccountDeletionStatus(ctx context.Context, receiptHash []byte) (AccountDeletionStatus, error) {
	return r.AccountDeletionStatusByReceiptHashes(ctx, receiptHash, nil)
}

func (r *Repository) AccountDeletionStatusByReceiptHashes(ctx context.Context, receiptHash, legacyReceiptHash []byte) (AccountDeletionStatus, error) {
	if len(receiptHash) != sha256.Size || (len(legacyReceiptHash) != 0 && len(legacyReceiptHash) != sha256.Size) {
		return AccountDeletionStatus{}, ErrDeletionReceiptInvalid
	}
	var status AccountDeletionStatus
	err := r.pool.QueryRow(ctx, `SELECT d.id::text,d.state,d.requested_at,
		(SELECT count(*) FROM recordings rec WHERE rec.user_id=d.user_id AND rec.status<>'deleted'),
		(SELECT count(*) FROM recording_cleanup_jobs j JOIN recordings rec ON rec.id=j.recording_id
		 WHERE rec.user_id=d.user_id AND j.state<>'succeeded'),
		(SELECT count(*) FROM account_deletion_provider_refs p WHERE p.request_id=d.id AND p.state='pending'),
		(SELECT count(*) FROM (
			SELECT DISTINCT rec.id FROM recordings rec JOIN recording_retention_exceptions e ON e.recording_id=rec.id
			WHERE rec.user_id=d.user_id AND e.released_at IS NULL AND (e.expires_at IS NULL OR e.expires_at>now())
			UNION
			SELECT DISTINCT rec.id FROM account_deletion_provider_refs p
				JOIN processing_jobs j ON j.id=p.processing_job_id
				JOIN recordings rec ON rec.id=j.recording_id
			WHERE p.request_id=d.id AND p.state='retention_exception'
		) held),
		d.completed_at
		FROM account_deletion_requests d WHERE d.receipt_hash=$1 OR ($2::bytea IS NOT NULL AND d.receipt_hash=$2) LIMIT 1`, receiptHash, nullableBytea(legacyReceiptHash)).Scan(
		&status.DeletionID, &status.State, &status.RequestedAt, &status.LocalRecordingsRemaining,
		&status.PendingStorageCleanup, &status.ProviderErasurePending, &status.RetentionExceptions, &status.CompletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountDeletionStatus{}, ErrDeletionReceiptInvalid
	}
	if err != nil {
		return AccountDeletionStatus{}, fmt.Errorf("read account deletion status: %w", err)
	}
	return status, nil
}

func (r *Repository) AccountDeletionStatusByReceiptCandidates(ctx context.Context, candidates map[string][]byte, legacyReceiptHash []byte) (AccountDeletionStatus, error) {
	for _, digest := range candidates {
		status, err := r.AccountDeletionStatusByReceiptHashes(ctx, digest, nil)
		if err == nil || !errors.Is(err, ErrDeletionReceiptInvalid) {
			return status, err
		}
	}
	if len(legacyReceiptHash) == sha256.Size {
		return r.AccountDeletionStatusByReceiptHashes(ctx, legacyReceiptHash, nil)
	}
	return AccountDeletionStatus{}, ErrDeletionReceiptInvalid
}

func (r *Repository) VerifyAccountDeletionIdempotencyWithReceiptKeys(ctx context.Context, candidates map[string][]byte, legacyReceiptHash, idempotencyHash []byte) error {
	if len(candidates) == 0 || len(candidates) > 4 || (len(legacyReceiptHash) != 0 && len(legacyReceiptHash) != sha256.Size) || len(idempotencyHash) != sha256.Size {
		return ErrDeletionReceiptInvalid
	}
	var storedHash, storedIdempotencyHash []byte
	var storedVersion string
	var storedKeyID *string
	err := r.pool.QueryRow(ctx, `SELECT receipt_hash,receipt_hash_version,receipt_hash_key_id,idempotency_key_hash
		FROM account_deletion_requests WHERE receipt_hash = ANY($1::bytea[]) OR ($2::bytea IS NOT NULL AND receipt_hash=$2) LIMIT 1`,
		byteaCandidates(candidates), nullableBytea(legacyReceiptHash)).Scan(&storedHash, &storedVersion, &storedKeyID, &storedIdempotencyHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDeletionReceiptInvalid
	}
	if err != nil {
		return fmt.Errorf("verify account deletion replay: %w", err)
	}
	matched := false
	if storedVersion == "hmac-sha256-v1" && storedKeyID != nil {
		if candidate, ok := candidates[*storedKeyID]; ok {
			matched = subtle.ConstantTimeCompare(storedHash, candidate) == 1
		}
	} else if storedVersion == "sha256-v0" && len(legacyReceiptHash) == sha256.Size {
		matched = subtle.ConstantTimeCompare(storedHash, legacyReceiptHash) == 1
	}
	if !matched {
		return ErrDeletionReceiptInvalid
	}
	if len(storedIdempotencyHash) != sha256.Size || subtle.ConstantTimeCompare(storedIdempotencyHash, idempotencyHash) != 1 {
		return ErrDeletionConflict
	}
	return nil
}

func byteaCandidates(candidates map[string][]byte) [][]byte {
	values := make([][]byte, 0, len(candidates))
	for _, digest := range candidates {
		values = append(values, digest)
	}
	return values
}
