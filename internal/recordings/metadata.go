package recordings

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	metadataCreateOperation = "recording.create"
	defaultMetadataPageSize = 20
	maxMetadataPageSize     = 100
	maxMetadataCursorLength = 2048
	metadataCursorTTL       = 15 * time.Minute
)

// MetadataService creates and reads durable recording metadata without depending on object storage.
type MetadataService struct {
	pool                  *pgxpool.Pool
	maxDuration           time.Duration
	cursorActiveKeyID     string
	cursorKeys            map[string][]byte
	cursorTTL             time.Duration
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
	UserID      string    `json:"u"`
	CreatedAt   time.Time `json:"c"`
	RecordingID string    `json:"r"`
	Limit       int       `json:"l"`
	FilterHash  string    `json:"f"`
	IssuedAt    time.Time `json:"iat"`
	ExpiresAt   time.Time `json:"exp"`
}

// NewMetadataService constructs the database-only metadata service. A cursor keyring is mandatory.
func NewMetadataService(pool *pgxpool.Pool, maxDuration time.Duration) (*MetadataService, error) {
	return nil, errors.New("Remote Vault metadata requires an explicit cursor keyring")
}

// NewMetadataServiceWithCursorKeys constructs the metadata service with an AEAD cursor keyring.
// Keep old keys during the cursor TTL when rotating; new cursors always use activeKeyID.
func NewMetadataServiceWithCursorKeys(pool *pgxpool.Pool, maxDuration time.Duration, activeKeyID string, keys map[string][]byte) (*MetadataService, error) {
	if pool == nil || maxDuration <= 0 || !validMetadataCursorKeyID(activeKeyID) || len(keys) == 0 || len(keys) > 4 {
		return nil, errors.New("invalid recording metadata dependencies or cursor keyring")
	}
	copied := make(map[string][]byte, len(keys))
	for keyID, key := range keys {
		if !validMetadataCursorKeyID(keyID) || len(key) != 32 {
			return nil, errors.New("cursor key IDs must be canonical and each key must be exactly 32 bytes")
		}
		copied[keyID] = append([]byte(nil), key...)
	}
	if _, ok := copied[activeKeyID]; !ok {
		return nil, errors.New("active cursor key ID is not present in the keyring")
	}
	return &MetadataService{
		pool: pool, maxDuration: maxDuration, cursorActiveKeyID: activeKeyID,
		cursorKeys: copied, cursorTTL: metadataCursorTTL,
	}, nil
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
		decoded, err := s.decodeMetadataCursor(userID, cursor, limit)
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
		nextCursor, encodeErr := s.encodeMetadataCursor(userID, last.CreatedAt, last.ID, limit)
		if encodeErr != nil {
			return MetadataRecordingPage{}, encodeErr
		}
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

func validMetadataCursorKeyID(value string) bool {
	if len(value) < 1 || len(value) > 32 {
		return false
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}

func metadataCursorFilterHash(limit int) string {
	sum := sha256.Sum256([]byte("remote-vault-recordings:v1:limit=" + strconv.Itoa(limit)))
	return hex.EncodeToString(sum[:])
}

func (s *MetadataService) encodeMetadataCursor(userID string, createdAt time.Time, recordingID string, limit int) (string, error) {
	key, ok := s.cursorKeys[s.cursorActiveKeyID]
	if !ok || len(key) != 32 || !validUUID(userID) || !validUUID(recordingID) || limit < 1 || limit > maxMetadataPageSize {
		return "", errors.New("metadata cursor keyring or cursor scope is unavailable")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	cursor := metadataCursor{
		UserID: userID, CreatedAt: createdAt.UTC(), RecordingID: recordingID,
		Limit: limit, FilterHash: metadataCursorFilterHash(limit),
		IssuedAt: now, ExpiresAt: now.Add(s.cursorTTL),
	}
	plaintext, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	aad := []byte("ghif.remote-vault.cursor.v1:" + s.cursorActiveKeyID)
	sealed := aead.Seal(nonce, nonce, plaintext, aad)
	return "v1." + s.cursorActiveKeyID + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (s *MetadataService) decodeMetadataCursor(userID, value string, limit int) (metadataCursor, error) {
	if len(value) == 0 || len(value) > maxMetadataCursorLength || limit < 1 || limit > maxMetadataPageSize {
		return metadataCursor{}, ErrInvalidInput
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] != "v1" || !validMetadataCursorKeyID(parts[1]) {
		return metadataCursor{}, ErrInvalidInput
	}
	key, ok := s.cursorKeys[parts[1]]
	if !ok || len(key) != 32 {
		return metadataCursor{}, ErrInvalidInput
	}
	sealed, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return metadataCursor{}, ErrInvalidInput
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return metadataCursor{}, ErrInvalidInput
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(sealed) < aead.NonceSize()+aead.Overhead() {
		return metadataCursor{}, ErrInvalidInput
	}
	nonce, ciphertext := sealed[:aead.NonceSize()], sealed[aead.NonceSize():]
	aad := []byte("ghif.remote-vault.cursor.v1:" + parts[1])
	plaintext, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return metadataCursor{}, ErrInvalidInput
	}
	var cursor metadataCursor
	if err = json.Unmarshal(plaintext, &cursor); err != nil ||
		cursor.UserID != userID || !validUUID(cursor.RecordingID) || cursor.CreatedAt.IsZero() ||
		cursor.Limit != limit || cursor.FilterHash != metadataCursorFilterHash(limit) ||
		cursor.IssuedAt.IsZero() || cursor.ExpiresAt.IsZero() {
		return metadataCursor{}, ErrInvalidInput
	}
	now := time.Now().UTC()
	if cursor.IssuedAt.After(now.Add(30*time.Second)) || !cursor.ExpiresAt.After(now) ||
		cursor.ExpiresAt.After(cursor.IssuedAt.Add(s.cursorTTL)) {
		return metadataCursor{}, ErrInvalidInput
	}
	return cursor, nil
}

func (s *MetadataService) CursorKeyIDs() []string {
	ids := make([]string, 0, len(s.cursorKeys))
	for id := range s.cursorKeys {
		ids = append(ids, id)
	}
	return ids
}
