package identity

import (
	"context"
	"fmt"
	"time"
)

const remoteVaultSecurityAlertLeaseDuration = 3 * time.Minute

type RemoteVaultSecurityAlert struct {
	RequestID   string
	EventType   string
	Outcome     string
	AbuseSignal string
	OccurredAt  time.Time
	Attempts    int
	LeaseUntil  time.Time
	EventID     string
}

func (r *Repository) ClaimRemoteVaultSecurityAlerts(
	ctx context.Context,
	now time.Time,
	limit int,
	leaseDuration time.Duration,
) ([]RemoteVaultSecurityAlert, error) {
	if limit < 1 || limit > 100 || leaseDuration <= 0 {
		return nil, ErrInvalidInput
	}
	leaseSeconds := int64(leaseDuration / time.Second)
	if leaseSeconds < 1 {
		leaseSeconds = 1
	}
	rows, err := r.pool.Query(ctx, `WITH candidates AS (
		SELECT request_id,event_type,abuse_signal
		FROM remote_vault_security_alert_outbox
		WHERE delivered_at IS NULL
		  AND next_attempt_at <= $1
		  AND (lease_until IS NULL OR lease_until <= $1)
		ORDER BY occurred_at,request_id,event_type,abuse_signal
		FOR UPDATE SKIP LOCKED
		LIMIT $2
	)
	UPDATE remote_vault_security_alert_outbox AS outbox
	SET attempts=outbox.attempts+1,
	    lease_until=$1 + ($3::double precision * interval '1 second'),
	    updated_at=$1
	FROM candidates
	WHERE outbox.request_id=candidates.request_id
	  AND outbox.event_type=candidates.event_type
	  AND outbox.abuse_signal=candidates.abuse_signal
	RETURNING outbox.request_id,outbox.event_type,'alert',outbox.abuse_signal,
	          outbox.occurred_at,outbox.attempts,outbox.lease_until`,
		now, limit, leaseSeconds)
	if err != nil {
		return nil, fmt.Errorf("claim Remote Vault security alerts: %w", err)
	}
	defer rows.Close()
	alerts := make([]RemoteVaultSecurityAlert, 0, limit)
	for rows.Next() {
		var alert RemoteVaultSecurityAlert
		if err := rows.Scan(
			&alert.RequestID, &alert.EventType, &alert.Outcome, &alert.AbuseSignal,
			&alert.OccurredAt, &alert.Attempts, &alert.LeaseUntil,
		); err != nil {
			return nil, fmt.Errorf("scan Remote Vault security alert: %w", err)
		}
		alert.EventID = remoteVaultSecurityAlertEventID(alert)
		alerts = append(alerts, alert)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Remote Vault security alerts: %w", err)
	}
	return alerts, nil
}

func (r *Repository) MarkRemoteVaultSecurityAlertDelivered(ctx context.Context, alert RemoteVaultSecurityAlert, deliveredAt time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE remote_vault_security_alert_outbox
		SET delivered_at=$5,lease_until=NULL,last_error_code=NULL,updated_at=$5
		WHERE request_id=$1 AND event_type=$2 AND abuse_signal=$3
		  AND lease_until=$4 AND delivered_at IS NULL`,
		alert.RequestID, alert.EventType, alert.AbuseSignal, alert.LeaseUntil, deliveredAt)
	if err != nil {
		return false, fmt.Errorf("mark Remote Vault security alert delivered: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *Repository) RetryRemoteVaultSecurityAlert(
	ctx context.Context,
	alert RemoteVaultSecurityAlert,
	nextAttemptAt time.Time,
	errorCode string,
	updatedAt time.Time,
) (bool, error) {
	if errorCode != "transport_error" && errorCode != "http_4xx" &&
		errorCode != "http_5xx" && errorCode != "delivery_error" {
		return false, ErrInvalidInput
	}
	tag, err := r.pool.Exec(ctx, `UPDATE remote_vault_security_alert_outbox
		SET next_attempt_at=$5,lease_until=NULL,last_error_code=$6,updated_at=$7
		WHERE request_id=$1 AND event_type=$2 AND abuse_signal=$3
		  AND lease_until=$4 AND delivered_at IS NULL`,
		alert.RequestID, alert.EventType, alert.AbuseSignal, alert.LeaseUntil,
		nextAttemptAt, errorCode, updatedAt)
	if err != nil {
		return false, fmt.Errorf("schedule Remote Vault security alert retry: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
