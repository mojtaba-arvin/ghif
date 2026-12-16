package pushtokens

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Upsert(ctx context.Context, userID, deviceID, provider, platform string, ciphertext, tokenHash []byte) (Registration, error) {
	var item Registration
	var revokedAt *time.Time
	err := r.pool.QueryRow(ctx, `
		INSERT INTO push_token_registrations
			(id, user_id, device_id, provider, platform, token_ciphertext, token_hash)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, device_id, provider) DO UPDATE SET
			platform = EXCLUDED.platform,
			token_ciphertext = EXCLUDED.token_ciphertext,
			token_hash = EXCLUDED.token_hash,
			updated_at = now(),
			revoked_at = NULL
		RETURNING id::text, provider, platform, created_at, updated_at, revoked_at
	`, userID, deviceID, provider, platform, ciphertext, tokenHash).Scan(
		&item.ID, &item.Provider, &item.Platform, &item.CreatedAt, &item.UpdatedAt, &revokedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Registration{}, ErrTokenInUse
		}
		return Registration{}, err
	}
	item.RevokedAt = revokedAt
	return item, nil
}

func (r *Repository) List(ctx context.Context, userID, deviceID string) ([]Registration, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, provider, platform, created_at, updated_at, revoked_at
		FROM push_token_registrations
		WHERE user_id = $1 AND device_id = $2
		ORDER BY provider
	`, userID, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Registration, 0)
	for rows.Next() {
		var item Registration
		if err = rows.Scan(&item.ID, &item.Provider, &item.Platform, &item.CreatedAt, &item.UpdatedAt, &item.RevokedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}


func (r *Repository) ResolveActive(ctx context.Context, userID, deviceID, provider string) ([]byte, error) {
	var ciphertext []byte
	err := r.pool.QueryRow(ctx, `
		SELECT p.token_ciphertext
		FROM push_token_registrations p
		JOIN devices d ON d.id=p.device_id AND d.user_id=p.user_id
		WHERE p.user_id=$1 AND p.device_id=$2 AND p.provider=$3
			AND p.revoked_at IS NULL AND d.revoked_at IS NULL
	`, userID, deviceID, provider).Scan(&ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return ciphertext, nil
}

func (r *Repository) RevokeIfHashMatches(ctx context.Context, userID, deviceID, provider string, tokenHash []byte) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE push_token_registrations
		SET revoked_at=COALESCE(revoked_at,now()),updated_at=now()
		WHERE user_id=$1 AND device_id=$2 AND provider=$3 AND token_hash=$4 AND revoked_at IS NULL
	`, userID, deviceID, provider, tokenHash)
	return err
}

func (r *Repository) Revoke(ctx context.Context, userID, deviceID, provider string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE push_token_registrations
		SET revoked_at = COALESCE(revoked_at, now()), updated_at = now()
		WHERE user_id = $1 AND device_id = $2 AND provider = $3
	`, userID, deviceID, provider)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

var _ Store = (*Repository)(nil)
var _ activeTokenStore = (*Repository)(nil)
var _ tokenHashRevoker = (*Repository)(nil)
