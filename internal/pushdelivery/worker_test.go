package pushdelivery

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	delivery Delivery
	lease string
	claimed bool
	state State
	code string
	messageID string
	nextAttempt time.Time
	receipts map[string][]byte
}

func (s *fakeStore) Claim(_ context.Context, _ string, _ time.Duration) (Delivery, string, error) {
	if s.claimed {
		return Delivery{}, "", ErrNoWork
	}
	s.claimed = true
	return s.delivery, s.lease, nil
}
func (s *fakeStore) MarkAccepted(_ context.Context, _ string, _ string, messageID string) error {
	s.state, s.messageID = StateProviderAccepted, messageID
	return nil
}
func (s *fakeStore) MarkRetryable(_ context.Context, _ string, _ string, code string, next time.Time) error {
	s.state, s.code, s.nextAttempt = StateRetryableFailure, code, next
	return nil
}
func (s *fakeStore) MarkPermanentFailure(_ context.Context, _ string, _ string, code string) error {
	s.state, s.code = StatePermanentFailure, code
	return nil
}
func (s *fakeStore) MarkUnregistered(_ context.Context, _ string, _ string, code string) error {
	s.state, s.code = StateUnregistered, code
	return nil
}
func (s *fakeStore) MarkUnknown(_ context.Context, _ string, _ string, code string) error {
	s.state, s.code = StateUnknown, code
	return nil
}
func (s *fakeStore) ApplyReceipt(_ context.Context, receipt VerifiedReceipt) error {
	if s.receipts == nil {
		s.receipts = map[string][]byte{}
	}
	if old, ok := s.receipts[receipt.EventID]; ok {
		if string(old) == string(receipt.PayloadHash) {
			return ErrDuplicateReceipt
		}
		return ErrReceiptConflict
	}
	s.receipts[receipt.EventID] = append([]byte(nil), receipt.PayloadHash...)
	if receipt.State == StateDelivered {
		s.state = StateDelivered
	}
	return nil
}

type fakeTokens struct {
	token string
	resolveErr error
	revoked []string
}
func (t *fakeTokens) Resolve(context.Context, string, string, string) (string, error) {
	return t.token, t.resolveErr
}
func (t *fakeTokens) Revoke(_ context.Context, userID, deviceID, provider string) error {
	t.revoked = append(t.revoked, userID+":"+deviceID+":"+provider)
	return nil
}

type fakeProvider struct {
	submission Submission
	err error
	requests []SendRequest
}
func (p *fakeProvider) Submit(_ context.Context, request SendRequest) (Submission, error) {
	p.requests = append(p.requests, request)
	return p.submission, p.err
}

type fakeRegistry map[string]Provider
func (r fakeRegistry) Provider(name string) (Provider, bool) {
	p, ok := r[name]
	return p, ok
}

type fakeVerifier struct {
	verified VerifiedReceipt
	err error
}
func (v fakeVerifier) Verify(_ context.Context, _ Receipt) (VerifiedReceipt, error) {
	return v.verified, v.err
}

func testDelivery() Delivery {
	return Delivery{
		ID: "delivery-1", UserID: "user-1", DeviceID: "device-1", Provider: "fcm",
		IdempotencyKey: "delivery-idempotency-0001", Notification: Notification{Title: "Ready", Body: "A recording is ready", Category: "recording_ready"},
		State: StateQueued, Attempts: 1,
	}
}

func testWorker(store *fakeStore, tokens *fakeTokens, provider *fakeProvider) *Worker {
	worker, err := NewWorker(store, tokens, fakeRegistry{"fcm": provider}, nil, "worker-1", time.Minute, RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute})
	if err != nil { panic(err) }
	return worker
}

func TestSubmissionSuccessIsProviderAcceptedNotDelivered(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{submission: Submission{ProviderMessageID: "provider-message-1"}}
	worker := testWorker(store, tokens, provider)
	if err := worker.RunOnce(context.Background()); err != nil { t.Fatal(err) }
	if store.state != StateProviderAccepted || store.state == StateDelivered {
		t.Fatalf("submission state = %q; provider acceptance must not imply delivery", store.state)
	}
	if store.messageID != "provider-message-1" { t.Fatalf("message ID = %q", store.messageID) }
}

func TestTimeoutAfterAcceptanceRetriesWithStableIdempotencyKey(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{err: &ProviderError{Code: "TIMEOUT_AFTER_ACCEPTANCE", Retryable: true}}
	worker := testWorker(store, tokens, provider)
	if err := worker.RunOnce(context.Background()); err != nil { t.Fatal(err) }
	if store.state != StateRetryableFailure { t.Fatalf("state = %q", store.state) }
	if provider.requests[0].IdempotencyKey != "delivery-idempotency-0001" { t.Fatal("stable idempotency key was not forwarded") }
}

func TestUnregisteredProviderResponseRevokesOnlyOwningDevice(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{err: &ProviderError{Code: "UNREGISTERED", Unregistered: true}}
	worker := testWorker(store, tokens, provider)
	if err := worker.RunOnce(context.Background()); err != nil { t.Fatal(err) }
	if store.state != StateUnregistered { t.Fatalf("state = %q", store.state) }
	if len(tokens.revoked) != 1 || tokens.revoked[0] != "user-1:device-1:fcm" {
		t.Fatalf("revoked registrations = %#v", tokens.revoked)
	}
}

func TestPermanentProviderFailureIsNotRetried(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{err: &ProviderError{Code: "INVALID_PAYLOAD"}}
	worker := testWorker(store, tokens, provider)
	if err := worker.RunOnce(context.Background()); err != nil { t.Fatal(err) }
	if store.state != StatePermanentFailure || store.code != "INVALID_PAYLOAD" { t.Fatalf("state/code = %q/%q", store.state, store.code) }
}

func TestMissingProviderMessageIDRemainsUnknown(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{submission: Submission{}}
	worker := testWorker(store, tokens, provider)
	if err := worker.RunOnce(context.Background()); err != nil { t.Fatal(err) }
	if store.state != StateUnknown { t.Fatalf("state = %q", store.state) }
}

func TestReceiptReplayIsIdempotentAndConflictsAreRejected(t *testing.T) {
	hash := []byte("01234567890123456789012345678901")
	verified := VerifiedReceipt{Receipt: Receipt{
		Provider: "fcm", EventID: "event-1", DeliveryID: "delivery-1",
		ProviderMessageID: "provider-message-1", State: StateDelivered,
		OccurredAt: time.Now().UTC(), PayloadHash: hash,
	}}
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{}
	worker, err := NewWorker(store, tokens, fakeRegistry{"fcm": provider}, map[string]ReceiptVerifier{"fcm": fakeVerifier{verified: verified}}, "worker-1", time.Minute, RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute})
	if err != nil { t.Fatal(err) }
	receipt := verified.Receipt
	if err := worker.ApplyReceipt(context.Background(), receipt); err != nil { t.Fatal(err) }
	if store.state != StateDelivered { t.Fatalf("state = %q", store.state) }
	if err := worker.ApplyReceipt(context.Background(), receipt); err != nil { t.Fatalf("same receipt replay must be idempotent: %v", err) }
	changed := verified
	changed.PayloadHash = []byte("11234567890123456789012345678901")
	conflictingVerifier := fakeVerifier{verified: changed}
	worker.verifiers["fcm"] = conflictingVerifier
	if err := worker.ApplyReceipt(context.Background(), receipt); !errors.Is(err, ErrReceiptConflict) { t.Fatalf("conflicting receipt error = %v", err) }
}

func TestReceiptWithoutVerifiedProviderIdentityIsRejected(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{}
	worker, err := NewWorker(store, tokens, fakeRegistry{"fcm": provider}, map[string]ReceiptVerifier{"fcm": fakeVerifier{verified: VerifiedReceipt{Receipt: Receipt{}}}}, "worker-1", time.Minute, RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute})
	if err != nil { t.Fatal(err) }
	if err := worker.ApplyReceipt(context.Background(), Receipt{Provider: "fcm"}); !errors.Is(err, ErrInvalidReceipt) { t.Fatalf("receipt error = %v", err) }
}

func TestRetryDelayIsBounded(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	store.delivery.Attempts = 20
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{err: &ProviderError{Code: "TEMPORARY", Retryable: true}}
	worker := testWorker(store, tokens, provider)
	if err := worker.RunOnce(context.Background()); err != nil { t.Fatal(err) }
	if store.nextAttempt.IsZero() || time.Until(store.nextAttempt) > time.Minute+time.Second { t.Fatalf("retry deadline is not bounded: %v", store.nextAttempt) }
}
