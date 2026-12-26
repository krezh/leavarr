package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/krezh/leavarr/internal/media"
)

// Votes returns all votes to remove a title, the oldest first.
func (s *Store) Votes(ctx context.Context) ([]media.Vote, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, keys, account, by_name, created_at FROM votes ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (media.Vote, error) {
		var v media.Vote
		err := row.Scan(&v.ID, &v.Keys, &v.Account, &v.By, &v.At)
		return v, err
	})
}

// AddVote stores a vote. It replaces an earlier one of the account for the
// title, which could be for a copy that is gone.
func (s *Store) AddVote(ctx context.Context, v media.Vote) error {
	return s.change(ctx, func(tx pgx.Tx) error {
		if err := removeVotes(ctx, tx, v.Keys, []string{v.Account}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO votes (keys, account, by_name) VALUES ($1, $2, $3)", v.Keys, v.Account, v.By)
		return err
	})
}

// ClearVotes removes the votes with these IDs.
func (s *Store) ClearVotes(ctx context.Context, ids []int64) error {
	_, err := s.changeRows(ctx, "DELETE FROM votes WHERE id = ANY($1)", ids)
	return err
}

// RemoveVotes removes the votes of accounts for the title with these keys.
func (s *Store) RemoveVotes(ctx context.Context, keys, accounts []string) error {
	return s.change(ctx, func(tx pgx.Tx) error { return removeVotes(ctx, tx, keys, accounts) })
}

func removeVotes(ctx context.Context, tx pgx.Tx, keys, accounts []string) error {
	rows, err := tx.Query(ctx, "SELECT id, keys FROM votes WHERE keys && $1 AND account = ANY($2) FOR UPDATE", keys, accounts)
	if err != nil {
		return err
	}
	var ids []int64
	var id int64
	var voted []string
	if _, err := pgx.ForEachRow(rows, []any{&id, &voted}, func() error {
		if media.Relate(keys, voted) == media.SameTitle {
			ids = append(ids, id)
		}
		return nil
	}); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "DELETE FROM votes WHERE id = ANY($1)", ids)
	return err
}
