package processing

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/identity"
)

type processingAuthenticator interface {
	RequireAuth(http.Handler) http.Handler
}

type RecordingStatusResponse struct {
	RecordingID string     `json:"recording_id"`
	State       string     `json:"state"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

func writeProcessingHTTPError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{Error: code})
}

func projectProcessingStatus(jobs []ProcessingJobStatus) (string, *time.Time, error) {
	if len(jobs) == 0 {
		return "not_enqueued", nil, nil
	}
	updatedAt := jobs[0].UpdatedAt
	switch jobs[0].State {
	case "queued", "dispatching", "processing", "retryable_failure":
		return "pending", &updatedAt, nil
	case "succeeded":
		return "completed", &updatedAt, nil
	case "terminal_failure":
		return "failed", &updatedAt, nil
	case "cancelled":
		return "cancelled", &updatedAt, nil
	default:
		return "", nil, ErrInvalidProviderResponse
	}
}

func NewHTTPHandler(repository *Repository, authenticator processingAuthenticator) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /v1/recordings/{recordingID}/processing",
		authenticator.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := identity.PrincipalFromContext(r.Context())
			if !ok {
				writeProcessingHTTPError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			recordingID := r.PathValue("recordingID")
			jobs, err := repository.ListRecordingStatuses(r.Context(), recordingID, principal.UserID, principal.DeviceID)
			if errors.Is(err, ErrRecordingNotFound) {
				writeProcessingHTTPError(w, http.StatusNotFound, "not_found")
				return
			}
			if err != nil {
				writeProcessingHTTPError(w, http.StatusServiceUnavailable, "processing_status_unavailable")
				return
			}
			state, updatedAt, projectionErr := projectProcessingStatus(jobs)
			if projectionErr != nil {
				writeProcessingHTTPError(w, http.StatusServiceUnavailable, "processing_status_unavailable")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			if err = json.NewEncoder(w).Encode(RecordingStatusResponse{
				RecordingID: recordingID,
				State:       state,
				UpdatedAt:   updatedAt,
			}); err != nil {
				return
			}
		})))

	mux.Handle("GET /v1/recordings/{recordingID}/processing/result",
		authenticator.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := identity.PrincipalFromContext(r.Context())
			if !ok {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			recordingID := r.PathValue("recordingID")
			result, err := repository.GetRecordingResult(r.Context(), recordingID, principal.UserID, principal.DeviceID)
			if errors.Is(err, ErrRecordingNotFound) {
				http.Error(w, "recording not found", http.StatusNotFound)
				return
			}
			if errors.Is(err, ErrResultNotPersisted) {
				writeProcessingHTTPError(w, http.StatusServiceUnavailable, "result_not_ready")
				return
			}
			if err != nil {
				writeProcessingHTTPError(w, http.StatusServiceUnavailable, "processing_result_unavailable")
				return
			}
			statusCode := http.StatusOK
			if result.State == "pending" || result.State == "not_enqueued" {
				statusCode = http.StatusAccepted
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			if result.SHA256 != "" {
				w.Header().Set("ETag", `"sha256:`+result.SHA256+`"`)
			}
			w.WriteHeader(statusCode)
			if err = json.NewEncoder(w).Encode(result); err != nil {
				return
			}
		})))
	return mux
}
