package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type Check func(context.Context) error

type Readiness struct {
	ready  atomic.Bool
	mu     sync.RWMutex
	checks []Check
}

func NewReadiness() *Readiness           { return &Readiness{} }
func (r *Readiness) SetReady(ready bool) { r.ready.Store(ready) }
func (r *Readiness) AddCheck(check Check) {
	if check == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checks = append(r.checks, check)
}
func (r *Readiness) IsReady(ctx context.Context) bool {
	if !r.ready.Load() {
		return false
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	r.mu.RLock()
	checks := append([]Check(nil), r.checks...)
	r.mu.RUnlock()
	for _, check := range checks {
		if check(checkCtx) != nil {
			return false
		}
	}
	return true
}

func NewHandler(readiness *Readiness, applicationHandlers ...http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeStatus(w, http.StatusOK, "ok")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !readiness.IsReady(r.Context()) {
			writeStatus(w, http.StatusServiceUnavailable, "not_ready")
			return
		}
		writeStatus(w, http.StatusOK, "ready")
	})
	if len(applicationHandlers) > 0 && applicationHandlers[0] != nil {
		mux.Handle("/v1/", applicationHandlers[0])
		mux.Handle("/remote-vault/", applicationHandlers[0])
		mux.Handle("/.well-known/", applicationHandlers[0])
	}
	return mux
}
func writeStatus(w http.ResponseWriter, status int, value string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Status string `json:"status"`
	}{Status: value})
}
