package recordings

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ReserveRemoteVaultCompletionKey durably binds an upload session to exactly one
// completion idempotency key. A retry with that key may resume an interrupted
// finalization; a different key cannot create a second completion operation.
func (s *Service) ReserveRemoteVaultCompletionKey(ctx context.Context, userID, deviceID, sessionID, key string) error {
	if !validMetadataIdempotencyKey(key) {
		return ErrInvalidInput
	}
	if !validUUID(sessionID) {
		return ErrNotFound
	}
	keyHash := sha256.Sum256([]byte(key))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var ownedID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM upload_sessions
		WHERE id=$1 AND user_id=$2 AND device_id=$3 FOR UPDATE`, sessionID, userID, deviceID).Scan(&ownedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}

	var storedHash []byte
	err = tx.QueryRow(ctx, `SELECT idempotency_key_hash FROM recording_upload_completions
		WHERE upload_session_id=$1 FOR UPDATE`, sessionID).Scan(&storedHash)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = tx.Exec(ctx, `INSERT INTO recording_upload_completions(upload_session_id,idempotency_key_hash)
			VALUES($1,$2)`, sessionID, keyHash[:])
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if len(storedHash) != len(keyHash) || subtle.ConstantTimeCompare(storedHash, keyHash[:]) != 1 {
		return ErrIdempotencyConflict
	}
	return tx.Commit(ctx)
}
