package identity

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AccountDeletionTombstoneWriter interface {
	AppendAccountDeleted(userID string) error
}

type Repository struct {
	pool            *pgxpool.Pool
	tombstoneWriter AccountDeletionTombstoneWriter
	logger          *slog.Logger
}

func (r *Repository) SetAccountDeletionTombstoneWriter(writer AccountDeletionTombstoneWriter) {
	r.tombstoneWriter = writer
}

type ChallengeInput struct {
	ID           string
	Phone        string
	VerifierHash []byte
	ExpiresAt    time.Time
	ResendAfter  time.Time
	MaxAttempts  int16
	CreatedAt    time.Time
}

type DeviceInput struct {
	ClientDeviceID string
	DisplayName    string
	Platform       string
}

type SessionInput struct {
	ID          string
	FamilyID    string
	RefreshHash []byte
	ExpiresAt   time.Time
}

type AuthIdentity struct {
	UserID    string
	DeviceID  string
	SessionID string
	FamilyID  string
}

type Device struct {
	ID             string     `json:"id"`
	ClientDeviceID string     `json:"client_device_id"`
	DisplayName    string     `json:"display_name"`
	Platform       string     `json:"platform"`
	CreatedAt      time.Time  `json:"created_at"`
	LastSeenAt     time.Time  `json:"last_seen_at"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
}

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

func (r *Repository) SetLogger(logger *slog.Logger) {
	r.logger = logger
}

func (r *Repository) logOTPStage(stage string, started time.Time, err error) {
	if r.logger == nil {
		return
	}
	attributes := []any{"stage", stage, "duration_ms", time.Since(started).Milliseconds()}
	if r.pool != nil && (stage == "db_begin_transaction" || err != nil) {
		stats := r.pool.Stat()
		attributes = append(attributes,
			"pool_total_conns", stats.TotalConns(),
			"pool_acquired_conns", stats.AcquiredConns(),
			"pool_idle_conns", stats.IdleConns(),
			"pool_max_conns", stats.MaxConns(),
		)
	}
	if err != nil {
		r.logger.Warn("otp challenge stage failed", append(attributes, "error_type", fmt.Sprintf("%T", err))...)
		return
	}
	r.logger.Info("otp challenge stage completed", attributes...)
}

func (r *Repository) CreateChallenge(ctx context.Context, input ChallengeInput, phoneRateKey, ipRateKey []byte) error {
	stageStarted := time.Now()
	tx, err := r.pool.Begin(ctx)
	r.logOTPStage("db_begin_transaction", stageStarted, err)
	if err != nil {
		return fmt.Errorf("begin otp challenge: %w", err)
	}
	defer tx.Rollback(ctx)

	stageStarted = time.Now()
	phoneCount, err := consumeRateLimit(ctx, tx, phoneRateKey, input.CreatedAt)
	r.logOTPStage("db_phone_rate_limit", stageStarted, err)
	if err != nil {
		return fmt.Errorf("consume phone otp rate limit: %w", err)
	}
	stageStarted = time.Now()
	ipCount, err := consumeRateLimit(ctx, tx, ipRateKey, input.CreatedAt)
	r.logOTPStage("db_ip_rate_limit", stageStarted, err)
	if err != nil {
		return fmt.Errorf("consume ip otp rate limit: %w", err)
	}
	if phoneCount > 3 || ipCount > 10 {
		stageStarted = time.Now()
		err = tx.Commit(ctx)
		r.logOTPStage("db_commit_rate_limit", stageStarted, err)
		if err != nil {
			return err
		}
		return ErrRateLimited
	}

	var resendAfter time.Time
	stageStarted = time.Now()
	err = tx.QueryRow(ctx, `SELECT resend_after FROM otp_challenges
		WHERE phone_e164=$1 AND consumed_at IS NULL AND delivery_failed_at IS NULL AND expires_at>$2
		ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, input.Phone, input.CreatedAt).Scan(&resendAfter)
	logErr := err
	if errors.Is(logErr, pgx.ErrNoRows) {
		logErr = nil
	}
	r.logOTPStage("db_check_resend_cooldown", stageStarted, logErr)
	if err == nil && input.CreatedAt.Before(resendAfter) {
		stageStarted = time.Now()
		err = tx.Commit(ctx)
		r.logOTPStage("db_commit_cooldown", stageStarted, err)
		if err != nil {
			return err
		}
		return ErrCooldown
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check otp resend cooldown: %w", err)
	}
	stageStarted = time.Now()
	_, err = tx.Exec(ctx, "UPDATE otp_challenges SET consumed_at=$2 WHERE phone_e164=$1 AND consumed_at IS NULL", input.Phone, input.CreatedAt)
	r.logOTPStage("db_invalidate_previous_challenge", stageStarted, err)
	if err != nil {
		return fmt.Errorf("invalidate prior otp challenge: %w", err)
	}
	stageStarted = time.Now()
	_, err = tx.Exec(ctx, `INSERT INTO otp_challenges(id,phone_e164,verifier_hash,expires_at,resend_after,max_attempts,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, input.ID, input.Phone, input.VerifierHash, input.ExpiresAt, input.ResendAfter, input.MaxAttempts, input.CreatedAt)
	r.logOTPStage("db_insert_challenge", stageStarted, err)
	if err != nil {
		return fmt.Errorf("create otp challenge: %w", err)
	}
	stageStarted = time.Now()
	err = tx.Commit(ctx)
	r.logOTPStage("db_commit_challenge", stageStarted, err)
	if err != nil {
		return fmt.Errorf("commit otp challenge: %w", err)
	}
	return nil
}

func consumeRateLimit(ctx context.Context, tx pgx.Tx, key []byte, now time.Time) (int, error) {
	var count int
	windowCutoff := now.Add(-time.Minute)
	err := tx.QueryRow(ctx, `INSERT INTO auth_rate_limits(bucket_key,window_started_at,request_count,updated_at)
		VALUES($1,$2,1,$2)
		ON CONFLICT(bucket_key) DO UPDATE SET
			request_count=CASE WHEN auth_rate_limits.window_started_at <= $3 THEN 1 ELSE auth_rate_limits.request_count+1 END,
			window_started_at=CASE WHEN auth_rate_limits.window_started_at <= $3 THEN $2 ELSE auth_rate_limits.window_started_at END,
			updated_at=$2
		RETURNING request_count`, key, now, windowCutoff).Scan(&count)
	if err == nil && count == 1 {
		retentionCutoff := now.Add(-24 * time.Hour)
		_, err = tx.Exec(ctx, "DELETE FROM auth_rate_limits WHERE updated_at < $1", retentionCutoff)
	}
	return count, err
}

func (r *Repository) ConsumeRemoteVaultReceiptStatusRateLimit(ctx context.Context, ipKey, receiptKey []byte, now time.Time) error {
	if len(ipKey) != 32 || (len(receiptKey) != 0 && len(receiptKey) != 32) {
		return ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin remote vault receipt status rate limit: %w", err)
	}
	defer tx.Rollback(ctx)

	ipCount, err := consumeRemoteVaultReceiptRateLimit(ctx, tx, "status_ip", ipKey, now)
	if err != nil {
		return fmt.Errorf("consume remote vault receipt status ip limit: %w", err)
	}
	receiptCount := 0
	if len(receiptKey) != 0 {
		receiptCount, err = consumeRemoteVaultReceiptRateLimit(ctx, tx, "status_receipt", receiptKey, now)
		if err != nil {
			return fmt.Errorf("consume remote vault receipt status receipt limit: %w", err)
		}
	}
	if ipCount > 60 || receiptCount > 30 {
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit remote vault receipt status rate limit: %w", err)
		}
		return ErrRateLimited
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit remote vault receipt status rate limit: %w", err)
	}
	return nil
}

func (r *Repository) ConsumeRemoteVaultInvalidReceiptRateLimit(ctx context.Context, ipKey []byte, now time.Time) error {
	if len(ipKey) != 32 {
		return ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin remote vault invalid receipt rate limit: %w", err)
	}
	defer tx.Rollback(ctx)

	count, err := consumeRemoteVaultReceiptRateLimit(ctx, tx, "invalid_ip", ipKey, now)
	if err != nil {
		return fmt.Errorf("consume remote vault invalid receipt rate limit: %w", err)
	}
	if count > 10 {
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit remote vault invalid receipt rate limit: %w", err)
		}
		return ErrRateLimited
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit remote vault invalid receipt rate limit: %w", err)
	}
	return nil
}

func consumeRemoteVaultReceiptRateLimit(ctx context.Context, tx pgx.Tx, bucketType string, key []byte, now time.Time) (int, error) {
	var count int
	windowCutoff := now.Add(-time.Minute)
	err := tx.QueryRow(ctx, `INSERT INTO remote_vault_receipt_rate_limits(bucket_type,bucket_key,window_started_at,request_count,updated_at)
		VALUES($1,$2,$3,1,$3)
		ON CONFLICT(bucket_type,bucket_key) DO UPDATE SET
			request_count=CASE
			WHEN remote_vault_receipt_rate_limits.window_started_at <= $4 THEN 1
			WHEN remote_vault_receipt_rate_limits.bucket_type='status_ip' THEN LEAST(remote_vault_receipt_rate_limits.request_count,60)+1
			WHEN remote_vault_receipt_rate_limits.bucket_type='status_receipt' THEN LEAST(remote_vault_receipt_rate_limits.request_count,30)+1
			ELSE LEAST(remote_vault_receipt_rate_limits.request_count,10)+1
		END,
			window_started_at=CASE WHEN remote_vault_receipt_rate_limits.window_started_at <= $4 THEN $3 ELSE remote_vault_receipt_rate_limits.window_started_at END,
			updated_at=$3
		RETURNING request_count`, bucketType, key, now, windowCutoff).Scan(&count)
	if err == nil {
		retentionCutoff := now.Add(-24 * time.Hour)
		_, err = tx.Exec(ctx, "DELETE FROM remote_vault_receipt_rate_limits WHERE updated_at < $1", retentionCutoff)
	}
	return count, err
}

func (r *Repository) MarkDeliveryFailed(ctx context.Context, challengeID string) error {
	_, err := r.pool.Exec(ctx, "UPDATE otp_challenges SET delivery_failed_at=now(),consumed_at=now() WHERE id=$1 AND consumed_at IS NULL", challengeID)
	return err
}

func (r *Repository) VerifyChallenge(ctx context.Context, challengeID string, verifier, challengeRateKey, ipRateKey, deviceRateKey []byte, now time.Time, device *DeviceInput, session SessionInput) (AuthIdentity, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("begin otp verification: %w", err)
	}
	defer tx.Rollback(ctx)

	challengeCount, err := consumeRateLimit(ctx, tx, challengeRateKey, now)
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("consume challenge rate limit: %w", err)
	}
	ipCount, err := consumeRateLimit(ctx, tx, ipRateKey, now)
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("consume verification ip rate limit: %w", err)
	}
	deviceCount := 0
	if len(deviceRateKey) > 0 {
		deviceCount, err = consumeRateLimit(ctx, tx, deviceRateKey, now)
		if err != nil {
			return AuthIdentity{}, fmt.Errorf("consume verification device rate limit: %w", err)
		}
	}
	if challengeCount > 10 || ipCount > 30 || deviceCount > 20 {
		if err = tx.Commit(ctx); err != nil {
			return AuthIdentity{}, err
		}
		return AuthIdentity{}, ErrRateLimited
	}

	var phone string
	var storedVerifier []byte
	var expiresAt time.Time
	var attempts, maxAttempts int16
	var consumedAt, deliveryFailedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT phone_e164,verifier_hash,expires_at,attempts,max_attempts,consumed_at,delivery_failed_at
		FROM otp_challenges WHERE id=$1 FOR UPDATE`, challengeID).
		Scan(&phone, &storedVerifier, &expiresAt, &attempts, &maxAttempts, &consumedAt, &deliveryFailedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return AuthIdentity{}, commitErr
		}
		return AuthIdentity{}, ErrUnauthorized
	}
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("load otp challenge: %w", err)
	}
	if consumedAt != nil || deliveryFailedAt != nil || !now.Before(expiresAt) || attempts >= maxAttempts {
		if err = tx.Commit(ctx); err != nil {
			return AuthIdentity{}, err
		}
		return AuthIdentity{}, ErrUnauthorized
	}
	if subtle.ConstantTimeCompare(storedVerifier, verifier) != 1 {
		if _, err = tx.Exec(ctx, "UPDATE otp_challenges SET attempts=attempts+1 WHERE id=$1", challengeID); err != nil {
			return AuthIdentity{}, fmt.Errorf("increment otp attempts: %w", err)
		}
		if err = tx.Commit(ctx); err != nil {
			return AuthIdentity{}, err
		}
		return AuthIdentity{}, ErrUnauthorized
	}
	if _, err = tx.Exec(ctx, "UPDATE otp_challenges SET consumed_at=$2 WHERE id=$1", challengeID, now); err != nil {
		return AuthIdentity{}, fmt.Errorf("consume otp challenge: %w", err)
	}

	generatedUserID, err := newID()
	if err != nil {
		return AuthIdentity{}, err
	}
	var userID string
	err = tx.QueryRow(ctx, `INSERT INTO users(id,phone_e164) VALUES($1,$2)
		ON CONFLICT(phone_e164) DO UPDATE SET updated_at=now()
		WHERE users.deletion_state='active' RETURNING id`, generatedUserID, phone).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AuthIdentity{}, ErrUnauthorized
	}
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("create or load user: %w", err)
	}

	deviceID := ""
	if device != nil && device.ClientDeviceID != "" {
		generatedDeviceID, idErr := newID()
		if idErr != nil {
			return AuthIdentity{}, idErr
		}
		err = tx.QueryRow(ctx, `INSERT INTO devices(id,user_id,client_device_id,display_name,platform)
			VALUES($1,$2,$3,$4,$5)
			ON CONFLICT(user_id,client_device_id) DO UPDATE SET
				display_name=EXCLUDED.display_name,platform=EXCLUDED.platform,last_seen_at=now(),revoked_at=NULL
			RETURNING id`, generatedDeviceID, userID, device.ClientDeviceID, device.DisplayName, device.Platform).Scan(&deviceID)
		if err != nil {
			return AuthIdentity{}, fmt.Errorf("register device during otp verification: %w", err)
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO sessions(id,user_id,device_id,family_id,refresh_token_hash,expires_at)
		VALUES($1,$2,NULLIF($3,'')::uuid,$4,$5,$6)`, session.ID, userID, deviceID, session.FamilyID, session.RefreshHash, session.ExpiresAt)
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("create session: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return AuthIdentity{}, fmt.Errorf("commit otp verification: %w", err)
	}
	return AuthIdentity{UserID: userID, DeviceID: deviceID, SessionID: session.ID, FamilyID: session.FamilyID}, nil
}

func (r *Repository) RefreshSession(ctx context.Context, oldHash []byte, next SessionInput, now time.Time) (AuthIdentity, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("begin refresh rotation: %w", err)
	}
	defer tx.Rollback(ctx)

	var identity AuthIdentity
	var expiresAt time.Time
	var revokedAt *time.Time
	var wasReplaced bool
	err = tx.QueryRow(ctx, `SELECT s.id,s.user_id,COALESCE(s.device_id::text,''),s.family_id,s.expires_at,s.revoked_at,
		s.replaced_by_session_id IS NOT NULL
		FROM sessions s JOIN users u ON u.id=s.user_id AND u.deletion_state='active'
		WHERE s.refresh_token_hash=$1 FOR UPDATE OF s`, oldHash).
		Scan(&identity.SessionID, &identity.UserID, &identity.DeviceID, &identity.FamilyID, &expiresAt, &revokedAt, &wasReplaced)
	if errors.Is(err, pgx.ErrNoRows) {
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return AuthIdentity{}, commitErr
		}
		return AuthIdentity{}, ErrUnauthorized
	}
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("load refresh session: %w", err)
	}
	if revokedAt != nil || wasReplaced {
		if _, err = tx.Exec(ctx, "UPDATE sessions SET revoked_at=COALESCE(revoked_at,$2) WHERE family_id=$1", identity.FamilyID, now); err != nil {
			return AuthIdentity{}, fmt.Errorf("revoke reused refresh family: %w", err)
		}
		if err = tx.Commit(ctx); err != nil {
			return AuthIdentity{}, err
		}
		return AuthIdentity{}, ErrRefreshReuse
	}
	if !now.Before(expiresAt) {
		_, _ = tx.Exec(ctx, "UPDATE sessions SET revoked_at=$2 WHERE id=$1", identity.SessionID, now)
		if err = tx.Commit(ctx); err != nil {
			return AuthIdentity{}, err
		}
		return AuthIdentity{}, ErrUnauthorized
	}
	_, err = tx.Exec(ctx, `INSERT INTO sessions(id,user_id,device_id,family_id,refresh_token_hash,expires_at)
		VALUES($1,$2,NULLIF($3,'')::uuid,$4,$5,$6)`, next.ID, identity.UserID, identity.DeviceID, identity.FamilyID, next.RefreshHash, next.ExpiresAt)
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("create rotated refresh session: %w", err)
	}
	_, err = tx.Exec(ctx, "UPDATE sessions SET revoked_at=$2,replaced_by_session_id=$3 WHERE id=$1", identity.SessionID, now, next.ID)
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("consume old refresh token: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return AuthIdentity{}, fmt.Errorf("commit refresh rotation: %w", err)
	}
	identity.SessionID = next.ID
	return identity, nil
}

func (r *Repository) SessionPrincipal(ctx context.Context, sessionID, userID string) (string, bool) {
	var deviceID string
	var active bool
	err := r.pool.QueryRow(ctx, `SELECT COALESCE(s.device_id::text,''), (s.revoked_at IS NULL AND s.expires_at>now()
		AND (s.device_id IS NULL OR d.revoked_at IS NULL)
		AND u.deletion_state='active')
		FROM sessions s JOIN users u ON u.id=s.user_id
		LEFT JOIN devices d ON d.id=s.device_id
		WHERE s.id=$1 AND s.user_id=$2`, sessionID, userID).Scan(&deviceID, &active)
	return deviceID, err == nil && active
}

func (r *Repository) SessionDetails(ctx context.Context, sessionID, userID string) (string, time.Time, bool) {
	var deviceID string
	var expiresAt time.Time
	var active bool
	err := r.pool.QueryRow(ctx, `SELECT COALESCE(s.device_id::text,''), s.expires_at,
		(s.revoked_at IS NULL AND s.expires_at>now()
			AND (s.device_id IS NULL OR d.revoked_at IS NULL)
			AND u.deletion_state='active')
		FROM sessions s JOIN users u ON u.id=s.user_id
		LEFT JOIN devices d ON d.id=s.device_id
		WHERE s.id=$1 AND s.user_id=$2`, sessionID, userID).Scan(&deviceID, &expiresAt, &active)
	return deviceID, expiresAt, err == nil && active
}

func (r *Repository) SessionActive(ctx context.Context, sessionID, userID string) bool {
	_, active := r.SessionPrincipal(ctx, sessionID, userID)
	return active
}

func (r *Repository) Logout(ctx context.Context, sessionID string) error {
	_, err := r.pool.Exec(ctx, "UPDATE sessions SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1", sessionID)
	return err
}

func (r *Repository) RegisterDevice(ctx context.Context, userID string, input DeviceInput) (Device, error) {
	id, err := newID()
	if err != nil {
		return Device{}, err
	}
	var device Device
	err = r.pool.QueryRow(ctx, `INSERT INTO devices(id,user_id,client_device_id,display_name,platform)
		VALUES($1,$2,$3,$4,$5)
		ON CONFLICT(user_id,client_device_id) DO UPDATE SET
			display_name=EXCLUDED.display_name,platform=EXCLUDED.platform,last_seen_at=now(),revoked_at=NULL
		RETURNING id,client_device_id,display_name,platform,created_at,last_seen_at,revoked_at`,
		id, userID, input.ClientDeviceID, input.DisplayName, input.Platform).
		Scan(&device.ID, &device.ClientDeviceID, &device.DisplayName, &device.Platform, &device.CreatedAt, &device.LastSeenAt, &device.RevokedAt)
	if err != nil {
		return Device{}, fmt.Errorf("register device: %w", err)
	}
	return device, nil
}

func (r *Repository) ListDevices(ctx context.Context, userID string) ([]Device, error) {
	rows, err := r.pool.Query(ctx, `SELECT id,client_device_id,display_name,platform,created_at,last_seen_at,revoked_at
		FROM devices WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	defer rows.Close()
	devices := make([]Device, 0)
	for rows.Next() {
		var device Device
		if err = rows.Scan(&device.ID, &device.ClientDeviceID, &device.DisplayName, &device.Platform, &device.CreatedAt, &device.LastSeenAt, &device.RevokedAt); err != nil {
			return nil, fmt.Errorf("scan device: %w", err)
		}
		devices = append(devices, device)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate devices: %w", err)
	}
	return devices, nil
}

func (r *Repository) RevokeDevice(ctx context.Context, userID, deviceID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, "UPDATE devices SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1 AND user_id=$2", deviceID, userID)
	if err != nil {
		return fmt.Errorf("revoke device: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err = tx.Exec(ctx, "UPDATE sessions SET revoked_at=COALESCE(revoked_at,now()) WHERE device_id=$1", deviceID); err != nil {
		return fmt.Errorf("revoke device sessions: %w", err)
	}
	return tx.Commit(ctx)
}

// RegisterRemoteVaultDevice creates or replays a contract-scoped device registration.
// The advisory lock serializes the same subject/operation/key while the unique
// device constraint handles concurrent registrations using different keys.
func (r *Repository) RegisterRemoteVaultDevice(
	ctx context.Context,
	userID string,
	input DeviceInput,
	keyHash, requestHash []byte,
) (Device, int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Device{}, 0, fmt.Errorf("begin remote vault device registration: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))", userID, fmt.Sprintf("%x", keyHash)); err != nil {
		return Device{}, 0, fmt.Errorf("lock remote vault idempotency key: %w", err)
	}

	var storedHash []byte
	var storedDeviceID string
	err = tx.QueryRow(ctx, `SELECT request_hash,device_id::text
		FROM remote_vault_idempotency
		WHERE user_id=$1 AND operation='device.create' AND key_hash=$2
		FOR UPDATE`, userID, keyHash).Scan(&storedHash, &storedDeviceID)
	if err == nil {
		if subtle.ConstantTimeCompare(storedHash, requestHash) != 1 {
			return Device{}, 0, ErrIdempotencyConflict
		}
		var device Device
		err = tx.QueryRow(ctx, `SELECT id,client_device_id,display_name,platform,created_at,last_seen_at,revoked_at
			FROM devices WHERE id=$1 AND user_id=$2 FOR UPDATE`, storedDeviceID, userID).
			Scan(&device.ID, &device.ClientDeviceID, &device.DisplayName, &device.Platform,
				&device.CreatedAt, &device.LastSeenAt, &device.RevokedAt)
		if err != nil {
			return Device{}, 0, fmt.Errorf("load idempotent remote vault device: %w", err)
		}
		if err = tx.Commit(ctx); err != nil {
			return Device{}, 0, fmt.Errorf("commit remote vault device replay: %w", err)
		}
		return device, 200, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Device{}, 0, fmt.Errorf("load remote vault idempotency record: %w", err)
	}

	var device Device
	status := 201
	err = tx.QueryRow(ctx, `SELECT id,client_device_id,display_name,platform,created_at,last_seen_at,revoked_at
		FROM devices WHERE user_id=$1 AND client_device_id=$2 FOR UPDATE`,
		userID, input.ClientDeviceID).
		Scan(&device.ID, &device.ClientDeviceID, &device.DisplayName, &device.Platform,
			&device.CreatedAt, &device.LastSeenAt, &device.RevokedAt)
	if err == nil {
		status = 200
		if device.RevokedAt != nil {
			err = tx.QueryRow(ctx, `UPDATE devices
				SET last_seen_at=now(),revoked_at=NULL
				WHERE id=$1
				RETURNING id,client_device_id,display_name,platform,created_at,last_seen_at,revoked_at`,
				device.ID).
				Scan(&device.ID, &device.ClientDeviceID, &device.DisplayName, &device.Platform,
					&device.CreatedAt, &device.LastSeenAt, &device.RevokedAt)
			if err != nil {
				return Device{}, 0, fmt.Errorf("reactivate remote vault device: %w", err)
			}
		}
	} else if errors.Is(err, pgx.ErrNoRows) {
		generatedID, idErr := newID()
		if idErr != nil {
			return Device{}, 0, idErr
		}
		err = tx.QueryRow(ctx, `INSERT INTO devices(id,user_id,client_device_id,display_name,platform)
			VALUES($1,$2,$3,$4,$5)
			ON CONFLICT(user_id,client_device_id) DO NOTHING
			RETURNING id,client_device_id,display_name,platform,created_at,last_seen_at,revoked_at`,
			generatedID, userID, input.ClientDeviceID, input.DisplayName, input.Platform).
			Scan(&device.ID, &device.ClientDeviceID, &device.DisplayName, &device.Platform,
				&device.CreatedAt, &device.LastSeenAt, &device.RevokedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			// A different idempotency key registered this client device concurrently.
			status = 200
			err = tx.QueryRow(ctx, `SELECT id,client_device_id,display_name,platform,created_at,last_seen_at,revoked_at
				FROM devices WHERE user_id=$1 AND client_device_id=$2 FOR UPDATE`,
				userID, input.ClientDeviceID).
				Scan(&device.ID, &device.ClientDeviceID, &device.DisplayName, &device.Platform,
					&device.CreatedAt, &device.LastSeenAt, &device.RevokedAt)
			if err != nil {
				return Device{}, 0, fmt.Errorf("load concurrently registered remote vault device: %w", err)
			}
			if device.RevokedAt != nil {
				err = tx.QueryRow(ctx, `UPDATE devices
					SET last_seen_at=now(),revoked_at=NULL
					WHERE id=$1
					RETURNING id,client_device_id,display_name,platform,created_at,last_seen_at,revoked_at`,
					device.ID).
					Scan(&device.ID, &device.ClientDeviceID, &device.DisplayName, &device.Platform,
						&device.CreatedAt, &device.LastSeenAt, &device.RevokedAt)
			}
		}
		if err != nil {
			return Device{}, 0, fmt.Errorf("create remote vault device: %w", err)
		}
	} else {
		return Device{}, 0, fmt.Errorf("find existing remote vault device: %w", err)
	}

	_, err = tx.Exec(ctx, `INSERT INTO remote_vault_idempotency(user_id,operation,key_hash,request_hash,device_id)
		VALUES($1,'device.create',$2,$3,$4)`, userID, keyHash, requestHash, device.ID)
	if err != nil {
		return Device{}, 0, fmt.Errorf("store remote vault idempotency result: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return Device{}, 0, fmt.Errorf("commit remote vault device registration: %w", err)
	}
	return device, status, nil
}
