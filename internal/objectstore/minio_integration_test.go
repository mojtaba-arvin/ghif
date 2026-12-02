package objectstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/database"
)

func TestMinIOPutGetHeadDelete(t *testing.T) {
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("GHIF_TEST_S3_ENDPOINT is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := NewMinIO(ctx, MinIOConfig{Endpoint: endpoint, AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"), Bucket: os.Getenv("GHIF_TEST_S3_BUCKET"), Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	key := "integration/test-object"
	payload := []byte("ghif integration payload")
	put, err := store.Put(ctx, key, bytes.NewReader(payload), int64(len(payload)), "audio/test", map[string]string{"sha256": "test-digest"})
	if err != nil {
		t.Fatal(err)
	}
	if put.Size != int64(len(payload)) {
		t.Fatalf("put size %d", put.Size)
	}
	reader, err := store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("got %q want %q", got, payload)
	}
	head, err := store.Head(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if head.Size != int64(len(payload)) || head.ContentType != "audio/test" {
		t.Fatalf("unexpected object metadata: %+v", head)
	}
	if err = store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Head(ctx, key); err == nil {
		t.Fatal("head after delete must fail")
	}
}

func TestMinIORejectsUnsafeObjectKeys(t *testing.T) {
	if err := validateKey("../escape"); err == nil {
		t.Fatal("expected traversal key rejection")
	}
	if err := validateKey("/absolute"); err == nil {
		t.Fatal("expected absolute key rejection")
	}
	if err := validateKey("safe/object"); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
}

func TestMinIOMetadataMatchesPostgresRecord(t *testing.T) {
	endpoint := os.Getenv("GHIF_TEST_S3_ENDPOINT")
	databaseURL := os.Getenv("GHIF_TEST_DATABASE_URL")
	if endpoint == "" || databaseURL == "" {
		t.Skip("GHIF_TEST_S3_ENDPOINT and GHIF_TEST_DATABASE_URL are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = database.MigrateUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	store, err := NewMinIO(ctx, MinIOConfig{
		Endpoint:  endpoint,
		AccessKey: os.Getenv("GHIF_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("GHIF_TEST_S3_SECRET_KEY"),
		Bucket:    os.Getenv("GHIF_TEST_S3_BUCKET"),
		Region:    "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("integration/metadata-%d", time.Now().UnixNano())
	payload := []byte("metadata consistency fixture")
	digest := sha256.Sum256(payload)
	sha := hex.EncodeToString(digest[:])
	info, err := store.Put(ctx, key, bytes.NewReader(payload), int64(len(payload)), "audio/test", map[string]string{"sha256": sha})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Delete(context.Background(), key)
		_ = database.DeleteObjectRecord(context.Background(), pool, key)
	})
	if err = database.RecordObject(ctx, pool, database.ObjectRecord{
		Key: key, Size: info.Size, ContentType: info.ContentType, SHA256: sha, ETag: info.ETag,
	}); err != nil {
		t.Fatal(err)
	}
	record, err := database.GetObjectRecord(ctx, pool, key)
	if err != nil {
		t.Fatal(err)
	}
	head, err := store.Head(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if record.Size != head.Size || record.ContentType != head.ContentType || record.SHA256 != sha {
		t.Fatalf("PostgreSQL record %+v does not match stored object %+v", record, head)
	}
	if err = store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err = database.DeleteObjectRecord(ctx, pool, key); err != nil {
		t.Fatal(err)
	}
}
