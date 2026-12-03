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
	ErrJobDeletionRequested     = errors.New("processing job was cancelled for deletion")
	ErrJobRetentionException    = errors.New("processing job is paused by a retention exception")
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

type ResultProvider interface {
	GetResult(context.Context, string, string, int, int, int) (IngestionResult, error)
}

type IngestionResult struct {
	SessionID string            `json:"session_id"`
	State     string            `json:"state"`
	ErrorCode string            `json:"error_code"`
	Result    *TranscriptResult `json:"result"`
}

type TranscriptResult struct {
	SchemaVersion string              `json:"schema_version"`
	TranscriptID  string              `json:"transcript_id"`
	Revision      int                 `json:"revision"`
	AssetID       string              `json:"asset_id"`
	Language      string              `json:"language"`
	Text          string              `json:"text"`
	Provider      string              `json:"provider"`
	Model         string              `json:"model"`
	ModelVersion  string              `json:"model_version"`
	AudioSHA256   string              `json:"audio_sha256"`
	GeneratedAt   time.Time           `json:"generated_at"`
	Speakers      []TranscriptSpeaker `json:"speakers"`
	Segments      []TranscriptSegment `json:"segments"`
	TotalSegments int                 `json:"total_segments"`
	Offset        int                 `json:"offset"`
	Limit         int                 `json:"limit"`
	NextOffset    *int                `json:"next_offset,omitempty"`
}

type TranscriptSpeaker struct {
	SpeakerID  string   `json:"speaker_id"`
	Label      string   `json:"label,omitempty"`
	Confidence *float64 `json:"confidence,omitempty"`
}

type TranscriptSegment struct {
	SegmentID  string           `json:"segment_id"`
	StartMS    int64            `json:"start_ms"`
	EndMS      int64            `json:"end_ms"`
	Text       string           `json:"text"`
	Confidence *float64         `json:"confidence,omitempty"`
	SpeakerID  *string          `json:"speaker_id,omitempty"`
	Words      []TranscriptWord `json:"words"`
}

type TranscriptWord struct {
	WordIndex  int      `json:"word_index"`
	StartMS    int64    `json:"start_ms"`
	EndMS      int64    `json:"end_ms"`
	Text       string   `json:"text"`
	Confidence *float64 `json:"confidence,omitempty"`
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
