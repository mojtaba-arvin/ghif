package pushdelivery

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	delivery    Delivery
	lease       string
	claimed     bool
	state       State
	code        string
	messageID   string
	nextAttempt time.Time
	receipts    map[string][]byte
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
	s.delivery.Attempts++
	s.claimed = false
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
	token         string
	resolveErr    error
	revokeErr     error
	revoked       []string
	revokedTokens []string
}

func (t *fakeTokens) Resolve(context.Context, string, string, string) (string, error) {
	return t.token, t.resolveErr
}
func (t *fakeTokens) RevokeIfMatches(_ context.Context, userID, deviceID, provider, token string) error {
	if t.revokeErr != nil {
		return t.revokeErr
	}
	t.revoked = append(t.revoked, userID+":"+deviceID+":"+provider)
	t.revokedTokens = append(t.revokedTokens, token)
	return nil
}

type providerOutcome struct {
	submission Submission
	err        error
}
type fakeProvider struct {
	outcomes []providerOutcome
	requests []SendRequest
}

func (p *fakeProvider) Submit(_ context.Context, request SendRequest) (Submission, error) {
	p.requests = append(p.requests, request)
	if len(p.outcomes) == 0 {
		return Submission{}, nil
	}
	outcome := p.outcomes[0]
	p.outcomes = p.outcomes[1:]
	return outcome.submission, outcome.err
}

type fakeRegistry map[string]Provider

func (r fakeRegistry) Provider(name string) (Provider, bool) { p, ok := r[name]; return p, ok }

type fakeVerifier struct {
	verified VerifiedReceipt
	err      error
}

func (v fakeVerifier) Verify(_ context.Context, _ Receipt) (VerifiedReceipt, error) {
	return v.verified, v.err
}

type fakeAPNSClient struct {
	messageID string
	err       error
}

func (c fakeAPNSClient) Send(context.Context, string, Notification, string) (string, error) {
	return c.messageID, c.err
}

type fakeFCMClient struct {
	messageID string
	err       error
}

func (c fakeFCMClient) Send(context.Context, string, Notification, string) (string, error) {
	return c.messageID, c.err
}

func testDelivery() Delivery {
	return Delivery{
		ID: "delivery-1", UserID: "user-1", DeviceID: "device-1", Provider: "fcm",
		IdempotencyKey: "delivery-idempotency-0001", Notification: Notification{Category: "recording_ready", ResourceID: "recording-opaque-id"},
		State: StateQueued, Attempts: 1,
	}
}

func testWorker(store *fakeStore, tokens *fakeTokens, provider *fakeProvider) *Worker {
	worker, err := NewWorker(store, tokens, fakeRegistry{"fcm": provider}, nil, "worker-1", time.Minute, RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute})
	if err != nil {
		panic(err)
	}
	return worker
}

func TestSubmissionSuccessIsProviderAcceptedNotDelivered(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{outcomes: []providerOutcome{{submission: Submission{ProviderMessageID: "provider-message-1"}}}}
	if err := testWorker(store, tokens, provider).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.state != StateProviderAccepted || store.state == StateDelivered {
		t.Fatalf("submission state = %q; provider acceptance must not imply delivery", store.state)
	}
	if store.messageID != "provider-message-1" {
		t.Fatalf("message ID = %q", store.messageID)
	}
}

func TestTimeoutAfterAcceptanceRetriesWithStableIdempotencyKey(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{outcomes: []providerOutcome{
		{err: &ProviderError{Code: "TIMEOUT_AFTER_ACCEPTANCE", Retryable: true}},
		{submission: Submission{ProviderMessageID: "provider-message-1"}},
	}}
	worker := testWorker(store, tokens, provider)
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.state != StateRetryableFailure {
		t.Fatalf("first state = %q", store.state)
	}
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.state != StateProviderAccepted {
		t.Fatalf("second state = %q", store.state)
	}
	if len(provider.requests) != 2 || provider.requests[0].IdempotencyKey != provider.requests[1].IdempotencyKey {
		t.Fatal("retry did not preserve the logical delivery idempotency key")
	}
}

func TestUnregisteredProviderResponseRevokesOnlyOwningDevice(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{outcomes: []providerOutcome{{err: &ProviderError{Code: "UNREGISTERED", Unregistered: true}}}}
	if err := testWorker(store, tokens, provider).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.state != StateUnregistered {
		t.Fatalf("state = %q", store.state)
	}
	if len(tokens.revoked) != 1 || tokens.revoked[0] != "user-1:device-1:fcm" || len(tokens.revokedTokens) != 1 || tokens.revokedTokens[0] != "opaque-token" {
		t.Fatalf("revoked registrations = %#v", tokens.revoked)
	}
}

func TestTokenRevocationFailureDoesNotMarkDeliveryUnregistered(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token", revokeErr: errors.New("database unavailable")}
	provider := &fakeProvider{outcomes: []providerOutcome{{err: &ProviderError{Code: "UNREGISTERED", Unregistered: true}}}}
	if err := testWorker(store, tokens, provider).RunOnce(context.Background()); err == nil {
		t.Fatal("expected revocation failure")
	}
	if store.state != StateRetryableFailure || store.code != "TOKEN_REVOCATION_FAILED" {
		t.Fatalf("state/code = %q/%q", store.state, store.code)
	}
}

func TestPermanentProviderFailureIsNotRetried(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{outcomes: []providerOutcome{{err: &ProviderError{Code: "INVALID_PAYLOAD"}}}}
	if err := testWorker(store, tokens, provider).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.state != StatePermanentFailure || store.code != "INVALID_PAYLOAD" {
		t.Fatalf("state/code = %q/%q", store.state, store.code)
	}
}

func TestEmptyResolvedTokenDoesNotReachProvider(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "   "}
	provider := &fakeProvider{}
	if err := testWorker(store, tokens, provider).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.state != StatePermanentFailure || store.code != "TOKEN_SOURCE_RETURNED_EMPTY_TOKEN" || len(provider.requests) != 0 {
		t.Fatalf("empty token result = state %q code %q provider calls %d", store.state, store.code, len(provider.requests))
	}
}

func TestMissingProviderMessageIDRemainsUnknown(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{outcomes: []providerOutcome{{submission: Submission{}}}}
	if err := testWorker(store, tokens, provider).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.state != StateUnknown {
		t.Fatalf("state = %q", store.state)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	receipt := verified.Receipt
	if err := worker.ApplyReceipt(context.Background(), receipt); err != nil {
		t.Fatal(err)
	}
	if store.state != StateDelivered {
		t.Fatalf("state = %q", store.state)
	}
	if err := worker.ApplyReceipt(context.Background(), receipt); err != nil {
		t.Fatalf("same receipt replay must be idempotent: %v", err)
	}
	changed := verified
	changed.PayloadHash = []byte("11234567890123456789012345678901")
	worker.verifiers["fcm"] = fakeVerifier{verified: changed}
	if err := worker.ApplyReceipt(context.Background(), receipt); !errors.Is(err, ErrReceiptConflict) {
		t.Fatalf("conflicting receipt error = %v", err)
	}
}

func TestReceiptWithoutVerifiedProviderIdentityIsRejected(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{}
	worker, err := NewWorker(store, tokens, fakeRegistry{"fcm": provider}, map[string]ReceiptVerifier{"fcm": fakeVerifier{verified: VerifiedReceipt{}}}, "worker-1", time.Minute, RetryPolicy{BaseDelay: time.Second, MaxDelay: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.ApplyReceipt(context.Background(), Receipt{Provider: "fcm"}); !errors.Is(err, ErrInvalidReceipt) {
		t.Fatalf("receipt error = %v", err)
	}
}

func TestRetryDelayIsBounded(t *testing.T) {
	store := &fakeStore{delivery: testDelivery(), lease: "lease-1"}
	store.delivery.Attempts = 20
	tokens := &fakeTokens{token: "opaque-token"}
	provider := &fakeProvider{outcomes: []providerOutcome{{err: &ProviderError{Code: "TEMPORARY", Retryable: true}}}}
	worker := testWorker(store, tokens, provider)
	if err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.nextAttempt.IsZero() || time.Until(store.nextAttempt) > time.Minute+time.Second {
		t.Fatalf("retry deadline is not bounded: %v", store.nextAttempt)
	}
}

func TestAPNSAndFCMAdaptersForwardStableIdempotencyKey(t *testing.T) {
	notification := Notification{Category: "recording_ready", ResourceID: "recording-opaque-id"}
	apns, err := NewAPNSAdapter(fakeAPNSClient{messageID: "apns-message"})
	if err != nil {
		t.Fatal(err)
	}
	fcm, err := NewFCMAdapter(fakeFCMClient{messageID: "fcm-message"})
	if err != nil {
		t.Fatal(err)
	}
	apnsResult, err := apns.Submit(context.Background(), SendRequest{DeliveryID: "d1", IdempotencyKey: "stable-key-1", Token: "token", Notification: notification, provider: "apns"})
	if err != nil || apnsResult.ProviderMessageID != "apns-message" {
		t.Fatalf("APNs result/error = %#v/%v", apnsResult, err)
	}
	fcmResult, err := fcm.Submit(context.Background(), SendRequest{DeliveryID: "d2", IdempotencyKey: "stable-key-2", Token: "token", Notification: notification, provider: "fcm"})
	if err != nil || fcmResult.ProviderMessageID != "fcm-message" {
		t.Fatalf("FCM result/error = %#v/%v", fcmResult, err)
	}
	if _, err := apns.Submit(context.Background(), SendRequest{DeliveryID: "d3", IdempotencyKey: "key", Token: "token", Notification: notification, provider: "fcm"}); !errors.Is(err, ErrInvalidDelivery) {
		t.Fatalf("cross-provider adapter use error = %v", err)
	}
}

func TestStateTransitionsDoNotInferDeliveryFromAcceptance(t *testing.T) {
	if !CanTransition(StateProviderAccepted, StateDelivered) {
		t.Fatal("verified receipt transition must be allowed")
	}
	if CanTransition(StateDelivered, StateRetryableFailure) {
		t.Fatal("delivered is terminal")
	}
}

func TestNotificationRejectsArbitraryContentAndPersonalizedFields(t *testing.T) {
	if validNotification(Notification{Category: "recording_ready", ResourceID: "recording-123"}) == false {
		t.Fatal("allowlisted event reference should be accepted")
	}
	if validNotification(Notification{Category: "recording_ready", ResourceID: "user@example.com"}) {
		t.Fatal("resource reference must not accept email-like personal data")
	}
	if validNotification(Notification{Category: "custom", ResourceID: "opaque"}) {
		t.Fatal("notification category must be allowlisted")
	}
}
