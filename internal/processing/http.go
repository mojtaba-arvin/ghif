package processing

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mojtaba-arvin/ghif/internal/identity"
)

func NewHTTPHandler(repository *Repository, authentication *identity.Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/recordings/{recordingID}/processing", func(w http.ResponseWriter, r *http.Request) {
		principal, ok := identity.PrincipalFromContext(r.Context())
		if !ok {
			writeJobError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		status, err := repository.GetForRecording(r.Context(), r.PathValue("recordingID"), principal.UserID, principal.DeviceID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				writeJobError(w, http.StatusNotFound, "not_found")
				return
			}
			writeJobError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(status)
	})
	return authentication.RequireAuth(mux)
}

func writeJobError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{Error: code})
}
