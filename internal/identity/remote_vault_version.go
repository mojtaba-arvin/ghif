package identity

import (
	"net/http"
	"regexp"
)

var remoteVaultVersionPath = regexp.MustCompile(`^/v([0-9]+)(?:/|$)`)

// NewRemoteVaultVersionHandler rejects unknown contract major versions before
// the route mux can turn them into an ambiguous 404. A supported v1 path is
// passed through unchanged; unrelated paths retain the downstream 404.
func NewRemoteVaultVersionHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		match := remoteVaultVersionPath.FindStringSubmatch(r.URL.Path)
		if len(match) == 2 && match[1] != "1" {
			WriteRemoteVaultError(w, http.StatusBadRequest, "UNSUPPORTED_API_VERSION", false)
			return
		}
		next.ServeHTTP(w, r)
	})
}
