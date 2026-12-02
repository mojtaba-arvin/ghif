package identity

import (
	"context"
	"errors"
)

var ErrDeliveryUnavailable = errors.New("otp delivery unavailable")

type OTPDelivery interface {
	Send(context.Context, string, string) error
}

type DisabledDelivery struct{}

func (DisabledDelivery) Send(context.Context, string, string) error {
	return ErrDeliveryUnavailable
}
