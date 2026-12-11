package objectstore

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type MinIOConfig struct {
	Endpoint, AccessKey, SecretKey, Bucket, Region string
	UseSSL                                         bool
}
type MinIO struct {
	client *minio.Client
	bucket string
}

func NewMinIO(ctx context.Context, cfg MinIOConfig) (*MinIO, error) {
	return newMinIO(ctx, cfg, true)
}

// NewMinIOExistingBucket opens an already provisioned bucket without creating
// one. Restore reconciliation must fail closed when the expected backup bucket
// is missing; creating an empty bucket would make every object appear deleted.
func NewMinIOExistingBucket(ctx context.Context, cfg MinIOConfig) (*MinIO, error) {
	return newMinIO(ctx, cfg, false)
}

func newMinIO(ctx context.Context, cfg MinIOConfig, createBucket bool) (*MinIO, error) {
	if cfg.Endpoint == "" || cfg.AccessKey == "" || cfg.SecretKey == "" || cfg.Bucket == "" {
		return nil, fmt.Errorf("incomplete MinIO configuration")
	}
	client, err := minio.New(cfg.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""), Secure: cfg.UseSSL, Region: cfg.Region})
	if err != nil {
		return nil, fmt.Errorf("create object storage client: %w", err)
	}
	exists, err := client.BucketExists(ctx, cfg.Bucket)
	if err != nil {
		return nil, fmt.Errorf("check object bucket: %w", err)
	}
	if !exists {
		if !createBucket {
			return nil, fmt.Errorf("required object bucket %q is missing", cfg.Bucket)
		}
		if err = client.MakeBucket(ctx, cfg.Bucket, minio.MakeBucketOptions{Region: cfg.Region}); err != nil {
			existsAfterRace, checkErr := client.BucketExists(ctx, cfg.Bucket)
			if checkErr != nil || !existsAfterRace {
				return nil, fmt.Errorf("create object bucket: %w", err)
			}
		}
	}
	return &MinIO{client: client, bucket: cfg.Bucket}, nil
}

func (s *MinIO) Check(ctx context.Context) error {
	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("check object bucket: %w", err)
	}
	if !exists {
		return fmt.Errorf("object bucket is missing")
	}
	return nil
}

func (s *MinIO) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string, metadata map[string]string) (ObjectInfo, error) {
	if err := validateKey(key); err != nil {
		return ObjectInfo{}, err
	}
	if size < 0 {
		return ObjectInfo{}, fmt.Errorf("object size must be known and non-negative")
	}
	if contentType == "" {
		return ObjectInfo{}, fmt.Errorf("content type is required")
	}
	info, err := s.client.PutObject(ctx, s.bucket, key, body, size, minio.PutObjectOptions{ContentType: contentType, UserMetadata: metadata})
	if err != nil {
		return ObjectInfo{}, fmt.Errorf("put object: %w", err)
	}
	return ObjectInfo{Key: key, Size: info.Size, ContentType: contentType, ETag: info.ETag, Metadata: metadata}, nil
}

func (s *MinIO) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := validateKey(key); err != nil {
		return nil, err
	}
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, mapObjectError(err)
	}
	if _, err = obj.Stat(); err != nil {
		_ = obj.Close()
		return nil, mapObjectError(err)
	}
	return obj, nil
}

func (s *MinIO) Head(ctx context.Context, key string) (ObjectInfo, error) {
	if err := validateKey(key); err != nil {
		return ObjectInfo{}, err
	}
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return ObjectInfo{}, mapObjectError(err)
	}
	return ObjectInfo{Key: key, Size: info.Size, ContentType: info.ContentType, ETag: info.ETag, Metadata: info.UserMetadata}, nil
}

func (s *MinIO) Delete(ctx context.Context, key string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return mapObjectError(err)
	}
	return nil
}

// HasAnyVersion reports whether the exact key has any current, non-current
// or delete-marker version. Restore planning must not mistake a missing current
// object for fully erased versioned media.
func (s *MinIO) HasAnyVersion(ctx context.Context, key string) (bool, error) {
	if err := validateKey(key); err != nil {
		return false, err
	}
	objects := s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{
		Prefix: key, Recursive: true, WithVersions: true,
	})
	found := false
	var listErr error
	for object := range objects {
		if object.Err != nil {
			if listErr == nil {
				listErr = mapObjectError(object.Err)
			}
			continue
		}
		if object.Key == key {
			found = true
		}
	}
	if listErr != nil {
		return false, listErr
	}
	return found, nil
}

func (s *MinIO) DeleteAllVersions(ctx context.Context, key string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	for pass := 0; pass < 3; pass++ {
		found := false
		objects := s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{
			Prefix: key, Recursive: true, WithVersions: true,
		})
		for object := range objects {
			if object.Err != nil {
				return fmt.Errorf("list object versions: %w", object.Err)
			}
			if object.Key != key {
				continue
			}
			found = true
			options := minio.RemoveObjectOptions{}
			if object.VersionID != "" {
				options.VersionID = object.VersionID
			}
			if err := s.client.RemoveObject(ctx, s.bucket, key, options); err != nil {
				return fmt.Errorf("remove object version: %w", mapObjectError(err))
			}
		}
		if found {
			continue
		}
		if _, err := s.Head(ctx, key); err != nil {
			if err == ErrObjectNotFound {
				return nil
			}
			return fmt.Errorf("verify object absence after version deletion: %w", err)
		}
		return fmt.Errorf("object %q remains visible but no versions were listed", key)
	}
	return fmt.Errorf("object %q still has versions after repeated deletion", key)
}

func validateKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.ContainsRune(key, 0) || path.Clean(key) != key || key == "." || strings.HasPrefix(key, "../") || key == ".." {
		return fmt.Errorf("invalid object key")
	}
	return nil
}

func mapObjectError(err error) error {
	response := minio.ToErrorResponse(err)
	if response.Code == "NoSuchKey" || response.Code == "NoSuchObject" {
		return ErrObjectNotFound
	}
	return fmt.Errorf("object storage operation failed: %w", err)
}
