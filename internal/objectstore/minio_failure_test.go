package objectstore

import (
	"context"
	"testing"
	"time"
)

func TestMinIOInitializationFailsWhenEndpointUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := NewMinIO(ctx, MinIOConfig{Endpoint: "127.0.0.1:1", AccessKey: "test", SecretKey: "test", Bucket: "ghif-test", Region: "us-east-1"})
	if err == nil {
		t.Fatal("expected unavailable object storage to fail initialization")
	}
}
