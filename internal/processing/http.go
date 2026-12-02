package processing

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mojtaba-arvin/ghif/internal/identity"
)

type processingAuthenticator interface {
	RequireAuth(http.Handler) http.Handler
}

type RecordingStatusResponse struct {
	RecordingID string                `json:"recording_id"`
	State       string                `json:"state"`
	Jobs        []ProcessingJobStatus `json:"jobs"`
}

func NewHTTPHandler(repository *Repository, authenticator processingAuthenticator) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /v1/recordings/{recordingID}/processing",
		authenticator.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := identity.PrincipalFromContext(r.Context())
			if !ok {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			recordingID := r.PathValue("recordingID")
			jobs, err := repository.ListRecordingStatuses(r.Context(), recordingID, principal.UserID, principal.DeviceID)
			if errors.Is(err, ErrRecordingNotFound) {
				http.Error(w, "recording not found", http.StatusNotFound)
				return
			}
			if err != nil {
				http.Error(w, "processing status unavailable", http.StatusServiceUnavailable)
				return
			}
			state := "not_enqueued"
			if len(jobs) > 0 {
				state = jobs[0].State
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			if err = json.NewEncoder(w).Encode(RecordingStatusResponse{
				RecordingID: recordingID,
				State:       state,
				Jobs:        jobs,
			}); err != nil {
				return
			}
		})))
	return mux
}
