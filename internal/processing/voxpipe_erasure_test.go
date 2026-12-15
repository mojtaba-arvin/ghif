package processing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestVoxPipeErasureConsumerAPIContract(t *testing.T) {
	const erasureID = "9a7f9d55-7d7a-4c8f-a01b-8c3d0a6d7f44"
	const idempotencyKey = "ghif-erasure-operation-0001"
	accepted := `{
		"erasure_id":"9a7f9d55-7d7a-4c8f-a01b-8c3d0a6d7f44",
		"session_id":"` + testSessionID + `",
		"state":"accepted",
		"local_state":"accepted",
		"end_to_end_state":"pending",
		"provider_state":"pending",
		"provider_retention":[],
		"backup_retention":{"state":"unknown","reason_code":"NOT_VERIFIED","evidence_source":"operator_evidence_unavailable","expires_at":null},
		"legal_hold":{"state":"unknown","reason_code":"NOT_VERIFIED","evidence_source":"registry_unavailable","provider_state":"unknown","provider_reason_code":"NOT_VERIFIED","provider_evidence_source":"registry_unavailable"},
		"requested_at":"2026-12-15T00:00:00Z",
		"attempts":0,
		"completed_at":null
	}`
	completed := `{
		"erasure_id":"9a7f9d55-7d7a-4c8f-a01b-8c3d0a6d7f44",
		"session_id":"` + testSessionID + `",
		"state":"completed",
		"local_state":"completed",
		"end_to_end_state":"pending",
		"provider_state":"pending",
		"provider_retention":[],
		"backup_retention":{"state":"unknown","reason_code":"NOT_VERIFIED","evidence_source":"operator_evidence_unavailable","expires_at":null},
		"legal_hold":{"state":"unknown","reason_code":"NOT_VERIFIED","evidence_source":"registry_unavailable","provider_state":"unknown","provider_reason_code":"NOT_VERIFIED","provider_evidence_source":"registry_unavailable"},
		"requested_at":"2026-12-15T00:00:00Z",
		"attempts":1,
		"completed_at":"2026-12-15T00:01:00Z"
	}`
	requestSeen, pollSeen := false, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("authorization header missing")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/ingestions/"+testSessionID+"/erasure":
			requestSeen = true
			if r.Header.Get("Idempotency-Key") != idempotencyKey {
				t.Errorf("stable erasure idempotency key missing")
			}
			if r.ContentLength != 0 {
				t.Errorf("erasure request unexpectedly contains a body: %d", r.ContentLength)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(accepted))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/erasures/"+erasureID:
			pollSeen = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(completed))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewVoxPipeClient(VoxPipeConfig{
		BaseURL: server.URL, BearerToken: "test-token",
		RequestTimeout: time.Second, MaxResponseBytes: 16 * 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	requested, err := client.RequestErasure(ctx, testSessionID, idempotencyKey)
	if err != nil {
		t.Fatalf("request local erasure: %v", err)
	}
	if !requestSeen || requested.ErasureID != erasureID || requested.LocalState != "accepted" ||
		requested.EndToEndState != "pending" || requested.ProviderState != "pending" {
		t.Fatalf("unexpected accepted erasure projection: %+v", requested)
	}
	status, err := client.GetErasure(ctx, erasureID)
	if err != nil {
		t.Fatalf("poll local erasure: %v", err)
	}
	if !pollSeen || status.LocalState != "completed" || status.State != "completed" ||
		status.EndToEndState != "pending" || status.ProviderState != "pending" || status.CompletedAt == nil {
		t.Fatalf("local completion was conflated with external provider/backup deletion: %+v", status)
	}
}

func TestVoxPipeErasureRejectsInvalidIdentifiersAndIdempotency(t *testing.T) {
	client, err := NewVoxPipeClient(VoxPipeConfig{
		BaseURL: "http://127.0.0.1:8080", BearerToken: "test-token",
		RequestTimeout: time.Second, MaxResponseBytes: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.RequestErasure(context.Background(), "not-a-uuid", "ghif-erasure-operation-0001"); err == nil {
		t.Fatal("invalid session identifier was accepted")
	}
	if _, err = client.RequestErasure(context.Background(), testSessionID, "short"); err == nil {
		t.Fatal("short idempotency key was accepted")
	}
	if _, err = client.RequestErasure(context.Background(), testSessionID, "ghif erasure operation 0001"); err == nil {
		t.Fatal("idempotency key with unsupported characters was accepted")
	}
	if _, err = client.GetErasure(context.Background(), "not-a-uuid"); err == nil {
		t.Fatal("invalid erasure identifier was accepted")
	}
}
