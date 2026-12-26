package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/krezh/leavarr/internal/media"
)

// DiscordUsers returns every Discord account that someone connected.
func (s *Store) DiscordUsers(ctx context.Context) ([]media.DiscordUser, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, account, name, refused FROM discord_users ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[media.DiscordUser])
}

// SaveDiscordUser stores a Discord account. It replaces the one that the person
// with these accounts had, and nobody else keeps it.
func (s *Store) SaveDiscordUser(ctx context.Context, accounts []string, user media.DiscordUser) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM discord_users WHERE id = $1 OR account = ANY($2)", user.ID, accounts); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO discord_users (id, account, name, refused) VALUES ($1, $2, $3, $4)", user.ID, user.Account, user.Name, user.Refused)
		return err
	})
}

// RefuseDiscordUser stores whether Discord lets Leavarr message someone.
func (s *Store) RefuseDiscordUser(ctx context.Context, id string, refused bool) error {
	_, err := s.pool.Exec(ctx, "UPDATE discord_users SET refused = $2 WHERE id = $1", id, refused)
	return err
}

// DeleteDiscordUser removes a Discord account.
func (s *Store) DeleteDiscordUser(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM discord_users WHERE id = $1", id)
	return err
}
