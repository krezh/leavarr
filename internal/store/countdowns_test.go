package store

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

func TestCountdowns(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	now := time.Now().Truncate(time.Second)
	for _, want := range []map[media.RuleKey]time.Time{
		{{Rule: "Movies", Key: "a"}: now, {Rule: "Movies", Key: "b"}: now, {Rule: "Series", Key: "a"}: now.Add(-time.Hour)},
		{{Rule: "Movies", Key: "b"}: now.Add(time.Hour)},
		{},
	} {
		if err := s.SaveCountdowns(ctx, want); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Countdowns(ctx); err != nil || !maps.EqualFunc(got, want, time.Time.Equal) {
			t.Errorf("countdowns = %v, %v, want %v", got, err, want)
		}
	}
}
