package objectstore

import (
	"context"
	"errors"
	"io"
)

var ErrObjectNotFound = errors.New("object not found")

type ObjectInfo struct {
	Key         string
	Size        int64
	ContentType string
	ETag        string
	Metadata    map[string]string
}

type Store interface {
	Put(context.Context, string, io.Reader, int64, string, map[string]string) (ObjectInfo, error)
	Get(context.Context, string) (io.ReadCloser, error)
	Head(context.Context, string) (ObjectInfo, error)
	Delete(context.Context, string) error
}
