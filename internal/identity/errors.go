package identity

import "errors"

var (
	ErrInvalidPhone = errors.New("invalid phone number")
	ErrRateLimited = errors.New("rate limited")
	ErrCooldown = errors.New("otp resend cooldown")
	ErrNotFound = errors.New("not found")
	ErrRefreshReuse = errors.New("refresh token reuse detected")
)
