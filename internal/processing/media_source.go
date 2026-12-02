package processing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
)

type StorageVerifiedMediaSource struct {
	pool     *pgxpool.Pool
	store    objectstore.Store
	maxBytes int64
}

func NewVerifiedMediaSource(pool *pgxpool.Pool, store objectstore.Store, maxBytes int64) (*StorageVerifiedMediaSource, error) {
	if pool == nil || store == nil || maxBytes < 1 {
		return nil, errors.New("invalid verified media source dependencies")
	}
	return &StorageVerifiedMediaSource{pool: pool, store: store, maxBytes: maxBytes}, nil
}

// OpenVerified resolves storage only through an authorized, accepted recording
// row. The returned reader verifies the complete byte stream before it can be
// considered safe to finalize at the provider.
func (s *StorageVerifiedMediaSource) OpenVerified(ctx context.Context, recordingID, userID, deviceID string) (VerifiedMedia, error) {
	if !validUUID(recordingID) || !validUUID(userID) || !validUUID(deviceID) {
		return VerifiedMedia{}, ErrNotEligible
	}

	var objectKey, expectedSHA, contentType string
	var expectedSize int64
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return VerifiedMedia{}, err
	}
	keepTransaction := false
	defer func() {
		if !keepTransaction {
			_ = tx.Rollback(context.Background())
		}
	}()

	err = tx.QueryRow(ctx, `SELECT r.object_key,COALESCE(r.actual_size,0),COALESCE(r.sha256_hex,''),v.verified_content_type
		FROM recordings r
		JOIN devices d ON d.id=r.device_id
		JOIN recording_media_validations v ON v.recording_id=r.id
		WHERE r.id=$1 AND r.user_id=$2 AND r.device_id=$3
			AND d.user_id=r.user_id AND d.revoked_at IS NULL
			AND r.status='uploaded' AND r.deleted_at IS NULL
			AND v.state='accepted' AND v.verified_content_type='audio/wav'
		FOR SHARE OF r,d,v`, recordingID, userID, deviceID).
		Scan(&objectKey, &expectedSize, &expectedSHA, &contentType)
	if errors.Is(err, pgx.ErrNoRows) {
		return VerifiedMedia{}, ErrNotEligible
	}
	if err != nil {
		return VerifiedMedia{}, err
	}
	if objectKey == "" || expectedSize < 1 || expectedSize > s.maxBytes || !validDigest(expectedSHA) || contentType != "audio/wav" {
		return VerifiedMedia{}, ErrVerifiedMediaMismatch
	}

	head, err := s.store.Head(ctx, objectKey)
	if errors.Is(err, objectstore.ErrObjectNotFound) {
		return VerifiedMedia{}, ErrVerifiedMediaMismatch
	}
	if err != nil {
		return VerifiedMedia{}, err
	}
	if head.Size != expectedSize || !hasSHA256Metadata(head.Metadata, expectedSHA) {
		return VerifiedMedia{}, ErrVerifiedMediaMismatch
	}
	body, err := s.store.Get(ctx, objectKey)
	if errors.Is(err, objectstore.ErrObjectNotFound) {
		return VerifiedMedia{}, ErrVerifiedMediaMismatch
	}
	if err != nil {
		return VerifiedMedia{}, err
	}
	reader := &verifiedObjectReader{
		body: body, tx: tx, expectedSize: expectedSize,
		expectedSHA: strings.ToLower(expectedSHA), hash: sha256.New(),
	}
	keepTransaction = true
	return VerifiedMedia{
		Body: reader,
		Size: expectedSize, SHA256: strings.ToLower(expectedSHA), ContentType: contentType,
	}, nil
}

func hasSHA256Metadata(metadata map[string]string, expected string) bool {
	for key, value := range metadata {
		normalized := strings.ToLower(strings.TrimPrefix(strings.ToLower(key), "x-amz-meta-"))
		if normalized == "sha256" && strings.EqualFold(value, expected) {
			return true
		}
	}
	return false
}

type verifiedObjectReader struct {
	body         io.ReadCloser
	tx           pgx.Tx
	closeOnce    sync.Once
	closeErr     error
	hash         hash.Hash
	expectedSize int64
	expectedSHA  string
	size         int64
	verified     bool
	finished     bool
	readErr      error
}

func (r *verifiedObjectReader) Read(buffer []byte) (int, error) {
	if r.finished {
		if r.readErr != nil {
			return 0, r.readErr
		}
		return 0, io.EOF
	}
	n, err := r.body.Read(buffer)
	if n > 0 {
		_, _ = r.hash.Write(buffer[:n])
		r.size += int64(n)
	}
	if err == io.EOF {
		r.finished = true
		if r.size != r.expectedSize || !strings.EqualFold(hex.EncodeToString(r.hash.Sum(nil)), r.expectedSHA) {
			r.readErr = ErrVerifiedMediaMismatch
			return n, r.readErr
		}
		r.verified = true
		return n, io.EOF
	}
	if err != nil {
		r.finished = true
		r.readErr = err
		return n, err
	}
	return n, nil
}

func (r *verifiedObjectReader) Close() error {
	r.closeOnce.Do(func() {
		r.closeErr = r.body.Close()
		if r.tx != nil {
			if err := r.tx.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) && r.closeErr == nil {
				r.closeErr = err
			}
		}
	})
	return r.closeErr
}

func (r *verifiedObjectReader) Verified() bool {
	return r.verified && r.finished && r.readErr == nil
}
