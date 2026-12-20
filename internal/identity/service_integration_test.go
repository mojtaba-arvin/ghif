package identity

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func newIntegrationIdentity(t *testing.T) (*Service, *FakeDelivery, context.Context) {
	t.Helper()
	databaseURL := os.Getenv("GHIF_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("GHIF_TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = database.MigrateUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := NewTokenManager(privateKey, "test-key", "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	fake := NewFakeDelivery()
	service, err := NewServiceWithRemoteVaultReceiptKey(NewRepository(pool), fake, tokens, []byte("otp-pepper-for-integration-tests-32-bytes"), []byte("refresh-pepper-for-integration-tests-32"), "receipt-test", bytes.Repeat([]byte{0x63}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return service, fake, ctx
}

func requestAndVerify(t *testing.T, service *Service, fake *FakeDelivery, ctx context.Context, phone, ip string, device *DeviceInput) IssuedTokens {
	t.Helper()
	challengeID, _, err := service.RequestOTP(ctx, phone, "", ip)
	if err != nil {
		t.Fatal(err)
	}
	message, ok := fake.Last()
	if !ok {
		t.Fatal("fake provider did not capture otp")
	}
	tokens, err := service.VerifyOTP(ctx, challengeID, message.Code, ip, device)
	if err != nil {
		t.Fatal(err)
	}
	return tokens
}

func TestAccountDeletionRevokesIdentityAndReturnsReceiptStatus(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0198", "192.0.2.98", &DeviceInput{
		ClientDeviceID: "delete-me-device", DisplayName: "Personal phone", Platform: "ios",
	})
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	telemetryEventID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.repository.pool.Exec(ctx, "INSERT INTO mobile_telemetry_events (event_id,user_id,device_id,sequence,event_type,occurred_at,app_version,platform,properties,payload_hash) VALUES ($1,$2,$3,1,'app_opened',now(),'1.2.3','ios','{\"launch_source\":\"launcher\"}'::jsonb,$4)",
		telemetryEventID, principal.UserID, principal.DeviceID, bytes.Repeat([]byte{0x41}, 32)); err != nil {
		t.Fatal(err)
	}
	receipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, 32))
	status, err := service.RequestAccountDeletion(ctx, principal.UserID, receipt)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "completed" || status.LocalRecordingsRemaining != 0 || status.ProviderErasurePending != 0 {
		t.Fatalf("unexpected no-recording deletion state: %+v", status)
	}
	if _, err = service.Authenticate(ctx, tokens.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("account access remained active after deletion: %v", err)
	}
	var phone *string
	var deletionState string
	if err = service.repository.pool.QueryRow(ctx, "SELECT phone_e164,deletion_state FROM users WHERE id=$1", principal.UserID).Scan(&phone, &deletionState); err != nil {
		t.Fatal(err)
	}
	if phone != nil || deletionState != "completed" {
		t.Fatalf("account PII/state after local completion: phone=%v state=%s", phone, deletionState)
	}
	var remainingTelemetry int
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_events WHERE user_id=$1", principal.UserID).Scan(&remainingTelemetry); err != nil {
		t.Fatal(err)
	}
	if remainingTelemetry != 0 {
		t.Fatalf("account deletion retained %d mobile telemetry events", remainingTelemetry)
	}
	var revokedDevices, retainedSessions, otpChallenges int
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM devices WHERE user_id=$1 AND revoked_at IS NOT NULL AND display_name=''", principal.UserID).Scan(&revokedDevices); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE user_id=$1 AND revoked_at IS NULL", principal.UserID).Scan(&retainedSessions); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM otp_challenges WHERE phone_e164=$1", "+12025550198").Scan(&otpChallenges); err != nil {
		t.Fatal(err)
	}
	if revokedDevices != 1 || retainedSessions != 0 || otpChallenges != 0 {
		t.Fatalf("identity cleanup incomplete: revoked_devices=%d active_sessions=%d otp_challenges=%d", revokedDevices, retainedSessions, otpChallenges)
	}
	repeated, err := service.RequestAccountDeletion(ctx, principal.UserID, receipt)
	if err != nil || repeated.State != "completed" {
		t.Fatalf("same receipt must be idempotent: status=%+v err=%v", repeated, err)
	}
	remoteReplay, err := service.RequestRemoteVaultAccountDeletion(ctx, principal.UserID, receipt, "remote-vault-delete-0001")
	if err != nil || remoteReplay.DeletionID == "" || remoteReplay.State != "completed" {
		t.Fatalf("Remote Vault receipt/idempotency binding: status=%+v err=%v", remoteReplay, err)
	}
	remoteReplayAgain, err := service.RequestRemoteVaultAccountDeletion(ctx, principal.UserID, receipt, "remote-vault-delete-0001")
	if err != nil || remoteReplayAgain.DeletionID != remoteReplay.DeletionID {
		t.Fatalf("same Remote Vault key must replay the same operation: first=%+v replay=%+v err=%v", remoteReplay, remoteReplayAgain, err)
	}
	if _, err = service.RequestRemoteVaultAccountDeletion(ctx, principal.UserID, receipt, "remote-vault-delete-0002"); !errors.Is(err, ErrDeletionConflict) {
		t.Fatalf("different Remote Vault key for the same deletion must conflict: %v", err)
	}
	if _, err = service.RequestAccountDeletion(ctx, principal.UserID, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x6b}, 32))); !errors.Is(err, ErrDeletionConflict) {
		t.Fatalf("different receipt for existing deletion = %v, want conflict", err)
	}
	lookedUp, err := service.GetAccountDeletionStatus(ctx, receipt)
	if err != nil || lookedUp.State != "completed" {
		t.Fatalf("receipt status lookup: status=%+v err=%v", lookedUp, err)
	}
}

func TestRemoteVaultAccountDeletionStoresOnlyKeyedReceiptDigest(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0171", "192.0.2.171", nil)
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	decoded := bytes.Repeat([]byte{0x5c}, 32)
	receipt := base64.RawURLEncoding.EncodeToString(decoded)
	const idempotencyKey = "remote-vault-keyed-receipt-0001"
	status, err := service.RequestRemoteVaultAccountDeletion(ctx, principal.UserID, receipt, idempotencyKey)
	if err != nil || status.DeletionID == "" {
		t.Fatalf("Remote Vault deletion: status=%+v err=%v", status, err)
	}

	var storedHash []byte
	var hashVersion, keyID string
	if err = service.repository.pool.QueryRow(ctx, `SELECT receipt_hash,receipt_hash_version,receipt_hash_key_id
		FROM account_deletion_requests WHERE user_id=$1`, principal.UserID).Scan(&storedHash, &hashVersion, &keyID); err != nil {
		t.Fatal(err)
	}
	wantHash := remoteVaultReceiptDigest(service.remoteVaultReceiptKey, decoded)
	legacyHash := sha256.Sum256(decoded)
	if !bytes.Equal(storedHash, wantHash) || bytes.Equal(storedHash, legacyHash[:]) ||
		bytes.Equal(storedHash, decoded) || hashVersion != "hmac-sha256-v1" || keyID != service.remoteVaultReceiptKeyID {
		t.Fatalf("receipt digest storage mismatch: version=%q key_id=%q digest_matches_hmac=%v", hashVersion, keyID, bytes.Equal(storedHash, wantHash))
	}

	replayed, err := service.ReplayRemoteVaultAccountDeletion(ctx, receipt, idempotencyKey)
	if err != nil || replayed.DeletionID != status.DeletionID {
		t.Fatalf("keyed receipt replay: first=%+v replay=%+v err=%v", status, replayed, err)
	}
	lookedUp, err := service.GetAccountDeletionStatus(ctx, receipt)
	if err != nil || lookedUp.DeletionID != status.DeletionID {
		t.Fatalf("keyed receipt status lookup: status=%+v err=%v", lookedUp, err)
	}
}

func TestRemoteVaultPreservesLegacySHA256DeletionReceipts(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0172", "192.0.2.172", nil)
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	decoded := bytes.Repeat([]byte{0x5d}, 32)
	receipt := base64.RawURLEncoding.EncodeToString(decoded)
	legacyHash := sha256.Sum256(decoded)
	if err = service.repository.RequestAccountDeletionWithIdempotency(ctx, principal.UserID, legacyHash[:], nil); err != nil {
		t.Fatal(err)
	}

	lookedUp, err := service.GetAccountDeletionStatus(ctx, receipt)
	if err != nil || lookedUp.DeletionID == "" {
		t.Fatalf("legacy receipt lookup: status=%+v err=%v", lookedUp, err)
	}
	const idempotencyKey = "remote-vault-legacy-receipt-0001"
	replayed, err := service.RequestRemoteVaultAccountDeletion(ctx, principal.UserID, receipt, idempotencyKey)
	if err != nil || replayed.DeletionID != lookedUp.DeletionID {
		t.Fatalf("legacy receipt idempotent binding: before=%+v after=%+v err=%v", lookedUp, replayed, err)
	}
	var storedHash []byte
	var hashVersion string
	var keyID *string
	if err = service.repository.pool.QueryRow(ctx, `SELECT receipt_hash,receipt_hash_version,receipt_hash_key_id
		FROM account_deletion_requests WHERE user_id=$1`, principal.UserID).Scan(&storedHash, &hashVersion, &keyID); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedHash, legacyHash[:]) || hashVersion != "sha256-v0" || keyID != nil {
		t.Fatalf("legacy row was rewritten or mis-versioned: version=%q key_id=%v", hashVersion, keyID)
	}
	if _, err = service.ReplayRemoteVaultAccountDeletion(ctx, receipt, idempotencyKey); err != nil {
		t.Fatalf("legacy receipt replay after idempotency binding: %v", err)
	}
}

func TestAccountDeletionAppendsOpaqueExternalTombstone(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0187", "192.0.2.87", nil)
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	registerPath := t.TempDir() + "/tombstones.jsonl"
	writer, err := tombstones.NewWriter(registerPath, privateKey, bytes.Repeat([]byte{0x71}, 32))
	if err != nil {
		t.Fatal(err)
	}
	service.repository.SetAccountDeletionTombstoneWriter(writer)
	receipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x72}, 32))
	if _, err = service.RequestAccountDeletion(ctx, principal.UserID, receipt); err != nil {
		t.Fatal(err)
	}
	events, err := tombstones.Verify(registerPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].EventType != "account_deleted" || events[0].AccountRef == principal.UserID {
		t.Fatalf("account deletion tombstone was not opaque and durable: %+v", events)
	}
	if _, err = service.RequestAccountDeletion(ctx, principal.UserID, receipt); err != nil {
		t.Fatalf("same-receipt retry should verify/replay the existing tombstone: %v", err)
	}
	events, err = tombstones.Verify(registerPath, publicKey)
	if err != nil || len(events) != 1 {
		t.Fatalf("same-receipt retry duplicated tombstone: events=%d err=%v", len(events), err)
	}
}

func TestAccountDeletionFailsClosedWhenExternalTombstoneRegisterUnavailable(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0186", "192.0.2.86", nil)
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := tombstones.NewWriter(t.TempDir()+"/missing/register.jsonl", privateKey, bytes.Repeat([]byte{0x73}, 32))
	if err != nil {
		t.Fatal(err)
	}
	service.repository.SetAccountDeletionTombstoneWriter(writer)
	receipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x74}, 32))
	if _, err = service.RequestAccountDeletion(ctx, principal.UserID, receipt); err == nil {
		t.Fatal("account deletion must fail closed when the independent register is unavailable")
	}
	var deletionState string
	var requestCount int
	if err = service.repository.pool.QueryRow(ctx, "SELECT deletion_state FROM users WHERE id=$1", principal.UserID).Scan(&deletionState); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM account_deletion_requests WHERE user_id=$1", principal.UserID).Scan(&requestCount); err != nil {
		t.Fatal(err)
	}
	if deletionState != "active" || requestCount != 0 {
		t.Fatalf("database mutation occurred despite failed tombstone append: state=%s requests=%d", deletionState, requestCount)
	}
}

func TestOTPVerifyAndDeviceOwnership(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	firstTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0123", "192.0.2.10", &DeviceInput{
		ClientDeviceID: "android-device-1", DisplayName: "Phone", Platform: "android",
	})
	firstPrincipal, err := service.Authenticate(ctx, firstTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	devices, err := service.ListDevices(ctx, firstPrincipal.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].ClientDeviceID != "android-device-1" {
		t.Fatalf("unexpected owner devices: %+v", devices)
	}

	secondTokens := requestAndVerify(t, service, fake, ctx, "+44 20 7946 0018", "192.0.2.11", nil)
	secondPrincipal, err := service.Authenticate(ctx, secondTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.RevokeDevice(ctx, secondPrincipal.UserID, devices[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user device revoke = %v, want not found", err)
	}
	if err = service.RevokeDevice(ctx, firstPrincipal.UserID, devices[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Authenticate(ctx, firstTokens.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked device session remained active: %v", err)
	}
	if _, err = service.Authenticate(ctx, secondTokens.AccessToken); err != nil {
		t.Fatalf("revoking another user's device affected this session: %v", err)
	}
}

func TestRefreshRotationDetectsReuseAndRevokesFamily(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	initial := requestAndVerify(t, service, fake, ctx, "+1 202 555 0144", "192.0.2.20", nil)
	rotated, err := service.Refresh(ctx, initial.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Authenticate(ctx, initial.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old access token remained active after refresh: %v", err)
	}
	if _, err = service.Refresh(ctx, initial.RefreshToken); !errors.Is(err, ErrRefreshReuse) {
		t.Fatalf("refresh reuse = %v, want reuse detection", err)
	}
	if _, err = service.Authenticate(ctx, rotated.AccessToken); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("refresh family was not revoked after reuse: %v", err)
	}
}

func TestOTPResendCooldownAndRateLimit(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	phone := "+1 202 555 0166"
	if _, _, err := service.RequestOTP(ctx, phone, "", "192.0.2.30"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, _, err := service.RequestOTP(ctx, phone, "", "192.0.2.30"); !errors.Is(err, ErrCooldown) {
			t.Fatalf("resend %d = %v, want cooldown", i, err)
		}
	}
	if _, _, err := service.RequestOTP(ctx, phone, "", "192.0.2.30"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("fourth request = %v, want rate limit", err)
	}
}

func TestDeliveryFailureInvalidatesChallenge(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	fake.SetError(ErrDeliveryUnavailable)
	phone := "+1 202 555 0188"
	if _, _, err := service.RequestOTP(ctx, phone, "", "192.0.2.40"); !errors.Is(err, ErrDeliveryUnavailable) {
		t.Fatalf("delivery failure = %v", err)
	}
	var deliveryFailedAt, consumedAt *time.Time
	if err := service.repository.pool.QueryRow(ctx, `SELECT delivery_failed_at,consumed_at FROM otp_challenges
		WHERE phone_e164=$1 ORDER BY created_at DESC LIMIT 1`, "+12025550188").Scan(&deliveryFailedAt, &consumedAt); err != nil {
		t.Fatal(err)
	}
	if deliveryFailedAt == nil || consumedAt == nil {
		t.Fatal("failed delivery challenge must be invalidated")
	}
}

func TestOTPVerifierAndRateLimitKeysArePseudonymous(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	phone := "+44 20 7946 0099"
	ip := "192.0.2.99"
	challengeID, _, err := service.RequestOTP(ctx, phone, "", ip)
	if err != nil {
		t.Fatal(err)
	}
	message, ok := fake.Last()
	if !ok {
		t.Fatal("fake provider did not capture otp")
	}
	var verifier []byte
	if err = service.repository.pool.QueryRow(ctx, "SELECT verifier_hash FROM otp_challenges WHERE id=$1", challengeID).Scan(&verifier); err != nil {
		t.Fatal(err)
	}
	if len(verifier) != 32 || bytes.Equal(verifier, []byte(message.Code)) {
		t.Fatal("otp verifier must be a keyed digest, not plaintext")
	}
	for _, key := range [][]byte{
		keyedDigest(service.otpPepper, "phone:"+message.Destination),
		keyedDigest(service.otpPepper, "ip:"+ip),
	} {
		var count int
		if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM auth_rate_limits WHERE bucket_key=$1", key).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("pseudonymous rate-limit key has %d rows, want 1", count)
		}
	}
}

func TestHTTPAuthResponsesDoNotExposePhoneOrOTP(t *testing.T) {
	service, fake, _ := newIntegrationIdentity(t)
	handler := NewHTTPHandler(service)
	phone := "+12025550177"
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/challenges", strings.NewReader(`{"phone":"+12025550177"}`))
	request.RemoteAddr = "192.0.2.77:12345"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("challenge status = %d, body=%s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), phone) {
		t.Fatal("phone number leaked in challenge response")
	}
	var challenge struct {
		ID string `json:"challenge_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	message, ok := fake.Last()
	if !ok {
		t.Fatal("fake provider did not capture otp")
	}
	if strings.Contains(response.Body.String(), message.Code) {
		t.Fatal("otp code leaked in challenge response")
	}
	verifyBody, _ := json.Marshal(otpVerifyRequest{ChallengeID: challenge.ID, Code: message.Code})
	verifyRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/verify", bytes.NewReader(verifyBody))
	verifyRequest.RemoteAddr = request.RemoteAddr
	verifyResponse := httptest.NewRecorder()
	handler.ServeHTTP(verifyResponse, verifyRequest)
	if verifyResponse.Code != http.StatusOK {
		t.Fatalf("verify status = %d, body=%s", verifyResponse.Code, verifyResponse.Body.String())
	}
	if strings.Contains(verifyResponse.Body.String(), phone) || strings.Contains(verifyResponse.Body.String(), message.Code) {
		t.Fatal("phone or otp leaked in token response")
	}
	var tokens IssuedTokens
	if err := json.Unmarshal(verifyResponse.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	devicesRequest := httptest.NewRequest(http.MethodGet, "/v1/devices", nil)
	devicesRequest.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	devicesResponse := httptest.NewRecorder()
	handler.ServeHTTP(devicesResponse, devicesRequest)
	if devicesResponse.Code != http.StatusOK {
		t.Fatalf("device list status = %d, body=%s", devicesResponse.Code, devicesResponse.Body.String())
	}
}

func TestOTPAttemptLimitLocksChallenge(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	challengeID, _, err := service.RequestOTP(ctx, "+1 202 555 0197", "", "192.0.2.97")
	if err != nil {
		t.Fatal(err)
	}
	message, ok := fake.Last()
	if !ok {
		t.Fatal("fake provider did not capture otp")
	}
	wrong := "000000"
	if wrong == message.Code {
		wrong = "111111"
	}
	for attempt := 0; attempt < otpMaxAttempts; attempt++ {
		if _, err = service.VerifyOTP(ctx, challengeID, wrong, "192.0.2.97", nil); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("wrong code attempt %d = %v", attempt+1, err)
		}
	}
	if _, err = service.VerifyOTP(ctx, challengeID, message.Code, "192.0.2.97", nil); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("correct code after lockout = %v, want unauthorized", err)
	}
	var attempts int16
	if err = service.repository.pool.QueryRow(ctx, "SELECT attempts FROM otp_challenges WHERE id=$1", challengeID).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != otpMaxAttempts {
		t.Fatalf("stored attempts = %d, want %d", attempts, otpMaxAttempts)
	}
}

func TestAccountDeletionRetainsInFlightProviderCreateReference(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0176", "192.0.2.176", &DeviceInput{
		ClientDeviceID: "deletion-race-device", DisplayName: "Test device", Platform: "android",
	})
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	var deviceID string
	if err = service.repository.pool.QueryRow(ctx, "SELECT id::text FROM devices WHERE user_id=$1 AND revoked_at IS NULL", principal.UserID).Scan(&deviceID); err != nil {
		t.Fatal(err)
	}
	recordingID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	jobID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	outboxID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	leaseToken, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	leaseUntil := time.Now().Add(5 * time.Minute)
	objectKey := "recordings/" + recordingID + "/deletion-race.wav"
	if _, err = service.repository.pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,expected_sha256,object_key,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',16,repeat('a',64),$4,now())`,
		recordingID, principal.UserID, deviceID, objectKey); err != nil {
		t.Fatal(err)
	}
	if _, err = service.repository.pool.Exec(ctx, `INSERT INTO processing_jobs(
		id,recording_id,workflow_version,provider,state,attempts,max_attempts,lease_token,lease_until,idempotency_key
	) VALUES($1,$2,'speech-v1','voxpipe','dispatching',1,3,$3,$4,$5)`,
		jobID, recordingID, leaseToken, leaseUntil, "deletion-race-"+jobID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.repository.pool.Exec(ctx, `INSERT INTO processing_outbox(
		id,job_id,state,lease_token,lease_until
	) VALUES($1,$2,'leased',$3,$4)`, outboxID, jobID, leaseToken, leaseUntil); err != nil {
		t.Fatal(err)
	}

	receiptBytes := make([]byte, 32)
	if _, err = rand.Read(receiptBytes); err != nil {
		t.Fatal(err)
	}
	receipt := base64.RawURLEncoding.EncodeToString(receiptBytes)
	status, err := service.RequestAccountDeletion(ctx, principal.UserID, receipt)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "local_cleanup_pending" || status.ProviderErasurePending != 1 {
		t.Fatalf("deletion must remain pending for an in-flight provider create: %+v", status)
	}
	var storedJobID string
	var providerSession *string
	var refState string
	if err = service.repository.pool.QueryRow(ctx, `SELECT processing_job_id::text,provider_session_id::text,state
		FROM account_deletion_provider_refs WHERE request_id=(SELECT id FROM account_deletion_requests WHERE user_id=$1)`,
		principal.UserID).Scan(&storedJobID, &providerSession, &refState); err != nil {
		t.Fatal(err)
	}
	if storedJobID != jobID || providerSession != nil || refState != "pending" {
		t.Fatalf("in-flight provider reference not retained: job=%s session=%v state=%s", storedJobID, providerSession, refState)
	}
	var erasureRecordingID, erasureKey, erasureState, erasureSession string
	if err = service.repository.pool.QueryRow(ctx, `SELECT recording_id::text,erasure_idempotency_key,state,
		COALESCE(provider_session_id::text,'')
		FROM recording_provider_erasure_jobs WHERE processing_job_id=$1`, jobID).
		Scan(&erasureRecordingID, &erasureKey, &erasureState, &erasureSession); err != nil {
		t.Fatal(err)
	}
	if erasureRecordingID != recordingID || erasureKey != "ghif-erasure:"+jobID ||
		erasureState != "pending" || erasureSession != "" {
		t.Fatalf("account deletion did not create a durable local erasure dependency: recording=%s key=%s state=%s session=%s",
			erasureRecordingID, erasureKey, erasureState, erasureSession)
	}
	var jobState, outboxState string
	if err = service.repository.pool.QueryRow(ctx, "SELECT state FROM processing_jobs WHERE id=$1", jobID).Scan(&jobState); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT state FROM processing_outbox WHERE job_id=$1", jobID).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if jobState != "cancelled" || outboxState != "completed" {
		t.Fatalf("local dispatch not fenced: job=%s outbox=%s", jobState, outboxState)
	}
}

func TestAccountDeletionReportsLegalHoldAsRetentionException(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0177", "192.0.2.177", &DeviceInput{
		ClientDeviceID: "legal-hold-device", DisplayName: "Test device", Platform: "ios",
	})
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	var deviceID string
	if err = service.repository.pool.QueryRow(ctx, "SELECT id::text FROM devices WHERE user_id=$1 AND revoked_at IS NULL", principal.UserID).Scan(&deviceID); err != nil {
		t.Fatal(err)
	}
	recordingID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	holdID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.repository.pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,expected_sha256,object_key,uploaded_at
	) VALUES($1,$2,$3,'uploaded','audio/wav',16,repeat('b',64),'recordings/legal-hold.wav',now()-interval '48 hours')`,
		recordingID, principal.UserID, deviceID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.repository.pool.Exec(ctx, `INSERT INTO recording_retention_exceptions(
		id,recording_id,reason_code,reference_hash,created_by,expires_at
	) VALUES($1,$2,'legal_hold',$3,'operator-test',now()+interval '24 hours')`,
		holdID, recordingID, strings.Repeat("c", 64)); err != nil {
		t.Fatal(err)
	}

	receipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x74}, 32))
	status, err := service.RequestAccountDeletion(ctx, principal.UserID, receipt)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "retention_exception" || status.RetentionExceptions != 1 ||
		status.LocalRecordingsRemaining != 1 || status.PendingStorageCleanup != 1 {
		t.Fatalf("legal hold must remain an explicit deletion exception: %+v", status)
	}
	var phone *string
	var deletionState string
	if err = service.repository.pool.QueryRow(ctx, "SELECT phone_e164,deletion_state FROM users WHERE id=$1", principal.UserID).Scan(&phone, &deletionState); err != nil {
		t.Fatal(err)
	}
	if phone != nil || deletionState != "retention_exception" {
		t.Fatalf("identity data was not minimized while preserving hold: phone=%v state=%s", phone, deletionState)
	}
	var recordingState, cleanupState string
	if err = service.repository.pool.QueryRow(ctx, "SELECT status FROM recordings WHERE id=$1", recordingID).Scan(&recordingState); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT state FROM recording_cleanup_jobs WHERE recording_id=$1", recordingID).Scan(&cleanupState); err != nil {
		t.Fatal(err)
	}
	if recordingState != "deletion_pending" || cleanupState != "pending" {
		t.Fatalf("held recording cleanup should remain paused: recording=%s cleanup=%s", recordingState, cleanupState)
	}
}

func TestRemoteVaultAccountDeletionReceiptProjection(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0187", "192.0.2.87", &DeviceInput{
		ClientDeviceID: "remote-vault-delete-device", DisplayName: "Remote Vault test", Platform: "ios",
	})
	receipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x39}, 32))
	handler := NewRemoteVaultProjectionHandler(service)

	request := httptest.NewRequest(http.MethodPost, "/v1/account/deletions", strings.NewReader(`{"confirm":true}`))
	request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "remote-vault-delete-0001")
	request.Header.Set("X-Deletion-Receipt", receipt)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("Remote Vault account deletion status=%d body=%s", response.Code, response.Body.String())
	}
	var accepted remoteVaultAccountDeletionStatus
	if err := json.Unmarshal(response.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.DeletionID == "" || accepted.State != "backup_retention_pending" || accepted.RequestedAt.IsZero() ||
		accepted.LocalCleanupRemaining != 0 || accepted.ProviderErasurePending != 0 ||
		accepted.BackupRetentionPending != nil || accepted.RetentionExceptionCount != 0 || accepted.CompletedAt != nil {
		t.Fatalf("unexpected contract account-deletion projection: %+v", accepted)
	}
	var envelope map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"phone", "recording_id", "storage_key", "provider_session_id", "receipt"} {
		if _, exists := envelope[forbidden]; exists {
			t.Fatalf("account deletion projection leaked forbidden field %q: %v", forbidden, envelope)
		}
	}

	retry := httptest.NewRequest(http.MethodPost, "/v1/account/deletions", strings.NewReader(`{"confirm":true}`))
	retry.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	retry.Header.Set("Content-Type", "application/json")
	retry.Header.Set("Idempotency-Key", "remote-vault-delete-0001")
	retry.Header.Set("X-Deletion-Receipt", receipt)
	retryResponse := httptest.NewRecorder()
	handler.ServeHTTP(retryResponse, retry)
	if retryResponse.Code != http.StatusAccepted {
		t.Fatalf("receipt-authorized lost-response replay=%d body=%s", retryResponse.Code, retryResponse.Body.String())
	}
	var replayed remoteVaultAccountDeletionStatus
	if err := json.Unmarshal(retryResponse.Body.Bytes(), &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed.DeletionID != accepted.DeletionID || replayed.State != accepted.State {
		t.Fatalf("lost-response retry created a different operation: accepted=%+v replayed=%+v", accepted, replayed)
	}

	conflictRetry := httptest.NewRequest(http.MethodPost, "/v1/account/deletions", strings.NewReader(`{"confirm":true}`))
	conflictRetry.Header.Set("Content-Type", "application/json")
	conflictRetry.Header.Set("Idempotency-Key", "remote-vault-delete-0002")
	conflictRetry.Header.Set("X-Deletion-Receipt", receipt)
	conflictResponse := httptest.NewRecorder()
	handler.ServeHTTP(conflictResponse, conflictRetry)
	if conflictResponse.Code != http.StatusConflict {
		t.Fatalf("receipt-authorized conflicting retry=%d body=%s, want 409", conflictResponse.Code, conflictResponse.Body.String())
	}

	poll := httptest.NewRequest(http.MethodGet, "/v1/account/deletions/status", nil)
	poll.Header.Set("X-Deletion-Receipt", receipt)
	pollResponse := httptest.NewRecorder()
	handler.ServeHTTP(pollResponse, poll)
	if pollResponse.Code != http.StatusOK {
		t.Fatalf("receipt-only status poll=%d body=%s", pollResponse.Code, pollResponse.Body.String())
	}
	var polled remoteVaultAccountDeletionStatus
	if err := json.Unmarshal(pollResponse.Body.Bytes(), &polled); err != nil {
		t.Fatal(err)
	}
	if polled.DeletionID != accepted.DeletionID || polled.State != accepted.State ||
		polled.BackupRetentionPending != nil || polled.CompletedAt != nil {
		t.Fatalf("receipt poll changed deletion operation: accepted=%+v polled=%+v", accepted, polled)
	}
}

func TestRemoteVaultAccountDeletionProjectionFailsClosedForBackupUnknown(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name   string
		status AccountDeletionStatus
		state  string
	}{
		{name: "local cleanup", status: AccountDeletionStatus{LocalRecordingsRemaining: 1}, state: "local_cleanup_pending"},
		{name: "provider erasure", status: AccountDeletionStatus{ProviderErasurePending: 2}, state: "provider_pending"},
		{name: "retention exception", status: AccountDeletionStatus{RetentionExceptions: 1}, state: "retention_exception"},
		{name: "backup inventory unknown", status: AccountDeletionStatus{CompletedAt: &now}, state: "backup_retention_pending"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := projectRemoteVaultAccountDeletion(tc.status)
			if got.State != tc.state || got.BackupRetentionPending != nil || got.CompletedAt != nil {
				t.Fatalf("projection must preserve unknown backup state: got=%+v want_state=%s", got, tc.state)
			}
		})
	}
}

func TestRemoteVaultReceiptRateLimitsUseHMACBuckets(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)

	const receiptRemoteAddr = "192.0.2.44:4321"
	receiptBytes := bytes.Repeat([]byte{0x71}, 32)
	receipt := base64.RawURLEncoding.EncodeToString(receiptBytes)
	for i := 0; i < 30; i++ {
		if err := service.CheckRemoteVaultReceiptStatusRateLimit(ctx, receiptRemoteAddr, receipt); err != nil {
			t.Fatalf("status receipt request %d was unexpectedly limited: %v", i+1, err)
		}
	}
	if err := service.CheckRemoteVaultReceiptStatusRateLimit(ctx, receiptRemoteAddr, receipt); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected per-receipt status limit, got %v", err)
	}

	const ipRemoteAddr = "10.193.1.45:4321"
	for i := 0; i < 60; i++ {
		candidate := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{byte(i + 1)}, 32))
		if err := service.CheckRemoteVaultReceiptStatusRateLimit(ctx, ipRemoteAddr, candidate); err != nil {
			t.Fatalf("status ip request %d was unexpectedly limited: %v", i+1, err)
		}
	}
	nextReceipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x7f}, 32))
	if err := service.CheckRemoteVaultReceiptStatusRateLimit(ctx, ipRemoteAddr, nextReceipt); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected per-ip status limit, got %v", err)
	}

	const invalidRemoteAddr = "10.193.2.46:4321"
	for i := 0; i < 10; i++ {
		if err := service.RecordRemoteVaultInvalidReceiptAttempt(ctx, invalidRemoteAddr); err != nil {
			t.Fatalf("invalid receipt attempt %d was unexpectedly limited: %v", i+1, err)
		}
	}
	if err := service.RecordRemoteVaultInvalidReceiptAttempt(ctx, invalidRemoteAddr); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected invalid receipt attempt limit, got %v", err)
	}

	forceCounter := func(bucketType string, key []byte) {
		t.Helper()
		if _, err := service.repository.pool.Exec(ctx, `UPDATE remote_vault_receipt_rate_limits SET request_count=2147483647 WHERE bucket_type=$1 AND bucket_key=$2`, bucketType, key); err != nil {
			t.Fatalf("force %s counter to max: %v", bucketType, err)
		}
	}
	assertCounter := func(bucketType string, key []byte, want int) {
		t.Helper()
		var got int
		if err := service.repository.pool.QueryRow(ctx, `SELECT request_count FROM remote_vault_receipt_rate_limits WHERE bucket_type=$1 AND bucket_key=$2`, bucketType, key).Scan(&got); err != nil {
			t.Fatalf("read %s counter: %v", bucketType, err)
		}
		if got != want {
			t.Fatalf("%s counter = %d, want saturated value %d", bucketType, got, want)
		}
	}

	receiptKey := keyedDigest(service.otpPepper, "remote-vault:receipt-status:receipt:"+string(receiptBytes))
	forceCounter("status_receipt", receiptKey)
	if err := service.CheckRemoteVaultReceiptStatusRateLimit(ctx, receiptRemoteAddr, receipt); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("saturated receipt counter should stay rate limited, got %v", err)
	}
	assertCounter("status_receipt", receiptKey, 31)

	statusIPKey := keyedDigest(service.otpPepper, "remote-vault:receipt-status:ip:"+remoteIP(ipRemoteAddr))
	forceCounter("status_ip", statusIPKey)
	if err := service.CheckRemoteVaultReceiptStatusRateLimit(ctx, ipRemoteAddr, nextReceipt); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("saturated status IP counter should stay rate limited, got %v", err)
	}
	assertCounter("status_ip", statusIPKey, 61)

	invalidIPKey := keyedDigest(service.otpPepper, "remote-vault:invalid-receipt:ip:"+remoteIP(invalidRemoteAddr))
	invalidNetworkKey := keyedDigest(service.otpPepper, "remote-vault:invalid-receipt:network:"+remoteNetwork(invalidRemoteAddr))
	if err := service.repository.ResetRemoteVaultAdaptiveRateLimit(ctx, invalidIPKey, invalidNetworkKey); err != nil {
		t.Fatalf("reset adaptive block before counter saturation check: %v", err)
	}
	forceCounter("invalid_ip", invalidIPKey)
	if err := service.RecordRemoteVaultInvalidReceiptAttempt(ctx, invalidRemoteAddr); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("saturated invalid IP counter should stay rate limited, got %v", err)
	}
	assertCounter("invalid_ip", invalidIPKey, 11)

	rows, err := service.repository.pool.Query(ctx, `SELECT bucket_type, bucket_key FROM remote_vault_receipt_rate_limits`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var bucketType string
		var bucketKey []byte
		if err = rows.Scan(&bucketType, &bucketKey); err != nil {
			t.Fatal(err)
		}
		if len(bucketKey) != 32 {
			t.Fatalf("bucket %q has key length %d, want 32", bucketType, len(bucketKey))
		}
		if bytes.Contains(bucketKey, []byte("192.0.2.")) || bytes.Equal(bucketKey, receiptBytes) {
			t.Fatalf("bucket %q persisted a raw network or receipt identifier", bucketType)
		}
		seen[bucketType] = true
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, bucketType := range []string{"status_ip", "status_receipt", "invalid_ip"} {
		if !seen[bucketType] {
			t.Fatalf("expected a %q monitoring bucket", bucketType)
		}
	}
}

func TestRemoteVaultInvalidReceiptResponsesAreUniformAndRateLimited(t *testing.T) {
	service, _, _ := newIntegrationIdentity(t)

	call := func(remoteAddr, receipt string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "/remote-vault/v1/account/deletion", nil)
		request.RemoteAddr = remoteAddr
		request.Header.Set("X-Deletion-Receipt", receipt)
		recorder := httptest.NewRecorder()
		service.handleRemoteVaultGetAccountDeletionStatus(recorder, request)
		return recorder
	}

	malformed := call("10.193.3.70:4321", "not-a-canonical-receipt")
	unknownReceipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x55}, 32))
	unknown := call("10.193.4.71:4321", unknownReceipt)
	if malformed.Code != http.StatusUnauthorized || unknown.Code != http.StatusUnauthorized {
		t.Fatalf("malformed and unknown receipts must have the same status, got malformed=%d unknown=%d", malformed.Code, unknown.Code)
	}
	var malformedBody, unknownBody map[string]any
	if err := json.Unmarshal(malformed.Body.Bytes(), &malformedBody); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(unknown.Body.Bytes(), &unknownBody); err != nil {
		t.Fatal(err)
	}
	malformedError, malformedOK := malformedBody["error"].(map[string]any)
	unknownError, unknownOK := unknownBody["error"].(map[string]any)
	if !malformedOK || !unknownOK || malformedError["code"] != "UNAUTHENTICATED" || malformedError["code"] != unknownError["code"] {
		t.Fatalf("malformed and unknown receipt errors differ: malformed=%v unknown=%v", malformedError["code"], unknownError["code"])
	}

	for i := 0; i < 10; i++ {
		response := call("192.0.2.72:4321", "not-a-canonical-receipt")
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("invalid attempt %d returned %d, want 401", i+1, response.Code)
		}
	}
	limited := call("192.0.2.72:4321", "not-a-canonical-receipt")
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("11th invalid receipt attempt returned %d, want 429", limited.Code)
	}
	if got := limited.Header().Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, want 60", got)
	}
}

// TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding covers canonical base64url and exact decoded-length rejection.
func TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding(t *testing.T) {
	service, _, ctx := newIntegrationIdentity(t)
	const syntheticUserID = "00000000-0000-0000-0000-000000000000"

	canonicalZero := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0}, 32))
	cases := []struct {
		name           string
		receipt        string
		idempotencyKey string
		remoteAddr     string
	}{
		{
			name:           "padding is rejected",
			receipt:        base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)),
			idempotencyKey: "remote-vault-cry-invalid-01",
			remoteAddr:     "198.18.0.192:12345",
		},
		{
			name:           "invalid alphabet is rejected",
			receipt:        strings.Repeat("!", 43),
			idempotencyKey: "remote-vault-cry-invalid-02",
			remoteAddr:     "198.18.0.193:12345",
		},
		{
			name:           "short decoded receipt is rejected",
			receipt:        base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 31)),
			idempotencyKey: "remote-vault-cry-invalid-03",
			remoteAddr:     "198.18.0.194:12345",
		},
		{
			name:           "long decoded receipt is rejected",
			receipt:        base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{3}, 33)),
			idempotencyKey: "remote-vault-cry-invalid-04",
			remoteAddr:     "198.18.0.195:12345",
		},
		{
			name:           "non-zero unused base64 bits are rejected",
			receipt:        canonicalZero[:len(canonicalZero)-1] + "B",
			idempotencyKey: "remote-vault-cry-invalid-05",
			remoteAddr:     "198.18.0.196:12345",
		},
	}

	unknownReceipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xee}, 32))
	unknownRequest := httptest.NewRequest(http.MethodGet, "/remote-vault/v1/account/deletion", nil)
	unknownRequest.Header.Set("X-Deletion-Receipt", unknownReceipt)
	unknownRequest.RemoteAddr = "198.18.0.191:12345"
	unknownResponse := httptest.NewRecorder()
	service.handleRemoteVaultGetAccountDeletionStatus(unknownResponse, unknownRequest)

	var unknownBody map[string]any
	if err := json.Unmarshal(unknownResponse.Body.Bytes(), &unknownBody); err != nil {
		t.Fatal(err)
	}
	unknownError, ok := unknownBody["error"].(map[string]any)
	if unknownResponse.Code != http.StatusUnauthorized || !ok || unknownError["code"] != "UNAUTHENTICATED" {
		t.Fatalf("unknown canonical receipt response = %d %v, want 401 UNAUTHENTICATED", unknownResponse.Code, unknownBody)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/remote-vault/v1/account/deletion", nil)
			request.Header.Set("X-Deletion-Receipt", tc.receipt)
			request.RemoteAddr = tc.remoteAddr
			response := httptest.NewRecorder()
			service.handleRemoteVaultGetAccountDeletionStatus(response, request)

			var body map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			errorObject, ok := body["error"].(map[string]any)
			if response.Code != unknownResponse.Code || !ok || errorObject["code"] != unknownError["code"] {
				t.Fatalf("invalid receipt response = %d %v, want same status/error as unknown receipt %d %v", response.Code, body, unknownResponse.Code, unknownError)
			}

			if _, err := service.RequestRemoteVaultAccountDeletion(ctx, syntheticUserID, tc.receipt, tc.idempotencyKey); !errors.Is(err, ErrDeletionReceiptInvalid) {
				t.Fatalf("invalid receipt error = %v, want ErrDeletionReceiptInvalid", err)
			}
			if _, err := service.ReplayRemoteVaultAccountDeletion(ctx, tc.receipt, tc.idempotencyKey); !errors.Is(err, ErrDeletionReceiptInvalid) {
				t.Fatalf("invalid replay receipt error = %v, want ErrDeletionReceiptInvalid", err)
			}
		})
	}

	var deletionCount int
	if err := service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM account_deletion_requests WHERE user_id=$1", syntheticUserID).Scan(&deletionCount); err != nil {
		t.Fatal(err)
	}
	if deletionCount != 0 {
		t.Fatalf("invalid receipt vectors created %d deletion operations, want none", deletionCount)
	}
}

func TestRemoteVaultReceiptKeyRotationPreservesExistingReceipts(t *testing.T) {
	oldService, fake, ctx := newIntegrationIdentity(t)
	oldTokens := requestAndVerify(t, oldService, fake, ctx, "+1 202 555 0141", "192.0.2.141", nil)
	oldPrincipal, err := oldService.Authenticate(ctx, oldTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	oldReceiptBytes := bytes.Repeat([]byte{0x41}, 32)
	oldReceipt := base64.RawURLEncoding.EncodeToString(oldReceiptBytes)
	const oldIdempotency = "receipt-rotation-old-retry-0001"
	oldStatus, err := oldService.RequestRemoteVaultAccountDeletion(ctx, oldPrincipal.UserID, oldReceipt, oldIdempotency)
	if err != nil {
		t.Fatalf("create receipt under old key: %v", err)
	}

	newKey := bytes.Repeat([]byte{0x72}, 32)
	rotatedService, err := NewServiceWithRemoteVaultReceiptKeySet(
		oldService.repository, fake, oldService.tokens, oldService.otpPepper, oldService.refreshPepper,
		"receipt-new", map[string][]byte{
			"receipt-test": bytes.Repeat([]byte{0x63}, 32),
			"receipt-new":  newKey,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	oldReplay, err := rotatedService.ReplayRemoteVaultAccountDeletion(ctx, oldReceipt, oldIdempotency)
	if err != nil || oldReplay.DeletionID != oldStatus.DeletionID {
		t.Fatalf("old receipt replay failed during overlap: status=%+v err=%v", oldReplay, err)
	}
	oldLookup, err := rotatedService.GetAccountDeletionStatus(ctx, oldReceipt)
	if err != nil || oldLookup.DeletionID != oldStatus.DeletionID {
		t.Fatalf("old receipt lookup failed during overlap: status=%+v err=%v", oldLookup, err)
	}

	newTokens := requestAndVerify(t, rotatedService, fake, ctx, "+1 202 555 0142", "192.0.2.142", nil)
	newPrincipal, err := rotatedService.Authenticate(ctx, newTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	newReceiptBytes := bytes.Repeat([]byte{0x42}, 32)
	newReceipt := base64.RawURLEncoding.EncodeToString(newReceiptBytes)
	newStatus, err := rotatedService.RequestRemoteVaultAccountDeletion(ctx, newPrincipal.UserID, newReceipt, "receipt-rotation-new-retry-0001")
	if err != nil {
		t.Fatalf("create receipt under active key: %v", err)
	}
	if newStatus.DeletionID == "" {
		t.Fatal("new active-key receipt did not return a deletion ID")
	}
	var storedHash []byte
	var storedKeyID, storedVersion string
	if err = rotatedService.repository.pool.QueryRow(ctx, `SELECT receipt_hash,receipt_hash_key_id,receipt_hash_version
		FROM account_deletion_requests WHERE user_id=$1`, newPrincipal.UserID).Scan(&storedHash, &storedKeyID, &storedVersion); err != nil {
		t.Fatal(err)
	}
	want := remoteVaultReceiptDigest(newKey, newReceiptBytes)
	if !bytes.Equal(storedHash, want) || storedKeyID != "receipt-new" || storedVersion != "hmac-sha256-v1" {
		t.Fatalf("new receipt did not use active key: key_id=%q version=%q digest_match=%v", storedKeyID, storedVersion, bytes.Equal(storedHash, want))
	}
	if _, err = rotatedService.GetAccountDeletionStatus(ctx, newReceipt); err != nil {
		t.Fatalf("new receipt lookup failed: %v", err)
	}

	retiredService, err := NewServiceWithRemoteVaultReceiptKeySet(
		oldService.repository, fake, oldService.tokens, oldService.otpPepper, oldService.refreshPepper,
		"receipt-new", map[string][]byte{"receipt-new": newKey},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = retiredService.GetAccountDeletionStatus(ctx, oldReceipt); !errors.Is(err, ErrDeletionReceiptInvalid) {
		t.Fatalf("retired key must fail closed for old receipts, got %v", err)
	}
	if _, err = retiredService.GetAccountDeletionStatus(ctx, newReceipt); err != nil {
		t.Fatalf("retiring old key invalidated new receipt: %v", err)
	}
}

func TestRemoteVaultDeletionReceiptTamperingFailsClosed(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0143", "192.0.2.143", nil)
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	receiptBytes := bytes.Repeat([]byte{0x51}, 32)
	receipt := base64.RawURLEncoding.EncodeToString(receiptBytes)
	if _, err = service.RequestRemoteVaultAccountDeletion(ctx, principal.UserID, receipt, "receipt-tamper-retry-0001"); err != nil {
		t.Fatal(err)
	}
	tamperedBytes := append([]byte(nil), receiptBytes...)
	tamperedBytes[0] ^= 0x80
	tampered := base64.RawURLEncoding.EncodeToString(tamperedBytes)
	if _, err = service.GetAccountDeletionStatus(ctx, tampered); !errors.Is(err, ErrDeletionReceiptInvalid) {
		t.Fatalf("tampered deletion receipt error=%v, want ErrDeletionReceiptInvalid", err)
	}
	if _, err = service.GetAccountDeletionStatus(ctx, receipt); err != nil {
		t.Fatalf("tampering attempt invalidated original receipt: %v", err)
	}
}

func TestRemoteVaultDeletionReceiptCannotBeReboundAcrossSubjects(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tombstonePath := t.TempDir() + "/tombstones.jsonl"
	_, tombstonePrivateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tombstonePublicKey := tombstonePrivateKey.Public().(ed25519.PublicKey)
	tombstoneIdentifierKey := bytes.Repeat([]byte{0x71}, 32)
	tombstoneWriter, err := tombstones.NewWriter(tombstonePath, tombstonePrivateKey, tombstoneIdentifierKey)
	if err != nil {
		t.Fatal(err)
	}
	service.repository.tombstoneWriter = tombstoneWriter
	firstTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0144", "192.0.2.144", nil)
	secondTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0145", "192.0.2.145", nil)
	first, err := service.Authenticate(ctx, firstTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Authenticate(ctx, secondTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}

	receipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x61}, 32))
	firstStatus, err := service.RequestRemoteVaultAccountDeletion(ctx, first.UserID, receipt, "cross-subject-receipt-first-0001")
	if err != nil {
		t.Fatalf("create first subject deletion: %v", err)
	}
	if _, err = service.RequestRemoteVaultAccountDeletion(ctx, second.UserID, receipt, "cross-subject-receipt-second-0001"); !errors.Is(err, ErrDeletionReceiptInvalid) {
		t.Fatalf("reusing another subject's receipt = %v, want ErrDeletionReceiptInvalid", err)
	}

	var secondDeletionCount, secondSessionCount int
	var secondDeletionState string
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM account_deletion_requests WHERE user_id=$1", second.UserID).Scan(&secondDeletionCount); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT deletion_state FROM users WHERE id=$1", second.UserID).Scan(&secondDeletionState); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE user_id=$1", second.UserID).Scan(&secondSessionCount); err != nil {
		t.Fatal(err)
	}
	if secondDeletionCount != 0 || secondDeletionState != "active" || secondSessionCount == 0 {
		t.Fatalf("cross-subject receipt reuse mutated second account: deletions=%d state=%q sessions=%d", secondDeletionCount, secondDeletionState, secondSessionCount)
	}
	events, err := tombstones.Verify(tombstonePath, tombstonePublicKey)
	if err != nil {
		t.Fatal(err)
	}
	firstAccountRef, err := tombstones.OpaqueRef(tombstoneIdentifierKey, "account", first.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].EventType != "account_deleted" || events[0].AccountRef != firstAccountRef {
		t.Fatalf("cross-subject receipt reuse appended an unexpected tombstone: %+v", events)
	}

	firstLookup, err := service.GetAccountDeletionStatus(ctx, receipt)
	if err != nil || firstLookup.DeletionID != firstStatus.DeletionID {
		t.Fatalf("original receipt binding changed: status=%+v err=%v", firstLookup, err)
	}
}

func TestRemoteVaultDeletionReceiptConcurrentReuseHasSingleOwner(t *testing.T) {
	service, fake, ctx := newIntegrationIdentity(t)
	tombstonePath := t.TempDir() + "/tombstones.jsonl"
	_, tombstonePrivateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tombstonePublicKey := tombstonePrivateKey.Public().(ed25519.PublicKey)
	tombstoneIdentifierKey := bytes.Repeat([]byte{0x72}, 32)
	tombstoneWriter, err := tombstones.NewWriter(tombstonePath, tombstonePrivateKey, tombstoneIdentifierKey)
	if err != nil {
		t.Fatal(err)
	}
	service.repository.tombstoneWriter = tombstoneWriter
	firstTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0146", "192.0.2.146", nil)
	secondTokens := requestAndVerify(t, service, fake, ctx, "+1 202 555 0147", "192.0.2.147", nil)
	first, err := service.Authenticate(ctx, firstTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Authenticate(ctx, secondTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}

	receiptBytes := bytes.Repeat([]byte{0x62}, 32)
	receipt := base64.RawURLEncoding.EncodeToString(receiptBytes)
	type result struct {
		userID string
		err    error
	}
	results := make(chan result, 2)
	var group sync.WaitGroup
	for _, userID := range []string{first.UserID, second.UserID} {
		group.Add(1)
		go func(id string) {
			defer group.Done()
			_, requestErr := service.RequestRemoteVaultAccountDeletion(ctx, id, receipt, "cross-subject-concurrent-"+id)
			results <- result{userID: id, err: requestErr}
		}(userID)
	}
	group.Wait()
	close(results)

	var winnerID, loserID string
	successes, rejected := 0, 0
	for result := range results {
		switch {
		case result.err == nil:
			successes++
			winnerID = result.userID
		case errors.Is(result.err, ErrDeletionReceiptInvalid):
			rejected++
			loserID = result.userID
		default:
			t.Fatalf("concurrent receipt request for %s returned unexpected error: %v", result.userID, result.err)
		}
	}
	if successes != 1 || rejected != 1 || winnerID == "" || loserID == "" {
		t.Fatalf("receipt ownership results: successes=%d rejected=%d winner=%q loser=%q", successes, rejected, winnerID, loserID)
	}

	digest := remoteVaultReceiptDigest(service.remoteVaultReceiptKey, receiptBytes)
	var receiptRows, loserRows, loserSessions int
	var loserState string
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM account_deletion_requests WHERE receipt_hash=$1", digest).Scan(&receiptRows); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM account_deletion_requests WHERE user_id=$1", loserID).Scan(&loserRows); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT deletion_state FROM users WHERE id=$1", loserID).Scan(&loserState); err != nil {
		t.Fatal(err)
	}
	if err = service.repository.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE user_id=$1", loserID).Scan(&loserSessions); err != nil {
		t.Fatal(err)
	}
	if receiptRows != 1 || loserRows != 0 || loserState != "active" || loserSessions == 0 {
		t.Fatalf("concurrent receipt reuse was not isolated: receipt_rows=%d loser_rows=%d loser_state=%q loser_sessions=%d", receiptRows, loserRows, loserState, loserSessions)
	}
	events, err := tombstones.Verify(tombstonePath, tombstonePublicKey)
	if err != nil {
		t.Fatal(err)
	}
	winnerAccountRef, err := tombstones.OpaqueRef(tombstoneIdentifierKey, "account", winnerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].EventType != "account_deleted" || events[0].AccountRef != winnerAccountRef {
		t.Fatalf("concurrent receipt reuse appended an unexpected tombstone: %+v", events)
	}
}


func TestHTTPOTPChallengeReturnsBoundedTimeoutWhenPoolIsExhausted(t *testing.T) {
	service, _, _ := newIntegrationIdentity(t)
	pool := service.repository.pool
	poolLimit := int(pool.Config().MaxConns)
	if poolLimit < 1 {
		t.Fatal("database pool has no available connection capacity")
	}

	acquireCtx, acquireCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer acquireCancel()
	connections := make([]*pgxpool.Conn, 0, poolLimit)
	for i := 0; i < poolLimit; i++ {
		connection, err := pool.Acquire(acquireCtx)
		if err != nil {
			t.Fatalf("exhaust database pool at connection %d/%d: %v", i+1, poolLimit, err)
		}
		connections = append(connections, connection)
	}
	defer func() {
		for _, connection := range connections {
			connection.Release()
		}
	}()

	requestCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/challenges",
		strings.NewReader(`{"phone":"+1 202 555 0143","region":"US"}`)).WithContext(requestCtx)
	response := httptest.NewRecorder()
	started := time.Now()
	NewHTTPHandler(service).ServeHTTP(response, request)
	elapsed := time.Since(started)

	if elapsed > 2*time.Second {
		t.Fatalf("OTP challenge handler exceeded bounded pool-acquisition deadline: %s", elapsed)
	}
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("OTP challenge timeout status=%d body=%s, want 503", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"error":"request_timeout"`) {
		t.Fatalf("OTP challenge timeout response is not classified: %s", response.Body.String())
	}
	for _, sensitive := range []string{"+1 202 555 0143", "otp", "challenge_id"} {
		if strings.Contains(response.Body.String(), sensitive) {
			t.Fatalf("OTP timeout response exposed sensitive or internal detail %q", sensitive)
		}
	}
}


type blockingOTPDelivery struct{}

func (blockingOTPDelivery) Send(ctx context.Context, _, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestHTTPOTPChallengeBoundsDeliveryAndPersistsFailureState(t *testing.T) {
	service, _, _ := newIntegrationIdentity(t)
	service.delivery = blockingOTPDelivery{}

	requestCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/challenges",
		strings.NewReader(`{"phone":"+1 202 555 0143","region":"US"}`)).WithContext(requestCtx)
	response := httptest.NewRecorder()
	started := time.Now()
	NewHTTPHandler(service).ServeHTTP(response, request)
	elapsed := time.Since(started)

	if elapsed > 3*time.Second {
		t.Fatalf("OTP challenge delivery did not respect the bounded request deadline: %s", elapsed)
	}
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"error":"request_timeout"`) {
		t.Fatalf("OTP delivery timeout status=%d body=%s", response.Code, response.Body.String())
	}

	var deliveryFailed bool
	if err := service.repository.pool.QueryRow(context.Background(),
		"SELECT delivery_failed_at IS NOT NULL FROM otp_challenges WHERE phone_e164=$1 ORDER BY created_at DESC LIMIT 1",
		"+12025550143").Scan(&deliveryFailed); err != nil {
		t.Fatalf("read sanitized OTP delivery failure state: %v", err)
	}
	if !deliveryFailed {
		t.Fatal("timed-out OTP delivery was not durably marked failed")
	}
}


func TestHTTPOTPChallengeReleasesPostgresConnection(t *testing.T) {
	service, fake, _ := newIntegrationIdentity(t)
	var logOutput bytes.Buffer
	service.SetLogger(slog.New(slog.NewJSONHandler(&logOutput, nil)))
	phone := "+1 202 555 0148"
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/otp/challenges",
		strings.NewReader(`{"phone":"+1 202 555 0148","region":"US"}`))
	response := httptest.NewRecorder()
	NewHTTPHandler(service).ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("OTP challenge status=%d body=%s, want 202", response.Code, response.Body.String())
	}
	if acquired := service.repository.pool.Stat().AcquiredConns(); acquired != 0 {
		t.Fatalf("OTP challenge leaked %d acquired PostgreSQL connections", acquired)
	}
	message, ok := fake.Last()
	if !ok {
		t.Fatal("fake provider did not capture the OTP challenge")
	}
	for _, sensitive := range []string{phone, message.Code, "challenge_id", "refresh_token", "authorization"} {
		if strings.Contains(logOutput.String(), sensitive) {
			t.Fatalf("OTP diagnostics exposed sensitive value %q", sensitive)
		}
	}
}
