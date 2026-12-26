package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// APIKey is a key that another program reads with. Only its hash is stored.
type APIKey struct {
	ID   int64
	Name string
	// UsedAt is when it was last used, or zero.
	UsedAt time.Time
}

// APIKeys returns every key.
func (s *Store) APIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, name, coalesce(used_at, '0001-01-01Z') FROM api_keys ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[APIKey])
}

// CreateAPIKey stores the hash of a new key. It returns false if there is one
// with this name, also if only the case differs.
func (s *Store) CreateAPIKey(ctx context.Context, name string, hash []byte) (bool, error) {
	tag, err := s.pool.Exec(ctx, "INSERT INTO api_keys (name, hash) VALUES ($1, $2) ON CONFLICT DO NOTHING", name, hash)
	return tag.RowsAffected() > 0, err
}

// DeleteAPIKey removes a key. It returns false if there is no such key.
func (s *Store) DeleteAPIKey(ctx context.Context, id int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, "DELETE FROM api_keys WHERE id = $1", id)
	return tag.RowsAffected() > 0, err
}

// UseAPIKey reports whether there is a key with this hash, and remembers that it
// was used.
func (s *Store) UseAPIKey(ctx context.Context, hash []byte) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE api_keys SET used_at = now() WHERE hash = $1", hash)
	return tag.RowsAffected() > 0, err
}
