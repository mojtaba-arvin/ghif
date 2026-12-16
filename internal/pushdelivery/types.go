package pushdelivery

import (
	"context"
	"errors"
	"time"
)

type State string

const (
	StateQueued            State = "queued"
	StateSubmitted         State = "submitted"
	StateProviderAccepted  State = "provider_accepted"
	StateDelivered         State = "delivered"
	StateRetryableFailure  State = "retryable_failure"
	StatePermanentFailure  State = "permanent_failure"
	StateUnregistered      State = "unregistered"
	StateUnknown           State = "unknown"
)

var (
	ErrNoWork            = errors.New("no push delivery work available")
	ErrUnregistered      = errors.New("push token registration is unavailable")
	ErrDuplicateReceipt  = errors.New("duplicate push delivery receipt")
	ErrReceiptConflict   = errors.New("push delivery receipt conflicts with an earlier event")
	ErrInvalidDelivery   = errors.New("invalid push delivery")
	ErrInvalidReceipt    = errors.New("invalid push delivery receipt")
)

type Notification struct {
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Category string            `json:"category"`
	Data     map[string]string `json:"data,omitempty"`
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
	Attempts           int
}

type SendRequest struct {
	DeliveryID     string
	IdempotencyKey string
	Token          string
	Notification   Notification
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
	Revoke(context.Context, string, string, string) error
}

type RetryPolicy struct {
	BaseDelay time.Duration
	MaxDelay  time.Duration
}
