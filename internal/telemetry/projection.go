package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func projectEvent(ctx context.Context, tx pgx.Tx, userID, deviceID string, event Event, receivedAt time.Time) error {
	switch event.EventType {
	case "app_opened":
		if err := appendDailyTimestamp(ctx, tx, userID, deviceID, receivedAt, event.Platform, event.AppVersion, "app_opened_at", event.OccurredAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO mobile_telemetry_account_activations(user_id, activated_at, platform, app_version)
			VALUES($1,$2,$3,$4) ON CONFLICT(user_id) DO NOTHING`, userID, receivedAt, event.Platform, event.AppVersion)
		if err != nil {
			return fmt.Errorf("record telemetry activation: %w", err)
		}
		return nil
	case "push_permission_changed":
		activityDate := utcDate(receivedAt)
		_, err := tx.Exec(ctx, `INSERT INTO mobile_telemetry_daily_contributions
			(user_id,device_id,activity_date,platform,app_version,push_permission_state,push_permission_occurred_at,push_permission_received_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT(user_id,device_id,activity_date,platform,app_version) DO UPDATE SET
			push_permission_state=EXCLUDED.push_permission_state,
			push_permission_occurred_at=EXCLUDED.push_permission_occurred_at,
			push_permission_received_at=EXCLUDED.push_permission_received_at
			WHERE mobile_telemetry_daily_contributions.push_permission_state IS NULL
			OR (mobile_telemetry_daily_contributions.push_permission_occurred_at, mobile_telemetry_daily_contributions.push_permission_received_at)
			< (EXCLUDED.push_permission_occurred_at, EXCLUDED.push_permission_received_at)`,
			userID, deviceID, activityDate, event.Platform, event.AppVersion, event.Properties["permission_state"], event.OccurredAt, receivedAt)
		if err != nil {
			return fmt.Errorf("project push permission state: %w", err)
		}
		return nil
	case "recording_started":
		return projectRecordingStarted(ctx, tx, userID, deviceID, event, receivedAt)
	case "recording_saved", "recording_failed":
		return projectRecordingTerminal(ctx, tx, userID, deviceID, event, receivedAt)
	default:
		return fmt.Errorf("unsupported telemetry projection event %q", event.EventType)
	}
}

func projectRecordingStarted(ctx context.Context, tx pgx.Tx, userID, deviceID string, event Event, receivedAt time.Time) error {
	operationID, err := operationIDString(event.OperationID)
	if err != nil {
		return err
	}
	var outcome string
	err = tx.QueryRow(ctx, `INSERT INTO mobile_telemetry_recording_operations
		(user_id,device_id,operation_id,started_at,started_received_at,platform,app_version,last_event_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$5) ON CONFLICT(user_id,device_id,operation_id) DO NOTHING
		RETURNING COALESCE(outcome,'')`, userID, deviceID, operationID, event.OccurredAt, receivedAt, event.Platform, event.AppVersion).Scan(&outcome)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `UPDATE mobile_telemetry_recording_operations
			SET started_at=$4,started_received_at=$5,platform=$6,app_version=$7,last_event_at=GREATEST(last_event_at,$5)
			WHERE user_id=$1 AND device_id=$2 AND operation_id=$3 AND started_at IS NULL
			RETURNING COALESCE(outcome,'')`, userID, deviceID, operationID, event.OccurredAt, receivedAt, event.Platform, event.AppVersion).Scan(&outcome)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, `UPDATE mobile_telemetry_recording_operations SET last_event_at=GREATEST(last_event_at,$4)
				WHERE user_id=$1 AND device_id=$2 AND operation_id=$3`, userID, deviceID, operationID, receivedAt)
			if err != nil {
				return fmt.Errorf("refresh telemetry operation retention: %w", err)
			}
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("record telemetry recording start: %w", err)
	}
	if err = appendDailyTimestamp(ctx, tx, userID, deviceID, receivedAt, event.Platform, event.AppVersion, "recording_attempt_started_at", event.OccurredAt); err != nil {
		return err
	}
	if outcome == "saved" || outcome == "failed" {
		column := "recording_saved_started_at"
		if outcome == "failed" {
			column = "recording_failed_started_at"
		}
		if err = appendDailyTimestamp(ctx, tx, userID, deviceID, receivedAt, event.Platform, event.AppVersion, column, event.OccurredAt); err != nil {
			return err
		}
	}
	return nil
}

func projectRecordingTerminal(ctx context.Context, tx pgx.Tx, userID, deviceID string, event Event, receivedAt time.Time) error {
	operationID, err := operationIDString(event.OperationID)
	if err != nil {
		return err
	}
	outcome := "saved"
	column := "recording_saved_started_at"
	if event.EventType == "recording_failed" {
		outcome = "failed"
		column = "recording_failed_started_at"
	}
	var startedAt, startedReceivedAt *time.Time
	var platform, appVersion string
	err = tx.QueryRow(ctx, `INSERT INTO mobile_telemetry_recording_operations
		(user_id,device_id,operation_id,terminal_at,outcome,platform,app_version,last_event_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$4) ON CONFLICT(user_id,device_id,operation_id) DO NOTHING
		RETURNING started_at,started_received_at,COALESCE(platform,''),COALESCE(app_version,'')`,
		userID, deviceID, operationID, receivedAt, outcome, event.Platform, event.AppVersion).Scan(&startedAt, &startedReceivedAt, &platform, &appVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `UPDATE mobile_telemetry_recording_operations
			SET terminal_at=$4,outcome=$5,last_event_at=GREATEST(last_event_at,$4)
			WHERE user_id=$1 AND device_id=$2 AND operation_id=$3 AND outcome IS NULL
			RETURNING started_at,started_received_at,COALESCE(platform,''),COALESCE(app_version,'')`,
			userID, deviceID, operationID, receivedAt, outcome).Scan(&startedAt, &startedReceivedAt, &platform, &appVersion)
		if errors.Is(err, pgx.ErrNoRows) {
			var existingOutcome string
			if err = tx.QueryRow(ctx, `SELECT COALESCE(outcome,'') FROM mobile_telemetry_recording_operations
				WHERE user_id=$1 AND device_id=$2 AND operation_id=$3`, userID, deviceID, operationID).Scan(&existingOutcome); err != nil {
				return fmt.Errorf("read telemetry recording outcome: %w", err)
			}
			if existingOutcome != outcome {
				return ErrConflict
			}
			_, err = tx.Exec(ctx, `UPDATE mobile_telemetry_recording_operations SET last_event_at=GREATEST(last_event_at,$4)
				WHERE user_id=$1 AND device_id=$2 AND operation_id=$3`, userID, deviceID, operationID, receivedAt)
			return err
		}
	}
	if err != nil {
		return fmt.Errorf("record telemetry recording outcome: %w", err)
	}
	if startedAt == nil {
		return nil
	}
	if startedReceivedAt == nil {
		return errors.New("telemetry operation start receive time is missing")
	}
	return appendDailyTimestamp(ctx, tx, userID, deviceID, *startedReceivedAt, platform, appVersion, column, *startedAt)
}

func operationIDString(raw json.RawMessage) (string, error) {
	var value string
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil || value == "" {
		return "", errors.New("invalid telemetry operation_id")
	}
	return value, nil
}

func appendDailyTimestamp(ctx context.Context, tx pgx.Tx, userID, deviceID string, cohortAt time.Time, platform, appVersion, column string, value time.Time) error {
	columns := map[string]bool{
		"app_opened_at":                true,
		"recording_attempt_started_at": true,
		"recording_saved_started_at":   true,
		"recording_failed_started_at":  true,
	}
	if !columns[column] {
		return errors.New("unsupported telemetry contribution column")
	}
	query := fmt.Sprintf(`INSERT INTO mobile_telemetry_daily_contributions
		(user_id,device_id,activity_date,platform,app_version,%s)
		VALUES($1,$2,$3,$4,$5,ARRAY[$6::timestamptz])
		ON CONFLICT(user_id,device_id,activity_date,platform,app_version) DO UPDATE SET
		%s=mobile_telemetry_daily_contributions.%s || EXCLUDED.%s`, column, column, column, column)
	_, err := tx.Exec(ctx, query, userID, deviceID, utcDate(cohortAt), platform, appVersion, value)
	if err != nil {
		return fmt.Errorf("append telemetry KPI contribution: %w", err)
	}
	return nil
}

func utcDate(value time.Time) time.Time {
	value = value.UTC()
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, time.UTC)
}
