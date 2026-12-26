package store

import (
	"context"
	"fmt"
	"testing"
)

func TestGroups(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	expect := func(want string) {
		t.Helper()
		groups, err := s.Groups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		permissions, err := s.Permissions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(groups, permissions); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	changed := func(want bool) func(bool, error) {
		return func(got bool, err error) {
			t.Helper()
			if got != want || err != nil {
				t.Errorf("changed = %t, %v, want %t", got, err, want)
			}
		}
	}
	access := func(keys, groups, permissions []string) {
		t.Helper()
		if err := s.SetAccess(ctx, keys, groups, permissions); err != nil {
			t.Fatal(err)
		}
	}

	expect("[] map[]")
	changed(true)(s.CreateGroup(ctx, "friends"))
	changed(true)(s.CreateGroup(ctx, "Family"))
	changed(false)(s.CreateGroup(ctx, "family"))
	changed(true)(s.SetGroupPermissions(ctx, "Family", []string{"a", "b"}))
	changed(false)(s.SetGroupPermissions(ctx, "nope", []string{"a"}))
	expect("[{Family [a b] []} {friends [] []}] map[]")

	access([]string{"plex:1", "sso:1"}, []string{"Family", "friends", "nope"}, []string{"a"})
	access([]string{"plex:2"}, []string{"Family"}, nil)
	expect("[{Family [a b] [plex:1 plex:2 sso:1]} {friends [] [plex:1 sso:1]}] map[plex:1:[a] sso:1:[a]]")
	access([]string{"plex:1", "sso:1"}, []string{"friends"}, nil)
	expect("[{Family [a b] [plex:2]} {friends [] [plex:1 sso:1]}] map[]")

	changed(true)(s.DeleteGroup(ctx, "friends"))
	changed(false)(s.DeleteGroup(ctx, "friends"))
	expect("[{Family [a b] [plex:2]}] map[]")
}
