package store

import (
	"context"
	"slices"
	"testing"

	"github.com/krezh/leavarr/internal/media"
)

func TestRemovalTotals(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	if totals, err := s.RemovalTotals(ctx); err != nil || len(totals) != 0 {
		t.Fatal(totals, err)
	}
	for _, r := range []media.Removal{
		{Keys: []string{"a"}, Rule: "Movies", Size: 5, Deleted: true},
		{Keys: []string{"b"}, Rule: "Movies", Size: 7, Deleted: true},
		{Keys: []string{"c"}, Rule: "Movies", Size: 100, Deleted: true, Error: "Delete it from Jellyfin: HTTP 500"},
		{Keys: []string{"c"}, Rule: "Movies", Error: "Delete it from Jellyfin: HTTP 500"},
		{Keys: []string{"d"}, Rule: "Tags", Steps: []string{"Added the tag old in Radarr"}},
		{Keys: []string{"e"}, Rule: "Series", Size: 1 << 40, Deleted: true},
	} {
		if _, err := s.AddRemoval(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	want := []RemovalTotal{{"Movies", 3, 112}, {"Series", 1, 1 << 40}}
	if totals, err := s.RemovalTotals(ctx); err != nil || !slices.Equal(totals, want) {
		t.Errorf("got %v, %v, want %v", totals, err, want)
	}
}
