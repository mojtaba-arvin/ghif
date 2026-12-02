package processing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

var (
	ErrNotFound = errors.New("processing job not found")
	ErrConflict = errors.New("processing job state conflict")
)

const workflowVersion = 1

type Options struct {
	Lease       time.Duration
	PollInterval time.Duration
	JobTimeout  time.Duration
	HTTPTimeout time.Duration
	MaxAttempts int
}

type Job struct {
	ID                  string
	RecordingID         string
	ObjectKey           string
	ContentType         string
	Size                int64
	SHA256              string
	State               string
	Attempts            int
	MaxAttempts         int
	LeaseToken          string
	IdempotencyKey      string
	ProviderSessionID   string
	ProviderJobID       string
	CancelRequested     bool
	DeadlineAt          *time.Time
}

type JobStatus struct {
	ID            string     `json:"id"`
	RecordingID   string     `json:"recording_id"`
	State         string     `json:"state"`
	Attempts      int        `json:"attempts"`
	MaxAttempts   int        `json:"max_attempts"`
	LastErrorCode string     `json:"last_error_code,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	CompletedAt   *time.Time `json:"completed_at,omitempty"`
}

type CreateRequest struct {
	ExpectedSize   int64
	ExpectedSHA256 string
	ContentType    string
	SourceKind     string
}

type ProviderSession struct {
	SessionID string
	State     string
	UploadURL string
}

type ProviderJob struct {
	SessionID string
	JobID     string
	State     string
}

type ProviderJobStatus struct {
	JobID         string
	State         string
	Attempts      int
	MaxAttempts   int
	LastErrorCode string
}

type ProviderFailure struct {
	Code      string
	Retryable bool
}

type ProviderStatus struct {
	SessionID string
	State     string
	Job       *ProviderJobStatus
	Failure   *ProviderFailure
}

type Provider interface {
	Create(context.Context, CreateRequest, string) (ProviderSession, error)
	Upload(context.Context, string, io.Reader, int64) error
	Finalize(context.Context, string) (ProviderJob, error)
	Status(context.Context, string) (ProviderStatus, error)
	Cancel(context.Context, string) error
}

type ProviderError struct {
	Code       string
	Retryable  bool
	StatusCode int
}

func (e *ProviderError) Error() string {
	if e == nil {
		return "processing provider error"
	}
	return fmt.Sprintf("processing provider error: %s", e.Code)
}
