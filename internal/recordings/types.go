package recordings

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

var (
	ErrInvalidInput        = errors.New("invalid recording request")
	ErrNotFound            = errors.New("recording not found")
	ErrConflict            = errors.New("recording state conflict")
	ErrPartConflict        = errors.Join(ErrConflict, errors.New("upload part conflicts with an already stored part"))
	ErrIdempotencyConflict = errors.Join(ErrConflict, errors.New("idempotency key conflicts with an earlier request"))
	ErrMissingParts        = errors.Join(ErrConflict, errors.New("upload is missing one or more durable parts"))
	ErrStateConflict       = errors.New("recording lifecycle state conflict")
	ErrTooLarge            = errors.New("recording upload too large")
	ErrQuotaExceeded       = errors.New("per-user staged upload quota exceeded")
	ErrChecksumMismatch    = errors.New("recording checksum mismatch")
	ErrStorageUnavailable  = errors.New("recording storage unavailable")
	ErrRequestTimeout      = errors.New("recording request body read timed out")
	ErrCleanupPending      = errors.New("recording cleanup remains pending")
	ErrInvalidMedia        = errors.New("recording media validation failed")
)

type Limits struct {
	MaxBytes              int64
	MaxStagedBytesPerUser int64
	PartBytes             int64
	MaxParts              int
	SessionTTL            time.Duration
	Retention             time.Duration
	MaxDuration           time.Duration
}

type CreateRequest struct {
	ContentType    string `json:"content_type"`
	ExpectedSize   int64  `json:"expected_size"`
	ExpectedSHA256 string `json:"expected_sha256"`
	DurationMS     int64  `json:"duration_ms"`
}

// AttachUploadRequest declares the upload metadata for an existing metadata-only recording.
type AttachUploadRequest struct {
	ExpectedSizeBytes int64
	ExpectedSHA256    string
	ContentTypeHint   string
	RecordedAt        *time.Time
	DurationMS        *int64
}

type Session struct {
	ID             string    `json:"id"`
	RecordingID    string    `json:"recording_id"`
	Status         string    `json:"status"`
	ContentType    string    `json:"content_type"`
	ExpectedSize   int64     `json:"expected_size"`
	ExpectedSHA256 string    `json:"expected_sha256"`
	PartSize       int64     `json:"part_size"`
	ExpectedParts  int       `json:"expected_parts"`
	ExpiresAt      time.Time `json:"expires_at"`
	CreatedAt      time.Time `json:"created_at"`
}

type Recording struct {
	ID          string     `json:"id"`
	Status      string     `json:"status"`
	ContentType string     `json:"content_type"`
	Size        int64      `json:"size"`
	SHA256      string     `json:"sha256,omitempty"`
	DurationMS  int64      `json:"duration_ms,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UploadedAt  *time.Time `json:"uploaded_at,omitempty"`
	DeletedAt   *time.Time `json:"deleted_at,omitempty"`
}

type RecordingEvent struct {
	EventType  string    `json:"event_type"`
	FromStatus string    `json:"from_status,omitempty"`
	ToStatus   string    `json:"to_status"`
	ActorType  string    `json:"actor_type"`
	CreatedAt  time.Time `json:"created_at"`
}

type MediaValidation struct {
	RecordingID         string    `json:"recording_id"`
	State               string    `json:"state"`
	DeclaredContentType string    `json:"declared_content_type"`
	DeclaredDurationMS  *int64    `json:"declared_duration_ms"`
	VerifiedContentType string    `json:"verified_content_type,omitempty"`
	ContainerFormat     string    `json:"container_format,omitempty"`
	Codec               string    `json:"codec,omitempty"`
	SampleRate          int       `json:"sample_rate,omitempty"`
	Channels            int       `json:"channels,omitempty"`
	BitsPerSample       int       `json:"bits_per_sample,omitempty"`
	VerifiedDurationMS  int64     `json:"verified_duration_ms,omitempty"`
	DataBytes           int64     `json:"data_bytes,omitempty"`
	MetadataBytes       int64     `json:"metadata_bytes,omitempty"`
	ContentTypeMismatch bool      `json:"content_type_mismatch"`
	DurationMismatch    bool      `json:"duration_mismatch"`
	ErrorCode           string    `json:"error_code,omitempty"`
	ValidatedAt         time.Time `json:"validated_at"`
}

type PartReceipt struct {
	PartNumber int       `json:"part_number"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256"`
	Status     string    `json:"status"`
	ReceivedAt time.Time `json:"-"`
}

type RecordingDeletionTombstoneWriter interface {
	AppendRecordingDeleted(userID, recordingID, reasonCode string) error
}

type Service struct {
	pool            *pgxpool.Pool
	store           objectstore.Store
	limits          Limits
	tombstoneWriter RecordingDeletionTombstoneWriter
	crashHook       func(string)
}

// crashAt is a nil-by-default fault-injection seam used by process-crash integration tests.
func (s *Service) crashAt(point string) {
	if s.crashHook != nil {
		s.crashHook(point)
	}
}

func (s *Service) SetRecordingDeletionTombstoneWriter(writer RecordingDeletionTombstoneWriter) {
	s.tombstoneWriter = writer
}

func NewService(pool *pgxpool.Pool, store objectstore.Store, limits Limits) (*Service, error) {
	if pool == nil || store == nil || limits.MaxBytes < 16 || limits.PartBytes < 16 ||
		limits.PartBytes > limits.MaxBytes || limits.MaxParts <= 0 ||
		(limits.MaxBytes-1)/limits.PartBytes+1 > int64(limits.MaxParts) ||
		limits.SessionTTL <= 0 || limits.Retention <= 0 || limits.MaxDuration <= 0 {
		return nil, errors.New("invalid recording service dependencies or limits")
	}
	if limits.MaxStagedBytesPerUser == 0 {
		if limits.MaxBytes > int64(^uint64(0)>>1)/3 {
			return nil, errors.New("per-user staged upload quota overflows")
		}
		limits.MaxStagedBytesPerUser = limits.MaxBytes * 3
	}
	if limits.MaxStagedBytesPerUser < limits.MaxBytes {
		return nil, errors.New("per-user staged upload quota must be at least one maximum-sized upload")
	}
	return &Service{pool: pool, store: store, limits: limits}, nil
}

func (s *Service) ValidateCreateRequest(request CreateRequest) error {
	request.ContentType = normalizeContentType(request.ContentType)
	if !allowedContentType(request.ContentType) || request.ExpectedSize < 16 || request.ExpectedSize > s.limits.MaxBytes ||
		!validSHA256(request.ExpectedSHA256) || request.DurationMS <= 0 ||
		request.DurationMS > int64(s.limits.MaxDuration/time.Millisecond) {
		return ErrInvalidInput
	}
	return nil
}

func normalizeContentType(value string) string {
	return strings.ToLower(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
}

func allowedContentType(value string) bool {
	switch value {
	case "audio/aac", "audio/amr", "audio/flac", "audio/mp4", "audio/mpeg", "audio/ogg", "audio/wav", "audio/webm":
		return true
	default:
		return false
	}
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func expectedPartSize(session Session, partNumber int) (int64, error) {
	if partNumber < 1 || partNumber > session.ExpectedParts {
		return 0, ErrInvalidInput
	}
	offset := int64(partNumber-1) * session.PartSize
	remaining := session.ExpectedSize - offset
	if remaining <= 0 {
		return 0, ErrInvalidInput
	}
	if remaining > session.PartSize {
		return session.PartSize, nil
	}
	return remaining, nil
}

func newObjectKey(prefix string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate object key: %w", err)
	}
	return prefix + "/" + hex.EncodeToString(raw[:]), nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func storageInfoHasHash(info objectstore.ObjectInfo, expected string) bool {
	for key, value := range info.Metadata {
		normalized := strings.ToLower(strings.TrimPrefix(strings.ToLower(key), "x-amz-meta-"))
		if normalized == "sha256" && strings.EqualFold(value, expected) {
			return true
		}
	}
	return false
}

func newUUID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate recording identifier: %w", err)
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(raw[:])
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

func validUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	compact := value[:8] + value[9:13] + value[14:18] + value[19:23] + value[24:]
	decoded, err := hex.DecodeString(compact)
	return err == nil && len(decoded) == 16
}
