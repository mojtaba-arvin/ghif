package identity

import (
	"context"
	"sync"
)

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
