package identity

import (
	"context"
	"errors"
	"sync"
)

var ErrDeliveryUnavailable = errors.New("otp delivery unavailable")

type OTPDelivery interface {
	Send(context.Context, string, string) error
}

type DisabledDelivery struct{}

func (DisabledDelivery) Send(context.Context, string, string) error {
	return ErrDeliveryUnavailable
}

// FakeDelivery is used by tests; production code must not expose captured codes.
type FakeDelivery struct {
	mu       sync.Mutex
	messages []DeliveredOTP
	err      error
}

type DeliveredOTP struct {
	Destination string
	Code        string
}

func NewFakeDelivery() *FakeDelivery { return &FakeDelivery{} }

func (f *FakeDelivery) Send(_ context.Context, destination, code string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.messages = append(f.messages, DeliveredOTP{Destination: destination, Code: code})
	return nil
}

func (f *FakeDelivery) Last() (DeliveredOTP, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) == 0 {
		return DeliveredOTP{}, false
	}
	return f.messages[len(f.messages)-1], true
}

func (f *FakeDelivery) SetError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}
