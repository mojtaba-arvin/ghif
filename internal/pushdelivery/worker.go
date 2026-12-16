package pushdelivery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Worker struct {
	store     Store
	tokens    TokenSource
	providers ProviderRegistry
	verifiers map[string]ReceiptVerifier
	workerID  string
	lease     time.Duration
	retry     RetryPolicy
	now       func() time.Time
}

func NewWorker(store Store, tokens TokenSource, providers ProviderRegistry, verifiers map[string]ReceiptVerifier, workerID string, lease time.Duration, retry RetryPolicy) (*Worker, error) {
	if store == nil || tokens == nil || providers == nil || strings.TrimSpace(workerID) == "" ||
		lease <= 0 || retry.BaseDelay <= 0 || retry.MaxDelay < retry.BaseDelay {
		return nil, errors.New("invalid push delivery worker configuration")
	}
	copied := make(map[string]ReceiptVerifier, len(verifiers))
	for name, verifier := range verifiers {
		if (name != "apns" && name != "fcm") || verifier == nil {
			return nil, errors.New("invalid push receipt verifier configuration")
		}
		copied[name] = verifier
	}
	return &Worker{store: store, tokens: tokens, providers: providers, verifiers: copied, workerID: workerID, lease: lease, retry: retry, now: time.Now}, nil
}

func (w *Worker) RunOnce(ctx context.Context) error {
	delivery, leaseToken, err := w.store.Claim(ctx, w.workerID, w.lease)
	if errors.Is(err, ErrNoWork) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("claim push delivery: %w", err)
	}
	if delivery.ID == "" || delivery.UserID == "" || delivery.DeviceID == "" ||
		(delivery.Provider != "apns" && delivery.Provider != "fcm") ||
		delivery.IdempotencyKey == "" || leaseToken == "" || delivery.Attempts < 0 ||
		!validNotification(delivery.Notification) {
		return w.store.MarkPermanentFailure(ctx, delivery.ID, leaseToken, "INVALID_DELIVERY")
	}

	token, err := w.tokens.Resolve(ctx, delivery.UserID, delivery.DeviceID, delivery.Provider)
	if err != nil {
		if errors.Is(err, ErrUnregistered) {
			return w.markUnregistered(ctx, delivery, leaseToken, "TOKEN_UNREGISTERED", "")
		}
		return w.markRetryable(ctx, delivery, leaseToken, "TOKEN_RESOLUTION_FAILED")
	}

	if strings.TrimSpace(token) == "" {
		return w.store.MarkPermanentFailure(ctx, delivery.ID, leaseToken, "TOKEN_SOURCE_RETURNED_EMPTY_TOKEN")
	}

	provider, ok := w.providers.Provider(delivery.Provider)
	if !ok || provider == nil {
		return w.store.MarkPermanentFailure(ctx, delivery.ID, leaseToken, "PROVIDER_UNAVAILABLE")
	}
	request := SendRequest{
		DeliveryID: delivery.ID, IdempotencyKey: delivery.IdempotencyKey,
		Token: token, Notification: delivery.Notification, provider: delivery.Provider,
	}
	submission, submitErr := provider.Submit(ctx, request)
	if submitErr != nil {
		var providerErr *ProviderError
		if errors.As(submitErr, &providerErr) {
			code := sanitizeCode(providerErr.Code)
			switch {
			case providerErr.Unregistered:
				return w.markUnregistered(ctx, delivery, leaseToken, code, token)
			case providerErr.Retryable:
				return w.markRetryable(ctx, delivery, leaseToken, code)
			default:
				return w.store.MarkPermanentFailure(ctx, delivery.ID, leaseToken, code)
			}
		}
		return w.markRetryable(ctx, delivery, leaseToken, "PROVIDER_REQUEST_FAILED")
	}
	if strings.TrimSpace(submission.ProviderMessageID) == "" {
		return w.store.MarkUnknown(ctx, delivery.ID, leaseToken, "MISSING_PROVIDER_MESSAGE_ID")
	}
	// A successful APNs/FCM submission is provider acceptance, not device delivery.
	return w.store.MarkAccepted(ctx, delivery.ID, leaseToken, submission.ProviderMessageID)
}

func (w *Worker) ApplyReceipt(ctx context.Context, receipt Receipt) error {
	if receipt.Provider != "apns" && receipt.Provider != "fcm" {
		return ErrInvalidReceipt
	}
	verifier := w.verifiers[receipt.Provider]
	if verifier == nil {
		return ErrInvalidReceipt
	}
	verified, err := verifier.Verify(ctx, receipt)
	if err != nil {
		return ErrInvalidReceipt
	}
	if verified.Provider != receipt.Provider || verified.EventID == "" ||
		verified.DeliveryID == "" || verified.ProviderMessageID == "" ||
		verified.OccurredAt.IsZero() || len(verified.PayloadHash) != 32 ||
		(verified.State != StateDelivered && verified.State != StatePermanentFailure &&
			verified.State != StateUnregistered && verified.State != StateUnknown) {
		return ErrInvalidReceipt
	}
	err = w.store.ApplyReceipt(ctx, verified)
	if errors.Is(err, ErrDuplicateReceipt) {
		return nil
	}
	return err
}

func (w *Worker) markUnregistered(ctx context.Context, delivery Delivery, leaseToken, code, token string) error {
	if token != "" {
		if err := w.tokens.RevokeIfMatches(ctx, delivery.UserID, delivery.DeviceID, delivery.Provider, token); err != nil {
			markErr := w.markRetryable(ctx, delivery, leaseToken, "TOKEN_REVOCATION_FAILED")
			if markErr != nil {
				return markErr
			}
			return err
		}
	}
	return w.store.MarkUnregistered(ctx, delivery.ID, leaseToken, code)
}

func (w *Worker) markRetryable(ctx context.Context, delivery Delivery, leaseToken, code string) error {
	delay := w.retry.BaseDelay
	for attempt := 1; attempt < delivery.Attempts && delay < w.retry.MaxDelay; attempt++ {
		if delay > w.retry.MaxDelay/2 {
			delay = w.retry.MaxDelay
			break
		}
		delay *= 2
	}
	if delay > w.retry.MaxDelay {
		delay = w.retry.MaxDelay
	}
	return w.store.MarkRetryable(ctx, delivery.ID, leaseToken, code, w.now().UTC().Add(delay))
}

func sanitizeCode(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" || len(value) > 64 {
		return "PROVIDER_REQUEST_FAILED"
	}
	for _, r := range value {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' {
			return "PROVIDER_REQUEST_FAILED"
		}
	}
	return value
}
