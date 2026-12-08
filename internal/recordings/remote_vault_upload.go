package recordings

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/mojtaba-arvin/ghif/internal/identity"
)

func (s *Service) handleRemoteVaultUploadGet(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	if principal.DeviceID == "" {
		identity.WriteRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}
	session, parts, err := s.GetSession(r.Context(), principal.UserID, principal.DeviceID, r.PathValue("uploadID"))
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	writeRemoteVaultRecordingJSON(w, http.StatusOK, remoteVaultUploadSessionProjection(session, parts))
}

func (s *Service) handleRemoteVaultUploadCancel(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	if principal.DeviceID == "" {
		identity.WriteRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}

	sessionID := r.PathValue("uploadID")
	session, parts, err := s.GetSession(r.Context(), principal.UserID, principal.DeviceID, sessionID)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	if session.Status == "cancelled" {
		writeRemoteVaultRecordingJSON(w, http.StatusAccepted, remoteVaultUploadSessionProjection(session, parts))
		return
	}
	if session.Status != "open" {
		identity.WriteRemoteVaultError(w, http.StatusConflict, "STATE_CONFLICT", false)
		return
	}
	if err = s.CancelSession(r.Context(), principal.UserID, principal.DeviceID, sessionID); err != nil {
		current, currentParts, getErr := s.GetSession(r.Context(), principal.UserID, principal.DeviceID, sessionID)
		if getErr == nil && current.Status == "cancelled" {
			writeRemoteVaultRecordingJSON(w, http.StatusAccepted, remoteVaultUploadSessionProjection(current, currentParts))
			return
		}
		writeRemoteVaultRecordingError(w, err)
		return
	}
	session, parts, err = s.GetSession(r.Context(), principal.UserID, principal.DeviceID, sessionID)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	writeRemoteVaultRecordingJSON(w, http.StatusAccepted, remoteVaultUploadSessionProjection(session, parts))
}

func (s *Service) handleRemoteVaultUploadPart(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	if principal.DeviceID == "" {
		identity.WriteRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}

	partNumber, err := strconv.Atoi(r.PathValue("partNumber"))
	if err != nil || partNumber < 1 {
		identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	uploadID := r.PathValue("uploadID")
	session, _, err := s.GetSession(r.Context(), principal.UserID, principal.DeviceID, uploadID)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	expectedSize, err := expectedPartSize(session, partNumber)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}

	start, end, total, err := parseRemoteVaultContentRange(r.Header.Get("Content-Range"))
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	expectedStart := int64(partNumber-1) * session.PartSize
	expectedEnd := expectedStart + expectedSize - 1
	if start != expectedStart || end != expectedEnd || total != session.ExpectedSize {
		identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}

	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/octet-stream" {
		identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	if r.ContentLength < 0 || r.ContentLength < expectedSize {
		identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	if r.ContentLength > expectedSize {
		identity.WriteRemoteVaultError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", false)
		return
	}
	partHash, err := parseRemoteVaultContentDigest(r.Header.Get("Content-Digest"))
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}

	_, err = s.UploadPart(
		r.Context(), principal.UserID, principal.DeviceID, uploadID, partNumber,
		http.MaxBytesReader(w, r.Body, expectedSize), r.ContentLength, partHash,
	)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}

	_, parts, err := s.GetSession(r.Context(), principal.UserID, principal.DeviceID, uploadID)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	receipt, ok := remoteVaultPartReceipt(parts, partNumber)
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusInternalServerError, "INTERNAL_ERROR", true)
		return
	}
	writeRemoteVaultRecordingJSON(w, http.StatusOK, receipt)
}

func remoteVaultUploadSessionProjection(session Session, parts []PartReceipt) remoteVaultUploadSessionResponse {
	received := make([]remoteVaultPartReceiptResponse, 0, len(parts))
	for _, part := range parts {
		if part.Status != "stored" && part.Status != "cleanup_pending" {
			continue
		}
		if part.Size <= 0 || part.ReceivedAt.IsZero() {
			continue
		}
		received = append(received, remoteVaultPartReceiptResponse{
			PartNumber: part.PartNumber, SizeBytes: part.Size, SHA256: part.SHA256, ReceivedAt: part.ReceivedAt,
		})
	}
	return remoteVaultUploadSessionResponse{
		UploadID: session.ID, RecordingID: session.RecordingID, State: session.Status,
		PartSizeBytes: session.PartSize, PartCount: session.ExpectedParts,
		ExpiresAt: session.ExpiresAt, ReceivedParts: received,
	}
}

func remoteVaultPartReceipt(parts []PartReceipt, partNumber int) (remoteVaultPartReceiptResponse, bool) {
	for _, part := range parts {
		if part.PartNumber != partNumber || part.Size <= 0 || part.ReceivedAt.IsZero() {
			continue
		}
		if part.Status != "stored" && part.Status != "cleanup_pending" {
			continue
		}
		return remoteVaultPartReceiptResponse{
			PartNumber: part.PartNumber, SizeBytes: part.Size, SHA256: part.SHA256, ReceivedAt: part.ReceivedAt,
		}, true
	}
	return remoteVaultPartReceiptResponse{}, false
}

func parseRemoteVaultContentDigest(value string) (string, error) {
	value = strings.TrimSpace(value)
	const prefix = "sha-256=:"
	if !strings.HasPrefix(value, prefix) || !strings.HasSuffix(value, ":") {
		return "", ErrInvalidInput
	}
	encoded := strings.TrimSuffix(strings.TrimPrefix(value, prefix), ":")
	if encoded == "" || strings.ContainsAny(encoded, ", \t\r\n") {
		return "", ErrInvalidInput
	}
	digest, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(digest) != sha256.Size {
		return "", ErrInvalidInput
	}
	return hex.EncodeToString(digest), nil
}

func parseRemoteVaultContentRange(value string) (int64, int64, int64, error) {
	if !strings.HasPrefix(value, "bytes ") {
		return 0, 0, 0, ErrInvalidInput
	}
	rangeAndTotal := strings.TrimPrefix(value, "bytes ")
	rangeValue, totalValue, ok := strings.Cut(rangeAndTotal, "/")
	if !ok || strings.Contains(totalValue, "/") {
		return 0, 0, 0, ErrInvalidInput
	}
	startValue, endValue, ok := strings.Cut(rangeValue, "-")
	if !ok || strings.Contains(endValue, "-") {
		return 0, 0, 0, ErrInvalidInput
	}
	start, err := parseRemoteVaultDecimal(startValue)
	if err != nil {
		return 0, 0, 0, err
	}
	end, err := parseRemoteVaultDecimal(endValue)
	if err != nil {
		return 0, 0, 0, err
	}
	total, err := parseRemoteVaultDecimal(totalValue)
	if err != nil || end < start || total <= end {
		return 0, 0, 0, ErrInvalidInput
	}
	return start, end, total, nil
}

func parseRemoteVaultDecimal(value string) (int64, error) {
	if value == "" {
		return 0, ErrInvalidInput
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return 0, ErrInvalidInput
		}
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, ErrInvalidInput
	}
	return parsed, nil
}


func (s *Service) handleRemoteVaultUploadComplete(w http.ResponseWriter, r *http.Request) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	if !ok {
		identity.WriteRemoteVaultError(w, http.StatusUnauthorized, "UNAUTHENTICATED", false)
		return
	}
	if principal.DeviceID == "" {
		identity.WriteRemoteVaultError(w, http.StatusForbidden, "FORBIDDEN", false)
		return
	}
	if r.ContentLength > 0 {
		identity.WriteRemoteVaultError(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	uploadID := r.PathValue("uploadID")
	if err := s.ReserveRemoteVaultCompletionKey(
		r.Context(), principal.UserID, principal.DeviceID, uploadID, r.Header.Get("Idempotency-Key"),
	); err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	recording, err := s.Finalize(r.Context(), principal.UserID, principal.DeviceID, uploadID)
	if err != nil {
		writeRemoteVaultRecordingError(w, err)
		return
	}
	if recording.Status == "finalizing" {
		session, parts, getErr := s.GetSession(r.Context(), principal.UserID, principal.DeviceID, uploadID)
		if getErr != nil {
			writeRemoteVaultRecordingError(w, getErr)
			return
		}
		writeRemoteVaultRecordingJSON(w, http.StatusAccepted, remoteVaultUploadSessionProjection(session, parts))
		return
	}

	expectedSize := recording.Size
	size := recording.Size
	var expectedSizePtr *int64
	var sizePtr *int64
	var shaPtr *string
	var contentTypePtr *string
	if expectedSize > 0 {
		expectedSizePtr = &expectedSize
		sizePtr = &size
	}
	if recording.SHA256 != "" {
		sha := recording.SHA256
		shaPtr = &sha
	}
	if recording.ContentType != "" {
		contentType := recording.ContentType
		contentTypePtr = &contentType
	}
	state := recording.Status
	if state == "uploaded" {
		state = "available"
	}
	response := remoteVaultRecordingResponse{
		RecordingID: recording.ID, State: state, CreatedAt: recording.CreatedAt,
		ExpectedSizeBytes: expectedSizePtr, SizeBytes: sizePtr, SHA256: shaPtr, ContentType: contentTypePtr,
	}
	if recording.DurationMS > 0 {
		duration := recording.DurationMS
		response.DurationMS = &duration
	}
	writeRemoteVaultRecordingJSON(w, http.StatusOK, response)
}
