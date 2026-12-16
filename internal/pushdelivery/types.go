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
	ErrNoWork           = errors.New("no push delivery work available")
	ErrUnregistered     = errors.New("push token registration is unavailable")
	ErrDuplicateReceipt = errors.New("duplicate push delivery receipt")
	ErrReceiptConflict  = errors.New("push delivery receipt conflicts with an earlier event")
	ErrInvalidDelivery  = errors.New("invalid push delivery")
	ErrInvalidReceipt   = errors.New("invalid push delivery receipt")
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
	Attempts          int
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

func validNotification(value Notification) bool {
	if strings.TrimSpace(value.Title) == "" || len(value.Title) > 128 ||
		strings.TrimSpace(value.Body) == "" || len(value.Body) > 1024 ||
		strings.TrimSpace(value.Category) == "" || len(value.Category) > 64 ||
		len(value.Data) > 16 {
		return false
	}
	for key, item := range value.Data {
		if strings.TrimSpace(key) == "" || len(key) > 64 || len(item) > 256 ||
			strings.ContainsAny(key, "\r\n") || strings.ContainsAny(item, "\r\n") {
			return false
		}
	}
	return true
}

func CanTransition(from, to State) bool {
	switch from {
	case StateQueued:
		return to == StateSubmitted || to == StatePermanentFailure || to == StateUnregistered
	case StateSubmitted:
		return to == StateProviderAccepted || to == StateRetryableFailure ||
			to == StatePermanentFailure || to == StateUnregistered || to == StateUnknown
	case StateRetryableFailure:
		return to == StateSubmitted || to == StatePermanentFailure ||
			to == StateUnregistered || to == StateUnknown
	case StateProviderAccepted:
		return to == StateDelivered || to == StatePermanentFailure ||
			to == StateUnregistered || to == StateUnknown
	case StateUnknown:
		return to == StateDelivered || to == StatePermanentFailure || to == StateUnregistered
	default:
		return false
	}
}
