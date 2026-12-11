package objectstore

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNewMinIOExistingBucketFailsClosedWhenBucketIsMissing(t *testing.T) {
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	if endpoint == "" || os.Getenv("GHIF_TEST_S3_ACCESS_KEY") == "" || os.Getenv("GHIF_TEST_S3_SECRET_KEY") == "" {
		t.Skip("GHIF_TEST_S3_ENDPOINT and credentials are not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg := MinIOConfig{
		Endpoint: endpoint, AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"),
		Bucket: fmt.Sprintf("ghif-restore-missing-%d", time.Now().UnixNano()),
		Region: "us-east-1",
	}
	if _, err := NewMinIOExistingBucket(ctx, cfg); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("restore must reject a missing bucket instead of creating an empty replacement: %v", err)
	}
}
