package identity

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRemoteVaultSecurityAlertWebhookSignsSanitizedPayload(t *testing.T) {
	secret := bytes.Repeat([]byte{0x42}, 32)
	received := make(chan remoteVaultSecurityAlertPayload, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Helper()
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected webhook request method/content type: %s %q", r.Method, r.Header.Get("Content-Type"))
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read webhook body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mac := hmac.New(sha256.New, secret)
		_, _ = mac.Write(body)
		wantSignature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if got := r.Header.Get("X-Ghif-Signature"); got != wantSignature {
			t.Errorf("signature = %q, want HMAC signature", got)
		}
		var payload remoteVaultSecurityAlertPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode webhook payload: %v", err)
		}
		if r.Header.Get("X-Ghif-Event-ID") != payload.EventID {
			t.Errorf("event ID header does not match payload")
		}
		received <- payload
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	webhook, err := NewRemoteVaultSecurityAlertWebhook(server.URL, secret)
	if err != nil {
		t.Fatal(err)
	}
	alert := RemoteVaultSecurityAlert{
		RequestID: "request-123", EventType: "invalid_receipt",
		Outcome: "alert", AbuseSignal: "distributed_guessing",
		OccurredAt: time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
	}
	alert.EventID = remoteVaultSecurityAlertEventID(alert)
	if err := webhook.Send(context.Background(), alert); err != nil {
		t.Fatalf("send signed alert: %v", err)
	}
	got := <-received
	if got.EventID != alert.EventID || got.RequestID != alert.RequestID ||
		got.EventType != alert.EventType || got.Outcome != alert.Outcome ||
		got.AbuseSignal != alert.AbuseSignal || !got.OccurredAt.Equal(alert.OccurredAt) {
		t.Fatalf("unexpected delivered payload: %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"account_id", "client_ip", "receipt", "cursor", "token", "phone", "user_id"} {
		if _, present := fields[forbidden]; present {
			t.Fatalf("security alert payload contains forbidden field %q", forbidden)
		}
	}
}

func TestRemoteVaultSecurityAlertWebhookRejectsUnsafeConfiguration(t *testing.T) {
	secret := bytes.Repeat([]byte{0x51}, 32)
	for _, test := range []struct {
		name     string
		endpoint string
		secret   []byte
	}{
		{name: "non-loopback HTTP", endpoint: "http://alerts.example.invalid/hook", secret: secret},
		{name: "URL credentials", endpoint: "https://user:pass@alerts.example.invalid/hook", secret: secret},
		{name: "URL query", endpoint: "https://alerts.example.invalid/hook?token=secret", secret: secret},
		{name: "short secret", endpoint: "https://alerts.example.invalid/hook", secret: []byte("short")},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewRemoteVaultSecurityAlertWebhook(test.endpoint, test.secret); err == nil {
				t.Fatal("unsafe alert webhook configuration was accepted")
			}
		})
	}
}

func TestRemoteVaultSecurityAlertWebhookRejectsNon2xx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	webhook, err := NewRemoteVaultSecurityAlertWebhook(server.URL, bytes.Repeat([]byte{0x31}, 32))
	if err != nil {
		t.Fatal(err)
	}
	alert := RemoteVaultSecurityAlert{
		RequestID: "request-503", EventType: "receipt_status", Outcome: "alert",
		AbuseSignal: "unusual_polling_volume", OccurredAt: time.Now().UTC(),
	}
	alert.EventID = remoteVaultSecurityAlertEventID(alert)
	err = webhook.Send(context.Background(), alert)
	if remoteVaultSecurityAlertErrorCode(err) != "http_5xx" {
		t.Fatalf("delivery error code = %q, want http_5xx", remoteVaultSecurityAlertErrorCode(err))
	}
}

func TestRemoteVaultSecurityAlertRetryDelayIsBounded(t *testing.T) {
	cases := []struct {
		attempts int
		want     time.Duration
	}{
		{attempts: 0, want: time.Minute},
		{attempts: 1, want: time.Minute},
		{attempts: 2, want: 2 * time.Minute},
		{attempts: 3, want: 4 * time.Minute},
		{attempts: 4, want: 8 * time.Minute},
		{attempts: 5, want: 15 * time.Minute},
		{attempts: 20, want: 15 * time.Minute},
	}
	for _, test := range cases {
		if got := remoteVaultSecurityAlertRetryDelay(test.attempts); got != test.want {
			t.Errorf("attempt %d retry delay = %s, want %s", test.attempts, got, test.want)
		}
	}
}
