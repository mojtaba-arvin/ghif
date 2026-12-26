package identity

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (r *Repository) ConsumeRemoteVaultReceiptStatusRateLimitWithBuckets(
	ctx context.Context,
	ipKey, networkKey, receiptKey, globalKey, adaptiveIPKey, adaptiveNetworkKey []byte,
	requestID string,
	now time.Time,
) error {
	if len(ipKey) != 32 || len(networkKey) != 32 || (len(receiptKey) != 0 && len(receiptKey) != 32) ||
		len(globalKey) != 32 || len(adaptiveIPKey) != 32 || len(adaptiveNetworkKey) != 32 {
		return ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin remote vault receipt status rate limit: %w", err)
	}
	defer tx.Rollback(ctx)

	retryAfter, err := remoteVaultAdaptiveRetryAfter(ctx, tx, adaptiveIPKey, adaptiveNetworkKey, now)
	if err != nil {
		return fmt.Errorf("check remote vault adaptive throttle: %w", err)
	}
	if retryAfter > 0 {
		retryAfter, err = extendRemoteVaultAdaptiveBlock(ctx, tx, adaptiveIPKey, adaptiveNetworkKey, now)
		if err != nil {
			return fmt.Errorf("extend remote vault adaptive throttle: %w", err)
		}
		if err = recordRemoteVaultSecurityEventTx(ctx, tx, requestID, "receipt_status", "rate_limited", "adaptive_throttle", now); err != nil {
			return fmt.Errorf("record remote vault adaptive throttle: %w", err)
		}
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit remote vault adaptive throttle: %w", err)
		}
		logRemoteVaultSecuritySignal(requestID, "rate_limited", "adaptive_throttle", 0)
		return &remoteVaultRateLimitError{RetryAfter: retryAfter, Signal: "adaptive_throttle"}
	}

	ipCount, err := consumeRemoteVaultAbuseRateLimit(ctx, tx, "status_ip", ipKey, now)
	if err != nil {
		return fmt.Errorf("consume remote vault receipt status ip limit: %w", err)
	}
	networkCount, err := consumeRemoteVaultAbuseRateLimit(ctx, tx, "status_network", networkKey, now)
	if err != nil {
		return fmt.Errorf("consume remote vault receipt status network limit: %w", err)
	}
	globalCount, err := consumeRemoteVaultAbuseRateLimit(ctx, tx, "status_global", globalKey, now)
	if err != nil {
		return fmt.Errorf("consume remote vault receipt status global limit: %w", err)
	}
	receiptCount := 0
	if len(receiptKey) == 32 {
		receiptCount, err = consumeRemoteVaultAbuseRateLimit(ctx, tx, "status_receipt", receiptKey, now)
		if err != nil {
			return fmt.Errorf("consume remote vault receipt status receipt limit: %w", err)
		}
	}

	signal := ""
	switch {
	case globalCount > remoteVaultStatusGlobalLimit:
		signal = "global_limit"
	case networkCount > remoteVaultStatusNetworkLimit:
		signal = "per_network_limit"
	case ipCount > remoteVaultStatusIPLimit:
		signal = "per_ip_limit"
	case receiptCount > remoteVaultStatusReceiptLimit:
		signal = "per_receipt_limit"
	}
	if signal != "" {
		if err = recordRemoteVaultSecurityEventTx(ctx, tx, requestID, "receipt_status", "rate_limited", signal, now); err != nil {
			return fmt.Errorf("record remote vault receipt status limit: %w", err)
		}
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit remote vault receipt status rate limit: %w", err)
		}
		logRemoteVaultSecuritySignal(requestID, "rate_limited", signal, 0)
		return &remoteVaultRateLimitError{RetryAfter: time.Minute, Signal: signal}
	}
	if globalCount == remoteVaultStatusGlobalLimit*4/5 {
		if err = recordRemoteVaultSecurityEventTx(ctx, tx, requestID, "receipt_status", "alert", "unusual_polling_volume", now); err != nil {
			return fmt.Errorf("record unusual remote vault polling volume: %w", err)
		}
		logRemoteVaultSecuritySignal(requestID, "alert", "unusual_polling_volume", 0)
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit remote vault receipt status rate limit: %w", err)
	}
	return nil
}

func (r *Repository) ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
	ctx context.Context,
	ipKey, networkKey, globalKey []byte,
	requestID string,
	now time.Time,
) error {
	if len(ipKey) != 32 || len(networkKey) != 32 || len(globalKey) != 32 {
		return ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin remote vault invalid receipt rate limit: %w", err)
	}
	defer tx.Rollback(ctx)

	retryAfter, err := remoteVaultAdaptiveRetryAfter(ctx, tx, ipKey, networkKey, now)
	if err != nil {
		return fmt.Errorf("check remote vault invalid receipt adaptive throttle: %w", err)
	}
	if retryAfter > 0 {
		retryAfter, err = extendRemoteVaultAdaptiveBlock(ctx, tx, ipKey, networkKey, now)
		if err != nil {
			return fmt.Errorf("extend remote vault invalid receipt adaptive throttle: %w", err)
		}
		if err = recordRemoteVaultSecurityEventTx(ctx, tx, requestID, "invalid_receipt", "rate_limited", "adaptive_throttle", now); err != nil {
			return fmt.Errorf("record remote vault invalid receipt adaptive throttle: %w", err)
		}
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit remote vault invalid receipt adaptive throttle: %w", err)
		}
		logRemoteVaultSecuritySignal(requestID, "rate_limited", "adaptive_throttle", 0)
		return &remoteVaultRateLimitError{RetryAfter: retryAfter, Signal: "adaptive_throttle"}
	}

	ipCount, err := consumeRemoteVaultAbuseRateLimit(ctx, tx, "invalid_ip", ipKey, now)
	if err != nil {
		return fmt.Errorf("consume remote vault invalid receipt ip limit: %w", err)
	}
	networkCount, err := consumeRemoteVaultAbuseRateLimit(ctx, tx, "invalid_network", networkKey, now)
	if err != nil {
		return fmt.Errorf("consume remote vault invalid receipt network limit: %w", err)
	}
	globalCount, err := consumeRemoteVaultAbuseRateLimit(ctx, tx, "invalid_global", globalKey, now)
	if err != nil {
		return fmt.Errorf("consume remote vault invalid receipt global limit: %w", err)
	}

	signal := ""
	switch {
	case globalCount > remoteVaultInvalidGlobalLimit:
		signal = "global_limit"
	case networkCount > remoteVaultInvalidNetworkLimit:
		signal = "per_network_limit"
	case ipCount > remoteVaultInvalidIPLimit:
		signal = "per_ip_limit"
	}
	if signal != "" {
		retryAfter := time.Minute
		if signal == "per_ip_limit" || signal == "per_network_limit" {
			retryAfter, err = extendRemoteVaultAdaptiveBlock(ctx, tx, ipKey, networkKey, now)
			if err != nil {
				return fmt.Errorf("apply remote vault adaptive throttle: %w", err)
			}
		}
		if err = recordRemoteVaultSecurityEventTx(ctx, tx, requestID, "invalid_receipt", "rate_limited", signal, now); err != nil {
			return fmt.Errorf("record remote vault invalid receipt limit: %w", err)
		}
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit remote vault invalid receipt rate limit: %w", err)
		}
		logRemoteVaultSecuritySignal(requestID, "rate_limited", signal, 0)
		return &remoteVaultRateLimitError{RetryAfter: retryAfter, Signal: signal}
	}

	if err = recordRemoteVaultSecurityEventTx(ctx, tx, requestID, "invalid_receipt", "rejected", "invalid_receipt", now); err != nil {
		return fmt.Errorf("record remote vault invalid receipt attempt: %w", err)
	}
	observedNetworks, err := countRecentRemoteVaultInvalidNetworks(ctx, tx, now)
	if err != nil {
		return fmt.Errorf("count remote vault invalid receipt networks: %w", err)
	}
	if observedNetworks >= 5 {
		if err = recordRemoteVaultSecurityEventTx(ctx, tx, requestID, "invalid_receipt", "alert", "distributed_guessing", now); err != nil {
			return fmt.Errorf("record distributed remote vault receipt guessing: %w", err)
		}
		logRemoteVaultSecuritySignal(requestID, "alert", "distributed_guessing", observedNetworks)
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit remote vault invalid receipt rate limit: %w", err)
	}
	return nil
}

func (r *Repository) ResetRemoteVaultAdaptiveRateLimit(ctx context.Context, ipKey, networkKey []byte) error {
	if len(ipKey) != 32 || len(networkKey) != 32 {
		return ErrInvalidInput
	}
	_, err := r.pool.Exec(ctx, `UPDATE remote_vault_receipt_rate_limits
		SET failure_streak=0, blocked_until=NULL
		WHERE (bucket_type='invalid_ip' AND bucket_key=$1)
		   OR (bucket_type='invalid_network' AND bucket_key=$2)`, ipKey, networkKey)
	return err
}

func (r *Repository) RecordRemoteVaultSecurityEvent(ctx context.Context, requestID, eventType, outcome, abuseSignal string, now time.Time) error {
	if requestID == "" || len(requestID) > 64 {
		return ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin remote vault security event: %w", err)
	}
	defer tx.Rollback(ctx)
	if err = recordRemoteVaultSecurityEventTx(ctx, tx, requestID, eventType, outcome, abuseSignal, now); err != nil {
		return fmt.Errorf("record remote vault security event: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit remote vault security event: %w", err)
	}
	return nil
}

func (r *Repository) PruneRemoteVaultSecurityData(ctx context.Context, now time.Time) error {
	if _, err := r.pool.Exec(ctx, "DELETE FROM remote_vault_receipt_rate_limits WHERE updated_at < $1", now.Add(-remoteVaultRateLimitRetention)); err != nil {
		return err
	}
	if _, err := r.pool.Exec(ctx, `DELETE FROM remote_vault_security_alert_outbox
		WHERE delivered_at IS NOT NULL AND delivered_at < $1`, now.Add(-90*24*time.Hour)); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, `DELETE FROM remote_vault_security_events e
		WHERE e.created_at < $1
		  AND NOT EXISTS (
			SELECT 1 FROM remote_vault_security_alert_outbox o
			WHERE o.request_id=e.request_id AND o.event_type=e.event_type
			  AND o.abuse_signal=e.abuse_signal AND o.delivered_at IS NULL
		  )`, now.Add(-remoteVaultSecurityRetention))
	return err
}

func remoteVaultAdaptiveRetryAfter(ctx context.Context, tx pgx.Tx, ipKey, networkKey []byte, now time.Time) (time.Duration, error) {
	var seconds int
	err := tx.QueryRow(ctx, `SELECT COALESCE(CEIL(EXTRACT(EPOCH FROM (MAX(blocked_until) - $3)))::int, 0)
		FROM remote_vault_receipt_rate_limits
		WHERE blocked_until > $3
		  AND ((bucket_type='invalid_ip' AND bucket_key=$1)
		    OR (bucket_type='invalid_network' AND bucket_key=$2))`, ipKey, networkKey, now).Scan(&seconds)
	return time.Duration(seconds) * time.Second, err
}

func extendRemoteVaultAdaptiveBlock(ctx context.Context, tx pgx.Tx, ipKey, networkKey []byte, now time.Time) (time.Duration, error) {
	_, err := tx.Exec(ctx, `UPDATE remote_vault_receipt_rate_limits
		SET failure_streak=LEAST(failure_streak+1, $4),
		    blocked_until=$3::timestamptz + make_interval(secs => LEAST(900, (60 * power(2, LEAST(failure_streak, 4)))::int)),
		    updated_at=$3
		WHERE (bucket_type='invalid_ip' AND bucket_key=$1)
		   OR (bucket_type='invalid_network' AND bucket_key=$2)`, ipKey, networkKey, now, remoteVaultAdaptiveMaxStreak)
	if err != nil {
		return 0, err
	}
	return remoteVaultAdaptiveRetryAfter(ctx, tx, ipKey, networkKey, now)
}

func recordRemoteVaultSecurityEventTx(ctx context.Context, tx pgx.Tx, requestID, eventType, outcome, abuseSignal string, now time.Time) error {
	if requestID == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO remote_vault_security_events(request_id,event_type,outcome,abuse_signal,created_at)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT(request_id,event_type,abuse_signal) DO NOTHING`,
		requestID, eventType, outcome, abuseSignal, now); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO remote_vault_security_alert_outbox(request_id,event_type,abuse_signal,occurred_at)
		SELECT request_id,event_type,abuse_signal,created_at
		FROM remote_vault_security_events
		WHERE request_id=$1 AND event_type=$2 AND abuse_signal=$3 AND outcome='alert'
		ON CONFLICT(request_id,event_type,abuse_signal) DO NOTHING`,
		requestID, eventType, abuseSignal)
	return err
}

func countRecentRemoteVaultInvalidNetworks(ctx context.Context, tx pgx.Tx, now time.Time) (int, error) {
	var count int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM remote_vault_receipt_rate_limits
		WHERE bucket_type='invalid_network' AND request_count >= 10
		  AND updated_at > $1::timestamptz - interval '5 minutes' AND updated_at <= $1::timestamptz`,
		now).Scan(&count)
	return count, err
}

func consumeRemoteVaultAbuseRateLimit(ctx context.Context, tx pgx.Tx, bucketType string, key []byte, now time.Time) (int, error) {
	var count int
	windowCutoff := now.Add(-time.Minute)
	err := tx.QueryRow(ctx, `INSERT INTO remote_vault_receipt_rate_limits(bucket_type,bucket_key,window_started_at,request_count,updated_at)
		VALUES($1,$2,$3,1,$3)
		ON CONFLICT(bucket_type,bucket_key) DO UPDATE SET
			request_count=CASE
			WHEN remote_vault_receipt_rate_limits.window_started_at <= $4 THEN 1
			WHEN remote_vault_receipt_rate_limits.bucket_type='status_ip' THEN LEAST(remote_vault_receipt_rate_limits.request_count,60)+1
			WHEN remote_vault_receipt_rate_limits.bucket_type='status_receipt' THEN LEAST(remote_vault_receipt_rate_limits.request_count,30)+1
			WHEN remote_vault_receipt_rate_limits.bucket_type='status_network' THEN LEAST(remote_vault_receipt_rate_limits.request_count,300)+1
			WHEN remote_vault_receipt_rate_limits.bucket_type='status_global' THEN LEAST(remote_vault_receipt_rate_limits.request_count,6000)+1
			WHEN remote_vault_receipt_rate_limits.bucket_type='invalid_network' THEN LEAST(remote_vault_receipt_rate_limits.request_count,50)+1
			WHEN remote_vault_receipt_rate_limits.bucket_type='invalid_global' THEN LEAST(remote_vault_receipt_rate_limits.request_count,1000)+1
			ELSE LEAST(remote_vault_receipt_rate_limits.request_count,10)+1
		END,
			window_started_at=CASE WHEN remote_vault_receipt_rate_limits.window_started_at <= $4 THEN $3 ELSE remote_vault_receipt_rate_limits.window_started_at END,
			updated_at=$3
		RETURNING request_count`, bucketType, key, now, windowCutoff).Scan(&count)
	return count, err
}
