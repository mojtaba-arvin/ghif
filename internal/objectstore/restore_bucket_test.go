package objectstore

import (
	"bytes"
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
		Bucket:    fmt.Sprintf("ghif-restore-missing-%d", time.Now().UnixNano()),
		Region:    "us-east-1",
	}
	if _, err := NewMinIOExistingBucket(ctx, cfg); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("restore must reject a missing bucket instead of creating an empty replacement: %v", err)
	}
}

func TestMinIOHasAnyVersionTracksExactObjectKey(t *testing.T) {
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	bucket := os.Getenv("GHIF_TEST_S3_BUCKET")
	if endpoint == "" || bucket == "" || os.Getenv("GHIF_TEST_S3_ACCESS_KEY") == "" || os.Getenv("GHIF_TEST_S3_SECRET_KEY") == "" {
		t.Skip("GHIF_TEST_S3_ENDPOINT, bucket and credentials are not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := NewMinIO(ctx, MinIOConfig{
		Endpoint: endpoint, AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"), Bucket: bucket, Region: "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("restore-version-check/%d/object.wav", time.Now().UnixNano())
	if _, err = store.Put(ctx, key, bytes.NewReader([]byte("restore-check")), int64(len("restore-check")), "audio/wav", nil); err != nil {
		t.Fatal(err)
	}
	present, err := store.HasAnyVersion(ctx, key)
	if err != nil || !present {
		t.Fatalf("new object version was not detected: present=%v err=%v", present, err)
	}
	if err = store.DeleteAllVersions(ctx, key); err != nil {
		t.Fatal(err)
	}
	present, err = store.HasAnyVersion(ctx, key)
	if err != nil || present {
		t.Fatalf("deleted object versions remain: present=%v err=%v", present, err)
	}
}
