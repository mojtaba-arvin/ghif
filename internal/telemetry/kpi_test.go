package telemetry

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestKPIDateDimensionGroupsBySelectedExpression(t *testing.T) {
	selectDimensions, groupDimensions := kpiDimensions(
		[]string{"date", "platform"},
		"activity.started_at AT TIME ZONE 'UTC'",
		"d.platform",
		"NULL::text",
	)
	dateExpression := "to_char((activity.started_at AT TIME ZONE 'UTC')::date,'YYYY-MM-DD')"
	if !strings.HasPrefix(selectDimensions, dateExpression) {
		t.Fatalf("selected date dimension does not use expected expression: %s", selectDimensions)
	}
	if !strings.HasPrefix(groupDimensions, dateExpression) {
		t.Fatalf("grouped date dimension does not match selected expression: %s", groupDimensions)
	}
}

func TestValidateKPIQueryBoundsAndDimensions(t *testing.T) {
	now := time.Now().UTC()
	validFrom := now.Add(-400 * 24 * time.Hour)
	if err := ValidateKPIQuery(validFrom, now, now, []string{"date", "platform", "app_version"}); err != nil {
		t.Fatalf("400-day query should be valid: %v", err)
	}
	for name, tc := range map[string]struct {
		from, to, asOf time.Time
		groupBy        []string
	}{
		"future_end":          {from: now.Add(-time.Hour), to: now.Add(time.Minute), asOf: now},
		"overlong_window":     {from: now.Add(-401 * 24 * time.Hour), to: now, asOf: now},
		"unknown_dimension":   {from: now.Add(-time.Hour), to: now, asOf: now, groupBy: []string{"user_id"}},
		"duplicate_dimension": {from: now.Add(-time.Hour), to: now, asOf: now, groupBy: []string{"platform", "platform"}},
		"too_many_dimensions": {from: now.Add(-time.Hour), to: now, asOf: now, groupBy: []string{"date", "platform", "app_version", "extra"}},
		"empty_window":        {from: now, to: now, asOf: now},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateKPIQuery(tc.from, tc.to, tc.asOf, tc.groupBy); err == nil {
				t.Fatal("invalid KPI query was accepted")
			}
		})
	}
}

func TestKPIHTTPHandlerRequiresDedicatedOperatorBearerKey(t *testing.T) {
	key := bytes.Repeat([]byte{0x71}, 32)
	handler := NewKPIHTTPHandler(nil, key)
	for name, authorization := range map[string]string{
		"missing":      "",
		"user_jwt":     "Bearer user-token",
		"wrong_key":    "Bearer " + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x72}, 32)),
		"padded_key":   "Bearer " + base64.URLEncoding.EncodeToString(key),
		"wrong_scheme": base64.RawURLEncoding.EncodeToString(key),
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/v1/telemetry/kpis", nil)
			if authorization != "" {
				request.Header.Set("Authorization", authorization)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized || response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d headers=%v body=%s", response.Code, response.Header(), response.Body.String())
			}
		})
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/telemetry/kpis", nil)
	request.Header.Set("Authorization", "Bearer "+base64.RawURLEncoding.EncodeToString(key))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || !bytes.Contains(response.Body.Bytes(), []byte("invalid_request")) {
		t.Fatalf("valid operator key without query should fail validation: status=%d body=%s", response.Code, response.Body.String())
	}
}
