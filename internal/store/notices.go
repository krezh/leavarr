package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ClaimNotices returns the keys that the channel didn't send before, and
// remembers them. Two copies of Leavarr never get the same key.
func (s *Store) ClaimNotices(ctx context.Context, channel string, keys []string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `INSERT INTO notices (channel, key) SELECT $1::text, unnest($2::text[])
		ON CONFLICT DO NOTHING RETURNING key`, channel, keys)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ForgetNotices lets a channel send these again, or every channel if it is
// empty.
func (s *Store) ForgetNotices(ctx context.Context, channel string, keys []string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM notices WHERE key = ANY($2) AND ($1 = '' OR channel = $1)", channel, keys)
	return err
}
