package identity

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type receivedSecurityAlertAttempt struct {
	eventID   string
	signature string
	status    int
	valid     bool
	safe      bool
	duplicate bool
}

func TestRemoteVaultSecurityAlertDeliveryEndToEndIncidentDrill(t *testing.T) {
	service, _, dbCtx := newIntegrationIdentity(t)
	requestID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	occurredAt := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := service.repository.pool.Exec(dbCtx, `
		INSERT INTO remote_vault_security_alert_outbox
			(request_id,event_type,abuse_signal,occurred_at,next_attempt_at,updated_at)
		VALUES ($1,'invalid_receipt','distributed_guessing',$2,$2,$2)`,
		requestID, occurredAt,
	); err != nil {
		t.Fatal(err)
	}

	secret := bytes.Repeat([]byte{0x42}, 32)
	attempts := make(chan receivedSecurityAlertAttempt, 4)
	var receiverMu sync.Mutex
	seen := make(map[string]int)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			attempts <- receivedSecurityAlertAttempt{status: http.StatusBadRequest}
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var payload remoteVaultSecurityAlertPayload
		decodeErr := json.Unmarshal(body, &payload)
		mac := hmac.New(sha256.New, secret)
		_, _ = mac.Write(body)
		wantSignature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		signature := r.Header.Get("X-Ghif-Signature")
		expectedEventID := remoteVaultSecurityAlertEventID(RemoteVaultSecurityAlert{
			RequestID: requestID, EventType: "invalid_receipt", AbuseSignal: "distributed_guessing",
		})
		valid := decodeErr == nil && hmac.Equal([]byte(signature), []byte(wantSignature)) &&
			payload.EventID == expectedEventID && payload.RequestID == requestID &&
			payload.EventType == "invalid_receipt" && payload.Outcome == "alert" &&
			payload.AbuseSignal == "distributed_guessing" &&
			r.Header.Get("X-Ghif-Event-ID") == payload.EventID &&
			r.Header.Get("X-Ghif-Event-Timestamp") == payload.OccurredAt.UTC().Format(time.RFC3339Nano)

		var fields map[string]json.RawMessage
		safe := json.Unmarshal(body, &fields) == nil
		for _, forbidden := range []string{"account_id", "client_ip", "receipt", "cursor", "token", "phone", "user_id", "key"} {
			if _, present := fields[forbidden]; present {
				safe = false
			}
		}

		receiverMu.Lock()
		previous := seen[payload.EventID]
		seen[payload.EventID] = previous + 1
		receiverMu.Unlock()
		status := http.StatusAccepted
		if previous == 0 {
			// Simulate an incident receiver that durably records the event but
			// returns a retryable failure before the sender receives an ACK.
			status = http.StatusServiceUnavailable
		}
		attempts <- receivedSecurityAlertAttempt{
			eventID: payload.EventID, signature: signature, status: status,
			valid: valid, safe: safe, duplicate: previous > 0,
		}
		w.WriteHeader(status)
	}))
	defer receiver.Close()

	webhook, err := NewRemoteVaultSecurityAlertWebhook(receiver.URL, secret)
	if err != nil {
		t.Fatal(err)
	}
	workerCtx, cancelWorker := context.WithCancel(context.Background())
	t.Cleanup(cancelWorker)
	workerDone := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		workerDone <- service.RunRemoteVaultSecurityAlertDelivery(workerCtx, webhook, 10*time.Millisecond, logger)
	}()

	waitAttempt := func(label string) receivedSecurityAlertAttempt {
		t.Helper()
		select {
		case attempt := <-attempts:
			if !attempt.valid || !attempt.safe {
				t.Fatalf("%s receiver rejected signature, headers or payload sanitization: %+v", label, attempt)
			}
			return attempt
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s alert delivery attempt", label)
			return receivedSecurityAlertAttempt{}
		}
	}

	first := waitAttempt("first")
	if first.status != http.StatusServiceUnavailable || first.duplicate {
		t.Fatalf("first receiver attempt should be durably recorded but return 503: %+v", first)
	}

	// Wait until the worker has persisted the retry state before moving the
	// next-attempt timestamp forward for a fast deterministic CI rehearsal.
	retryDeadline := time.Now().Add(5 * time.Second)
	for {
		var storedAttempts int
		var lastError string
		var leaseUntil *time.Time
		err := service.repository.pool.QueryRow(dbCtx, `
			SELECT attempts,COALESCE(last_error_code,''),lease_until
			FROM remote_vault_security_alert_outbox WHERE request_id=$1
			 AND event_type='invalid_receipt' AND abuse_signal='distributed_guessing'`,
			requestID,
		).Scan(&storedAttempts, &lastError, &leaseUntil)
		if err != nil {
			t.Fatal(err)
		}
		if storedAttempts == 1 && lastError == "http_5xx" && leaseUntil == nil {
			break
		}
		if time.Now().After(retryDeadline) {
			t.Fatalf("worker did not persist retry state: attempts=%d last_error=%q lease=%v", storedAttempts, lastError, leaseUntil)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := service.repository.pool.Exec(dbCtx, `
		UPDATE remote_vault_security_alert_outbox
		SET next_attempt_at=$2,updated_at=$2
		WHERE request_id=$1 AND event_type='invalid_receipt' AND abuse_signal='distributed_guessing'`,
		requestID, time.Now().UTC().Add(-time.Second),
	); err != nil {
		t.Fatal(err)
	}

	second := waitAttempt("retry")
	if second.status != http.StatusAccepted || !second.duplicate ||
		second.eventID != first.eventID || second.signature != first.signature {
		t.Fatalf("retry must replay the same signed event ID for receiver deduplication: first=%+v second=%+v", first, second)
	}

	deliveryDeadline := time.Now().Add(5 * time.Second)
	for {
		var storedAttempts int
		var deliveredAt *time.Time
		var leaseUntil *time.Time
		var lastError string
		err := service.repository.pool.QueryRow(dbCtx, `
			SELECT attempts,delivered_at,lease_until,COALESCE(last_error_code,'')
			FROM remote_vault_security_alert_outbox WHERE request_id=$1
			 AND event_type='invalid_receipt' AND abuse_signal='distributed_guessing'`,
			requestID,
		).Scan(&storedAttempts, &deliveredAt, &leaseUntil, &lastError)
		if err != nil {
			t.Fatal(err)
		}
		if storedAttempts == 2 && deliveredAt != nil && leaseUntil == nil && lastError == "" {
			break
		}
		if time.Now().After(deliveryDeadline) {
			t.Fatalf("outbox was not acknowledged after receiver accepted retry: attempts=%d delivered=%v lease=%v last_error=%q", storedAttempts, deliveredAt, leaseUntil, lastError)
		}
		time.Sleep(10 * time.Millisecond)
	}

	receiverMu.Lock()
	receivedCount := seen[first.eventID]
	receiverMu.Unlock()
	if receivedCount != 2 {
		t.Fatalf("receiver should observe two attempts for one deduplicated event, got %d", receivedCount)
	}

	cancelWorker()
	select {
	case workerErr := <-workerDone:
		if !errors.Is(workerErr, context.Canceled) {
			t.Fatalf("delivery worker stopped unexpectedly: %v", workerErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("delivery worker did not stop after cancellation")
	}
}
