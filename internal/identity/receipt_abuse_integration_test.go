package identity

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
	"time"
)

func remoteVaultAbuseTestKey(prefix byte, value uint32) []byte {
	key := bytes.Repeat([]byte{prefix}, 32)
	binary.BigEndian.PutUint32(key[28:], value)
	return key
}

func TestRemoteVaultStatusRateLimitEnforcesNetworkBucket(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC()
	networkKey := bytes.Repeat([]byte{0x11}, 32)
	globalKey := bytes.Repeat([]byte{0x22}, 32)
	adaptiveNetworkKey := bytes.Repeat([]byte{0x44}, 32)

	for i := 0; i <= remoteVaultStatusNetworkLimit; i++ {
		err := service.repository.ConsumeRemoteVaultReceiptStatusRateLimitWithBuckets(
			ctx,
			remoteVaultAbuseTestKey(0x31, uint32(i)),
			networkKey,
			nil,
			globalKey,
			remoteVaultAbuseTestKey(0x32, uint32(i)),
			adaptiveNetworkKey,
			fmt.Sprintf("status-network-%d", i),
			now,
		)
		if i < remoteVaultStatusNetworkLimit && err != nil {
			t.Fatalf("request %d unexpectedly failed: %v", i+1, err)
		}
		if i == remoteVaultStatusNetworkLimit {
			var limitErr *remoteVaultRateLimitError
			if !errors.As(err, &limitErr) || limitErr.Signal != "per_network_limit" {
				t.Fatalf("network threshold error = %v, want per_network_limit", err)
			}
		}
	}

	var events int
	if err := service.repository.pool.QueryRow(ctx, `SELECT count(*) FROM remote_vault_security_events
		WHERE event_type='receipt_status' AND outcome='rate_limited' AND abuse_signal='per_network_limit'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("network-limit security events = %d, want 1", events)
	}
}

func TestRemoteVaultInvalidReceiptDetectsDistributedGuessing(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC()
	globalKey := bytes.Repeat([]byte{0x71}, 32)

	for network := uint32(0); network < 5; network++ {
		ipKey := remoteVaultAbuseTestKey(0x51, network)
		networkKey := remoteVaultAbuseTestKey(0x61, network)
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
		WHERE event_type='invalid_receipt' AND outcome='alert' AND abuse_signal='distributed_guessing'`).Scan(&alerts); err != nil {
		t.Fatal(err)
	}
	if alerts != 1 {
		t.Fatalf("distributed-guessing alerts = %d, want 1", alerts)
	}
}

func TestRemoteVaultInvalidReceiptAdaptiveThrottleEscalates(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	now := time.Now().UTC()
	ipKey := bytes.Repeat([]byte{0x81}, 32)
	networkKey := bytes.Repeat([]byte{0x82}, 32)
	globalKey := bytes.Repeat([]byte{0x83}, 32)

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

	if err := service.repository.RecordRemoteVaultSecurityEvent(ctx, "old-security-event", "invalid_receipt", "rejected", "invalid_receipt", old); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.RecordRemoteVaultSecurityEvent(ctx, "new-security-event", "invalid_receipt", "rejected", "invalid_receipt", now); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
		ctx, remoteVaultAbuseTestKey(0x91, 1), remoteVaultAbuseTestKey(0x92, 1),
		remoteVaultAbuseTestKey(0x93, 1), "old-rate-limit", old,
	); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.ConsumeRemoteVaultInvalidReceiptRateLimitWithBuckets(
		ctx, remoteVaultAbuseTestKey(0x91, 2), remoteVaultAbuseTestKey(0x92, 2),
		remoteVaultAbuseTestKey(0x93, 2), "new-rate-limit", now,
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
	if err := service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM remote_vault_receipt_rate_limits WHERE bucket_key=$1", remoteVaultAbuseTestKey(0x91, 1)).Scan(&oldBuckets); err != nil {
		t.Fatal(err)
	}
	if err := service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM remote_vault_receipt_rate_limits WHERE bucket_key=$1", remoteVaultAbuseTestKey(0x91, 2)).Scan(&newBuckets); err != nil {
		t.Fatal(err)
	}
	if oldEvents != 0 || newEvents != 1 || oldBuckets != 0 || newBuckets != 1 {
		t.Fatalf("retention results old_events=%d new_events=%d old_buckets=%d new_buckets=%d", oldEvents, newEvents, oldBuckets, newBuckets)
	}
}

var _ context.Context
