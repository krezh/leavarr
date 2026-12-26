package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/krezh/leavarr/internal/media"
)

const unlockTimeout = 5 * time.Second

// RemovalLock is held by the only copy of Leavarr that may remove titles.
type RemovalLock interface {
	// Held returns an error if the lock is lost.
	Held(ctx context.Context) error
	// HoldChanges makes everyone wait who changes a protection, vote, group or
	// link, until the returned function is called.
	HoldChanges(ctx context.Context) (func(), error)
	Release()
}

type lock struct{ conn *pgx.Conn }

func (l *lock) Held(ctx context.Context) error { return l.conn.Ping(ctx) }

func (l *lock) HoldChanges(ctx context.Context) (func(), error) {
	if _, err := l.conn.Exec(ctx, "SELECT pg_advisory_lock($1)", changeLock); err != nil {
		return nil, err
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
		defer cancel()
		if _, err := l.conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", changeLock); err != nil {
			// The lock ends with the connection.
			l.Release()
		}
	}, nil
}

func (l *lock) Release() { _ = l.conn.Close(context.Background()) }

// change runs a change that a removal must see. It waits while a title is
// removed.
func (s *Store) change(ctx context.Context, do func(pgx.Tx) error) error {
	select {
	case s.changing <- struct{}{}:
		defer func() { <-s.changing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared($1)", changeLock); err != nil {
			return err
		}
		return do(tx)
	})
}

// changeRows is change for one statement. It returns how many rows changed.
func (s *Store) changeRows(ctx context.Context, sql string, args ...any) (int64, error) {
	var rows int64
	err := s.change(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, args...)
		rows = tag.RowsAffected()
		return err
	})
	return rows, err
}

// LockRemovals returns nil if another copy of Leavarr has the lock. The lock
// belongs to the connection, so it ends with it.
func (s *Store) LockRemovals(ctx context.Context) (RemovalLock, error) {
	pooled, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	conn := pooled.Hijack()
	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", removalLock).Scan(&locked); err != nil || !locked {
		_ = conn.Close(ctx)
		return nil, err
	}
	return &lock{conn}, nil
}

// Paused reports whether an admin stopped all removals.
func (s *Store) Paused(ctx context.Context) (bool, error) {
	var paused bool
	err := s.pool.QueryRow(ctx, "SELECT paused FROM removal_settings").Scan(&paused)
	return paused, err
}

// SetPaused stops all removals or lets them continue.
func (s *Store) SetPaused(ctx context.Context, paused bool) error {
	_, err := s.pool.Exec(ctx, "UPDATE removal_settings SET paused = $1", paused)
	return err
}

// AddRemoval stores a removal and returns its ID. It replaces earlier tries of
// the same that failed before anything was deleted, and keeps what they did.
func (s *Store) AddRemoval(ctx context.Context, r media.Removal) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		episodes := episodesText(r.Episodes)
		rows, err := tx.Query(ctx, `SELECT id, keys, steps FROM removals
			WHERE error <> '' AND NOT deleted AND rule = $1 AND keys && $2 AND manager = $3 AND episodes = $4 ORDER BY id FOR UPDATE`, r.Rule, r.Keys, r.Manager, episodes)
		if err != nil {
			return err
		}
		var replaced []int64
		var steps, keys, before []string
		var old int64
		if _, err := pgx.ForEachRow(rows, []any{&old, &keys, &before}, func() error {
			if media.Relate(r.Keys, keys) != media.SameTitle {
				return nil
			}
			replaced = append(replaced, old)
			for _, step := range before {
				if !slices.Contains(steps, step) && !slices.Contains(r.Steps, step) {
					steps = append(steps, step)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM removals WHERE id = ANY($1)", replaced); err != nil {
			return err
		}
		r.Steps = append(steps, r.Steps...)
		return tx.QueryRow(ctx, `INSERT INTO removals (keys, name, year, kind, rule, why, size, steps, error, requested_from, in_seerr, deleted, manager, episodes, seen_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING id`,
			r.Keys, r.Name, r.Year, r.Kind, r.Rule, r.Why, r.Size, append([]string{}, r.Steps...), r.Error, r.RequestedFrom, r.InSeerr, r.Deleted, r.Manager, episodes, orNull(r.SeenAt)).Scan(&id)
	})
	return id, err
}

func episodesText(list []media.EpisodeKey) []string {
	texts := []string{}
	for _, e := range list {
		texts = append(texts, fmt.Sprintf("%d/%d", e.Season, e.Episode))
	}
	return texts
}

// Deleted returns every removal that deleted files, and of which it is known
// what they were.
func (s *Store) Deleted(ctx context.Context) ([]media.Removal, error) {
	return s.removals(ctx, "WHERE deleted AND manager IS NOT NULL ORDER BY id")
}

// Removals returns the last removals, the newest first.
func (s *Store) Removals(ctx context.Context, limit int) ([]media.Removal, error) {
	return s.removals(ctx, "ORDER BY id DESC LIMIT $1", limit)
}

// StillInSeerr returns the removals that Seerr still has to forget. Those that
// failed most recently come last, so that they don't keep the others waiting.
func (s *Store) StillInSeerr(ctx context.Context) ([]media.Removal, error) {
	return s.removals(ctx, "WHERE in_seerr ORDER BY seerr_failed_at NULLS FIRST, id")
}

// ForgottenBySeerr stores that a removal is finished, with the last step.
func (s *Store) ForgottenBySeerr(ctx context.Context, id int64, step string) error {
	_, err := s.pool.Exec(ctx, "UPDATE removals SET in_seerr = false, error = '', steps = array_append(steps, $2) WHERE id = $1", id, step)
	return err
}

// FailedInSeerr stores why Seerr didn't forget a removed title.
func (s *Store) FailedInSeerr(ctx context.Context, id int64, problem string) error {
	_, err := s.pool.Exec(ctx, "UPDATE removals SET error = $2, seerr_failed_at = now() WHERE id = $1 AND in_seerr", id, problem)
	return err
}

func (s *Store) removals(ctx context.Context, which string, args ...any) ([]media.Removal, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, keys, name, year, kind, rule, why, size, steps, error, removed_at, requested_from, requested_again, in_seerr, deleted,
		coalesce(manager, ''), episodes, seen_at
		FROM removals `+which, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (media.Removal, error) {
		var r media.Removal
		var again, seen *time.Time
		var episodes []string
		if err := row.Scan(&r.ID, &r.Keys, &r.Name, &r.Year, &r.Kind, &r.Rule, &r.Why, &r.Size, &r.Steps, &r.Error, &r.At, &r.RequestedFrom, &again, &r.InSeerr, &r.Deleted,
			&r.Manager, &episodes, &seen); err != nil {
			return r, err
		}
		if again != nil {
			r.RequestedAgain = *again
		}
		if seen != nil {
			r.SeenAt = *seen
		}
		for _, text := range episodes {
			var e media.EpisodeKey
			if _, err := fmt.Sscanf(text, "%d/%d", &e.Season, &e.Episode); err != nil {
				return r, fmt.Errorf("the episodes of removal %d: %w", r.ID, err)
			}
			r.Episodes = append(r.Episodes, e)
		}
		return r, nil
	})
}

// Finished returns when each rule did everything it does to a title, by the name
// of the rule. Seerr doesn't count, since that is tried on its own.
func (s *Store) Finished(ctx context.Context) (map[string][]media.Finished, error) {
	rows, err := s.pool.Query(ctx, `SELECT rule, keys, coalesce(manager, ''), removed_at FROM removals
		WHERE error = '' OR in_seerr ORDER BY id`)
	if err != nil {
		return nil, err
	}
	finished := map[string][]media.Finished{}
	var rule string
	var done media.Finished
	_, err = pgx.ForEachRow(rows, []any{&rule, &done.Keys, &done.Manager, &done.At}, func() error {
		finished[rule] = append(finished[rule], done)
		done.Keys = nil
		return nil
	})
	return finished, err
}

// RemovalTotal is what a rule has removed so far.
type RemovalTotal struct {
	Rule  string
	Count int64
	Size  int64
}

// RemovalTotals adds up the removals that deleted something, also if a later
// step failed.
func (s *Store) RemovalTotals(ctx context.Context) ([]RemovalTotal, error) {
	rows, err := s.pool.Query(ctx, `SELECT rule, count(*), sum(size)::bigint FROM removals
		WHERE deleted
		GROUP BY rule ORDER BY rule`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[RemovalTotal])
}

// SetRequestedAgain remembers that a removed title was requested again.
func (s *Store) SetRequestedAgain(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE removals SET requested_again = now(), in_seerr = false WHERE id = $1", id)
	return err
}

// Collected returns what Leavarr put in collections.
func (s *Store) Collected(ctx context.Context) ([]media.Owned, error) {
	rows, err := s.pool.Query(ctx, "SELECT server, collection, item, collection_id, keys FROM collected ORDER BY server, collection, item")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[media.Owned])
}

// AddCollected remembers what Leavarr puts in a collection.
func (s *Store) AddCollected(ctx context.Context, c media.Owned) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO collected (server, collection, item, collection_id, keys) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (server, collection, item) DO UPDATE SET collection_id = excluded.collection_id, keys = excluded.keys`,
		c.Server, c.Collection, c.Item, c.In, append([]string{}, c.Keys...))
	return err
}

// RemoveCollected forgets what Leavarr took out of a collection.
func (s *Store) RemoveCollected(ctx context.Context, c media.Collected) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM collected WHERE server = $1 AND collection = $2 AND item = $3", c.Server, c.Collection, c.Item)
	return err
}
