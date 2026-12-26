package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// AddDelivery stores a message until every one of these webhooks got it.
func (s *Store) AddDelivery(ctx context.Context, webhooks []string, body []byte) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO deliveries (webhook, body) SELECT unnest($1::text[]), $2::bytea", webhooks, body)
	return err
}

// Deliver sends the oldest message for a webhook that comes after another one,
// and forgets it if that worked. It returns the ID of the message, or 0 if there
// is none. Two copies of Leavarr never send the same one at the same time.
func (s *Store) Deliver(ctx context.Context, webhook string, after int64, send func(body []byte) error) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var body []byte
		err := tx.QueryRow(ctx, "SELECT id, body FROM deliveries WHERE webhook = $1 AND id > $2 ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED", webhook, after).Scan(&id, &body)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := send(body); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM deliveries WHERE id = $1", id)
		return err
	})
	return id, err
}

// DropDeliveries forgets messages that are too old, and those for webhooks that
// aren't in the config any more. It returns how many there were.
func (s *Store) DropDeliveries(ctx context.Context, webhooks []string, before time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, "DELETE FROM deliveries WHERE created_at < $2 OR webhook <> ALL($1)", webhooks, before)
	return tag.RowsAffected(), err
}
