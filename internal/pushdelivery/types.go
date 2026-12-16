package pushdelivery

import (
	"context"
	"errors"
	"strings"
	"time"
)

type State string

const (
	StateQueued           State = "queued"
	StateSubmitted        State = "submitted"
	StateProviderAccepted State = "provider_accepted"
	StateDelivered        State = "delivered"
	StateRetryableFailure State = "retryable_failure"
	StatePermanentFailure State = "permanent_failure"
	StateUnregistered     State = "unregistered"
	StateUnknown          State = "unknown"
)

var (
	ErrNoWork              = errors.New("no push delivery work available")
	ErrUnregistered        = errors.New("push token registration is unavailable")
	ErrDuplicateReceipt    = errors.New("duplicate push delivery receipt")
	ErrReceiptConflict     = errors.New("push delivery receipt conflicts with an earlier event")
	ErrIdempotencyConflict = errors.New("push delivery idempotency key conflicts with an earlier request")
	ErrLeaseLost           = errors.New("push delivery lease is no longer owned by this worker")
	ErrInvalidDelivery     = errors.New("invalid push delivery")
	ErrInvalidReceipt      = errors.New("invalid push delivery receipt")
)

type Notification struct {
	Category   string `json:"category"`
	ResourceID string `json:"resource_id,omitempty"`
}

type Delivery struct {
	ID                string
	UserID            string
	DeviceID          string
	Provider          string
	IdempotencyKey    string
	Notification      Notification
	State             State
	ProviderMessageID string
	Attempts          int
	MaxAttempts       int
}

type SendRequest struct {
	DeliveryID     string
	IdempotencyKey string
	Token          string
	Notification   Notification
	provider       string
}

func (r SendRequest) Provider() string {
	if r.DeliveryID == "" || r.IdempotencyKey == "" || r.Token == "" {
		return ""
	}
	return r.provider
}

type Submission struct {
	ProviderMessageID string
}

type Provider interface {
	Submit(context.Context, SendRequest) (Submission, error)
}

type ProviderRegistry interface {
	Provider(name string) (Provider, bool)
}

type ProviderError struct {
	Code         string
	Retryable    bool
	Unregistered bool
}

func (e *ProviderError) Error() string {
	return "push provider submission failed"
}

type Receipt struct {
	Provider          string
	EventID           string
	DeliveryID        string
	ProviderMessageID string
	State             State
	OccurredAt        time.Time
	PayloadHash       []byte
}

type VerifiedReceipt struct {
	Receipt
}

type ReceiptVerifier interface {
	Verify(context.Context, Receipt) (VerifiedReceipt, error)
}

type Enqueuer interface {
	Enqueue(context.Context, string, string, string, string, Notification) (Delivery, error)
}

type Store interface {
	Claim(context.Context, string, time.Duration) (Delivery, string, error)
	MarkAccepted(context.Context, string, string, string) error
	MarkRetryable(context.Context, string, string, string, time.Time) error
	MarkPermanentFailure(context.Context, string, string, string) error
	MarkUnregistered(context.Context, string, string, string) error
	MarkUnknown(context.Context, string, string, string) error
	ApplyReceipt(context.Context, VerifiedReceipt) error
}

type TokenSource interface {
	Resolve(context.Context, string, string, string) (string, error)
	RevokeIfMatches(context.Context, string, string, string, string) error
}

type RetryPolicy struct {
	BaseDelay time.Duration
	MaxDelay  time.Duration
}

func validNotification(value Notification) bool {
	if value.Category != "recording_ready" && value.Category != "recording_failed" &&
		value.Category != "account_security" && value.Category != "generic" {
		return false
	}
	if len(value.ResourceID) > 128 {
		return false
	}
	for _, r := range value.ResourceID {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' || r == ':') {
			return false
		}
	}
	return strings.TrimSpace(value.ResourceID) == value.ResourceID
}

func CanTransition(from, to State) bool {
	switch from {
	case StateQueued:
		return to == StateSubmitted || to == StatePermanentFailure || to == StateUnregistered
	case StateSubmitted:
		return to == StateProviderAccepted || to == StateRetryableFailure ||
			to == StatePermanentFailure || to == StateUnregistered || to == StateUnknown || to == StateDelivered
	case StateRetryableFailure:
		return to == StateSubmitted || to == StatePermanentFailure ||
			to == StateUnregistered || to == StateUnknown || to == StateDelivered
	case StateProviderAccepted:
		return to == StateDelivered || to == StatePermanentFailure ||
			to == StateUnregistered || to == StateUnknown
	case StateUnknown:
		return to == StateDelivered || to == StatePermanentFailure || to == StateUnregistered
	default:
		return false
	}
}
