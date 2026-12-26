package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestAccounts(t *testing.T) {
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
		signedIn, links, err := s.Accounts(ctx)
		check(err)
		if got := fmt.Sprint(signedIn, links); got != want {
			t.Errorf("accounts = %s, want %s", got, want)
		}
	}
	expect("[] []")
	for i, name := range []string{"Alex", "Alexander"} {
		check(s.SaveSession(ctx, []byte{byte(i)}, Session{User: User{Account: "plex:42", Name: name}}, time.Now().Add(time.Hour)))
		_, _, err := s.DeleteSession(ctx, []byte{byte(i)})
		check(err)
	}
	check(s.Link(ctx, []string{"a", "b"}))
	check(s.Link(ctx, []string{"c", "d"}))
	expect("[{[plex:42] Alexander}] [{[a b] } {[c d] }]")
	check(s.Link(ctx, []string{"a", "b", "c", "d"}))
	check(s.Unlink(ctx, []string{"b", "nope"}))
	expect("[{[plex:42] Alexander}] [{[a c d] }]")
}
