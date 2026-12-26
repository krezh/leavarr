package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/krezh/leavarr/internal/media"
)

// Protections returns the protections that haven't ended.
func (s *Store) Protections(ctx context.Context) ([]media.Protection, error) {
	return protections(ctx, s.pool, "ORDER BY id")
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func protections(ctx context.Context, from querier, which string, args ...any) ([]media.Protection, error) {
	rows, err := from.Query(ctx, `SELECT id, keys, name, season, episode, until, account, by_name, duration, state, decided_by, reason
		FROM protections
		WHERE (until IS NULL OR until > now()) `+which, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (media.Protection, error) {
		var p media.Protection
		var until *time.Time
		err := row.Scan(&p.ID, &p.Keys, &p.Name, &p.Season, &p.Episode, &until, &p.Account, &p.By, &p.Duration, &p.State, &p.DecidedBy, &p.Reason)
		if until != nil {
			p.Until = *until
		}
		return p, err
	})
}

// AddProtection stores a new protection. It replaces what the same person, who
// has these accounts, requested earlier, and returns that. The title is never
// without both. The error is media.ErrDenied if an admin denied it before.
func (s *Store) AddProtection(ctx context.Context, p media.Protection, markers map[media.RuleKey]time.Time, accounts ...string) (replaced []media.Protection, err error) {
	err = s.change(ctx, func(tx pgx.Tx) error {
		earlier, err := protections(ctx, tx, "AND keys && $1 ORDER BY id FOR UPDATE", p.Keys)
		if err != nil {
			return err
		}
		if replaced, err = p.Replaces(earlier, accounts); err != nil {
			return err
		}
		for _, old := range replaced {
			if err := endProtection(ctx, tx, old.ID); err != nil {
				return err
			}
		}
		err = tx.QueryRow(ctx, `INSERT INTO protections (keys, name, season, episode, until, account, by_name, duration, state)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`, p.Keys, p.Name, p.Season, p.Episode, orNull(p.Until), p.Account, p.By, p.Duration, p.State).Scan(&p.ID)
		if err != nil {
			return err
		}
		suffix := ""
		if p.State == media.Pending {
			suffix = p.PendingSuffix()
		}
		return insertCountdowns(ctx, tx, markers, suffix)
	})
	return replaced, err
}

// DecideProtection approves or denies a protection. It returns false if that
// one isn't waiting for approval any more.
func (s *Store) DecideProtection(ctx context.Context, p media.Protection) (bool, error) {
	var found bool
	err := s.change(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE protections SET state = $2, until = $3, decided_by = $4, reason = $5 WHERE id = $1 AND state = 'pending'",
			p.ID, p.State, orNull(p.Until), p.DecidedBy, p.Reason)
		if err != nil {
			return err
		}
		found = tag.RowsAffected() > 0
		if !found || p.State != media.Approved {
			return nil
		}
		// Approval can end before the next complete load. Record it in the
		// same transaction so the episode still gets its grace period.
		_, err = tx.Exec(ctx, `INSERT INTO countdowns (rule, key, since)
			SELECT rule, left(key, -length($1::text)), since FROM countdowns
			WHERE key LIKE '%/kept/%' AND right(key, length($1::text)) = $1
			ON CONFLICT DO NOTHING`, p.PendingSuffix())
		return err
	})
	return found, err
}

// EndProtection removes a protection. A denied one is only dismissed.
func (s *Store) EndProtection(ctx context.Context, id int64) error {
	return s.change(ctx, func(tx pgx.Tx) error { return endProtection(ctx, tx, id) })
}

func endProtection(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, "DELETE FROM protections WHERE id = $1 AND state NOT IN ('denied', 'dismissed')", id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE protections SET state = 'dismissed' WHERE id = $1 AND state = 'denied'", id)
	return err
}
