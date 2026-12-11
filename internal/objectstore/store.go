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

// VersionedDeleter removes every stored version and delete marker for an object.
// Implementations must verify that no versions remain before returning nil.
type VersionedDeleter interface {
	DeleteAllVersions(context.Context, string) error
}

type VersionPresence interface {
	HasAnyVersion(context.Context, string) (bool, error)
}
