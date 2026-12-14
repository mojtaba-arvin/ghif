package identity

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemoteVaultSecurityLogsExcludeReceiptCursorAndClientAddress(t *testing.T) {
	service, _, _ := newIntegrationIdentity(t)

	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
	})

	receipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xa7}, 32))
	cursor := "v1.redaction-test." + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xb8}, 48))
	clientIP := "198.51.100.73"
	remoteAddr := clientIP + ":4321"

	var lastStatus int
	for attempt := 0; attempt < remoteVaultInvalidIPLimit+1; attempt++ {
		request := httptest.NewRequest(http.MethodGet, "/remote-vault/v1/account/deletion?cursor="+cursor, nil)
		request.RemoteAddr = remoteAddr
		request.Header.Set("X-Deletion-Receipt", receipt)
		response := httptest.NewRecorder()
		service.handleRemoteVaultGetAccountDeletionStatus(response, request)
		lastStatus = response.Code
	}
	if lastStatus != http.StatusTooManyRequests {
		t.Fatalf("invalid receipt threshold returned %d, want %d", lastStatus, http.StatusTooManyRequests)
	}

	logs := output.String()
	if !strings.Contains(logs, "remote vault receipt abuse signal") {
		t.Fatal("expected the invalid-receipt threshold to emit a structured security event")
	}
	for _, secret := range []string{receipt, cursor, clientIP} {
		if strings.Contains(logs, secret) {
			t.Fatalf("security logs contain a raw receipt, cursor, or client address: %q", secret)
		}
	}

	allowedFields := map[string]struct{}{
		"time": {}, "level": {}, "msg": {}, "request_id": {},
		"outcome": {}, "abuse_signal": {}, "observed_networks": {},
	}
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("security log is not valid JSON: %v", err)
		}
		for field := range event {
			if _, ok := allowedFields[field]; !ok {
				t.Fatalf("security log contains unexpected field %q: %v", field, event)
			}
		}
	}
}
