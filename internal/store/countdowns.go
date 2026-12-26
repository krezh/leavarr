package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/krezh/leavarr/internal/media"
)

// Countdowns returns since when the rules match titles.
func (s *Store) Countdowns(ctx context.Context) (map[media.RuleKey]time.Time, error) {
	rows, err := s.pool.Query(ctx, "SELECT rule, key, since FROM countdowns")
	if err != nil {
		return nil, err
	}
	countdowns := map[media.RuleKey]time.Time{}
	var key media.RuleKey
	var since time.Time
	_, err = pgx.ForEachRow(rows, []any{&key.Rule, &key.Key, &since}, func() error {
		countdowns[key] = since
		return nil
	})
	return countdowns, err
}

// SaveCountdowns replaces the stored countdowns.
func (s *Store) SaveCountdowns(ctx context.Context, countdowns map[media.RuleKey]time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM countdowns"); err != nil {
			return err
		}
		return insertCountdowns(ctx, tx, countdowns, "")
	})
}

func insertCountdowns(ctx context.Context, tx pgx.Tx, countdowns map[media.RuleKey]time.Time, suffix string) error {
	if len(countdowns) == 0 {
		return nil
	}
	var ruleNames, keys []string
	var since []time.Time
	for key, start := range countdowns {
		ruleNames, keys, since = append(ruleNames, key.Rule), append(keys, key.Key+suffix), append(since, start)
	}
	_, err := tx.Exec(ctx, `INSERT INTO countdowns SELECT * FROM unnest($1::text[], $2::text[], $3::timestamptz[])
			ON CONFLICT DO NOTHING`, ruleNames, keys, since)
	return err
}
