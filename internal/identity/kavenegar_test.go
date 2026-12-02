package identity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestKavenegarDeliverySendsTemplatePayload(t *testing.T) {
	var received url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		received = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"return":{"status":200}}`))
	}))
	defer server.Close()
	delivery, err := NewKavenegarDelivery("owner-key", "owner-template")
	if err != nil {
		t.Fatal(err)
	}
	delivery.endpoint = server.URL
	if err = delivery.Send(context.Background(), "+12025550123", "004201"); err != nil {
		t.Fatal(err)
	}
	if received.Get("receptor") != "+12025550123" || received.Get("token") != "004201" || received.Get("template") != "owner-template" {
		t.Fatalf("unexpected provider payload: %v", received)
	}
}

func TestKavenegarDeliveryDoesNotExposeProviderResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "provider response contains sensitive details", http.StatusBadGateway)
	}))
	defer server.Close()
	delivery, err := NewKavenegarDelivery("owner-key", "owner-template")
	if err != nil {
		t.Fatal(err)
	}
	delivery.endpoint = server.URL
	err = delivery.Send(context.Background(), "+12025550123", "004201")
	if err != ErrDeliveryUnavailable {
		t.Fatalf("got %v, want generic delivery error", err)
	}
	if strings.Contains(err.Error(), "sensitive") {
		t.Fatal("provider response leaked through error")
	}
}
