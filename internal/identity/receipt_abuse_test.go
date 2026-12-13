package identity

import (
	"testing"
	"time"
)

func TestRemoteNetwork(t *testing.T) {
	tests := []struct {
		name string
		addr string
		want string
	}{
		{name: "ipv4", addr: "192.0.2.129:8080", want: "192.0.2.0/24"},
		{name: "ipv6", addr: "[2001:db8:abcd:12::1234]:443", want: "2001:db8:abcd:12::/64"},
		{name: "invalid", addr: "not-an-address", want: "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := remoteNetwork(tt.addr); got != tt.want {
				t.Fatalf("remoteNetwork(%q) = %q, want %q", tt.addr, got, tt.want)
			}
		})
	}
}

func TestRemoteVaultRateLimitRetryAfter(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "nil defaults", err: nil, want: 60},
		{name: "positive duration rounds up", err: &remoteVaultRateLimitError{RetryAfter: 1500 * time.Millisecond}, want: 2},
		{name: "zero defaults", err: &remoteVaultRateLimitError{}, want: 60},
		{name: "negative defaults", err: &remoteVaultRateLimitError{RetryAfter: -time.Second}, want: 60},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := remoteVaultRateLimitRetryAfter(tt.err); got != tt.want {
				t.Fatalf("remoteVaultRateLimitRetryAfter() = %d, want %d", got, tt.want)
			}
		})
	}
}
