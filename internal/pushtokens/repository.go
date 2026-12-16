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

func (r *Repository) Upsert(userID, deviceID, provider, platform string, ciphertext, tokenHash []byte) (Registration, error) {
    var item Registration
    var revokedAt *time.Time
    err := r.pool.QueryRow(context.Background(), `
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

func (r *Repository) List(userID, deviceID string) ([]Registration, error) {
    rows, err := r.pool.Query(context.Background(), `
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

func (r *Repository) Revoke(userID, deviceID, provider string) error {
    tag, err := r.pool.Exec(context.Background(), `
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
var _ = pgx.ErrNoRows
