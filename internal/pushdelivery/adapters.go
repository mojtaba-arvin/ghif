package pushdelivery

import (
	"context"
	"errors"
)

type APNSClient interface {
	Send(context.Context, string, Notification, string) (string, error)
}

type FCMClient interface {
	Send(context.Context, string, Notification, string) (string, error)
}

type APNSAdapter struct {
	client APNSClient
}

type FCMAdapter struct {
	client FCMClient
}

func NewAPNSAdapter(client APNSClient) (*APNSAdapter, error) {
	if client == nil {
		return nil, errors.New("APNs adapter requires a client")
	}
	return &APNSAdapter{client: client}, nil
}

func NewFCMAdapter(client FCMClient) (*FCMAdapter, error) {
	if client == nil {
		return nil, errors.New("FCM adapter requires a client")
	}
	return &FCMAdapter{client: client}, nil
}

func (a *APNSAdapter) Submit(ctx context.Context, request SendRequest) (Submission, error) {
	if a == nil || a.client == nil || request.Provider() != "apns" || !validNotification(request.Notification) {
		return Submission{}, ErrInvalidDelivery
	}
	messageID, err := a.client.Send(ctx, request.Token, request.Notification, request.IdempotencyKey)
	if err != nil {
		return Submission{}, err
	}
	if messageID == "" {
		return Submission{}, &ProviderError{Code: "EMPTY_PROVIDER_MESSAGE_ID"}
	}
	return Submission{ProviderMessageID: messageID}, nil
}

func (a *FCMAdapter) Submit(ctx context.Context, request SendRequest) (Submission, error) {
	if a == nil || a.client == nil || request.Provider() != "fcm" || !validNotification(request.Notification) {
		return Submission{}, ErrInvalidDelivery
	}
	messageID, err := a.client.Send(ctx, request.Token, request.Notification, request.IdempotencyKey)
	if err != nil {
		return Submission{}, err
	}
	if messageID == "" {
		return Submission{}, &ProviderError{Code: "EMPTY_PROVIDER_MESSAGE_ID"}
	}
	return Submission{ProviderMessageID: messageID}, nil
}
