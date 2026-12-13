package telemetry

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

func NewKPIHTTPHandler(repository *Repository, operatorKey []byte) http.Handler {
	key := append([]byte(nil), operatorKey...)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization := r.Header.Values("Authorization")
		if len(key) != 32 || len(authorization) != 1 || !matchesOperatorBearer(authorization[0], key) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		query := r.URL.Query()
		for name := range query {
			if name != "from" && name != "to" && name != "group_by" {
				writeError(w, http.StatusBadRequest, "invalid_request")
				return
			}
		}
		if len(query["from"]) != 1 || len(query["to"]) != 1 || len(query["group_by"]) > 1 {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		from, err := time.Parse(time.RFC3339Nano, query.Get("from"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		to, err := time.Parse(time.RFC3339Nano, query.Get("to"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		var groupBy []string
		if raw := query.Get("group_by"); raw != "" {
			for _, dimension := range strings.Split(raw, ",") {
				groupBy = append(groupBy, strings.TrimSpace(dimension))
			}
		}
		now := time.Now().UTC()
		if err = ValidateKPIQuery(from, to, now, groupBy); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		if repository == nil {
			writeError(w, http.StatusServiceUnavailable, "telemetry_unavailable")
			return
		}
		report, err := repository.BuildKPIReport(r.Context(), from, to, groupBy, now)
		if err != nil {
			if errors.Is(err, ErrInvalidKPIQuery) || errors.Is(err, ErrTooManyKPIResults) {
				writeError(w, http.StatusBadRequest, "invalid_request")
			} else {
				writeError(w, http.StatusServiceUnavailable, "telemetry_unavailable")
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(report)
	})
}

func matchesOperatorBearer(header string, expected []byte) bool {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return false
	}
	presented, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		presented, err = base64.URLEncoding.DecodeString(parts[1])
	}
	if err != nil || len(presented) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare(presented, expected) == 1
}
