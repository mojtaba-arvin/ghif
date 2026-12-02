package processing

import (
	"context"
	"errors"
	"io"
	"time"
)

const (
	DefaultWorkflowVersion = "speech-v1"
	DefaultMaxAttempts     = 5
)

var (
	ErrVerifiedMediaMismatch    = errors.New("verified media integrity mismatch")
	ErrInvalidProviderResponse  = errors.New("invalid provider response")
	ErrUnsafeUploadURL          = errors.New("unsafe provider upload url")
	ErrProviderResponseTooLarge = errors.New("provider response too large")
	ErrNoJob                    = errors.New("no processing job available")
)

type CreateRequest struct {
	ExpectedSizeBytes int64
	ExpectedSHA256    string
	ContentTypeHint   string
	SourceKind        string
}

type Session struct {
	ID                string
	State             string
	UploadURL         string
	ExpectedSizeBytes int64
	ExpectedSHA256    string
}

type AcceptedJob struct {
	SessionID string
	JobID     string
	State     string
}

type JobStatus struct {
	ID            string
	State         string
	Attempts      int
	MaxAttempts   int
	LastErrorCode string
}

type Failure struct {
	Code      string
	Retryable bool
}

type Status struct {
	SessionID string
	State     string
	Job       *JobStatus
	Failure   *Failure
}

type Provider interface {
	Create(context.Context, CreateRequest, string) (Session, error)
	Upload(context.Context, Session, io.Reader, int64) error
	Finalize(context.Context, Session) (AcceptedJob, error)
	Status(context.Context, string) (Status, error)
	Cancel(context.Context, string) error
}

type VerifiedMedia struct {
	Body        io.ReadCloser
	Size        int64
	SHA256      string
	ContentType string
}

type VerifiedMediaSource interface {
	OpenVerified(context.Context, string, string, string) (VerifiedMedia, error)
}

type RetryPolicy struct {
	BaseDelay time.Duration
	MaxDelay  time.Duration
}
