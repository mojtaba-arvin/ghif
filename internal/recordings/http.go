package recordings

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/mojtaba-arvin/ghif/internal/identity"
)

const maxCreateBody = 16 * 1024

type sessionResponse struct {
	Session Session       `json:"session"`
	Parts   []PartReceipt `json:"parts"`
}

func NewHTTPHandler(service *Service, authentication *identity.Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/recordings/uploads", service.handleCreateSession)
	mux.HandleFunc("PUT /v1/recordings/uploads/{sessionID}/parts/{partNumber}", service.handleUploadPart)
	mux.HandleFunc("GET /v1/recordings/uploads/{sessionID}", service.handleGetSession)
	mux.HandleFunc("POST /v1/recordings/uploads/{sessionID}/finalize", service.handleFinalize)
	mux.HandleFunc("DELETE /v1/recordings/uploads/{sessionID}", service.handleCancelSession)
	mux.HandleFunc("GET /v1/recordings", service.handleListRecordings)
	mux.HandleFunc("GET /v1/recordings/{recordingID}", service.handleGetRecording)
	mux.HandleFunc("GET /v1/recording-validations/{recordingID}", service.handleGetMediaValidation)
	mux.HandleFunc("GET /v1/recording-events/{recordingID}", service.handleListEvents)
	mux.HandleFunc("DELETE /v1/recordings/{recordingID}", service.handleDeleteRecording)
	return authentication.RequireAuth(mux)
}

func (s *Service) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	var request CreateRequest
	if err := decodeRecordingJSON(w, r, &request); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeRecordingError(w, ErrTooLarge)
		} else {
			writeRecordingError(w, ErrInvalidInput)
		}
		return
	}
	session, err := s.CreateSession(r.Context(), principal.UserID, principal.DeviceID, r.Header.Get("Idempotency-Key"), request)
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	writeRecordingJSON(w, http.StatusCreated, session)
}

func (s *Service) handleUploadPart(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	partNumber, err := strconv.Atoi(r.PathValue("partNumber"))
	if err != nil || r.ContentLength < 0 {
		writeRecordingError(w, ErrInvalidInput)
		return
	}
	session, _, err := s.GetSession(r.Context(), principal.UserID, principal.DeviceID, r.PathValue("sessionID"))
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	expectedSize, err := expectedPartSize(session, partNumber)
	if err != nil {
		writeRecordingError(w, ErrInvalidInput)
		return
	}
	if r.ContentLength > expectedSize {
		writeRecordingError(w, ErrTooLarge)
		return
	}
	if r.ContentLength != expectedSize {
		writeRecordingError(w, ErrInvalidInput)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, expectedSize)
	receipt, err := s.UploadPart(r.Context(), principal.UserID, principal.DeviceID, session.ID, partNumber, r.Body, r.ContentLength, r.Header.Get("X-Part-SHA256"))
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	writeRecordingJSON(w, http.StatusOK, receipt)
}

func (s *Service) handleGetSession(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	session, parts, err := s.GetSession(r.Context(), principal.UserID, principal.DeviceID, r.PathValue("sessionID"))
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	writeRecordingJSON(w, http.StatusOK, sessionResponse{Session: session, Parts: parts})
}

func (s *Service) handleFinalize(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	recording, err := s.Finalize(r.Context(), principal.UserID, principal.DeviceID, r.PathValue("sessionID"))
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	status := http.StatusOK
	if recording.Status == "finalizing" {
		status = http.StatusAccepted
	}
	writeRecordingJSON(w, status, recording)
}

func (s *Service) handleCancelSession(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	if err := s.CancelSession(r.Context(), principal.UserID, principal.DeviceID, r.PathValue("sessionID")); err != nil {
		writeRecordingError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleListRecordings(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	recordings, err := s.ListRecordings(r.Context(), principal.UserID, principal.DeviceID)
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	writeRecordingJSON(w, http.StatusOK, struct {
		Recordings []Recording `json:"recordings"`
	}{Recordings: recordings})
}

func (s *Service) handleGetRecording(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	recording, err := s.GetRecording(r.Context(), r.PathValue("recordingID"), principal.UserID, principal.DeviceID)
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	writeRecordingJSON(w, http.StatusOK, recording)
}

func (s *Service) handleDeleteRecording(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	if err := s.DeleteRecording(r.Context(), principal.UserID, principal.DeviceID, r.PathValue("recordingID")); err != nil {
		writeRecordingError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func recordingPrincipal(r *http.Request) (identity.Principal, bool) {
	principal, ok := identity.PrincipalFromContext(r.Context())
	return principal, ok && principal.DeviceID != ""
}

func decodeRecordingJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxCreateBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return ErrInvalidInput
	}
	return nil
}

func writeRecordingJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeRecordingError(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, ErrInvalidInput):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, identity.ErrUnauthorized):
		status, code = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrConflict):
		status, code = http.StatusConflict, "state_conflict"
	case errors.Is(err, ErrQuotaExceeded):
		status, code = http.StatusTooManyRequests, "quota_exceeded"
	case errors.Is(err, ErrRequestTimeout):
		status, code = http.StatusRequestTimeout, "request_timeout"
	case errors.Is(err, ErrTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "too_large"
	case errors.Is(err, ErrInvalidMedia):
		status, code = http.StatusUnprocessableEntity, "invalid_media"
	case errors.Is(err, ErrChecksumMismatch):
		status, code = http.StatusUnprocessableEntity, "checksum_mismatch"
	case errors.Is(err, ErrStorageUnavailable):
		status, code = http.StatusServiceUnavailable, "storage_unavailable"
	}
	writeRecordingJSON(w, status, struct {
		Error string `json:"error"`
	}{Error: code})
}

func (s *Service) handleListEvents(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	events, err := s.ListEvents(r.Context(), r.PathValue("recordingID"), principal.UserID, principal.DeviceID)
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	writeRecordingJSON(w, http.StatusOK, struct {
		Events []RecordingEvent `json:"events"`
	}{Events: events})
}

func (s *Service) handleGetMediaValidation(w http.ResponseWriter, r *http.Request) {
	principal, ok := recordingPrincipal(r)
	if !ok {
		writeRecordingError(w, identity.ErrUnauthorized)
		return
	}
	validation, err := s.GetMediaValidation(r.Context(), r.PathValue("recordingID"), principal.UserID, principal.DeviceID)
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	writeRecordingJSON(w, http.StatusOK, validation)
}
