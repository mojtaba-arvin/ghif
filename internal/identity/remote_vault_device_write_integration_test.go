package identity

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type remoteVaultDeviceWriteResult struct {
	status int
	device remoteVaultDevice
	err    error
}

func remoteVaultDeviceRequest(handler http.Handler, method, path, token, key, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestRemoteVaultDeviceWritesAreIdempotentAndUserScoped(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	const phone = "+1 202 555 0181"
	tokens := requestAndVerify(t, service, fake, ctx, phone, "192.0.2.181", nil)
	handler := NewRemoteVaultProjectionHandler(service)
	body := `{"client_device_id":"remote-vault-write-device","display_name":"Primary phone","platform":"ios"}`
	const key = "remote-vault-device-create-key-001"

	first := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", tokens.AccessToken, key, body)
	if first.Code != http.StatusCreated {
		t.Fatalf("first registration status=%d body=%s", first.Code, first.Body.String())
	}
	var created remoteVaultDevice
	if err := json.Unmarshal(first.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.DeviceID == "" || created.ClientDeviceID != "remote-vault-write-device" ||
		created.Platform != "ios" || created.Revoked {
		t.Fatalf("invalid created device projection: %+v", created)
	}

	replay := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", tokens.AccessToken, key, body)
	if replay.Code != http.StatusOK {
		t.Fatalf("same-key replay status=%d body=%s", replay.Code, replay.Body.String())
	}
	var replayed remoteVaultDevice
	if err := json.Unmarshal(replay.Body.Bytes(), &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed.DeviceID != created.DeviceID {
		t.Fatalf("replay created a second device: first=%+v replay=%+v", created, replayed)
	}

	conflictBody := `{"client_device_id":"remote-vault-write-device","display_name":"Different name","platform":"ios"}`
	conflict := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", tokens.AccessToken, key, conflictBody)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("changed request replay status=%d body=%s", conflict.Code, conflict.Body.String())
	}
	var conflictEnvelope struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
			Retryable bool   `json:"retryable"`
		} `json:"error"`
	}
	if err := json.Unmarshal(conflict.Body.Bytes(), &conflictEnvelope); err != nil {
		t.Fatal(err)
	}
	if conflictEnvelope.Error.Code != "IDEMPOTENCY_CONFLICT" ||
		conflictEnvelope.Error.RequestID == "" || conflictEnvelope.Error.Retryable ||
		conflict.Header().Get("X-Request-Id") != conflictEnvelope.Error.RequestID {
		t.Fatalf("invalid idempotency conflict envelope: %+v headers=%v", conflictEnvelope, conflict.Header())
	}

	missingKey := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", tokens.AccessToken, "", body)
	shortKey := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", tokens.AccessToken, "short", body)
	invalidPlatform := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", tokens.AccessToken,
		"remote-vault-device-invalid-platform", `{"client_device_id":"invalid-platform-device","platform":"windows-phone"}`)
	unauthenticated := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", "", "", body)
	for name, testCase := range map[string]struct {
		response   *httptest.ResponseRecorder
		statusCode int
		errorCode  string
	}{
		"unauthenticated":  {unauthenticated, http.StatusUnauthorized, "UNAUTHENTICATED"},
		"missing key":      {missingKey, http.StatusBadRequest, "INVALID_REQUEST"},
		"short key":        {shortKey, http.StatusBadRequest, "INVALID_REQUEST"},
		"invalid platform": {invalidPlatform, http.StatusBadRequest, "INVALID_REQUEST"},
	} {
		response := testCase.response
		if response.Code != testCase.statusCode {
			t.Errorf("%s status=%d want=%d body=%s", name, response.Code, testCase.statusCode, response.Body.String())
			continue
		}
		var envelope struct {
			Error struct {
				Code      string `json:"code"`
				Message   string `json:"message"`
				Retryable bool   `json:"retryable"`
				RequestID string `json:"request_id"`
			} `json:"error"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Errorf("%s error envelope: %v body=%s", name, err, response.Body.String())
			continue
		}
		if envelope.Error.Code != testCase.errorCode || envelope.Error.Message == "" ||
			envelope.Error.Retryable || envelope.Error.RequestID == "" ||
			response.Header().Get("X-Request-Id") != envelope.Error.RequestID {
			t.Errorf("%s invalid error envelope: %+v headers=%v", name, envelope.Error, response.Header())
		}
	}

	// A different key for the same subject/client_device_id returns the same
	// logical device instead of creating a duplicate.
	otherKey := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", tokens.AccessToken,
		"remote-vault-device-create-key-002", conflictBody)
	if otherKey.Code != http.StatusOK {
		t.Fatalf("same client device with a new key status=%d body=%s", otherKey.Code, otherKey.Body.String())
	}
	var updated remoteVaultDevice
	if err := json.Unmarshal(otherKey.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.DeviceID != created.DeviceID || updated.DisplayName != "Primary phone" {
		t.Fatalf("client device identity or descriptive metadata changed on duplicate registration: created=%+v updated=%+v", created, updated)
	}

	// The same idempotency key is independent for another authenticated subject.
	otherTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0182", "192.0.2.182", nil)
	otherUser := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", otherTokens.AccessToken, key, body)
	if otherUser.Code != http.StatusCreated {
		t.Fatalf("other subject reused another user's idempotency record: status=%d body=%s", otherUser.Code, otherUser.Body.String())
	}
	var otherDevice remoteVaultDevice
	if err := json.Unmarshal(otherUser.Body.Bytes(), &otherDevice); err != nil {
		t.Fatal(err)
	}
	if otherDevice.DeviceID == created.DeviceID {
		t.Fatalf("device identifier crossed user boundary: %s", created.DeviceID)
	}

	// A session bound to the device becomes unusable after device revocation.
	boundTokens := requestAndVerify(t, service, fake, ctx, phone, "192.0.2.183", &DeviceInput{
		ClientDeviceID: "remote-vault-write-device", DisplayName: "Different name", Platform: "ios",
	})
	boundPrincipal, err := service.Authenticate(ctx, boundTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if boundPrincipal.DeviceID != created.DeviceID {
		t.Fatalf("bound session device=%s, want %s", boundPrincipal.DeviceID, created.DeviceID)
	}

	crossUserDelete := remoteVaultDeviceRequest(handler, http.MethodDelete, "/v1/devices/"+created.DeviceID,
		otherTokens.AccessToken, "", "")
	if crossUserDelete.Code != http.StatusNotFound {
		t.Fatalf("cross-user device revoke status=%d body=%s", crossUserDelete.Code, crossUserDelete.Body.String())
	}
	unknownDelete := remoteVaultDeviceRequest(handler, http.MethodDelete, "/v1/devices/unknown-device",
		tokens.AccessToken, "", "")
	if unknownDelete.Code != http.StatusNotFound {
		t.Fatalf("unknown device revoke status=%d body=%s", unknownDelete.Code, unknownDelete.Body.String())
	}

	firstRevoke := remoteVaultDeviceRequest(handler, http.MethodDelete, "/v1/devices/"+created.DeviceID,
		tokens.AccessToken, "", "")
	secondRevoke := remoteVaultDeviceRequest(handler, http.MethodDelete, "/v1/devices/"+created.DeviceID,
		tokens.AccessToken, "", "")
	if firstRevoke.Code != http.StatusNoContent || secondRevoke.Code != http.StatusNoContent {
		t.Fatalf("repeated revocation statuses=%d,%d bodies=%s,%s",
			firstRevoke.Code, secondRevoke.Code, firstRevoke.Body.String(), secondRevoke.Body.String())
	}
	if _, err = service.Authenticate(ctx, boundTokens.AccessToken); err != ErrUnauthorized {
		t.Fatalf("revoked device session authenticate error=%v, want unauthorized", err)
	}

	list := httptest.NewRecorder()
	listRequest := httptest.NewRequest(http.MethodGet, "/v1/devices", nil)
	listRequest.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	handler.ServeHTTP(list, listRequest)
	if list.Code != http.StatusOK {
		t.Fatalf("device list after revoke status=%d body=%s", list.Code, list.Body.String())
	}
	var listed struct {
		Items []remoteVaultDevice `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	foundRevoked := false
	for _, item := range listed.Items {
		if item.DeviceID == created.DeviceID {
			foundRevoked = item.Revoked
		}
	}
	if !foundRevoked {
		t.Fatalf("revoked device not represented as revoked: %+v", listed.Items)
	}
}

func TestRemoteVaultDeviceRegistrationConcurrentReplayIsDurable(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0184", "192.0.2.184", nil)
	handler := NewRemoteVaultProjectionHandler(service)
	const workers = 12
	const key = "remote-vault-concurrent-device-key"
	const body = `{"client_device_id":"concurrent-remote-device","display_name":"Concurrent phone","platform":"android"}`

	results := make(chan remoteVaultDeviceWriteResult, workers)
	var group sync.WaitGroup
	for i := 0; i < workers; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			response := remoteVaultDeviceRequest(handler, http.MethodPost, "/v1/devices", tokens.AccessToken, key, body)
			var device remoteVaultDevice
			err := json.Unmarshal(response.Body.Bytes(), &device)
			results <- remoteVaultDeviceWriteResult{status: response.Code, device: device, err: err}
		}()
	}
	group.Wait()
	close(results)

	createdCount, replayCount := 0, 0
	deviceID := ""
	for result := range results {
		if result.err != nil {
			t.Errorf("decode concurrent response: %v", result.err)
			continue
		}
		switch result.status {
		case http.StatusCreated:
			createdCount++
		case http.StatusOK:
			replayCount++
		default:
			t.Errorf("concurrent registration status=%d device=%+v", result.status, result.device)
		}
		if result.device.DeviceID == "" {
			t.Errorf("concurrent response omitted device id: %+v", result.device)
		} else if deviceID == "" {
			deviceID = result.device.DeviceID
		} else if result.device.DeviceID != deviceID {
			t.Errorf("concurrent replay produced multiple devices: first=%s next=%s", deviceID, result.device.DeviceID)
		}
	}
	if createdCount != 1 || replayCount != workers-1 {
		t.Fatalf("concurrent statuses created=%d replayed=%d, want 1 and %d", createdCount, replayCount, workers-1)
	}
	if deviceID == "" {
		t.Fatal(fmt.Sprintf("no device id returned"))
	}
}

func TestRemoteVaultIdempotencyKeyValidation(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want bool
	}{
		{name: "minimum length", key: strings.Repeat("a", 16), want: true},
		{name: "maximum length", key: strings.Repeat("b", 128), want: true},
		{name: "unicode is outside printable ASCII", key: strings.Repeat("é", 16), want: false},
		{name: "internal whitespace", key: strings.Repeat("a", 8) + " " + strings.Repeat("b", 8), want: false},
		{name: "control character", key: strings.Repeat("a", 8) + "\t" + strings.Repeat("b", 8), want: false},
		{name: "empty", key: "", want: false},
		{name: "too short", key: strings.Repeat("c", 15), want: false},
		{name: "too long", key: strings.Repeat("d", 129), want: false},
		{name: "leading whitespace", key: " " + strings.Repeat("e", 16), want: false},
		{name: "trailing whitespace", key: strings.Repeat("f", 16) + " ", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validRemoteVaultIdempotencyKey(test.key); got != test.want {
				t.Fatalf("validRemoteVaultIdempotencyKey(%q)=%t, want %t", test.key, got, test.want)
			}
		})
	}
}
