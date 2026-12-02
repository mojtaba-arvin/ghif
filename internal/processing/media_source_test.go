package processing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

type verifiedSourceStore struct {
	objects  map[string][]byte
	metadata map[string]map[string]string
}

func (s *verifiedSourceStore) Put(_ context.Context, key string, body io.Reader, size int64, contentType string, metadata map[string]string) (objectstore.ObjectInfo, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return objectstore.ObjectInfo{}, err
	}
	if int64(len(data)) != size {
		return objectstore.ObjectInfo{}, io.ErrUnexpectedEOF
	}
	s.objects[key] = data
	s.metadata[key] = metadata
	return objectstore.ObjectInfo{Key: key, Size: size, ContentType: contentType, Metadata: metadata}, nil
}

func (s *verifiedSourceStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	data, ok := s.objects[key]
	if !ok {
		return nil, objectstore.ErrObjectNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *verifiedSourceStore) Head(_ context.Context, key string) (objectstore.ObjectInfo, error) {
	data, ok := s.objects[key]
	if !ok {
		return objectstore.ObjectInfo{}, objectstore.ErrObjectNotFound
	}
	return objectstore.ObjectInfo{Key: key, Size: int64(len(data)), Metadata: s.metadata[key]}, nil
}

func (s *verifiedSourceStore) Delete(_ context.Context, key string) error {
	delete(s.objects, key)
	delete(s.metadata, key)
	return nil
}

func TestStorageVerifiedMediaSourceChecksOwnershipAndStreamIntegrity(t *testing.T) {
	ctx, pool := processingTestDB(t)
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	audio := []byte("verified-audio-object")
	sum := sha256.Sum256(audio)
	digest := hex.EncodeToString(sum[:])
	if _, err := pool.Exec(ctx, "UPDATE recordings SET actual_size=$2,sha256_hex=$3 WHERE id=$1", recording.ID, len(audio), digest); err != nil {
		t.Fatal(err)
	}
	objectKey := "recordings/final/" + recording.ID
	store := &verifiedSourceStore{
		objects:  map[string][]byte{objectKey: audio},
		metadata: map[string]map[string]string{objectKey: {"sha256": digest}},
	}
	source, err := NewVerifiedMediaSource(pool, store, 1024)
	if err != nil {
		t.Fatal(err)
	}

	media, err := source.OpenVerified(ctx, recording.ID, recording.UserID, recording.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(media.Body)
	if err != nil {
		t.Fatal(err)
	}
	_ = media.Body.Close()
	if !bytes.Equal(got, audio) || media.Size != int64(len(audio)) || media.SHA256 != digest || media.ContentType != "audio/wav" {
		t.Fatalf("unexpected verified media: size=%d sha=%s type=%s", media.Size, media.SHA256, media.ContentType)
	}
	verifier, ok := media.Body.(interface{ Verified() bool })
	if !ok || !verifier.Verified() {
		t.Fatal("complete stream was not marked verified")
	}

	if _, err = source.OpenVerified(ctx, recording.ID, "00000000-0000-4000-8000-000000000001", recording.DeviceID); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("cross-user source access=%v, want not eligible", err)
	}

	tampered := []byte("tampered-audio-object")
	if len(tampered) != len(audio) {
		t.Fatal("test fixture must preserve object length")
	}
	store.objects[objectKey] = tampered
	media, err = source.OpenVerified(ctx, recording.ID, recording.UserID, recording.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(media.Body)
	_ = media.Body.Close()
	if !errors.Is(err, ErrVerifiedMediaMismatch) {
		t.Fatalf("tampered object stream error=%v, want integrity mismatch", err)
	}
}


func TestStorageVerifiedMediaSourceHoldsReadLockUntilStreamClose(t *testing.T) {
	ctx, pool := processingTestDB(t)
	recording := insertProcessingRecording(t, ctx, pool, "accepted")
	audio := []byte("verified-audio-object")
	sum := sha256.Sum256(audio)
	digest := hex.EncodeToString(sum[:])
	if _, err := pool.Exec(ctx, "UPDATE recordings SET actual_size=$2,sha256_hex=$3 WHERE id=$1", recording.ID, len(audio), digest); err != nil {
		t.Fatal(err)
	}
	objectKey := "recordings/final/" + recording.ID
	store := &verifiedSourceStore{
		objects:  map[string][]byte{objectKey: audio},
		metadata: map[string]map[string]string{objectKey: {"sha256": digest}},
	}
	source, err := NewVerifiedMediaSource(pool, store, 1024)
	if err != nil {
		t.Fatal(err)
	}
	media, err := source.OpenVerified(ctx, recording.ID, recording.UserID, recording.DeviceID)
	if err != nil {
		t.Fatal(err)
	}

	blockedCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, updateErr := pool.Exec(blockedCtx, "UPDATE recordings SET status='deletion_pending' WHERE id=$1", recording.ID)
	cancel()
	if !errors.Is(updateErr, context.DeadlineExceeded) {
		_ = media.Body.Close()
		t.Fatalf("recording deletion update error=%v, want lock timeout while media is open", updateErr)
	}
	if err = media.Body.Close(); err != nil {
		t.Fatal(err)
	}
	releaseCtx, releaseCancel := context.WithTimeout(ctx, 2*time.Second)
	defer releaseCancel()
	if _, err = pool.Exec(releaseCtx, "UPDATE recordings SET status='deletion_pending' WHERE id=$1", recording.ID); err != nil {
		t.Fatalf("recording deletion did not proceed after stream close: %v", err)
	}
}
