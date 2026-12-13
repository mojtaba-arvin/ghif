package telemetry

import (
	"context"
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

var (
	ErrConflict    = errors.New("telemetry idempotency conflict")
	ErrRateLimited = errors.New("telemetry rate limit exceeded")
	ErrForbidden   = errors.New("telemetry device is not active for this account")
	uuidPattern    = regexp.MustCompile("^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")
	versionPattern = regexp.MustCompile("^[0-9]+\\.[0-9]+\\.[0-9]+([+-][A-Za-z0-9.-]+)?$")
)

type Event struct {
	EventID     string            `json:"event_id"`
	Sequence    int64             `json:"sequence"`
	EventType   string            `json:"event_type"`
	OccurredAt  time.Time         `json:"occurred_at"`
	AppVersion  string            `json:"app_version"`
	Platform    string            `json:"platform"`
	OperationID json.RawMessage   `json:"operation_id,omitempty"`
	Properties  map[string]string `json:"properties"`
}
type BatchRequest struct {
	SchemaVersion int     `json:"schema_version"`
	Events        []Event `json:"events"`
}
type EventDisposition struct {
	EventID     string `json:"event_id"`
	Disposition string `json:"disposition"`
}
type BatchReceipt struct {
	AcceptedCount  int                `json:"accepted_count"`
	DuplicateCount int                `json:"duplicate_count"`
	Events         []EventDisposition `json:"events"`
}
type Repository struct{ pool *pgxpool.Pool }

func NewRepository(pool *pgxpool.Pool) (*Repository, error) {
	if pool == nil {
		return nil, errors.New("telemetry database is required")
	}
	return &Repository{pool: pool}, nil
}

func ValidateBatch(batch BatchRequest, now time.Time) error {
	if batch.SchemaVersion != 1 || len(batch.Events) < 1 || len(batch.Events) > 50 {
		return errors.New("invalid telemetry batch")
	}
	ids := map[string]bool{}
	sequences := map[int64]bool{}
	for _, e := range batch.Events {
		if !uuidPattern.MatchString(e.EventID) || e.Sequence < 1 || e.Sequence > 9007199254740991 ||
			!versionPattern.MatchString(e.AppVersion) || (e.Platform != "android" && e.Platform != "ios") ||
			e.OccurredAt.IsZero() || e.OccurredAt.Before(now.Add(-7*24*time.Hour)) || e.OccurredAt.After(now.Add(5*time.Minute)) {
			return errors.New("invalid telemetry event metadata")
		}
		eventKey := strings.ToLower(e.EventID)
		if ids[eventKey] || sequences[e.Sequence] {
			return errors.New("duplicate event ID or sequence in batch")
		}
		ids[eventKey] = true
		sequences[e.Sequence] = true
		if err := validateProperties(e); err != nil {
			return err
		}
		recording := e.EventType == "recording_started" || e.EventType == "recording_saved" || e.EventType == "recording_failed"
		var operationID string
		if recording {
			if len(e.OperationID) == 0 || json.Unmarshal(e.OperationID, &operationID) != nil || !uuidPattern.MatchString(operationID) {
				return errors.New("recording event requires operation_id")
			}
		} else if len(e.OperationID) > 0 {
			return errors.New("operation_id is not allowed for this event")
		}
	}
	return nil
}

func validateProperties(e Event) error {
	if e.Properties == nil {
		return errors.New("event properties are required")
	}
	var key string
	var values []string
	switch e.EventType {
	case "app_opened":
		key = "launch_source"
		values = []string{"launcher", "notification", "deep_link", "other"}
	case "recording_started":
		key = "capture_mode"
		values = []string{"manual", "scheduled", "other"}
	case "recording_saved":
		key = "duration_bucket"
		values = []string{"lt_1m", "1_5m", "5_15m", "15_30m", "30_60m", "gt_60m"}
	case "recording_failed":
		key = "failure_class"
		values = []string{"permission_denied", "storage_unavailable", "capture_unavailable", "user_cancelled", "unknown"}
	case "push_permission_changed":
		key = "permission_state"
		values = []string{"granted", "denied", "provisional", "not_determined"}
	default:
		return errors.New("unsupported telemetry event type")
	}
	if len(e.Properties) != 1 {
		return errors.New("unknown or missing telemetry property")
	}
	value, ok := e.Properties[key]
	if !ok {
		return errors.New("required telemetry property is missing")
	}
	for _, v := range values {
		if value == v {
			return nil
		}
	}
	return errors.New("invalid telemetry property value")
}

func (r *Repository) Ingest(ctx context.Context, userID, deviceID string, events []Event, now time.Time) (BatchReceipt, error) {
	if err := ValidateBatch(BatchRequest{SchemaVersion: 1, Events: events}, now); err != nil {
		return BatchReceipt{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return BatchReceipt{}, fmt.Errorf("begin telemetry ingestion: %w", err)
	}
	defer tx.Rollback(ctx)
	var locked string
	if err = tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 FOR UPDATE", userID).Scan(&locked); err != nil {
		return BatchReceipt{}, ErrForbidden
	}
	if err = tx.QueryRow(ctx, "SELECT id::text FROM devices WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL FOR UPDATE", deviceID, userID).Scan(&locked); err != nil {
		return BatchReceipt{}, ErrForbidden
	}

	type item struct {
		event Event
		hash  [32]byte
		props []byte
	}
	prepared := make([]item, len(events))
	receipt := BatchReceipt{Events: make([]EventDisposition, 0, len(events))}
	newCount := 0
	for i, e := range events {
		canonical, marshalErr := json.Marshal(e)
		if marshalErr != nil {
			return BatchReceipt{}, errors.New("invalid telemetry event")
		}
		prepared[i].event = e
		prepared[i].hash = sha256.Sum256(canonical)
		prepared[i].props, _ = json.Marshal(e.Properties)
		var oldHash []byte
		err = tx.QueryRow(ctx, "SELECT payload_hash FROM mobile_telemetry_events WHERE user_id=$1 AND device_id=$2 AND event_id=$3", userID, deviceID, e.EventID).Scan(&oldHash)
		if err == nil {
			if !equalHash(oldHash, prepared[i].hash[:]) {
				return BatchReceipt{}, ErrConflict
			}
			receipt.DuplicateCount++
			receipt.Events = append(receipt.Events, EventDisposition{e.EventID, "duplicate"})
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return BatchReceipt{}, fmt.Errorf("read telemetry idempotency key: %w", err)
		}
		var sequenceExists bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM mobile_telemetry_events WHERE device_id=$1 AND sequence=$2)", deviceID, e.Sequence).Scan(&sequenceExists); err != nil {
			return BatchReceipt{}, fmt.Errorf("check telemetry sequence: %w", err)
		}
		if sequenceExists {
			return BatchReceipt{}, ErrConflict
		}
		newCount++
		receipt.Events = append(receipt.Events, EventDisposition{e.EventID, "accepted"})
	}
	var deviceCount, accountCount int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_events WHERE device_id=$1 AND received_at >= $2", deviceID, now.Add(-time.Minute)).Scan(&deviceCount); err != nil {
		return BatchReceipt{}, fmt.Errorf("count device telemetry: %w", err)
	}
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_events WHERE user_id=$1 AND received_at >= $2", userID, now.Add(-time.Minute)).Scan(&accountCount); err != nil {
		return BatchReceipt{}, fmt.Errorf("count account telemetry: %w", err)
	}
	if deviceCount+newCount > 60 || accountCount+newCount > 300 {
		return BatchReceipt{}, ErrRateLimited
	}
	for _, it := range prepared {
		var exists bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM mobile_telemetry_events WHERE user_id=$1 AND device_id=$2 AND event_id=$3)", userID, deviceID, it.event.EventID).Scan(&exists); err != nil {
			return BatchReceipt{}, err
		}
		if exists {
			continue
		}
		operationID := ""
		if len(it.event.OperationID) > 0 {
			if err = json.Unmarshal(it.event.OperationID, &operationID); err != nil {
				return BatchReceipt{}, errors.New("invalid telemetry operation_id")
			}
		}
		_, err = tx.Exec(ctx, "INSERT INTO mobile_telemetry_events (event_id,user_id,device_id,sequence,event_type,occurred_at,received_at,app_version,platform,operation_id,properties,payload_hash) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,'')::uuid,$11::jsonb,$12)",
			it.event.EventID, userID, deviceID, it.event.Sequence, it.event.EventType, it.event.OccurredAt, now, it.event.AppVersion, it.event.Platform, operationID, string(it.props), it.hash[:])
		if err != nil {
			return BatchReceipt{}, fmt.Errorf("persist telemetry event: %w", err)
		}
		if err = projectEvent(ctx, tx, userID, deviceID, it.event, now); err != nil {
			if errors.Is(err, ErrConflict) {
				return BatchReceipt{}, ErrConflict
			}
			return BatchReceipt{}, fmt.Errorf("project telemetry event: %w", err)
		}
		receipt.AcceptedCount++
	}
	if err = tx.Commit(ctx); err != nil {
		return BatchReceipt{}, fmt.Errorf("commit telemetry batch: %w", err)
	}
	return receipt, nil
}

func equalHash(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// DeleteExpired removes raw events after the contract's 90-day retention window.
func (r *Repository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, "DELETE FROM mobile_telemetry_events WHERE received_at < $1", now.Add(-90*24*time.Hour))
	if err != nil {
		return 0, fmt.Errorf("delete expired mobile telemetry: %w", err)
	}
	return tag.RowsAffected(), nil
}

// DeleteExpiredOperations removes operation identifiers after the raw-event correlation window.
func (r *Repository) DeleteExpiredOperations(ctx context.Context, now time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, "DELETE FROM mobile_telemetry_recording_operations WHERE last_event_at < $1", now.Add(-90*24*time.Hour))
	if err != nil {
		return 0, fmt.Errorf("delete expired telemetry operation correlations: %w", err)
	}
	return tag.RowsAffected(), nil
}

// DeleteExpiredContributions removes account-linked daily KPI rows after their 400-day window.
// The one-row-per-account activation watermark remains until account deletion to prevent reactivation
// from being incorrectly counted as a first activation.
func (r *Repository) DeleteExpiredContributions(ctx context.Context, now time.Time) (int64, error) {
	cutoff := utcDate(now.Add(-400 * 24 * time.Hour))
	tag, err := r.pool.Exec(ctx, "DELETE FROM mobile_telemetry_daily_contributions WHERE activity_date < $1", cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete expired telemetry KPI contributions: %w", err)
	}
	return tag.RowsAffected(), nil
}

// RunRetention enforces raw-event, operation-correlation and account-linked KPI retention.
func (r *Repository) RunRetention(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return errors.New("telemetry retention interval must be positive")
	}
	if err := r.runRetentionAt(ctx, time.Now().UTC()); err != nil {
		return err
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			if err := r.runRetentionAt(ctx, now.UTC()); err != nil {
				return err
			}
		}
	}
}

func (r *Repository) runRetentionAt(ctx context.Context, now time.Time) error {
	if _, err := r.DeleteExpired(ctx, now); err != nil {
		return err
	}
	if _, err := r.DeleteExpiredOperations(ctx, now); err != nil {
		return err
	}
	if _, err := r.DeleteExpiredContributions(ctx, now); err != nil {
		return err
	}
	return nil
}
