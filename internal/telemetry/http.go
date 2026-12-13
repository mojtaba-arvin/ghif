package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/identity"
)

type authenticator interface {
	RequireAuth(http.Handler) http.Handler
}

type ingester interface {
	Ingest(context.Context, string, string, []Event, time.Time) (BatchReceipt, error)
}

func NewHTTPHandler(repository ingester, authentication authenticator) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /v1/telemetry/events", authentication.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var batch BatchRequest
		if err := decoder.Decode(&batch); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeError(w, http.StatusRequestEntityTooLarge, "request_too_large")
			} else {
				writeError(w, http.StatusBadRequest, "invalid_request")
			}
			return
		}
		var extra any
		if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		now := time.Now().UTC()
		if err := ValidateBatch(batch, now); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		principal, ok := identity.PrincipalFromContext(r.Context())
		if !ok || principal.DeviceID == "" {
			writeError(w, http.StatusForbidden, "device_required")
			return
		}
		receipt, err := repository.Ingest(r.Context(), principal.UserID, principal.DeviceID, batch.Events, now)
		switch {
		case err == nil:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(receipt)
		case errors.Is(err, ErrForbidden):
			writeError(w, http.StatusForbidden, "device_required")
		case errors.Is(err, ErrConflict):
			writeError(w, http.StatusConflict, "idempotency_conflict")
		case errors.Is(err, ErrRateLimited):
			w.Header().Set("Retry-After", "60")
			writeError(w, http.StatusTooManyRequests, "rate_limited")
		default:
			writeError(w, http.StatusServiceUnavailable, "telemetry_unavailable")
		}
	})))
	return mux
}

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "60")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{Error: code})
}
