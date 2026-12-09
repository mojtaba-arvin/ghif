package objectstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

func TestMinIODeleteAllVersions(t *testing.T) {
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("GHIF_TEST_S3_ENDPOINT is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	bucket := fmt.Sprintf("ghif-versioned-%d", time.Now().UnixNano())
	store, err := NewMinIO(ctx, MinIOConfig{
		Endpoint: endpoint, AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"), Bucket: bucket, Region: "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.client.RemoveBucket(context.Background(), bucket) }()
	if err = store.client.SetBucketVersioning(ctx, bucket, minio.BucketVersioningConfiguration{Status: "Enabled"}); err != nil {
		t.Fatalf("enable bucket versioning: %v", err)
	}

	key := "integration/versioned-hard-delete"
	for _, payload := range [][]byte{[]byte("first version"), []byte("second version")} {
		if _, err = store.Put(ctx, key, bytes.NewReader(payload), int64(len(payload)), "application/octet-stream", nil); err != nil {
			t.Fatalf("put version: %v", err)
		}
	}
	if err = store.Delete(ctx, key); err != nil {
		t.Fatalf("create delete marker: %v", err)
	}
	if err = store.DeleteAllVersions(ctx, key); err != nil {
		t.Fatalf("delete all versions: %v", err)
	}
	if _, err = store.Head(ctx, key); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("head after hard delete = %v, want ErrObjectNotFound", err)
	}
	for object := range store.client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: key, Recursive: true, WithVersions: true}) {
		if object.Err != nil {
			t.Fatalf("list remaining versions: %v", object.Err)
		}
		if object.Key == key {
			t.Fatalf("version %q remains after hard delete", object.VersionID)
		}
	}
	if err = store.DeleteAllVersions(ctx, key); err != nil {
		t.Fatalf("repeated hard delete must be idempotent: %v", err)
	}
}
