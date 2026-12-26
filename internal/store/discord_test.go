package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/krezh/leavarr/internal/media"
)

func TestDiscordUsers(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expect := func(want string) {
		t.Helper()
		users, err := s.DiscordUsers(ctx)
		check(err)
		if got := fmt.Sprint(users); got != want {
			t.Errorf("users = %s, want %s", got, want)
		}
	}
	expect("[]")
	check(s.SaveDiscordUser(ctx, []string{"plex:1", "sso:1"}, media.DiscordUser{ID: "1", Account: "plex:1", Name: "alex"}))
	check(s.SaveDiscordUser(ctx, []string{"plex:2"}, media.DiscordUser{ID: "2", Account: "plex:2", Name: "sam", Refused: true}))
	expect("[{1 plex:1 alex false} {2 plex:2 sam true}]")
	check(s.RefuseDiscordUser(ctx, "1", true))
	check(s.RefuseDiscordUser(ctx, "2", false))
	expect("[{1 plex:1 alex true} {2 plex:2 sam false}]")

	// Another Discord account replaces the first, also from another sign-in.
	check(s.SaveDiscordUser(ctx, []string{"plex:1", "sso:1"}, media.DiscordUser{ID: "3", Account: "sso:1", Name: "alex2"}))
	expect("[{2 plex:2 sam false} {3 sso:1 alex2 false}]")
	// A Discord account belongs to who connected it last.
	check(s.SaveDiscordUser(ctx, []string{"plex:2"}, media.DiscordUser{ID: "3", Account: "plex:2", Name: "alex2"}))
	expect("[{3 plex:2 alex2 false}]")
	check(s.DeleteDiscordUser(ctx, "3"))
	expect("[]")
}
