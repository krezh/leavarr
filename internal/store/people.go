package store

import (
	"context"
	"crypto/rand"

	"github.com/jackc/pgx/v5"

	"github.com/krezh/leavarr/internal/media"
)

// Accounts returns the accounts that signed in, and those that were linked by
// hand.
func (s *Store) Accounts(ctx context.Context) (signedIn, links []media.Account, err error) {
	read := func(query string) ([]media.Account, error) {
		rows, err := s.pool.Query(ctx, query)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[media.Account])
	}
	if signedIn, err = read("SELECT ARRAY[key], name FROM accounts ORDER BY key"); err != nil {
		return nil, nil, err
	}
	links, err = read("SELECT array_agg(key ORDER BY key) AS keys, '' FROM links GROUP BY person ORDER BY keys")
	return signedIn, links, err
}

// Link makes the accounts belong to one person. Keys must have all accounts of
// the people that become one.
func (s *Store) Link(ctx context.Context, keys []string) error {
	_, err := s.changeRows(ctx, `INSERT INTO links (key, person) SELECT key, $2 FROM unnest($1::text[]) AS key
		ON CONFLICT (key) DO UPDATE SET person = excluded.person`, keys, rand.Text())
	return err
}

// Unlink removes the accounts from the person they were linked to.
func (s *Store) Unlink(ctx context.Context, keys []string) error {
	_, err := s.changeRows(ctx, "DELETE FROM links WHERE key = ANY($1)", keys)
	return err
}
