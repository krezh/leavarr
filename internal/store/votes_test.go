package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

func TestVotes(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	expect := func(want string) {
		t.Helper()
		list, err := s.Votes(ctx)
		got := []string{}
		for _, v := range list {
			got = append(got, fmt.Sprint(v.Keys, v.Account, " ", v.By))
			if time.Since(v.At).Abs() > time.Minute {
				t.Errorf("voted at %v", v.At)
			}
		}
		if err != nil || strings.Join(got, ", ") != want {
			t.Errorf("votes = %v, %v, want %s", got, err, want)
		}
	}
	for _, v := range []media.Vote{
		{Keys: []string{"a", "b"}, Account: "plex:1", By: "Alex"},
		{Keys: []string{"b", "c"}, Account: "plex:1", By: "Alex"},
		{Keys: []string{"b"}, Account: "sso:a", By: "Alex"},
		{Keys: []string{"b"}, Account: "", By: "Admin"},
		{Keys: []string{"d"}, Account: "plex:1", By: "Alex"},
	} {
		if err := s.AddVote(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	expect("[b c]plex:1 Alex, [b]sso:a Alex, [b] Admin, [d]plex:1 Alex")
	if err := s.RemoveVotes(ctx, []string{"b", "x"}, []string{"plex:1", "sso:a"}); err != nil {
		t.Fatal(err)
	}
	expect("[b] Admin, [d]plex:1 Alex")

	// A media server gave the item's ID to another movie.
	first, second := []string{"item/plex/main/1", "movie/tmdb/1"}, []string{"item/plex/main/1", "movie/tmdb/2"}
	for _, keys := range [][]string{first, second} {
		if err := s.AddVote(ctx, media.Vote{Keys: keys, Account: "sso:b", By: "Kim"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveVotes(ctx, second, []string{"sso:b"}); err != nil {
		t.Fatal(err)
	}
	expect("[b] Admin, [d]plex:1 Alex, [item/plex/main/1 movie/tmdb/1]sso:b Kim")
}
