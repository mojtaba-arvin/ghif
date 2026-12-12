package recordings

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ghif/internal/identity"
)

type remoteVaultRecordingResponse struct {
	RecordingID       string     "json:\"recording_id\""
	State             string     "json:\"state\""
	CreatedAt         time.Time  "json:\"created_at\""
	RecordedAt        *time.Time "json:\"recorded_at,omitempty\""
	ExpectedSizeBytes *int64     "json:\"expected_size_bytes\""
	SizeBytes         *int64     "json:\"size_bytes\""
	SHA256            *string    "json:\"sha256\""
	ContentType       *string    "json:\"content_type\""
	DurationMS        *int64     "json:\"duration_ms,omitempty\""
	ErrorCode         *string    "json:\"error_code,omitempty\""
}

type remoteVaultRecordingPageResponse struct {
	Items      []remoteVaultRecordingResponse "json:\"items\""
	NextCursor *string                        "json:\"next_cursor\""
	Limit      int                            "json:\"limit\""
}

type remoteVaultUploadCreateRequest struct {
	ExpectedSizeBytes int64      `json:"expected_size_bytes"`
	ExpectedSHA256    string     `json:"expected_sha256"`
	ContentTypeHint   string     `json:"content_type_hint,omitempty"`
	RecordedAt        *time.Time `json:"recorded_at,omitempty"`
	DurationMS        *int64     `json:"duration_ms,omitempty"`
}

type remoteVaultUploadSessionResponse struct {
	UploadID      string                           `json:"upload_id"`
	RecordingID   string                           `json:"recording_id"`
	State         string                           `json:"state"`
	PartSizeBytes int64                            `json:"part_size_bytes"`
	PartCount     int                              `json:"part_count"`
	ExpiresAt     time.Time                        `json:"expires_at"`
	ReceivedParts []remoteVaultPartReceiptResponse `json:"received_parts"`
}

type remoteVaultPartReceiptResponse struct {
	PartNumber int       `json:"part_number"`
	SizeBytes  int64     `json:"size_bytes"`
	SHA256     string    `json:"sha256"`
	ReceivedAt time.Time `json:"received_at"`
}

// NewRemoteVaultRecordingHandler exposes the opt-in Remote Vault recording projection.
func NewRemoteVaultRecordingHandler(service *MetadataService, authentication *identity.Service) http.Handler {
	return NewRemoteVaultRecordingHandlerWithUploads(service, nil, authentication)
}

// NewRemoteVaultRecordingHandlerWithUploads adds the opt-in upload-session projection to metadata routes.
func NewRemoteVaultRecordingHandlerWithUploads(service *MetadataService, uploadService *Service, authentication *identity.Service) http.Handler {
	mux := http.NewServeMux()
	read := func(handler http.Handler) http.Handler {
		return authentication.RequireRemoteVaultScope(identity.ScopeVaultRead, handler)
	}
	write := func(handler http.Handler) http.Handler {
		return authentication.RequireRemoteVaultScope(identity.ScopeVaultWrite, handler)
	}
	mux.Handle("POST /v1/recordings", write(http.HandlerFunc(service.handleRemoteVaultCreate)))
	mux.Handle("GET /v1/recordings", read(http.HandlerFunc(service.handleRemoteVaultList)))
	mux.Handle("GET /v1/recordings/{recordingID}", read(http.HandlerFunc(service.handleRemoteVaultGet)))
	uploadRoute := func(scope string, handler func(*Service, http.ResponseWriter, *http.Request)) http.Handler {
		return authentication.RequireRemoteVaultScope(scope, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if uploadService == nil {
				identity.WriteRemoteVaultError(w, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", true)
				return
			}
			handler(uploadService, w, r)
		}))
	}
	mux.Handle("GET /v1/recordings/{recordingID}/content", uploadRoute(identity.ScopeVaultRead, (*Service).handleRemoteVaultMedia))
	mux.Handle("POST /v1/recordings/{recordingID}/uploads", uploadRoute(identity.ScopeVaultWrite, (*Service).handleRemoteVaultUploadCreate))
	mux.Handle("GET /v1/uploads/{uploadID}", uploadRoute(identity.ScopeVaultRead, (*Service).handleRemoteVaultUploadGet))
	mux.Handle("PUT /v1/uploads/{uploadID}/parts/{partNumber}", uploadRoute(identity.ScopeVaultWrite, (*Service).handleRemoteVaultUploadPart))
	mux.Handle("DELETE /v1/uploads/{uploadID}", uploadRoute(identity.ScopeVaultWrite, (*Service).handleRemoteVaultUploadCancel))
	mux.Handle("POST /v1/uploads/{uploadID}/complete", uploadRoute(identity.ScopeVaultWrite, (*Service).handleRemoteVaultUploadComplete))
	mux.Handle("DELETE /v1/recordings/{recordingID}", uploadRoute(identity.ScopeVaultWrite, (*Service).handleRemoteVaultRecordingDelete))
	mux.Handle("GET /v1/recording-deletions/{deletionID}", uploadRoute(identity.ScopeVaultRead, (*Service).handleRemoteVaultDeletionStatus))
	mux.Handle("/", read(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity.WriteRemoteVaultError(w, http.StatusNotFound, "NOT_FOUND", false)
	})))
	return mux
}

func decodeRemoteVaultRecordingJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	// Reject declared oversized bodies before json.Decoder can read or buffer them.
	if r.ContentLength > maxCreateBody {
		return ErrTooLarge
	}
	err := decodeRecordingJSON(w, r, destination)
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return ErrTooLarge
	}
	return err
}

func (s *Service) handleRemoteVaultUploadCreate(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	if principal.DeviceID == "" {
		identity.WriteRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}
	var request remoteVaultUploadCreateRequest
	if err := decodeRemoteVaultRecordingJSON(w, r, &request); err != nil {
		if errors.Is(err, ErrTooLarge) {
			identity.WriteRemoteVaultError(w, http.StatusRequestEntityTooLarge, "SIZE_LIMIT", false)
			return
		}
		identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	session, replayed, err := s.CreateSessionForRecording(
		r.Context(), principal.UserID, principal.DeviceID, r.PathValue("recordingID"),
		r.Header.Get("Idempotency-Key"),
		AttachUploadRequest{
			ExpectedSizeBytes: request.ExpectedSizeBytes,
			ExpectedSHA256:    request.ExpectedSHA256,
			ContentTypeHint:   request.ContentTypeHint,
			RecordedAt:        request.RecordedAt,
			DurationMS:        request.DurationMS,
		},
	)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeRemoteVaultRecordingJSON(w, status, remoteVaultUploadSessionResponse{
		UploadID: session.ID, RecordingID: session.RecordingID, State: session.Status,
		PartSizeBytes: session.PartSize, PartCount: session.ExpectedParts, ExpiresAt: session.ExpiresAt,
		ReceivedParts: []remoteVaultPartReceiptResponse{},
	})
}

func (s *MetadataService) handleRemoteVaultCreate(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	if principal.DeviceID == "" {
		identity.WriteRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}

	var request MetadataCreateRequest
	if err := decodeRemoteVaultRecordingJSON(w, r, &request); err != nil {
		if errors.Is(err, ErrTooLarge) {
			identity.WriteRemoteVaultError(w, http.StatusRequestEntityTooLarge, "SIZE_LIMIT", false)
			return
		}
		identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	recording, replayed, err := s.Create(
		r.Context(),
		principal.UserID,
		principal.DeviceID,
		r.Header.Get("Idempotency-Key"),
		request,
	)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	response, err := projectRemoteVaultRecording(recording)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeRemoteVaultRecordingJSON(w, status, response)
}

func (s *MetadataService) handleRemoteVaultList(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	limit := 0
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsedLimit, err := strconv.Atoi(rawLimit)
		if err != nil {
			identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
			return
		}
		limit = parsedLimit
	}
	page, err := s.List(r.Context(), principal.UserID, r.URL.Query().Get("cursor"), limit)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	items := make([]remoteVaultRecordingResponse, 0, len(page.Items))
	for _, recording := range page.Items {
		response, projectErr := projectRemoteVaultRecording(recording)
		if projectErr != nil {
			writeRemoteVaultRecordingError(w, projectErr)
			return
		}
		items = append(items, response)
	}
	writeRemoteVaultRecordingJSON(w, http.StatusOK, remoteVaultRecordingPageResponse{
		Items:      items,
		NextCursor: page.NextCursor,
		Limit:      page.Limit,
	})
}

func (s *MetadataService) handleRemoteVaultGet(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	recording, err := s.Get(r.Context(), principal.UserID, r.PathValue("recordingID"))
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	response, err := projectRemoteVaultRecording(recording)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	writeRemoteVaultRecordingJSON(w, http.StatusOK, response)
}

func projectRemoteVaultRecording(recording MetadataRecording) (remoteVaultRecordingResponse, error) {
	state := recording.Status
	errorCode := recording.ErrorCode
	switch recording.Status {
	case "created", "uploading", "finalizing", "deletion_pending", "deleted", "failed", "expired":
	case "uploaded":
		state = "available"
	case "cancelled":
		state = "failed"
		if errorCode == nil {
			cancelledCode := "UPLOAD_CANCELLED"
			errorCode = &cancelledCode
		}
	default:
		return remoteVaultRecordingResponse{}, ErrInvalidInput
	}
	return remoteVaultRecordingResponse{
		RecordingID:       recording.ID,
		State:             state,
		CreatedAt:         recording.CreatedAt,
		RecordedAt:        recording.RecordedAt,
		ExpectedSizeBytes: recording.ExpectedSizeBytes,
		SizeBytes:         recording.SizeBytes,
		SHA256:            recording.SHA256,
		ContentType:       recording.VerifiedContentType,
		DurationMS:        recording.DurationMS,
		ErrorCode:         errorCode,
	}, nil
}

func writeRemoteVaultRecordingError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidInput):
		identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
	case errors.Is(err, ErrNotFound):
		identity.WriteRemoteVaultError(w, http.StatusNotFound, "NOT_FOUND", false)
	case errors.Is(err, ErrPartConflict):
		identity.WriteRemoteVaultError(w, http.StatusConflict, "PART_CONFLICT", false)
	case errors.Is(err, ErrIdempotencyConflict):
		identity.WriteRemoteVaultError(w, http.StatusConflict, "IDEMPOTENCY_CONFLICT", false)
	case errors.Is(err, ErrMissingParts), errors.Is(err, ErrStateConflict), errors.Is(err, ErrConflict):
		identity.WriteRemoteVaultError(w, http.StatusConflict, "STATE_CONFLICT", false)
	case errors.Is(err, ErrQuotaExceeded):
		identity.WriteRemoteVaultError(w, http.StatusTooManyRequests, "RATE_LIMITED", true)
	case errors.Is(err, ErrRequestTimeout):
		identity.WriteRemoteVaultError(w, http.StatusRequestTimeout, "REQUEST_TIMEOUT", true)
	case errors.Is(err, ErrTooLarge):
		identity.WriteRemoteVaultError(w, http.StatusRequestEntityTooLarge, "SIZE_LIMIT", false)
	case errors.Is(err, ErrInvalidMedia):
		identity.WriteRemoteVaultError(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA", false)
	case errors.Is(err, ErrChecksumMismatch):
		identity.WriteRemoteVaultError(w, http.StatusUnprocessableEntity, "INTEGRITY_MISMATCH", false)
	case errors.Is(err, ErrStorageUnavailable):
		identity.WriteRemoteVaultError(w, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", true)
	default:
		identity.WriteRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
	}
}

func writeRemoteVaultRecordingJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

const remoteVaultMaxRangeBytes int64 = 8 << 20

func (s *Service) handleRemoteVaultMedia(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	if principal.DeviceID == "" {
		identity.WriteRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}
	file, size, sha256Hex, err := s.materializeVerifiedMedia(r.Context(), principal.UserID, principal.DeviceID, r.PathValue("recordingID"))
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()

	etag := "\"sha256-" + sha256Hex + "\""
	start, length, status := int64(0), size, http.StatusOK
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	if rangeHeader != "" && (r.Header.Get("If-Range") == "" || r.Header.Get("If-Range") == etag) {
		var rangeErr error
		start, length, rangeErr = parseRemoteVaultByteRange(rangeHeader, size)
		if errors.Is(rangeErr, ErrTooLarge) {
			identity.WriteRemoteVaultError(w, http.StatusRequestEntityTooLarge, "SIZE_LIMIT", false)
			return
		}
		if rangeErr != nil {
			w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
			identity.WriteRemoteVaultError(w, http.StatusRequestedRangeNotSatisfiable, "RANGE_NOT_SATISFIABLE", false)
			return
		}
		status = http.StatusPartialContent
	}

	section := io.NewSectionReader(file, start, length)
	digest := sha256.New()
	if _, err = io.Copy(digest, section); err != nil {
		identity.WriteRemoteVaultError(w, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", true)
		return
	}
	if _, err = file.Seek(start, io.SeekStart); err != nil {
		identity.WriteRemoteVaultError(w, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", true)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(digest.Sum(nil))+":")
	w.Header().Set("Cache-Control", "private, no-store")
	if status == http.StatusPartialContent {
		w.Header().Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(start+length-1, 10)+"/"+strconv.FormatInt(size, 10))
	}
	w.WriteHeader(status)
	_, _ = io.CopyN(w, file, length)
}

func (s *Service) materializeVerifiedMedia(ctx context.Context, userID, deviceID, recordingID string) (*os.File, int64, string, error) {
	if !validUUID(recordingID) {
		return nil, 0, "", ErrNotFound
	}
	var objectKey, state, sha256Hex, contentType string
	var size int64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(object_key,''),status,COALESCE(actual_size,0),
		COALESCE(sha256_hex,''),COALESCE(content_type,'')
		FROM recordings WHERE id=$1 AND user_id=$2 AND device_id=$3`, recordingID, userID, deviceID).
		Scan(&objectKey, &state, &size, &sha256Hex, &contentType)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, "", ErrNotFound
	}
	if err != nil {
		return nil, 0, "", err
	}
	if state != "uploaded" || objectKey == "" || size <= 0 || size > s.limits.MaxBytes || len(sha256Hex) != 64 || contentType == "" {
		return nil, 0, "", ErrConflict
	}
	if _, err = hex.DecodeString(sha256Hex); err != nil {
		return nil, 0, "", ErrChecksumMismatch
	}
	head, err := s.store.Head(ctx, objectKey)
	if err != nil {
		return nil, 0, "", ErrStorageUnavailable
	}
	if head.Size != size || !storageInfoHasHash(head, sha256Hex) {
		return nil, 0, "", ErrChecksumMismatch
	}
	reader, err := s.store.Get(ctx, objectKey)
	if err != nil {
		return nil, 0, "", ErrStorageUnavailable
	}
	defer reader.Close()

	file, err := os.CreateTemp("", "ghif-remote-vault-media-*")
	if err != nil {
		return nil, 0, "", ErrStorageUnavailable
	}
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(reader, s.limits.MaxBytes+1))
	if copyErr != nil {
		cleanup()
		return nil, 0, "", ErrStorageUnavailable
	}
	if written != size || hex.EncodeToString(hash.Sum(nil)) != sha256Hex {
		cleanup()
		return nil, 0, "", ErrChecksumMismatch
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, 0, "", ErrStorageUnavailable
	}
	return file, size, sha256Hex, nil
}

func parseRemoteVaultByteRange(value string, size int64) (int64, int64, error) {
	if size <= 0 || !strings.HasPrefix(value, "bytes=") || strings.Contains(value, ",") {
		return 0, 0, ErrInvalidInput
	}
	spec := strings.TrimPrefix(value, "bytes=")
	parts := strings.Split(spec, "-")
	if len(parts) != 2 {
		return 0, 0, ErrInvalidInput
	}
	var start, end int64
	if parts[0] == "" {
		suffix, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, ErrInvalidInput
		}
		if suffix > size {
			suffix = size
		}
		start, end = size-suffix, size-1
	} else {
		parsedStart, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || parsedStart < 0 || parsedStart >= size {
			return 0, 0, ErrInvalidInput
		}
		start = parsedStart
		if parts[1] == "" {
			end = size - 1
		} else {
			parsedEnd, parseErr := strconv.ParseInt(parts[1], 10, 64)
			if parseErr != nil || parsedEnd < start {
				return 0, 0, ErrInvalidInput
			}
			end = parsedEnd
			if end >= size {
				end = size - 1
			}
		}
	}
	length := end - start + 1
	if length <= 0 {
		return 0, 0, ErrInvalidInput
	}
	if length > remoteVaultMaxRangeBytes {
		return 0, 0, ErrTooLarge
	}
	return start, length, nil
}
