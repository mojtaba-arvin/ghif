package telemetry

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/identity"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/recordings"
)

type telemetryCaptureDelivery struct {
	code string
}

func (d *telemetryCaptureDelivery) Send(_ context.Context, _, code string) error {
	d.code = code
	return nil
}

func newTelemetryHTTPTestIdentity(t *testing.T, ctx context.Context, pool *pgxpool.Pool, withDevice bool) (*identity.Service, identity.IssuedTokens) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := identity.NewTokenManager(privateKey, "telemetry-test-key", "ghif-telemetry-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	delivery := &telemetryCaptureDelivery{}
	service, err := identity.NewService(
		identity.NewRepository(pool),
		delivery,
		tokens,
		bytes.Repeat([]byte{0x41}, 32),
		bytes.Repeat([]byte{0x42}, 32),
	)
	if err != nil {
		t.Fatal(err)
	}

	phoneSuffix, err := rand.Int(rand.Reader, big.NewInt(9000))
	if err != nil {
		t.Fatal(err)
	}
	phone := fmt.Sprintf("+1 202 555 %04d", 1000+phoneSuffix.Int64())
	ipSuffix, err := rand.Int(rand.Reader, big.NewInt(254))
	if err != nil {
		t.Fatal(err)
	}
	remoteIP := fmt.Sprintf("198.51.100.%d", ipSuffix.Int64()+1)
	challengeID, _, err := service.RequestOTP(ctx, phone, "", remoteIP)
	if err != nil {
		t.Fatal(err)
	}

	var device *identity.DeviceInput
	if withDevice {
		device = &identity.DeviceInput{
			ClientDeviceID: "telemetry-" + telemetryTestUUID(t),
			DisplayName:    "Telemetry integration test",
			Platform:       "ios",
		}
	}
	issued, err := service.VerifyOTP(ctx, challengeID, delivery.code, remoteIP, device)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := service.Authenticate(ctx, issued.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM upload_sessions WHERE user_id=$1", principal.UserID); cleanupErr != nil {
			t.Errorf("clean up telemetry HTTP test upload sessions: %v", cleanupErr)
		}
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM recordings WHERE user_id=$1", principal.UserID); cleanupErr != nil {
			t.Errorf("clean up telemetry HTTP test recordings: %v", cleanupErr)
		}
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM account_deletion_requests WHERE user_id=$1", principal.UserID); cleanupErr != nil {
			t.Errorf("clean up telemetry test account deletion requests: %v", cleanupErr)
		}
		if _, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM users WHERE id=$1", principal.UserID); cleanupErr != nil {
			t.Errorf("clean up telemetry HTTP test user: %v", cleanupErr)
		}
	})
	return service, issued
}

func sendTelemetryHTTPRequest(handler http.Handler, token string, body []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/v1/telemetry/events", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestHTTPHandlerEnforcesAuthenticationDeviceScopeAndIdempotency(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}

	noDeviceService, noDeviceTokens := newTelemetryHTTPTestIdentity(t, ctx, pool, false)
	noDeviceHandler := NewHTTPHandler(repository, noDeviceService)

	now := time.Now().UTC()
	event := telemetryTestEvent(t, 1, now)
	batch := BatchRequest{SchemaVersion: 1, Events: []Event{event}}
	body, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}

	if response := sendTelemetryHTTPRequest(noDeviceHandler, "", body); response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	if response := sendTelemetryHTTPRequest(noDeviceHandler, noDeviceTokens.AccessToken, body); response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "device_required") {
		t.Fatalf("authenticated session without device: status=%d body=%s", response.Code, response.Body.String())
	}

	deviceService, deviceTokens := newTelemetryHTTPTestIdentity(t, ctx, pool, true)
	handler := NewHTTPHandler(repository, deviceService)
	first := sendTelemetryHTTPRequest(handler, deviceTokens.AccessToken, body)
	if first.Code != http.StatusOK || first.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("first authenticated ingest: status=%d headers=%v body=%s", first.Code, first.Header(), first.Body.String())
	}
	var firstReceipt BatchReceipt
	if err = json.Unmarshal(first.Body.Bytes(), &firstReceipt); err != nil {
		t.Fatal(err)
	}
	if firstReceipt.AcceptedCount != 1 || firstReceipt.DuplicateCount != 0 {
		t.Fatalf("first receipt = %+v, want one accepted event", firstReceipt)
	}

	replay := sendTelemetryHTTPRequest(handler, deviceTokens.AccessToken, body)
	if replay.Code != http.StatusOK {
		t.Fatalf("exact replay status = %d, body=%s", replay.Code, replay.Body.String())
	}
	var replayReceipt BatchReceipt
	if err = json.Unmarshal(replay.Body.Bytes(), &replayReceipt); err != nil {
		t.Fatal(err)
	}
	if replayReceipt.AcceptedCount != 0 || replayReceipt.DuplicateCount != 1 {
		t.Fatalf("replay receipt = %+v, want one duplicate", replayReceipt)
	}

	changed := batch
	changed.Events = append([]Event(nil), batch.Events...)
	changed.Events[0].Properties = map[string]string{"launch_source": "notification"}
	changedBody, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	conflict := sendTelemetryHTTPRequest(handler, deviceTokens.AccessToken, changedBody)
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "idempotency_conflict") {
		t.Fatalf("changed replay: status=%d body=%s", conflict.Code, conflict.Body.String())
	}
}

func TestHTTPHandlerRejectsUnknownAndOversizedPayloads(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	service, tokens := newTelemetryHTTPTestIdentity(t, ctx, pool, true)
	handler := NewHTTPHandler(repository, service)

	unknown := []byte(`{"schema_version":1,"events":[],"unexpected":true}`)
	if response := sendTelemetryHTTPRequest(handler, tokens.AccessToken, unknown); response.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d, want %d", response.Code, http.StatusBadRequest)
	}

	oversized := []byte(strings.Repeat(" ", 65<<10))
	if response := sendTelemetryHTTPRequest(handler, tokens.AccessToken, oversized); response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, want %d; body=%s", response.Code, http.StatusRequestEntityTooLarge, response.Body.String())
	}
}

func TestIngestRejectsDeviceOwnedByAnotherAccount(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	ownerID, deviceID := insertTelemetrySubject(t, ctx, pool)
	otherUserID, _ := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	event := telemetryTestEvent(t, 1, now)
	if _, err = repository.Ingest(ctx, otherUserID, deviceID, []Event{event}, now); err != ErrForbidden {
		t.Fatalf("cross-account device ingest = %v, want forbidden (owner %s)", err, ownerID)
	}
}

func TestDeleteExpiredOnlyRemovesEventsPastRetentionWindow(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	userID, deviceID := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	oldEventID := telemetryTestUUID(t)
	recentEventID := telemetryTestUUID(t)
	properties := []byte(`{"launch_source":"launcher"}`)
	oldHash := sha256.Sum256([]byte(oldEventID))
	recentHash := sha256.Sum256([]byte(recentEventID))
	insert := `INSERT INTO mobile_telemetry_events
		(event_id,user_id,device_id,sequence,event_type,occurred_at,received_at,app_version,platform,properties,payload_hash)
		VALUES($1,$2,$3,$4,'app_opened',$5,$6,'1.2.3','ios',$7::jsonb,$8)`
	if _, err = pool.Exec(ctx, insert, oldEventID, userID, deviceID, 1, now.Add(-time.Hour), now.Add(-91*24*time.Hour), properties, oldHash[:]); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, insert, recentEventID, userID, deviceID, 2, now.Add(-time.Hour), now.Add(-89*24*time.Hour), properties, recentHash[:]); err != nil {
		t.Fatal(err)
	}

	deleted, err := repository.DeleteExpired(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("DeleteExpired removed %d rows, want 1", deleted)
	}
	var oldCount, recentCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_events WHERE event_id=$1", oldEventID).Scan(&oldCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_events WHERE event_id=$1", recentEventID).Scan(&recentCount); err != nil {
		t.Fatal(err)
	}
	if oldCount != 0 || recentCount != 1 {
		t.Fatalf("retention result old=%d recent=%d, want 0 and 1", oldCount, recentCount)
	}
}

type unavailableTelemetryIngestor struct{}

func (unavailableTelemetryIngestor) Ingest(context.Context, string, string, []Event, time.Time) (BatchReceipt, error) {
	return BatchReceipt{}, errors.New("telemetry database unavailable")
}

type telemetryOutageTestStore struct{}

func (telemetryOutageTestStore) Put(context.Context, string, io.Reader, int64, string, map[string]string) (objectstore.ObjectInfo, error) {
	return objectstore.ObjectInfo{}, errors.New("unexpected object write")
}

func (telemetryOutageTestStore) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("unexpected object read")
}

func (telemetryOutageTestStore) Head(context.Context, string) (objectstore.ObjectInfo, error) {
	return objectstore.ObjectInfo{}, errors.New("unexpected object head")
}

func (telemetryOutageTestStore) Delete(context.Context, string) error {
	return errors.New("unexpected object delete")
}

func TestTelemetryDatabaseOutageDoesNotBlockRecordingCreation(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	identityService, tokens := newTelemetryHTTPTestIdentity(t, ctx, pool, true)

	telemetryHandler := NewHTTPHandler(unavailableTelemetryIngestor{}, identityService)
	event := telemetryTestEvent(t, 1, time.Now().UTC())
	body, err := json.Marshal(BatchRequest{SchemaVersion: 1, Events: []Event{event}})
	if err != nil {
		t.Fatal(err)
	}
	telemetryResponse := sendTelemetryHTTPRequest(telemetryHandler, tokens.AccessToken, body)
	if telemetryResponse.Code != http.StatusServiceUnavailable || telemetryResponse.Header().Get("Retry-After") != "60" {
		t.Fatalf("telemetry outage response: status=%d headers=%v body=%s", telemetryResponse.Code, telemetryResponse.Header(), telemetryResponse.Body.String())
	}

	recordingService, err := recordings.NewService(pool, telemetryOutageTestStore{}, recordings.Limits{
		MaxBytes: 1024, PartBytes: 16, MaxParts: 64,
		SessionTTL: time.Hour, Retention: 24 * time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	recordingBody, err := json.Marshal(recordings.CreateRequest{
		ContentType: "audio/wav", ExpectedSize: 16,
		ExpectedSHA256: strings.Repeat("a", 64), DurationMS: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/recordings/uploads", bytes.NewReader(recordingBody))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	request.Header.Set("Idempotency-Key", "telemetry-outage-recording-create-001")
	recordingResponse := httptest.NewRecorder()
	recordings.NewHTTPHandler(recordingService, identityService).ServeHTTP(recordingResponse, request)
	if recordingResponse.Code != http.StatusCreated {
		t.Fatalf("recording creation during telemetry outage: status=%d body=%s", recordingResponse.Code, recordingResponse.Body.String())
	}
}
