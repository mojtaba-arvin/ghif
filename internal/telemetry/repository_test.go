package telemetry

import (
	"encoding/json"
	"testing"
	"time"
)

func TestValidateBatchAcceptsOutOfOrderSequence(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	batch := BatchRequest{SchemaVersion: 1, Events: []Event{
		{EventID: "11111111-1111-4111-8111-111111111111", Sequence: 12, EventType: "app_opened", OccurredAt: now, AppVersion: "1.2.3", Platform: "android", Properties: map[string]string{"launch_source": "launcher"}},
		{EventID: "22222222-2222-4222-8222-222222222222", Sequence: 11, EventType: "push_permission_changed", OccurredAt: now, AppVersion: "1.2.3", Platform: "ios", Properties: map[string]string{"permission_state": "granted"}},
	}}
	if err := ValidateBatch(batch, now); err != nil {
		t.Fatalf("ValidateBatch() error = %v", err)
	}
}

func TestValidateBatchRejectsForbiddenProperties(t *testing.T) {
	now := time.Now().UTC()
	batch := BatchRequest{SchemaVersion: 1, Events: []Event{{
		EventID: "11111111-1111-4111-8111-111111111111", Sequence: 1, EventType: "app_opened", OccurredAt: now, AppVersion: "1.2.3", Platform: "android",
		Properties: map[string]string{"launch_source": "launcher", "phone_number": "+10000000000"},
	}}}
	if err := ValidateBatch(batch, now); err == nil {
		t.Fatal("expected forbidden property rejection")
	}
}

func TestValidateBatchRequiresOperationIDForRecordingEvents(t *testing.T) {
	now := time.Now().UTC()
	batch := BatchRequest{SchemaVersion: 1, Events: []Event{{
		EventID: "11111111-1111-4111-8111-111111111111", Sequence: 1, EventType: "recording_started", OccurredAt: now, AppVersion: "1.2.3", Platform: "android",
		Properties: map[string]string{"capture_mode": "manual"},
	}}}
	if err := ValidateBatch(batch, now); err == nil {
		t.Fatal("expected operation_id requirement")
	}
}

func TestValidateBatchRejectsNullOperationIDOnNonRecordingEvent(t *testing.T) {
	now := time.Now().UTC()
	empty := json.RawMessage([]byte("null"))
	batch := BatchRequest{SchemaVersion: 1, Events: []Event{{
		EventID:     "11111111-1111-4111-8111-111111111111",
		Sequence:    1,
		EventType:   "app_opened",
		OccurredAt:  now,
		AppVersion:  "1.2.3",
		Platform:    "android",
		OperationID: empty,
		Properties:  map[string]string{"launch_source": "launcher"},
	}}}
	if err := ValidateBatch(batch, now); err == nil {
		t.Fatal("expected explicit null operation_id to be rejected")
	}
}
