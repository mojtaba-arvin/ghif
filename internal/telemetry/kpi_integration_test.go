package telemetry

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/identity"
)

func kpiEvent(t *testing.T, sequence int64, eventType string, occurredAt time.Time, operationID string, properties map[string]string) Event {
	t.Helper()
	var operation json.RawMessage
	if operationID != "" {
		encoded, err := json.Marshal(operationID)
		if err != nil {
			t.Fatal(err)
		}
		operation = encoded
	}
	return Event{
		EventID: telemetryTestUUID(t), Sequence: sequence, EventType: eventType,
		OccurredAt: occurredAt, AppVersion: "1.2.3", Platform: "ios",
		Properties: properties, OperationID: operation,
	}
}

func insertKPIUploadSession(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID, deviceID, status string, createdAt time.Time) {
	t.Helper()
	recordingID := telemetryTestUUID(t)
	sessionID := telemetryTestUUID(t)
	recordingStatus := "uploading"
	var uploadedAt any
	if status == "completed" {
		recordingStatus = "uploaded"
		uploadedAt = createdAt
	}
	if _, err := pool.Exec(ctx, `INSERT INTO recordings(
		id,user_id,device_id,status,content_type,expected_size,expected_sha256,uploaded_at,created_at,updated_at
	) VALUES($1,$2,$3,$4,'audio/wav',100,repeat('a',64),$5,$6,$6)`,
		recordingID, userID, deviceID, recordingStatus, uploadedAt, createdAt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO upload_sessions(
		id,recording_id,user_id,device_id,idempotency_key,request_fingerprint,status,
		expected_size,expected_sha256,content_type,part_size,expected_parts,expires_at,created_at,updated_at
	) VALUES($1,$2,$3,$4,$5,$6,$7,100,repeat('a',64),'audio/wav',100,1,$8,$9,$9)`,
		sessionID, recordingID, userID, deviceID, sessionID, []byte("kpi-test-fingerprint"), status,
		createdAt.Add(24*time.Hour), createdAt); err != nil {
		t.Fatal(err)
	}
}

func kpiResult(t *testing.T, report KPIReport, metric string) KPIResult {
	t.Helper()
	for _, result := range report.Results {
		if result.Metric == metric {
			return result
		}
	}
	t.Fatalf("KPI metric %q not present in report: %+v", metric, report.Results)
	return KPIResult{}
}

func TestKPIReportProjectsOutOfOrderLifecycleAndOmitsUnknownSources(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	userID, deviceID := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()

	appOpened := kpiEvent(t, 1, "app_opened", now.Add(-30*time.Minute), "", map[string]string{"launch_source": "launcher"})
	permission := kpiEvent(t, 2, "push_permission_changed", now.Add(-20*time.Minute), "", map[string]string{"permission_state": "granted"})
	operationID := telemetryTestUUID(t)
	saved := kpiEvent(t, 3, "recording_saved", now.Add(-10*time.Minute), operationID, map[string]string{"duration_bucket": "1_5m"})
	started := kpiEvent(t, 4, "recording_started", now.Add(-15*time.Minute), operationID, map[string]string{"capture_mode": "manual"})

	insertKPIUploadSession(t, ctx, pool, userID, deviceID, "completed", now.Add(-2*time.Hour))
	insertKPIUploadSession(t, ctx, pool, userID, deviceID, "open", now.Add(-90*time.Minute))

	for i, event := range []Event{appOpened, permission, saved, started} {
		if _, err = repository.Ingest(ctx, userID, deviceID, []Event{event}, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatalf("ingest %s: %v", event.EventType, err)
		}
	}

	from, to, asOf := now.Add(-24*time.Hour), now.Add(time.Minute), now.Add(2*time.Minute)
	var contributionRows, activeCandidates int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_daily_contributions WHERE user_id=$1 AND device_id=$2", userID, deviceID).Scan(&contributionRows); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM mobile_telemetry_daily_contributions d
		CROSS JOIN LATERAL unnest(d.app_opened_at) AS activity(active_at)
		JOIN devices device ON device.id=d.device_id AND device.user_id=d.user_id AND device.revoked_at IS NULL
		WHERE d.user_id=$1 AND d.device_id=$2
		AND d.activity_date >= (($3::timestamptz AT TIME ZONE 'UTC')::date - 31) AND d.activity_date <= (($3::timestamptz AT TIME ZONE 'UTC')::date + 7)
		AND activity.active_at >= $3::timestamptz - interval '30 days' AND activity.active_at < $3::timestamptz`, userID, deviceID, to).Scan(&activeCandidates); err != nil {
		t.Fatal(err)
	}
	if contributionRows != 1 || activeCandidates != 1 {
		var activityDate time.Time
		var appOpenedAt []time.Time
		var deviceActive bool
		if err = pool.QueryRow(ctx, `SELECT d.activity_date,d.app_opened_at,device.revoked_at IS NULL
			FROM mobile_telemetry_daily_contributions d JOIN devices device ON device.id=d.device_id
			WHERE d.user_id=$1 AND d.device_id=$2`, userID, deviceID).Scan(&activityDate, &appOpenedAt, &deviceActive); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("expected one active-device contribution, got rows=%d candidates=%d activity_date=%s app_opened_at=%v device_active=%t to=%s", contributionRows, activeCandidates, activityDate.Format(time.RFC3339Nano), appOpenedAt, deviceActive, to.Format(time.RFC3339Nano))
	}
	report, err := repository.BuildKPIReport(ctx, from, to, []string{"platform", "app_version"}, asOf)
	if err != nil {
		t.Fatal(err)
	}
	for _, metric := range []string{"telemetry_observed_activation", "active_devices_30d", "push_permission_granted_devices", "recording_attempts", "local_recordings_saved"} {
		result := kpiResult(t, report, metric)
		if result.Value != 1 || result.Source != "client_reported" || result.Unit != "count" {
			t.Fatalf("unexpected %s result: %+v", metric, result)
		}
		if result.Dimensions["platform"] != "ios" || result.Dimensions["app_version"] != "1.2.3" {
			t.Fatalf("unexpected dimensions for %s: %+v", metric, result.Dimensions)
		}
	}
	serverUpload := kpiResult(t, report, "server_upload_success_rate")
	if serverUpload.Value != 0.5 || serverUpload.Source != "ghif_server_observed" || serverUpload.Unit != "ratio" ||
		serverUpload.Numerator == nil || serverUpload.Denominator == nil || *serverUpload.Numerator != 1 || *serverUpload.Denominator != 2 {
		t.Fatalf("unexpected server upload success rate: %+v", serverUpload)
	}
	if serverUpload.Dimensions["platform"] != "ios" {
		t.Fatalf("server upload metric lost its platform dimension: %+v", serverUpload.Dimensions)
	}
	if _, hasAppVersion := serverUpload.Dimensions["app_version"]; hasAppVersion {
		t.Fatalf("server upload metric invented an unavailable app_version dimension: %+v", serverUpload.Dimensions)
	}
	for _, metric := range []string{"recording_failure_rate", "retention_d1", "retention_d7", "retention_d30", "push_delivery_success", "store_reported_installs"} {
		for _, result := range report.Results {
			if result.Metric == metric {
				t.Fatalf("metric %s must be omitted when its source/window is unavailable: %+v", metric, result)
			}
		}
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(userID)) || bytes.Contains(encoded, []byte(deviceID)) || bytes.Contains(encoded, []byte(operationID)) {
		t.Fatalf("KPI report exposed account/device/operation identifiers: %s", encoded)
	}

	conflictingFailure := kpiEvent(t, 5, "recording_failed", now.Add(-9*time.Minute), operationID, map[string]string{"failure_class": "unknown"})
	if _, err = repository.Ingest(ctx, userID, deviceID, []Event{conflictingFailure}, now.Add(5*time.Second)); err != ErrConflict {
		t.Fatalf("conflicting terminal event = %v, want conflict", err)
	}
}

func TestKPIReportUsesSevenDayFailureWindowAndExactRetentionCohorts(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	userID, deviceID := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	activation := now.Add(-40 * 24 * time.Hour)
	start := now.Add(-8 * 24 * time.Hour)
	activity := []time.Time{activation.Add(25 * time.Hour), activation.Add(169 * time.Hour), activation.Add(721 * time.Hour)}
	if _, err = pool.Exec(ctx, `INSERT INTO mobile_telemetry_account_activations(user_id,activated_at,platform,app_version) VALUES($1,$2,'ios','1.2.3')`, userID, activation); err != nil {
		t.Fatal(err)
	}
	for _, activeAt := range activity {
		if _, err = pool.Exec(ctx, `INSERT INTO mobile_telemetry_daily_contributions
			(user_id,device_id,activity_date,platform,app_version,app_opened_at)
			VALUES($1,$2,$3,'ios','1.2.3',$4)`, userID, deviceID, utcDate(activeAt), []time.Time{activeAt}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = pool.Exec(ctx, `INSERT INTO mobile_telemetry_daily_contributions
		(user_id,device_id,activity_date,platform,app_version,recording_failed_started_at)
		VALUES($1,$2,$3,'ios','1.2.3',$4)`, userID, deviceID, utcDate(start), []time.Time{start}); err != nil {
		t.Fatal(err)
	}

	from, to, asOf := activation.Add(-time.Hour), now.Add(time.Minute), now.Add(2*time.Minute)
	report, err := repository.BuildKPIReport(ctx, from, to, nil, asOf)
	if err != nil {
		t.Fatal(err)
	}
	failure := kpiResult(t, report, "recording_failure_rate")
	if failure.Value != 1 || failure.Numerator == nil || failure.Denominator == nil || *failure.Numerator != 1 || *failure.Denominator != 1 {
		t.Fatalf("failure rate should be 1/1 after seven days: %+v", failure)
	}
	for _, metric := range []string{"retention_d1", "retention_d7", "retention_d30"} {
		result := kpiResult(t, report, metric)
		if result.Value != 1 || result.Numerator == nil || result.Denominator == nil || *result.Numerator != 1 || *result.Denominator != 1 {
			t.Fatalf("unexpected %s result: %+v", metric, result)
		}
	}
}

func TestKPIContributionAndOperationRetention(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	userID, deviceID := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	oldDate := utcDate(now.Add(-401 * 24 * time.Hour))
	recentDate := utcDate(now.Add(-399 * 24 * time.Hour))
	for _, day := range []time.Time{oldDate, recentDate} {
		if _, err = pool.Exec(ctx, `INSERT INTO mobile_telemetry_daily_contributions(user_id,device_id,activity_date,platform,app_version)
			VALUES($1,$2,$3,'ios','1.2.3')`, userID, deviceID, day); err != nil {
			t.Fatal(err)
		}
	}
	oldOperationID, recentOperationID := telemetryTestUUID(t), telemetryTestUUID(t)
	for _, item := range []struct {
		id   string
		last time.Time
	}{{oldOperationID, now.Add(-91 * 24 * time.Hour)}, {recentOperationID, now.Add(-89 * 24 * time.Hour)}} {
		if _, err = pool.Exec(ctx, `INSERT INTO mobile_telemetry_recording_operations(user_id,device_id,operation_id,last_event_at) VALUES($1,$2,$3,$4)`, userID, deviceID, item.id, item.last); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = pool.Exec(ctx, `INSERT INTO mobile_telemetry_account_activations(user_id,activated_at,platform,app_version) VALUES($1,$2,'ios','1.2.3')`, userID, now.Add(-500*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	deletedDaily, err := repository.DeleteExpiredContributions(ctx, now)
	if err != nil || deletedDaily != 1 {
		t.Fatalf("DeleteExpiredContributions = %d, %v; want 1", deletedDaily, err)
	}
	deletedOperations, err := repository.DeleteExpiredOperations(ctx, now)
	if err != nil || deletedOperations != 1 {
		t.Fatalf("DeleteExpiredOperations = %d, %v; want 1", deletedOperations, err)
	}
	var dailyCount, operationCount, activationCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_daily_contributions WHERE user_id=$1", userID).Scan(&dailyCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_recording_operations WHERE user_id=$1", userID).Scan(&operationCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM mobile_telemetry_account_activations WHERE user_id=$1", userID).Scan(&activationCount); err != nil {
		t.Fatal(err)
	}
	if dailyCount != 1 || operationCount != 1 || activationCount != 1 {
		t.Fatalf("retention counts daily=%d operations=%d activation=%d", dailyCount, operationCount, activationCount)
	}
}

func TestAccountDeletionPurgesTelemetryKPIContributions(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	service, tokens := newTelemetryHTTPTestIdentity(t, ctx, pool, true)
	principal, err := service.Authenticate(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err = repository.Ingest(ctx, principal.UserID, principal.DeviceID, []Event{telemetryTestEvent(t, 1, now)}, now); err != nil {
		t.Fatal(err)
	}
	operationID := telemetryTestUUID(t)
	started := kpiEvent(t, 2, "recording_started", now.Add(-time.Minute), operationID, map[string]string{"capture_mode": "manual"})
	if _, err = repository.Ingest(ctx, principal.UserID, principal.DeviceID, []Event{started}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	receipt := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x61}, 32))
	request := httptest.NewRequest(http.MethodDelete, "/v1/account", strings.NewReader(`{"confirm":true}`))
	request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	request.Header.Set("X-Deletion-Receipt", receipt)
	response := httptest.NewRecorder()
	identity.NewHTTPHandler(service).ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("account deletion status=%d body=%s", response.Code, response.Body.String())
	}
	for _, table := range []string{"mobile_telemetry_events", "mobile_telemetry_recording_operations", "mobile_telemetry_daily_contributions", "mobile_telemetry_account_activations"} {
		var count int
		if err = pool.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE user_id=$1", principal.UserID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("account deletion left %d rows in %s", count, table)
		}
	}
}

func TestKPIHTTPHandlerReturnsOperatorOnlyAggregateReport(t *testing.T) {
	ctx, pool := telemetryTestDB(t)
	userID, deviceID := insertTelemetrySubject(t, ctx, pool)
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	event := telemetryTestEvent(t, 1, now.Add(-30*time.Minute))
	if _, err = repository.Ingest(ctx, userID, deviceID, []Event{event}, now.Add(-5*time.Second)); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{0x71}, 32)
	handler := NewKPIHTTPHandler(repository, key)
	from := url.QueryEscape(now.Add(-24 * time.Hour).Format(time.RFC3339Nano))
	to := url.QueryEscape(now.Format(time.RFC3339Nano))
	request := httptest.NewRequest(http.MethodGet, "/v1/telemetry/kpis?from="+from+"&to="+to+"&group_by=platform%2Capp_version", nil)
	request.Header.Set("Authorization", "Bearer "+base64.RawURLEncoding.EncodeToString(key))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("KPI report status=%d headers=%v body=%s", response.Code, response.Header(), response.Body.String())
	}
	var report KPIReport
	if err = json.Unmarshal(response.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	activation := kpiResult(t, report, "telemetry_observed_activation")
	if activation.Value != 1 || activation.Dimensions["platform"] != "ios" || activation.Dimensions["app_version"] != "1.2.3" {
		t.Fatalf("unexpected aggregate API result: %+v", activation)
	}
	if strings.Contains(response.Body.String(), userID) || strings.Contains(response.Body.String(), deviceID) {
		t.Fatalf("operator API exposed an account/device identifier: %s", response.Body.String())
	}
}
