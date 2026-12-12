package mediadelivery

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/identity"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

const maxDownloadRangeBytes int64 = 8 << 20

type Handler struct {
	pool     *pgxpool.Pool
	store    objectstore.Store
	maxBytes int64
}

func NewHTTPHandler(pool *pgxpool.Pool, store objectstore.Store, authentication *identity.Service, maxBytes int64) (http.Handler, error) {
	if pool == nil || store == nil || authentication == nil || maxBytes < 1 {
		return nil, errors.New("invalid media delivery dependencies")
	}
	handler := &Handler{pool: pool, store: store, maxBytes: maxBytes}
	return authentication.RequireAuth(http.HandlerFunc(handler.serve)), nil
}

type asset struct {
	status          string
	deleted         bool
	validationState string
	objectKey       string
	size            int64
	sha256          string
	mimeType        string
}

type byteRange struct {
	start int64
	end   int64
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok || principal.UserID == "" || principal.DeviceID == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	recordingID := r.PathValue("recordingID")
	if !validUUID(recordingID) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	tx, err := h.pool.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}
	defer tx.Rollback(context.Background())

	var item asset
	err = tx.QueryRow(r.Context(), `SELECT r.status,r.deleted_at IS NOT NULL,COALESCE(v.state,''),
		r.object_key,r.actual_size,r.sha256_hex,COALESCE(v.verified_content_type,'')
		FROM recordings r
		JOIN devices d ON d.id=r.device_id
		LEFT JOIN recording_media_validations v ON v.recording_id=r.id
		WHERE r.id=$1 AND r.user_id=$2 AND r.device_id=$3 AND d.revoked_at IS NULL
		FOR SHARE OF r`, recordingID, principal.UserID, principal.DeviceID).
		Scan(&item.status, &item.deleted, &item.validationState,
			&item.objectKey, &item.size, &item.sha256, &item.mimeType)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}
	if item.status != "uploaded" || item.deleted || item.validationState != "accepted" {
		if strings.HasPrefix(r.URL.Path, "/remote-vault/") {
			writeError(w, http.StatusConflict, "state_conflict")
		} else {
			writeError(w, http.StatusNotFound, "not_found")
		}
		return
	}
	if item.objectKey == "" || item.size < 1 || item.size > h.maxBytes || !validSHA256(item.sha256) || item.mimeType != "audio/wav" {
		writeError(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}

	info, err := h.store.Head(r.Context(), item.objectKey)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeStorageError(w, err)
		return
	}
	if info.Size != item.size || !metadataHasSHA256(info.Metadata, item.sha256) {
		writeError(w, http.StatusServiceUnavailable, "media_integrity_failed")
		return
	}
	verified, err := h.store.Get(r.Context(), item.objectKey)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeStorageError(w, err)
		return
	}
	hash := sha256.New()
	count, copyErr := io.Copy(hash, verified)
	closeErr := verified.Close()
	if copyErr != nil || closeErr != nil || count != item.size || hex.EncodeToString(hash.Sum(nil)) != item.sha256 {
		if r.Context().Err() != nil {
			return
		}
		writeError(w, http.StatusServiceUnavailable, "media_integrity_failed")
		return
	}

	etag := `"` + item.sha256 + `"`
	selectedRange, ranged, oversized, valid := requestedRange(r, etag, item.size)
	if oversized {
		writeError(w, http.StatusRequestEntityTooLarge, "size_limit")
		return
	}
	if !valid {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", item.size))
		writeError(w, http.StatusRequestedRangeNotSatisfiable, "invalid_range")
		return
	}

	body, err := h.store.Get(r.Context(), item.objectKey)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeStorageError(w, err)
		return
	}
	defer body.Close()

	disposition := "inline"
	if strings.HasPrefix(r.URL.Path, "/v1/recording-downloads/") {
		disposition = "attachment"
	}
	contentType := item.mimeType
	if strings.HasPrefix(r.URL.Path, "/remote-vault/") {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Vary", "Authorization")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", disposition+`; filename="recording-`+recordingID+`.wav"`)

	if !ranged {
		digestBytes, decodeErr := hex.DecodeString(item.sha256)
		if decodeErr != nil {
			writeError(w, http.StatusServiceUnavailable, "media_integrity_failed")
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(item.size, 10))
		w.Header().Set("Content-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(digestBytes)+":")
		w.WriteHeader(http.StatusOK)
		if _, err = io.CopyN(w, body, item.size); err != nil {
			return
		}
		_ = tx.Commit(r.Context())
		return
	}

	length := selectedRange.end - selectedRange.start + 1
	if _, err = io.CopyN(io.Discard, body, selectedRange.start); err != nil {
		writeError(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}
	rangeBytes := make([]byte, int(length))
	if _, err = io.ReadFull(body, rangeBytes); err != nil {
		writeError(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}
	rangeDigest := sha256.Sum256(rangeBytes)
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", selectedRange.start, selectedRange.end, item.size))
	w.Header().Set("Content-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(rangeDigest[:])+":")
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(rangeBytes)
	_ = tx.Commit(r.Context())
}

func requestedRange(r *http.Request, etag string, size int64) (byteRange, bool, bool, bool) {
	value := strings.TrimSpace(r.Header.Get("Range"))
	if value == "" {
		return byteRange{}, false, false, true
	}
	if ifRange := strings.TrimSpace(r.Header.Get("If-Range")); ifRange != "" && ifRange != etag {
		return byteRange{}, false, false, true
	}
	parsed, ok, oversized := parseRange(value, size)
	if oversized {
		return byteRange{}, false, true, true
	}
	if !ok {
		return byteRange{}, false, false, false
	}
	return parsed, true, false, true
}

func parseRange(value string, size int64) (byteRange, bool, bool) {
	if size <= 0 || !strings.HasPrefix(value, "bytes=") || strings.Contains(value, ",") {
		return byteRange{}, false, false
	}
	spec := strings.TrimPrefix(value, "bytes=")
	bounds := strings.Split(spec, "-")
	if len(bounds) != 2 {
		return byteRange{}, false, false
	}
	var start, end int64
	if bounds[0] == "" {
		suffix, err := strconv.ParseInt(bounds[1], 10, 64)
		if err != nil || suffix <= 0 {
			return byteRange{}, false, false
		}
		if suffix > size {
			suffix = size
		}
		start, end = size-suffix, size-1
	} else {
		parsedStart, err := strconv.ParseInt(bounds[0], 10, 64)
		if err != nil || parsedStart < 0 || parsedStart >= size {
			return byteRange{}, false, false
		}
		start = parsedStart
		if bounds[1] == "" {
			end = size - 1
		} else {
			parsedEnd, parseErr := strconv.ParseInt(bounds[1], 10, 64)
			if parseErr != nil || parsedEnd < start {
				return byteRange{}, false, false
			}
			end = parsedEnd
			if end >= size {
				end = size - 1
			}
		}
	}
	if end < start {
		return byteRange{}, false, false
	}
	if end-start+1 > maxDownloadRangeBytes {
		return byteRange{}, false, true
	}
	return byteRange{start: start, end: end}, true, false
}

func validUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(value, "-", "")
	decoded, err := hex.DecodeString(compact)
	return err == nil && len(decoded) == 16
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func metadataHasSHA256(metadata map[string]string, expected string) bool {
	for key, value := range metadata {
		normalized := strings.ToLower(strings.TrimPrefix(strings.ToLower(key), "x-amz-meta-"))
		if normalized == "sha256" && strings.EqualFold(value, expected) {
			return true
		}
	}
	return false
}

func writeStorageError(w http.ResponseWriter, err error) {
	if errors.Is(err, objectstore.ErrObjectNotFound) {
		writeError(w, http.StatusServiceUnavailable, "media_missing")
		return
	}
	writeError(w, http.StatusServiceUnavailable, "media_unavailable")
}

func writeError(w http.ResponseWriter, status int, code string) {
	remoteCode := "INTERNAL_ERROR"
	switch code {
	case "unauthorized":
		remoteCode = "UNAUTHENTICATED"
	case "not_found":
		remoteCode = "NOT_FOUND"
	case "invalid_range":
		remoteCode = "INVALID_RANGE"
	case "size_limit":
		remoteCode = "SIZE_LIMIT"
	case "state_conflict":
		remoteCode = "STATE_CONFLICT"
	}
	identity.WriteRemoteVaultError(w, status, remoteCode, status >= http.StatusInternalServerError)
}
