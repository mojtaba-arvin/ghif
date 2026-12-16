package pushtokens

import (
	"context"
	"errors"

	"github.com/mojtaba-arvin/ghif/internal/pushdelivery"
)

// DeliveryTokenSource adapts the registration service to the worker's internal
// token-source contract. Revocation is idempotent for an already-absent token.
type DeliveryTokenSource struct {
	service *Service
}

func NewDeliveryTokenSource(service *Service) (*DeliveryTokenSource, error) {
	if service == nil {
		return nil, errors.New("push delivery token source requires a service")
	}
	return &DeliveryTokenSource{service: service}, nil
}

func (s *DeliveryTokenSource) Resolve(ctx context.Context, userID, deviceID, provider string) (string, error) {
	return s.service.Resolve(ctx, userID, deviceID, provider)
}

func (s *DeliveryTokenSource) Revoke(ctx context.Context, userID, deviceID, provider string) error {
	err := s.service.Revoke(ctx, userID, deviceID, provider)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

var _ pushdelivery.TokenSource = (*DeliveryTokenSource)(nil)
