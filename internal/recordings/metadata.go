package recordings

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	metadataCreateOperation = "recording.create"
	defaultMetadataPageSize = 20
	maxMetadataPageSize     = 100
	maxMetadataCursorLength = 2048
)

// MetadataService creates and reads durable recording metadata without depending on object storage.
type MetadataService struct {
	pool        *pgxpool.Pool
	maxDuration time.Duration
}

// MetadataCreateRequest contains client declarations; none of these fields are verified media facts.
type MetadataCreateRequest struct {
	RecordedAt      *time.Time "json:\"recorded_at,omitempty\""
	DurationMS      *int64     "json:\"duration_ms,omitempty\""
	ContentTypeHint string     "json:\"content_type_hint,omitempty\""
	ClientReference string     "json:\"client_reference,omitempty\""
}

// MetadataRecording is the domain representation of a recording, independent of an API projection.
type MetadataRecording struct {
	ID                  string
	Status              string
	CreatedAt           time.Time
	RecordedAt          *time.Time
	DurationMS          *int64
	ExpectedSizeBytes   *int64
	SizeBytes           *int64
	SHA256              *string
	VerifiedContentType *string
	ErrorCode           *string
}

// MetadataRecordingPage is a stable, subject-scoped page of recording domain resources.
type MetadataRecordingPage struct {
	Items      []MetadataRecording
	NextCursor *string
	Limit      int
}

type metadataRecordingRow struct {
	RecordingID       string
	Status            string
	CreatedAt         time.Time
	RecordedAt        *time.Time
	DurationMS        *int64
	ExpectedSizeBytes *int64
	SizeBytes         *int64
	SHA256            *string
	ContentType       *string
	ErrorCode         *string
}

type metadataQueryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

type metadataRowScanner interface {
	Scan(...any) error
}

type metadataCursor struct {
	UserID      string    "json:\"u\""
	CreatedAt   time.Time "json:\"c\""
	RecordingID string    "json:\"r\""
}

// NewMetadataService constructs the database-only metadata service. It deliberately has no object-store dependency.
func NewMetadataService(pool *pgxpool.Pool, maxDuration time.Duration) (*MetadataService, error) {
	if pool == nil || maxDuration <= 0 {
		return nil, errors.New("invalid recording metadata service dependencies or limits")
	}
	return &MetadataService{pool: pool, maxDuration: maxDuration}, nil
}

// Create creates a metadata-only recording or returns the existing resource for an idempotent replay.
func (s *MetadataService) Create(
	ctx context.Context,
	userID string,
	deviceID string,
	idempotencyKey string,
	request MetadataCreateRequest,
) (MetadataRecording, bool, error) {
	if !validUUID(userID) || !validUUID(deviceID) || !validMetadataIdempotencyKey(idempotencyKey) {
		return MetadataRecording{}, false, ErrInvalidInput
	}
	normalized, err := normalizeMetadataCreateRequest(request, s.maxDuration)
	if err != nil {
		return MetadataRecording{}, false, err
	}
	canonicalRequest, err := json.Marshal(normalized)
	if err != nil {
		return MetadataRecording{}, false, err
	}
	requestHash := sha256.Sum256(canonicalRequest)
	keyHash := sha256.Sum256([]byte(idempotencyKey))
	lockMaterial := append([]byte(userID+":"+metadataCreateOperation+":"), keyHash[:]...)
	lockDigest := sha256.Sum256(lockMaterial)
	lockKey := int64(binary.BigEndian.Uint64(lockDigest[:8]))

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MetadataRecording{}, false, err
	}
	defer tx.Rollback(ctx)

	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return MetadataRecording{}, false, err
	}
	var lockedDeviceID string
	err = tx.QueryRow(ctx, `SELECT id::text FROM devices
		WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL FOR UPDATE`, deviceID, userID).Scan(&lockedDeviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return MetadataRecording{}, false, ErrNotFound
	}
	if err != nil {
		return MetadataRecording{}, false, err
	}

	var storedRequestHash []byte
	var existingRecordingID string
	err = tx.QueryRow(ctx, `SELECT request_hash,recording_id::text
		FROM recording_metadata_idempotency
		WHERE user_id=$1 AND operation=$2 AND key_hash=$3
		FOR UPDATE`, userID, metadataCreateOperation, keyHash[:]).Scan(&storedRequestHash, &existingRecordingID)
	if err == nil {
		if subtle.ConstantTimeCompare(storedRequestHash, requestHash[:]) != 1 {
			return MetadataRecording{}, false, ErrIdempotencyConflict
		}
		recording, loadErr := loadMetadataRecording(ctx, tx, existingRecordingID, userID)
		if loadErr != nil {
			return MetadataRecording{}, false, loadErr
		}
		if err = tx.Commit(ctx); err != nil {
			return MetadataRecording{}, false, err
		}
		return recording, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return MetadataRecording{}, false, err
	}

	recordingID, err := newUUID()
	if err != nil {
		return MetadataRecording{}, false, err
	}
	var recordedAt any
	if normalized.RecordedAt != nil {
		recordedAt = *normalized.RecordedAt
	}
	var durationMS any
	if normalized.DurationMS != nil {
		durationMS = *normalized.DurationMS
	}
	var contentTypeHint any
	if normalized.ContentTypeHint != "" {
		contentTypeHint = normalized.ContentTypeHint
	}
	var clientReference any
	if normalized.ClientReference != "" {
		clientReference = normalized.ClientReference
	}
	_, err = tx.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,expected_sha256,
		duration_ms,recorded_at,content_type_hint,client_reference
	) VALUES($1,$2,$3,'created',NULL,NULL,NULL,$4,$5,$6,$7)`,
		recordingID, userID, deviceID, durationMS, recordedAt, contentTypeHint, clientReference)
	if err != nil {
		return MetadataRecording{}, false, err
	}
	if err = insertRecordingEvent(ctx, tx, recordingID, userID, deviceID, "created", "", "created", "user"); err != nil {
		return MetadataRecording{}, false, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO recording_metadata_idempotency(
		user_id,operation,key_hash,request_hash,device_id,recording_id
	) VALUES($1,$2,$3,$4,$5,$6)`,
		userID, metadataCreateOperation, keyHash[:], requestHash[:], deviceID, recordingID)
	if err != nil {
		return MetadataRecording{}, false, err
	}
	recording, err := loadMetadataRecording(ctx, tx, recordingID, userID)
	if err != nil {
		return MetadataRecording{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return MetadataRecording{}, false, err
	}
	return recording, false, nil
}

// Get returns a recording only when it belongs to the authenticated subject.
func (s *MetadataService) Get(ctx context.Context, userID, recordingID string) (MetadataRecording, error) {
	if !validUUID(userID) || !validUUID(recordingID) {
		return MetadataRecording{}, ErrNotFound
	}
	return loadMetadataRecording(ctx, s.pool, recordingID, userID)
}

// List returns a stable page ordered by creation time and recording ID, scoped to one subject.
func (s *MetadataService) List(ctx context.Context, userID, cursor string, limit int) (MetadataRecordingPage, error) {
	if !validUUID(userID) {
		return MetadataRecordingPage{}, ErrNotFound
	}
	if limit == 0 {
		limit = defaultMetadataPageSize
	}
	if limit < 1 || limit > maxMetadataPageSize {
		return MetadataRecordingPage{}, ErrInvalidInput
	}

	var cursorTime any
	var cursorID any
	if cursor != "" {
		decoded, err := decodeMetadataCursor(userID, cursor)
		if err != nil {
			return MetadataRecordingPage{}, err
		}
		cursorTime = decoded.CreatedAt
		cursorID = decoded.RecordingID
	}

	rows, err := s.pool.Query(ctx, `SELECT r.id::text,r.status,r.created_at,r.recorded_at,r.duration_ms,
		r.expected_size,r.actual_size,r.sha256_hex,
		CASE WHEN mv.state='accepted' THEN mv.verified_content_type ELSE NULL END,
		mv.error_code
		FROM recordings r
		LEFT JOIN recording_media_validations mv ON mv.recording_id=r.id
		WHERE r.user_id=$1
		AND ($2::timestamptz IS NULL OR (r.created_at,r.id)<($2::timestamptz,$3::uuid))
		ORDER BY r.created_at DESC,r.id DESC
		LIMIT $4`, userID, cursorTime, cursorID, limit+1)
	if err != nil {
		return MetadataRecordingPage{}, err
	}
	defer rows.Close()

	items := make([]MetadataRecording, 0, limit+1)
	for rows.Next() {
		row, scanErr := scanMetadataRecordingRow(rows)
		if scanErr != nil {
			return MetadataRecordingPage{}, scanErr
		}
		recording := metadataRecordingFromRow(row)
		items = append(items, recording)
	}
	if err = rows.Err(); err != nil {
		return MetadataRecordingPage{}, err
	}

	page := MetadataRecordingPage{Items: items, Limit: limit}
	if len(items) > limit {
		last := items[limit-1]
		nextCursor := encodeMetadataCursor(userID, last.CreatedAt, last.ID)
		page.NextCursor = &nextCursor
		page.Items = items[:limit]
	}
	return page, nil
}

func normalizeMetadataCreateRequest(request MetadataCreateRequest, maxDuration time.Duration) (MetadataCreateRequest, error) {
	if request.RecordedAt != nil {
		if request.RecordedAt.IsZero() {
			return MetadataCreateRequest{}, ErrInvalidInput
		}
		normalized := request.RecordedAt.UTC().Truncate(time.Microsecond)
		request.RecordedAt = &normalized
	}
	if request.DurationMS != nil &&
		(*request.DurationMS <= 0 || *request.DurationMS > int64(maxDuration/time.Millisecond)) {
		return MetadataCreateRequest{}, ErrInvalidInput
	}
	request.ContentTypeHint = strings.ToLower(strings.TrimSpace(request.ContentTypeHint))
	if len(request.ContentTypeHint) > 128 || len(request.ClientReference) > 128 {
		return MetadataCreateRequest{}, ErrInvalidInput
	}
	return request, nil
}

func validMetadataIdempotencyKey(value string) bool {
	if len(value) < 16 || len(value) > 128 {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x21 || value[i] > 0x7e {
			return false
		}
	}
	return true
}

func loadMetadataRecording(ctx context.Context, queryer metadataQueryRower, recordingID, userID string) (MetadataRecording, error) {
	row, err := scanMetadataRecordingRow(queryer.QueryRow(ctx, `SELECT r.id::text,r.status,r.created_at,r.recorded_at,r.duration_ms,
		r.expected_size,r.actual_size,r.sha256_hex,
		CASE WHEN mv.state='accepted' THEN mv.verified_content_type ELSE NULL END,
		mv.error_code
		FROM recordings r
		LEFT JOIN recording_media_validations mv ON mv.recording_id=r.id
		WHERE r.id=$1 AND r.user_id=$2`, recordingID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return MetadataRecording{}, ErrNotFound
	}
	if err != nil {
		return MetadataRecording{}, err
	}
	return metadataRecordingFromRow(row), nil
}

func scanMetadataRecordingRow(scanner metadataRowScanner) (metadataRecordingRow, error) {
	var row metadataRecordingRow
	err := scanner.Scan(
		&row.RecordingID,
		&row.Status,
		&row.CreatedAt,
		&row.RecordedAt,
		&row.DurationMS,
		&row.ExpectedSizeBytes,
		&row.SizeBytes,
		&row.SHA256,
		&row.ContentType,
		&row.ErrorCode,
	)
	return row, err
}

func metadataRecordingFromRow(row metadataRecordingRow) MetadataRecording {
	return MetadataRecording{
		ID:                  row.RecordingID,
		Status:              row.Status,
		CreatedAt:           row.CreatedAt,
		RecordedAt:          row.RecordedAt,
		DurationMS:          row.DurationMS,
		ExpectedSizeBytes:   row.ExpectedSizeBytes,
		SizeBytes:           row.SizeBytes,
		SHA256:              row.SHA256,
		VerifiedContentType: row.ContentType,
		ErrorCode:           row.ErrorCode,
	}
}

func encodeMetadataCursor(userID string, createdAt time.Time, recordingID string) string {
	payload, _ := json.Marshal(metadataCursor{
		UserID:      userID,
		CreatedAt:   createdAt.UTC(),
		RecordingID: recordingID,
	})
	return base64.RawURLEncoding.EncodeToString(payload)
}

func decodeMetadataCursor(userID, value string) (metadataCursor, error) {
	if len(value) > maxMetadataCursorLength {
		return metadataCursor{}, ErrInvalidInput
	}
	payload, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return metadataCursor{}, ErrInvalidInput
	}
	var cursor metadataCursor
	if err = json.Unmarshal(payload, &cursor); err != nil ||
		cursor.UserID != userID || !validUUID(cursor.RecordingID) || cursor.CreatedAt.IsZero() {
		return metadataCursor{}, ErrInvalidInput
	}
	return cursor, nil
}
