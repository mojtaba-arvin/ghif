package pushdelivery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultMaxAttempts = 8

var (
	deliveryUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) (*Repository, error) {
	if pool == nil {
		return nil, errors.New("push delivery database pool is required")
	}
	return &Repository{pool: pool}, nil
}

// Enqueue is idempotent for the same owner, device, provider and key. Reusing
// the key with a different notification is a conflict, not a second delivery.
func (r *Repository) Enqueue(ctx context.Context, userID, deviceID, provider, idempotencyKey string, notification Notification) (Delivery, error) {
	if !deliveryUUIDPattern.MatchString(userID) || !deliveryUUIDPattern.MatchString(deviceID) ||
		(provider != "apns" && provider != "fcm") ||
		!idempotencyKeyPattern.MatchString(idempotencyKey) || !validNotification(notification) {
		return Delivery{}, ErrInvalidDelivery
	}
	payload, err := json.Marshal(notification)
	if err != nil {
		return Delivery{}, ErrInvalidDelivery
	}
	payloadHash := sha256.Sum256(payload)
	id, err := newDeliveryUUID()
	if err != nil {
		return Delivery{}, err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Delivery{}, err
	}
	defer tx.Rollback(ctx)

	var eligible bool
	err = tx.QueryRow(ctx, `SELECT true
		FROM devices d
		JOIN push_token_registrations p ON p.user_id=d.user_id AND p.device_id=d.id
		WHERE d.id=$1 AND d.user_id=$2 AND d.revoked_at IS NULL
			AND p.provider=$3 AND p.revoked_at IS NULL
		FOR SHARE OF d,p`, deviceID, userID, provider).Scan(&eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrUnregistered
	}
	if err != nil {
		return Delivery{}, err
	}

	var insertedID string
	err = tx.QueryRow(ctx, `INSERT INTO push_deliveries(
			id,user_id,device_id,provider,idempotency_key,notification,payload_hash,max_attempts
		) VALUES($1,$2,$3,$4,$5,$6::jsonb,$7,$8)
		ON CONFLICT(user_id,device_id,provider,idempotency_key) DO NOTHING
		RETURNING id::text`, id, userID, deviceID, provider, idempotencyKey, string(payload), payloadHash[:], defaultMaxAttempts).Scan(&insertedID)
	if err == nil {
		delivery, readErr := r.getDelivery(ctx, tx, insertedID)
		if readErr != nil {
			return Delivery{}, readErr
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return Delivery{}, commitErr
		}
		return delivery, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, err
	}

	existing, err := r.getDeliveryByKey(ctx, tx, userID, deviceID, provider, idempotencyKey)
	if err != nil {
		return Delivery{}, err
	}
	if !equalBytes(existing.PayloadHash, payloadHash[:]) {
		return Delivery{}, ErrIdempotencyConflict
	}
	if err = tx.Commit(ctx); err != nil {
		return Delivery{}, err
	}
	return existing.Delivery, nil
}

func (r *Repository) Claim(ctx context.Context, workerID string, lease time.Duration) (Delivery, string, error) {
	if strings.TrimSpace(workerID) == "" || len(workerID) > 64 || lease <= 0 || lease > 30*time.Minute {
		return Delivery{}, "", errors.New("invalid push delivery lease")
	}
	leaseToken, err := newDeliveryUUID()
	if err != nil {
		return Delivery{}, "", err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Delivery{}, "", err
	}
	defer tx.Rollback(ctx)

	var delivery Delivery
	var notification []byte
	err = tx.QueryRow(ctx, `WITH exhausted AS (
			UPDATE push_deliveries
			SET state='permanent_failure',last_error_code='lease_recovery_exhausted',
				lease_owner=NULL,lease_token=NULL,lease_until=NULL,updated_at=now()
			WHERE state='submitted' AND lease_until<=now() AND attempts>=max_attempts
			RETURNING id
		), candidate AS (
			SELECT id FROM push_deliveries
			WHERE attempts<max_attempts AND next_attempt_at<=now()
				AND (state IN ('queued','retryable_failure')
					OR (state='submitted' AND lease_until<=now()))
			ORDER BY next_attempt_at,created_at
			LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		UPDATE push_deliveries d
		SET state='submitted',attempts=d.attempts+1,lease_owner=$1,lease_token=$2,
			lease_until=now()+($3::bigint * interval '1 millisecond'),updated_at=now()
		FROM candidate c WHERE d.id=c.id
		RETURNING d.id::text,d.user_id::text,d.device_id::text,d.provider,d.idempotency_key,
			d.notification::text,d.state,d.provider_message_id,d.attempts,d.max_attempts`,
		workerID, leaseToken, lease.Milliseconds()).Scan(
		&delivery.ID, &delivery.UserID, &delivery.DeviceID, &delivery.Provider,
		&delivery.IdempotencyKey, &notification, &delivery.State,
		&delivery.ProviderMessageID, &delivery.Attempts, &delivery.MaxAttempts,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return Delivery{}, "", commitErr
		}
		return Delivery{}, "", ErrNoWork
	}
	if err != nil {
		return Delivery{}, "", err
	}
	if err = json.Unmarshal(notification, &delivery.Notification); err != nil {
		return Delivery{}, "", ErrInvalidDelivery
	}
	if err = tx.Commit(ctx); err != nil {
		return Delivery{}, "", err
	}
	return delivery, leaseToken, nil
}

func (r *Repository) MarkAccepted(ctx context.Context, deliveryID, leaseToken, messageID string) error {
	if messageID == "" || len(messageID) > 256 {
		return ErrInvalidDelivery
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `UPDATE push_deliveries
		SET state='provider_accepted',provider_message_id=$3,lease_owner=NULL,lease_token=NULL,
			lease_until=NULL,last_error_code=NULL,updated_at=now()
		WHERE id=$1 AND lease_token=$2 AND state='submitted'`, deliveryID, leaseToken, messageID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var state, existingMessageID string
		err = tx.QueryRow(ctx, `SELECT state,COALESCE(provider_message_id,'')
			FROM push_deliveries WHERE id=$1`, deliveryID).Scan(&state, &existingMessageID)
		if err != nil {
			return ErrLeaseLost
		}
		if existingMessageID == messageID && state != string(StateSubmitted) {
			return tx.Commit(ctx)
		}
		return ErrLeaseLost
	}

	var receiptState string
	err = tx.QueryRow(ctx, `SELECT state FROM push_delivery_receipts
		WHERE delivery_id=$1 AND provider_message_id=$2
		ORDER BY occurred_at DESC,created_at DESC LIMIT 1`, deliveryID, messageID).Scan(&receiptState)
	if err == nil && CanTransition(StateProviderAccepted, State(receiptState)) {
		_, err = tx.Exec(ctx, `UPDATE push_deliveries SET state=$2,updated_at=now() WHERE id=$1`, deliveryID, receiptState)
		if err != nil {
			return err
		}
		if receiptState == string(StateUnregistered) {
			if err = r.revokeDeliveryRegistration(ctx, tx, deliveryID); err != nil {
				return err
			}
		}
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return tx.Commit(ctx)
}

func (r *Repository) MarkRetryable(ctx context.Context, deliveryID, leaseToken, code string, next time.Time) error {
	if next.IsZero() {
		return ErrInvalidDelivery
	}
	return r.finish(ctx, deliveryID, leaseToken, StateRetryableFailure, code, next)
}

func (r *Repository) MarkPermanentFailure(ctx context.Context, deliveryID, leaseToken, code string) error {
	return r.finish(ctx, deliveryID, leaseToken, StatePermanentFailure, code, time.Time{})
}

func (r *Repository) MarkUnregistered(ctx context.Context, deliveryID, leaseToken, code string) error {
	return r.finish(ctx, deliveryID, leaseToken, StateUnregistered, code, time.Time{})
}

func (r *Repository) MarkUnknown(ctx context.Context, deliveryID, leaseToken, code string) error {
	return r.finish(ctx, deliveryID, leaseToken, StateUnknown, code, time.Time{})
}

func (r *Repository) finish(ctx context.Context, deliveryID, leaseToken string, state State, code string, next time.Time) error {
	if deliveryID == "" || leaseToken == "" || !validErrorCode(code) {
		return ErrInvalidDelivery
	}
	var rowsAffected int64
	var err error
	if state == StateRetryableFailure {
		tag, execErr := r.pool.Exec(ctx, `UPDATE push_deliveries
			SET state=CASE WHEN attempts>=max_attempts THEN 'permanent_failure' ELSE 'retryable_failure' END,
				last_error_code=CASE WHEN attempts>=max_attempts THEN 'retry_exhausted' ELSE $3 END,
				next_attempt_at=CASE WHEN attempts>=max_attempts THEN next_attempt_at ELSE $4 END,
				lease_owner=NULL,lease_token=NULL,lease_until=NULL,updated_at=now()
			WHERE id=$1 AND lease_token=$2 AND state='submitted'`, deliveryID, leaseToken, code, next.UTC())
		rowsAffected = tag.RowsAffected()
		err = execErr
	} else {
		tag, execErr := r.pool.Exec(ctx, `UPDATE push_deliveries
			SET state=$3,last_error_code=$4,lease_owner=NULL,lease_token=NULL,lease_until=NULL,updated_at=now()
			WHERE id=$1 AND lease_token=$2 AND state='submitted'`, deliveryID, leaseToken, string(state), code)
		rowsAffected = tag.RowsAffected()
		err = execErr
	}
	if err != nil {
		return err
	}
	if rowsAffected == 1 {
		return nil
	}
	var current string
	if err = r.pool.QueryRow(ctx, "SELECT state FROM push_deliveries WHERE id=$1", deliveryID).Scan(&current); err == nil && current == string(state) {
		return nil
	}
	return ErrLeaseLost
}

func (r *Repository) ApplyReceipt(ctx context.Context, receipt VerifiedReceipt) error {
	if (receipt.Provider != "apns" && receipt.Provider != "fcm") ||
		receipt.EventID == "" || len(receipt.EventID) > 256 ||
		receipt.DeliveryID == "" || receipt.ProviderMessageID == "" ||
		len(receipt.ProviderMessageID) > 256 || receipt.OccurredAt.IsZero() ||
		len(receipt.PayloadHash) != sha256.Size ||
		(receipt.State != StateDelivered && receipt.State != StatePermanentFailure &&
			receipt.State != StateUnregistered && receipt.State != StateUnknown) {
		return ErrInvalidReceipt
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var userID, deviceID, provider, existingMessageID, currentState string
	err = tx.QueryRow(ctx, `SELECT user_id::text,device_id::text,provider,
			COALESCE(provider_message_id,''),state
		FROM push_deliveries WHERE id=$1 FOR UPDATE`, receipt.DeliveryID).Scan(
		&userID, &deviceID, &provider, &existingMessageID, &currentState,
	)
	if err != nil || provider != receipt.Provider {
		return ErrInvalidReceipt
	}

	receiptID, err := newDeliveryUUID()
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO push_delivery_receipts(
			id,provider,event_id,delivery_id,provider_message_id,state,occurred_at,payload_hash
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT(provider,event_id) DO NOTHING`,
		receiptID, receipt.Provider, receipt.EventID, receipt.DeliveryID,
		receipt.ProviderMessageID, string(receipt.State), receipt.OccurredAt.UTC(), receipt.PayloadHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var existingHash []byte
		var existingDeliveryID, existingMessageID, existingState string
		err = tx.QueryRow(ctx, `SELECT delivery_id::text,provider_message_id,state,payload_hash
			FROM push_delivery_receipts WHERE provider=$1 AND event_id=$2`, receipt.Provider, receipt.EventID).Scan(
			&existingDeliveryID, &existingMessageID, &existingState, &existingHash,
		)
		if err != nil {
			return err
		}
		if existingDeliveryID == receipt.DeliveryID && existingMessageID == receipt.ProviderMessageID &&
			existingState == string(receipt.State) && equalBytes(existingHash, receipt.PayloadHash) {
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return commitErr
			}
			return ErrDuplicateReceipt
		}
		return ErrReceiptConflict
	}

	if existingMessageID != "" && existingMessageID != receipt.ProviderMessageID {
		return ErrInvalidReceipt
	}
	if currentState == string(receipt.State) && existingMessageID == receipt.ProviderMessageID {
		return tx.Commit(ctx)
	}
	if !CanTransition(State(currentState), receipt.State) {
		return ErrInvalidReceipt
	}
	_, err = tx.Exec(ctx, `UPDATE push_deliveries
		SET state=$2,provider_message_id=$3,lease_owner=NULL,lease_token=NULL,lease_until=NULL,
			last_error_code=NULL,updated_at=now()
		WHERE id=$1`, receipt.DeliveryID, string(receipt.State), receipt.ProviderMessageID)
	if err != nil {
		return err
	}
	if receipt.State == StateUnregistered {
		_, err = tx.Exec(ctx, `UPDATE push_token_registrations
			SET revoked_at=COALESCE(revoked_at,now()),updated_at=now()
			WHERE user_id=$1 AND device_id=$2 AND provider=$3 AND revoked_at IS NULL`,
			userID, deviceID, provider)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

type storedDelivery struct {
	Delivery
	PayloadHash []byte
}

func (r *Repository) getDelivery(ctx context.Context, tx pgx.Tx, id string) (Delivery, error) {
	var delivery Delivery
	var notification []byte
	err := tx.QueryRow(ctx, `SELECT id::text,user_id::text,device_id::text,provider,idempotency_key,
			notification::text,state,COALESCE(provider_message_id,''),attempts,max_attempts
		FROM push_deliveries WHERE id=$1`, id).Scan(
		&delivery.ID, &delivery.UserID, &delivery.DeviceID, &delivery.Provider,
		&delivery.IdempotencyKey, &notification, &delivery.State,
		&delivery.ProviderMessageID, &delivery.Attempts, &delivery.MaxAttempts,
	)
	if err != nil {
		return Delivery{}, err
	}
	if err = json.Unmarshal(notification, &delivery.Notification); err != nil {
		return Delivery{}, ErrInvalidDelivery
	}
	return delivery, nil
}

func (r *Repository) getDeliveryByKey(ctx context.Context, tx pgx.Tx, userID, deviceID, provider, key string) (storedDelivery, error) {
	var result storedDelivery
	var notification []byte
	err := tx.QueryRow(ctx, `SELECT id::text,user_id::text,device_id::text,provider,idempotency_key,
			notification::text,payload_hash,state,COALESCE(provider_message_id,''),attempts,max_attempts
		FROM push_deliveries
		WHERE user_id=$1 AND device_id=$2 AND provider=$3 AND idempotency_key=$4
		FOR UPDATE`, userID, deviceID, provider, key).Scan(
		&result.ID, &result.UserID, &result.DeviceID, &result.Provider,
		&result.IdempotencyKey, &notification, &result.PayloadHash, &result.State,
		&result.ProviderMessageID, &result.Attempts, &result.MaxAttempts,
	)
	if err != nil {
		return storedDelivery{}, err
	}
	if err = json.Unmarshal(notification, &result.Notification); err != nil {
		return storedDelivery{}, ErrInvalidDelivery
	}
	return result, nil
}

func (r *Repository) revokeDeliveryRegistration(ctx context.Context, tx pgx.Tx, deliveryID string) error {
	_, err := tx.Exec(ctx, `UPDATE push_token_registrations p
		SET revoked_at=COALESCE(p.revoked_at,now()),updated_at=now()
		FROM push_deliveries d
		WHERE d.id=$1 AND p.user_id=d.user_id AND p.device_id=d.device_id
			AND p.provider=d.provider AND p.revoked_at IS NULL`, deliveryID)
	return err
}

var _ Store = (*Repository)(nil)
var _ Enqueuer = (*Repository)(nil)

func newDeliveryUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}


func equalBytes(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func validErrorCode(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' {
			return false
		}
	}
	return true
}

