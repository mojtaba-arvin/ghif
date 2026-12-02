package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type ObjectRecord struct {
	Key         string
	Size        int64
	ContentType string
	SHA256      string
	ETag        string
	CreatedAt   time.Time
}

func RecordObject(ctx context.Context, pool *pgxpool.Pool, record ObjectRecord) error {
	_, err := pool.Exec(ctx, `INSERT INTO storage_objects(object_key,size_bytes,content_type,sha256_hex,etag)
	VALUES($1,$2,$3,$4,$5)
	ON CONFLICT(object_key) DO UPDATE SET size_bytes=EXCLUDED.size_bytes,content_type=EXCLUDED.content_type,sha256_hex=EXCLUDED.sha256_hex,etag=EXCLUDED.etag`,
		record.Key, record.Size, record.ContentType, record.SHA256, record.ETag)
	if err != nil {
		return fmt.Errorf("record stored object metadata: %w", err)
	}
	return nil
}

func GetObjectRecord(ctx context.Context, pool *pgxpool.Pool, key string) (ObjectRecord, error) {
	var r ObjectRecord
	err := pool.QueryRow(ctx, `SELECT object_key,size_bytes,content_type,sha256_hex,etag,created_at FROM storage_objects WHERE object_key=$1`, key).
		Scan(&r.Key, &r.Size, &r.ContentType, &r.SHA256, &r.ETag, &r.CreatedAt)
	if err != nil {
		return ObjectRecord{}, fmt.Errorf("get stored object metadata: %w", err)
	}
	return r, nil
}

func DeleteObjectRecord(ctx context.Context, pool *pgxpool.Pool, key string) error {
	_, err := pool.Exec(ctx, "DELETE FROM storage_objects WHERE object_key=$1", key)
	if err != nil {
		return fmt.Errorf("delete stored object metadata: %w", err)
	}
	return nil
}
