package store

import (
	"context"
	"testing"

	"github.com/krezh/leavarr/internal/media"
)

func TestInbox(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	list := func(admin bool, accounts ...string) (text string) {
		t.Helper()
		items, err := s.Inbox(ctx, accounts, admin)
		check(err)
		for _, i := range items {
			text += i.Heading
			if i.New {
				text += "*"
			}
			if !i.SettledAt.IsZero() {
				text += "!"
			}
			text += " "
		}
		return text
	}
	expect := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("inbox = %q, want %q", got, want)
		}
	}
	check(s.AddInbox(ctx, []media.InboxItem{
		{Key: "x", Account: "plex:1", Kind: "leaving", Heading: "A", Text: "text", Title: "k"},
		{Key: "y", Account: "plex:2", Heading: "B"},
		{Key: "z", Heading: "C"},
	}))
	expect(list(false, "plex:1", "seerr:1"), "A* ")
	expect(list(true, "plex:1"), "C* A* ")
	// Without sign-in there is no account, which must not match a stranger.
	expect(list(false, ""), "")
	expect(list(true, ""), "C* ")

	items, err := s.Inbox(ctx, []string{"plex:1"}, true)
	check(err)
	if i := items[1]; i.Key != "x" || i.Kind != "leaving" || i.Text != "text" || i.Title != "k" || i.At.IsZero() {
		t.Errorf("item = %+v", i)
	}
	// Seen with one account counts for all of that person's.
	check(s.SeeInbox(ctx, "seerr:1", items[1].ID))
	check(s.SeeInbox(ctx, "seerr:1", 0))
	expect(list(true, "plex:1", "seerr:1"), "C* A ")
	expect(list(false, "plex:2"), "B* ")
	check(s.SettleInbox(ctx, []string{"z", "nothing"}))
	expect(list(true, "plex:2"), "C*! B* ")

	_, err = s.pool.Exec(ctx, "UPDATE inbox SET at = now() - interval '91 days' WHERE key = 'y'")
	check(err)
	check(s.AddInbox(ctx, []media.InboxItem{{Key: "new", Account: "plex:2", Heading: "D"}}))
	expect(list(false, "plex:2"), "D* ")
}
