package recordings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

type fakeStoredObject struct {
	data        []byte
	contentType string
	etag        string
	metadata    map[string]string
}

type fakeStore struct {
	mu         sync.Mutex
	objects    map[string]fakeStoredObject
	failPut    bool
	partialPut bool
	failGet    bool
	failDelete bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{objects: make(map[string]fakeStoredObject)}
}

func (s *fakeStore) Put(_ context.Context, key string, body io.Reader, size int64, contentType string, metadata map[string]string) (objectstore.ObjectInfo, error) {
	s.mu.Lock()
	failPut, partialPut := s.failPut, s.partialPut
	s.mu.Unlock()
	if failPut {
		return objectstore.ObjectInfo{}, errors.New("injected object store unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(body, size+1))
	if err != nil {
		return objectstore.ObjectInfo{}, err
	}
	if partialPut {
		partial := append([]byte(nil), data...)
		if len(partial) > 4 {
			partial = partial[:4]
		}
		s.mu.Lock()
		s.objects[key] = fakeStoredObject{data: partial, contentType: contentType, metadata: cloneMetadata(metadata)}
		s.mu.Unlock()
		return objectstore.ObjectInfo{}, errors.New("injected partial object write")
	}
	if int64(len(data)) != size {
		return objectstore.ObjectInfo{}, fmt.Errorf("fake store received %d bytes, expected %d", len(data), size)
	}
	sum := sha256.Sum256(data)
	etag := hex.EncodeToString(sum[:])
	object := fakeStoredObject{data: data, contentType: contentType, etag: etag, metadata: cloneMetadata(metadata)}
	s.mu.Lock()
	s.objects[key] = object
	s.mu.Unlock()
	return objectstore.ObjectInfo{Key: key, Size: int64(len(data)), ContentType: contentType, ETag: etag, Metadata: cloneMetadata(metadata)}, nil
}

func (s *fakeStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failGet {
		return nil, errors.New("injected object read failure")
	}
	object, ok := s.objects[key]
	if !ok {
		return nil, objectstore.ErrObjectNotFound
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), object.data...))), nil
}

func (s *fakeStore) Head(_ context.Context, key string) (objectstore.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	object, ok := s.objects[key]
	if !ok {
		return objectstore.ObjectInfo{}, objectstore.ErrObjectNotFound
	}
	return objectstore.ObjectInfo{Key: key, Size: int64(len(object.data)), ContentType: object.contentType,
		ETag: object.etag, Metadata: cloneMetadata(object.metadata)}, nil
}

func (s *fakeStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failDelete {
		return errors.New("injected object deletion failure")
	}
	delete(s.objects, key)
	return nil
}

func cloneMetadata(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}
