package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Group is a group of people. Everyone in it has its permissions.
type Group struct {
	Name        string
	Permissions []string
	// Members has the accounts of everyone in the group.
	Members []string
}

// Groups returns all groups.
func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, permissions, ARRAY(SELECT key FROM members WHERE group_name = name ORDER BY key)
		FROM groups ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Group])
}

// CreateGroup adds an empty group. It returns false if there is one with this
// name, also if only the case differs.
func (s *Store) CreateGroup(ctx context.Context, name string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "INSERT INTO groups (name) VALUES ($1) ON CONFLICT DO NOTHING", name)
	return tag.RowsAffected() > 0, err
}

// SetGroupPermissions replaces the permissions of a group. It returns false if
// there is no such group.
func (s *Store) SetGroupPermissions(ctx context.Context, name string, permissions []string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE groups SET permissions = $2 WHERE name = $1", name, permissions)
	return tag.RowsAffected() > 0, err
}

// DeleteGroup removes a group. It returns false if there is no such group.
func (s *Store) DeleteGroup(ctx context.Context, name string) (bool, error) {
	rows, err := s.changeRows(ctx, "DELETE FROM groups WHERE name = $1", name)
	return rows > 0, err
}

// Permissions returns the permissions that accounts have without a group.
func (s *Store) Permissions(ctx context.Context) (map[string][]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT key, permissions FROM permissions")
	if err != nil {
		return nil, err
	}
	all := map[string][]string{}
	var key string
	var list []string
	_, err = pgx.ForEachRow(rows, []any{&key, &list}, func() error {
		all[key] = list
		list = nil
		return nil
	})
	return all, err
}

// SetAccess replaces the groups and permissions of a person, who has the
// accounts in keys. Groups that don't exist are left out.
func (s *Store) SetAccess(ctx context.Context, keys, groups, permissions []string) error {
	return s.change(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM members WHERE key = ANY($1)", keys); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM permissions WHERE key = ANY($1)", keys); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO members SELECT name, key FROM groups, unnest($1::text[]) AS key
			WHERE name = ANY($2) ON CONFLICT DO NOTHING`, keys, groups); err != nil {
			return err
		}
		if len(permissions) == 0 {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO permissions SELECT key, $2 FROM unnest($1::text[]) AS key
			ON CONFLICT (key) DO UPDATE SET permissions = excluded.permissions`, keys, permissions)
		return err
	})
}
