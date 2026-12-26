package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/krezh/leavarr/internal/media"
)

const (
	inboxLimit = 50
	inboxAge   = "90 days"
)

// AddInbox stores notifications and deletes old ones.
func (s *Store) AddInbox(ctx context.Context, items []media.InboxItem) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, i := range items {
			if _, err := tx.Exec(ctx, "INSERT INTO inbox (key, account, kind, heading, text, title) VALUES ($1, $2, $3, $4, $5, $6)",
				i.Key, i.Account, i.Kind, i.Heading, i.Text, i.Title); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "DELETE FROM inbox WHERE at < now() - $1::interval", inboxAge)
		return err
	})
}

// SettleInbox stores that what these are about is over.
func (s *Store) SettleInbox(ctx context.Context, keys []string) error {
	_, err := s.pool.Exec(ctx, "UPDATE inbox SET settled_at = now() WHERE settled_at IS NULL AND key = ANY($1)", keys)
	return err
}

// Inbox returns the last notifications of someone with these accounts, the
// newest first.
func (s *Store) Inbox(ctx context.Context, accounts []string, admin bool) ([]media.InboxItem, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, key, account, kind, heading, text, title, at, settled_at,
			id > coalesce((SELECT max(id) FROM inbox_seen WHERE account = ANY($1)), 0)
		FROM inbox WHERE (account <> '' AND account = ANY($1)) OR (account = '' AND $2)
		ORDER BY id DESC LIMIT $3`, accounts, admin, inboxLimit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (media.InboxItem, error) {
		var i media.InboxItem
		var settled *time.Time
		err := row.Scan(&i.ID, &i.Key, &i.Account, &i.Kind, &i.Heading, &i.Text, &i.Title, &i.At, &settled, &i.New)
		if settled != nil {
			i.SettledAt = *settled
		}
		return i, err
	})
}

// SeeInbox stores that an account has seen everything up to an ID.
func (s *Store) SeeInbox(ctx context.Context, account string, id int64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO inbox_seen VALUES ($1, $2)
		ON CONFLICT (account) DO UPDATE SET id = greatest(inbox_seen.id, excluded.id)`, account, id)
	return err
}
