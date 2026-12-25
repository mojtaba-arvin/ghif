package identity

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	remoteVaultSecurityAlertBatchSize = 10
	remoteVaultSecurityAlertInterval  = 10 * time.Second
	remoteVaultSecurityAlertTimeout   = 10 * time.Second
)

type RemoteVaultSecurityAlertSender interface {
	Send(context.Context, RemoteVaultSecurityAlert) error
}

type RemoteVaultSecurityAlertWebhook struct {
	endpoint string
	secret   []byte
	client   *http.Client
}

type remoteVaultSecurityAlertPayload struct {
	EventID     string    `json:"event_id"`
	OccurredAt  time.Time `json:"occurred_at"`
	RequestID   string    `json:"request_id"`
	EventType   string    `json:"event_type"`
	Outcome     string    `json:"outcome"`
	AbuseSignal string    `json:"abuse_signal"`
}

type remoteVaultSecurityAlertDeliveryError struct {
	code string
}

func (e *remoteVaultSecurityAlertDeliveryError) Error() string {
	return "Remote Vault security alert delivery failed"
}

func NewRemoteVaultSecurityAlertWebhook(endpoint string, secret []byte) (*RemoteVaultSecurityAlertWebhook, error) {
	parsed, err := url.ParseRequestURI(strings.TrimSpace(endpoint))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" ||
		parsed.Fragment != "" || parsed.Opaque != "" {
		return nil, errors.New("Remote Vault alert webhook URL must be an absolute HTTPS URL without user info, query, or fragment")
	}
	if parsed.Scheme != "https" {
		if parsed.Scheme != "http" || !remoteVaultAlertLoopbackHost(parsed.Hostname()) {
			return nil, errors.New("Remote Vault alert webhook URL must use HTTPS")
		}
	}
	if len(secret) < 32 {
		return nil, errors.New("Remote Vault alert webhook signing secret must contain at least 32 bytes")
	}
	client := &http.Client{
		Timeout: remoteVaultSecurityAlertTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &RemoteVaultSecurityAlertWebhook{
		endpoint: parsed.String(),
		secret:   append([]byte(nil), secret...),
		client:   client,
	}, nil
}

func remoteVaultAlertLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (w *RemoteVaultSecurityAlertWebhook) Send(ctx context.Context, alert RemoteVaultSecurityAlert) error {
	if w == nil || w.client == nil || len(w.secret) < 32 || alert.EventID == "" {
		return errors.New("Remote Vault alert webhook is not initialized")
	}
	payload := remoteVaultSecurityAlertPayload{
		EventID: alert.EventID, OccurredAt: alert.OccurredAt.UTC(),
		RequestID: alert.RequestID, EventType: alert.EventType,
		Outcome: alert.Outcome, AbuseSignal: alert.AbuseSignal,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("encode Remote Vault security alert")
	}
	mac := hmac.New(sha256.New, w.secret)
	_, _ = mac.Write(body)
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, w.endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("create Remote Vault security alert request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "ghif-security-alerts/1")
	request.Header.Set("X-Ghif-Event-ID", alert.EventID)
	request.Header.Set("X-Ghif-Signature", signature)
	request.Header.Set("X-Ghif-Event-Timestamp", alert.OccurredAt.UTC().Format(time.RFC3339Nano))

	response, err := w.client.Do(request)
	if err != nil {
		return &remoteVaultSecurityAlertDeliveryError{code: "transport_error"}
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		code := "http_5xx"
		if response.StatusCode < http.StatusInternalServerError {
			code = "http_4xx"
		}
		return &remoteVaultSecurityAlertDeliveryError{code: code}
	}
	return nil
}

func remoteVaultSecurityAlertEventID(alert RemoteVaultSecurityAlert) string {
	value := alert.RequestID + "\x00" + alert.EventType + "\x00" + alert.AbuseSignal
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func remoteVaultSecurityAlertRetryDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	shift := attempts - 1
	if shift > 4 {
		shift = 4
	}
	delay := time.Minute * time.Duration(1<<shift)
	if delay > 15*time.Minute {
		return 15 * time.Minute
	}
	return delay
}

func remoteVaultSecurityAlertErrorCode(err error) string {
	var deliveryErr *remoteVaultSecurityAlertDeliveryError
	if errors.As(err, &deliveryErr) {
		return deliveryErr.code
	}
	return "delivery_error"
}

func (s *Service) RunRemoteVaultSecurityAlertDelivery(
	ctx context.Context,
	sender RemoteVaultSecurityAlertSender,
	interval time.Duration,
	logger *slog.Logger,
) error {
	if s == nil || s.repository == nil || sender == nil {
		return errors.New("invalid Remote Vault security alert delivery dependencies")
	}
	if interval <= 0 {
		interval = remoteVaultSecurityAlertInterval
	}
	if logger == nil {
		logger = slog.Default()
	}
	deliverPending := func() {
		alerts, err := s.repository.ClaimRemoteVaultSecurityAlerts(
			ctx, time.Now().UTC(), remoteVaultSecurityAlertBatchSize, remoteVaultSecurityAlertLeaseDuration,
		)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				logger.Error("Remote Vault security alert claim failed", "error_type", fmt.Sprintf("%T", err))
			}
			return
		}
		for _, alert := range alerts {
			if ctx.Err() != nil {
				return
			}
			sendCtx, cancel := context.WithTimeout(ctx, remoteVaultSecurityAlertTimeout)
			sendErr := sender.Send(sendCtx, alert)
			cancel()
			now := time.Now().UTC()
			if sendErr != nil {
				code := remoteVaultSecurityAlertErrorCode(sendErr)
				_, updateErr := s.repository.RetryRemoteVaultSecurityAlert(
					ctx, alert, now.Add(remoteVaultSecurityAlertRetryDelay(alert.Attempts)), code, now,
				)
				if updateErr != nil {
					logger.Error("Remote Vault security alert retry scheduling failed", "event_id", alert.EventID, "error_type", fmt.Sprintf("%T", updateErr))
				} else {
					logger.Warn("Remote Vault security alert delivery deferred", "event_id", alert.EventID, "error_code", code, "attempt", alert.Attempts)
				}
				continue
			}
			delivered, updateErr := s.repository.MarkRemoteVaultSecurityAlertDelivered(ctx, alert, now)
			if updateErr != nil {
				logger.Error("Remote Vault security alert acknowledgement failed", "event_id", alert.EventID, "error_type", fmt.Sprintf("%T", updateErr))
			} else if !delivered {
				logger.Warn("Remote Vault security alert lease expired before acknowledgement", "event_id", alert.EventID)
			} else {
				logger.Info("Remote Vault security alert delivered", "event_id", alert.EventID, "attempt", alert.Attempts)
			}
		}
	}
	deliverPending()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			deliverPending()
		}
	}
}
