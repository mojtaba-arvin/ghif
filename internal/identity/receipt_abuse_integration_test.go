package identity

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func remoteVaultAbuseTestKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func seedRemoteVaultAbuseBucket(t *testing.T, service *Service, bucketType string, key []byte, count int, now time.Time) {
	t.Helper()
	_, err := service.repository.pool.Exec(context.Background(), `INSERT INTO remote_vault_receipt_rate_limits
		(bucket_type,bucket_key,window_started_at,request_count,updated_at)
		VALUES($1,$2,$3,$4,$3)`, bucketType, key, now, count)
	if err != nil {
		t.Fatal(err)
	}
}

func TestRemoteVaultStatusRateLimitEnforcesNetworkBucket(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC()
	networkKey := remoteVaultAbuseTestKey(t)
	seedRemoteVaultAbuseBucket(t, service, "status_network", networkKey, remoteVaultStatusNetworkLimit, now)

	err := service.repository.ConsumeRemoteVaultReceiptStatusRateLimitWithBuckets(
		ctx, remoteVaultAbuseTestKey(t), networkKey, nil, remoteVaultAbuseTestKey(t),
		remoteVaultAbuseTestKey(t), remoteVaultAbuseTestKey(t), "status-network-limit", now,
	)
	var limitErr *remoteVaultRateLimitError
	if !errors.As(err, &limitErr) || limitErr.Signal != "per_network_limit" {
		t.Fatalf("network threshold error = %v, want per_network_limit", err)
	}
}

func TestRemoteVaultStatusRateLimitEnforcesGlobalBucket(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC()
	globalKey := remoteVaultAbuseTestKey(t)
	seedRemoteVaultAbuseBucket(t, service, "status_global", globalKey, remoteVaultStatusGlobalLimit, now)

	err := service.repository.ConsumeRemoteVaultReceiptStatusRateLimitWithBuckets(
		ctx, remoteVaultAbuseTestKey(t), remoteVaultAbuseTestKey(t), nil, globalKey,
		remoteVaultAbuseTestKey(t), remoteVaultAbuseTestKey(t), "status-global-limit", now,
	)
	var limitErr *remoteVaultRateLimitError
	if !errors.As(err, &limitErr) || limitErr.Signal != "global_limit" {
		t.Fatalf("global threshold error = %v, want global_limit", err)
	}
}

func TestRemoteVaultInvalidReceiptRateLimitEnforcesNetworkAndGlobalBuckets(t *testing.T) {
	t.Run("network", func(t *testing.T) {
		service, _, ctx := newIntegrationIdentity(t)
		now := time.Now().UTC()
		networkKey := remoteVaultAbuseTestKey(t)
		seedRemoteVaultAbuseBucket(t, service, "invalid_network", networkKey, remoteVaultInvalidNetworkLimit, now)

		err := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
			ctx, remoteVaultAbuseTestKey(t), networkKey, remoteVaultAbuseTestKey(t), "invalid-network-limit", now,
		)
		var limitErr *remoteVaultRateLimitError
		if !errors.As(err, &limitErr) || limitErr.Signal != "per_network_limit" {
			t.Fatalf("network threshold error = %v, want per_network_limit", err)
		}
	})
	t.Run("global", func(t *testing.T) {
		service, _, ctx := newIntegrationIdentity(t)
		now := time.Now().UTC()
		globalKey := remoteVaultAbuseTestKey(t)
		seedRemoteVaultAbuseBucket(t, service, "invalid_global", globalKey, remoteVaultInvalidGlobalLimit, now)

		err := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
			ctx, remoteVaultAbuseTestKey(t), remoteVaultAbuseTestKey(t), globalKey, "invalid-global-limit", now,
		)
		var limitErr *remoteVaultRateLimitError
		if !errors.As(err, &limitErr) || limitErr.Signal != "global_limit" {
			t.Fatalf("global threshold error = %v, want global_limit", err)
		}
	})
}

func TestRemoteVaultInvalidReceiptDetectsDistributedGuessing(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC().Add(time.Hour)
	globalKey := remoteVaultAbuseTestKey(t)

	for network := 0; network < 5; network++ {
		ipKey := remoteVaultAbuseTestKey(t)
		networkKey := remoteVaultAbuseTestKey(t)
		for attempt := 0; attempt < 10; attempt++ {
			err := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
				ctx, ipKey, networkKey, globalKey,
				fmt.Sprintf("distributed-%d-%d", network, attempt), now,
			)
			if err != nil {
				t.Fatalf("network %d attempt %d unexpectedly failed: %v", network, attempt, err)
			}
		}
	}

	var alerts int
	if err := service.repository.pool.QueryRow(ctx, `SELECT count(*) FROM remote_vault_security_events
		WHERE request_id='distributed-4-9' AND event_type='invalid_receipt' AND outcome='alert' AND abuse_signal='distributed_guessing'`).Scan(&alerts); err != nil {
		t.Fatal(err)
	}
	if alerts != 1 {
		t.Fatalf("distributed-guessing alerts = %d, want 1", alerts)
	}
	var queued int
	if err := service.repository.pool.QueryRow(ctx, `SELECT count(*) FROM remote_vault_security_alert_outbox
		WHERE request_id='distributed-4-9' AND event_type='invalid_receipt' AND abuse_signal='distributed_guessing'`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("distributed-guessing outbox rows = %d, want 1", queued)
	}
}

func TestRemoteVaultInvalidReceiptAdaptiveThrottleEscalates(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC()
	ipKey := remoteVaultAbuseTestKey(t)
	networkKey := remoteVaultAbuseTestKey(t)
	globalKey := remoteVaultAbuseTestKey(t)

	for i := 0; i < remoteVaultInvalidIPLimit; i++ {
		if err := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
			ctx, ipKey, networkKey, globalKey, fmt.Sprintf("adaptive-%d", i), now,
		); err != nil {
			t.Fatalf("request %d unexpectedly failed: %v", i+1, err)
		}
	}
	firstErr := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
		ctx, ipKey, networkKey, globalKey, "adaptive-threshold", now,
	)
	var firstLimit *remoteVaultRateLimitError
	if !errors.As(firstErr, &firstLimit) || firstLimit.Signal != "per_ip_limit" || firstLimit.RetryAfter != time.Minute {
		t.Fatalf("first adaptive limit = %#v, want per_ip_limit for 60s", firstErr)
	}

	secondErr := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
		ctx, ipKey, networkKey, globalKey, "adaptive-repeat", now.Add(time.Second),
	)
	var secondLimit *remoteVaultRateLimitError
	if !errors.As(secondErr, &secondLimit) || secondLimit.Signal != "adaptive_throttle" || secondLimit.RetryAfter != 2*time.Minute {
		t.Fatalf("escalated adaptive limit = %#v, want adaptive_throttle for 120s", secondErr)
	}
}

func TestRemoteVaultSecurityRetentionPrunesOnlyExpiredData(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC()
	old := now.Add(-31 * 24 * time.Hour)
	oldBucketKey := remoteVaultAbuseTestKey(t)
	newBucketKey := remoteVaultAbuseTestKey(t)

	if err := service.repository.RecordRemoteVaultSecurityEvent(ctx, "old-security-event", "invalid_receipt", "rejected", "invalid_receipt", old); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.RecordRemoteVaultSecurityEvent(ctx, "new-security-event", "invalid_receipt", "rejected", "invalid_receipt", now); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
		ctx, oldBucketKey, remoteVaultAbuseTestKey(t), remoteVaultAbuseTestKey(t), "old-rate-limit", old,
	); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
		ctx, newBucketKey, remoteVaultAbuseTestKey(t), remoteVaultAbuseTestKey(t), "new-rate-limit", now,
	); err != nil {
		t.Fatal(err)
	}

	if err := service.repository.PruneRemoteVaultSecurityData(ctx, now); err != nil {
		t.Fatal(err)
	}
	var oldEvents, newEvents, oldBuckets, newBuckets int
	if err := service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM remote_vault_security_events WHERE request_id='old-security-event'").Scan(&oldEvents); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM remote_vault_security_events WHERE request_id='new-security-event'").Scan(&newEvents); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM remote_vault_receipt_rate_limits WHERE bucket_key=$1", oldBucketKey).Scan(&oldBuckets); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM remote_vault_receipt_rate_limits WHERE bucket_key=$1", newBucketKey).Scan(&newBuckets); err != nil {
		t.Fatal(err)
	}
	if oldEvents != 0 || newEvents != 1 || oldBuckets != 0 || newBuckets != 1 {
		t.Fatalf("retention results old_events=%d new_events=%d old_buckets=%d new_buckets=%d", oldEvents, newEvents, oldBuckets, newBuckets)
	}
}

func clearRemoteVaultSecurityAlertOutbox(t *testing.T, service *Service, ctx context.Context, requestID string) {
	t.Helper()
	if _, err := service.repository.pool.Exec(ctx, "DELETE FROM remote_vault_security_alert_outbox"); err != nil {
		t.Fatalf("clear alert outbox test fixture: %v", err)
	}
	if _, err := service.repository.pool.Exec(ctx, "DELETE FROM remote_vault_security_events WHERE request_id=$1", requestID); err != nil {
		t.Fatalf("clear security event test fixture %q: %v", requestID, err)
	}
}

func TestRemoteVaultSecurityAlertOutboxRetriesAndAcknowledges(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	clearRemoteVaultSecurityAlertOutbox(t, service, ctx, "alert-outbox-request")
	now := time.Now().UTC()
	if err := service.repository.RecordRemoteVaultSecurityEvent(
		ctx, "alert-outbox-request", "invalid_receipt", "alert", "distributed_guessing", now,
	); err != nil {
		t.Fatal(err)
	}
	claimNow := time.Now().UTC().Add(time.Second)

	first, err := service.repository.ClaimRemoteVaultSecurityAlerts(ctx, claimNow, 10, remoteVaultSecurityAlertLeaseDuration)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].RequestID != "alert-outbox-request" || first[0].Attempts != 1 || first[0].EventID == "" {
		t.Fatalf("first claim = %+v, want one event on attempt 1", first)
	}
	var persistedLease time.Time
	var outboxRows int
	if err := service.repository.pool.QueryRow(ctx, `SELECT lease_until FROM remote_vault_security_alert_outbox
		WHERE request_id='alert-outbox-request'`).Scan(&persistedLease); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.pool.QueryRow(ctx, `SELECT count(*) FROM remote_vault_security_alert_outbox
		WHERE request_id='alert-outbox-request'`).Scan(&outboxRows); err != nil {
		t.Fatal(err)
	}
	if outboxRows != 1 || !persistedLease.Equal(first[0].LeaseUntil) || !persistedLease.After(claimNow) {
		t.Fatalf("claim was not persisted: rows=%d persisted_lease=%s returned_lease=%s", outboxRows, persistedLease, first[0].LeaseUntil)
	}
	claimedAgain, err := service.repository.ClaimRemoteVaultSecurityAlerts(ctx, claimNow.Add(time.Second), 10, remoteVaultSecurityAlertLeaseDuration)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimedAgain) != 0 {
		t.Fatalf("leased alert was claimed twice: %+v", claimedAgain)
	}

	retryAt := claimNow.Add(time.Minute)
	updated, err := service.repository.RetryRemoteVaultSecurityAlert(ctx, first[0], retryAt, "http_5xx", claimNow.Add(time.Second))
	if err != nil || !updated {
		t.Fatalf("schedule retry updated=%v err=%v", updated, err)
	}
	tooEarly, err := service.repository.ClaimRemoteVaultSecurityAlerts(ctx, retryAt.Add(-time.Second), 10, remoteVaultSecurityAlertLeaseDuration)
	if err != nil {
		t.Fatal(err)
	}
	if len(tooEarly) != 0 {
		t.Fatalf("alert was claimed before retry deadline: %+v", tooEarly)
	}

	second, err := service.repository.ClaimRemoteVaultSecurityAlerts(ctx, retryAt, 10, remoteVaultSecurityAlertLeaseDuration)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || second[0].Attempts != 2 {
		t.Fatalf("second claim = %+v, want one event on attempt 2", second)
	}
	updated, err = service.repository.MarkRemoteVaultSecurityAlertDelivered(ctx, second[0], retryAt.Add(time.Second))
	if err != nil || !updated {
		t.Fatalf("delivery acknowledgement updated=%v err=%v", updated, err)
	}
	remaining, err := service.repository.ClaimRemoteVaultSecurityAlerts(ctx, retryAt.Add(time.Hour), 10, remoteVaultSecurityAlertLeaseDuration)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Fatalf("delivered alert was claimed again: %+v", remaining)
	}

	var attempts int
	var delivered bool
	if err := service.repository.pool.QueryRow(ctx, `SELECT attempts,delivered_at IS NOT NULL FROM remote_vault_security_alert_outbox
		WHERE request_id='alert-outbox-request'`).Scan(&attempts, &delivered); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || !delivered {
		t.Fatalf("outbox attempts=%d delivered=%v, want 2 and a delivery timestamp", attempts, delivered)
	}
}

func TestRemoteVaultSecurityRetentionPreservesUndeliveredAlerts(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC()
	old := now.Add(-31 * 24 * time.Hour)
	if err := service.repository.RecordRemoteVaultSecurityEvent(
		ctx, "old-pending-alert", "invalid_receipt", "alert", "distributed_guessing", old,
	); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.PruneRemoteVaultSecurityData(ctx, now); err != nil {
		t.Fatal(err)
	}
	var events, pending int
	if err := service.repository.pool.QueryRow(ctx, `SELECT count(*) FROM remote_vault_security_events
		WHERE request_id='old-pending-alert'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.pool.QueryRow(ctx, `SELECT count(*) FROM remote_vault_security_alert_outbox
		WHERE request_id='old-pending-alert' AND delivered_at IS NULL`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if events != 1 || pending != 1 {
		t.Fatalf("retention deleted pending alert data: events=%d pending=%d", events, pending)
	}
}

func TestRemoteVaultSecurityAlertDeliveryWorkerSendsAndAcknowledges(t *testing.T) {
	service, _, dbCtx := newIntegrationIdentity(t)
	clearRemoteVaultSecurityAlertOutbox(t, service, dbCtx, "alert-worker-request")
	now := time.Now().UTC()
	if err := service.repository.RecordRemoteVaultSecurityEvent(
		dbCtx, "alert-worker-request", "invalid_receipt", "alert", "distributed_guessing", now,
	); err != nil {
		t.Fatal(err)
	}

	expectedEventID := remoteVaultSecurityAlertEventID(RemoteVaultSecurityAlert{
		RequestID: "alert-worker-request", EventType: "invalid_receipt", AbuseSignal: "distributed_guessing",
	})
	received := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Ghif-Event-ID") == expectedEventID {
			select {
			case received <- expectedEventID:
			default:
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	webhook, err := NewRemoteVaultSecurityAlertWebhook(server.URL, bytes.Repeat([]byte{0x61}, 32))
	if err != nil {
		t.Fatal(err)
	}

	workerCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- service.RunRemoteVaultSecurityAlertDelivery(workerCtx, webhook, time.Hour, nil)
	}()
	select {
	case eventID := <-received:
		if eventID != expectedEventID {
			t.Fatalf("webhook event ID = %q, want %q", eventID, expectedEventID)
		}
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("alert delivery worker did not call the webhook")
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var delivered bool
		if err := service.repository.pool.QueryRow(dbCtx, `SELECT delivered_at IS NOT NULL FROM remote_vault_security_alert_outbox
			WHERE request_id='alert-worker-request'`).Scan(&delivered); err != nil {
			cancel()
			t.Fatal(err)
		}
		if delivered {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var delivered bool
	if err := service.repository.pool.QueryRow(dbCtx, `SELECT delivered_at IS NOT NULL FROM remote_vault_security_alert_outbox
		WHERE request_id='alert-worker-request'`).Scan(&delivered); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	if !delivered {
		t.Fatal("webhook accepted the event but the outbox was not acknowledged")
	}
	select {
	case workerErr := <-done:
		if !errors.Is(workerErr, context.Canceled) {
			t.Fatalf("worker shutdown error = %v, want context cancellation", workerErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("alert delivery worker did not stop after cancellation")
	}
}
