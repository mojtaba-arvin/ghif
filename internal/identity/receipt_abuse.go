package identity

import (
	"errors"
	"log/slog"
	"math"
	"net/netip"
	"time"
)

const (
	remoteVaultStatusIPLimit       = 60
	remoteVaultStatusReceiptLimit  = 30
	remoteVaultStatusNetworkLimit  = 300
	remoteVaultStatusGlobalLimit   = 6000
	remoteVaultInvalidIPLimit      = 10
	remoteVaultInvalidNetworkLimit = 50
	remoteVaultInvalidGlobalLimit  = 1000
	remoteVaultAdaptiveMaxStreak   = 5
	remoteVaultSecurityRetention   = 30 * 24 * time.Hour
	remoteVaultRateLimitRetention = 24 * time.Hour
)

type remoteVaultRateLimitError struct {
	RetryAfter time.Duration
	Signal     string
}

func (e *remoteVaultRateLimitError) Error() string {
	return ErrRateLimited.Error()
}

func (e *remoteVaultRateLimitError) Is(target error) bool {
	return target == ErrRateLimited
}

func remoteVaultRateLimitRetryAfter(err error) int {
	var rateLimitErr *remoteVaultRateLimitError
	if !errors.As(err, &rateLimitErr) || rateLimitErr.RetryAfter <= 0 {
		return 60
	}
	seconds := int(math.Ceil(rateLimitErr.RetryAfter.Seconds()))
	if seconds < 1 {
		return 1
	}
	return seconds
}

func remoteNetwork(remoteAddr string) string {
	address, err := netip.ParseAddr(remoteIP(remoteAddr))
	if err != nil {
		return "unknown"
	}
	address = address.WithZone("").Unmap()
	prefixBits := 64
	if address.Is4() {
		prefixBits = 24
	}
	return netip.PrefixFrom(address, prefixBits).Masked().String()
}

func newRemoteVaultRequestID(w interface{ Header() map[string][]string }) string {
	requestID, err := newID()
	if err != nil {
		requestID = "request-id-unavailable"
	}
	w.Header()["X-Request-Id"] = []string{requestID}
	return requestID
}

func logRemoteVaultSecuritySignal(requestID, outcome, signal string, observedNetworks int) {
	if signal == "none" && outcome == "allowed" {
		return
	}
	slog.Warn("remote vault receipt abuse signal",
		"request_id", requestID,
		"outcome", outcome,
		"abuse_signal", signal,
		"observed_networks", observedNetworks,
	)
}
