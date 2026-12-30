package store

import (
	"bytes"
	"context"
	"reflect"
	"testing"
	"time"
)

func TestSignIn(t *testing.T) {
	ctx := context.Background()
	connect := open(t)
	s := connect()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	later, earlier := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)

	id, err := s.ClientID(ctx)
	check(err)
	if again, err := connect().ClientID(ctx); len(id) != 36 || again != id || err != nil {
		t.Errorf("client ID = %q, then %q, %v", id, again, err)
	}

	check(s.StartSignIn(ctx, []byte("a"), []byte("data"), later))
	check(s.StartSignIn(ctx, []byte("old"), []byte("data"), earlier))
	if data, ok, err := s.TakeSignIn(ctx, []byte("a")); string(data) != "data" || !ok || err != nil {
		t.Errorf("sign-in = %q, %t, %v", data, ok, err)
	}
	for _, hash := range []string{"a", "old", "nope"} {
		if _, ok, err := s.TakeSignIn(ctx, []byte(hash)); ok || err != nil {
			t.Errorf("sign-in %q: %t, %v", hash, ok, err)
		}
	}

	user := User{Account: "plex:42", Name: "Alex", Admin: true, Libraries: []string{"plex/main/1"}}
	check(s.SaveSession(ctx, []byte("a"), Session{User: user, RenewAt: earlier, PlexID: "id", PlexKey: []byte("key"), Policy: "p"}, later))
	check(s.SaveSession(ctx, []byte("old"), Session{User: user}, earlier))
	same := func(got Session, want User, renew time.Time) bool {
		return reflect.DeepEqual(got.User, want) && got.RenewAt.Sub(renew).Abs() < time.Millisecond && got.PlexID == "id" && got.Policy == "p" && bytes.Equal(got.PlexKey, []byte("key"))
	}
	if got, ok, err := s.Session(ctx, []byte("a")); !same(got, user, earlier) || !ok || err != nil {
		t.Errorf("session = %+v, %t, %v", got, ok, err)
	}
	user.Admin, user.Libraries = false, []string{}
	check(s.RenewSession(ctx, []byte("a"), user, later, later))
	check(s.RenewSession(ctx, []byte("a"), user, later, time.Time{}))
	check(s.SaveSession(ctx, []byte("ends"), Session{User: user}, time.Now().Add(100*time.Millisecond)))
	check(s.RenewSession(ctx, []byte("ends"), user, later, time.Time{}))
	time.Sleep(200 * time.Millisecond)
	if _, ok, err := s.Session(ctx, []byte("ends")); ok || err != nil {
		t.Errorf("a renewed session lasts longer: %v", err)
	}
	check(s.RenewSession(ctx, []byte("nope"), user, later, later))
	if _, ok, err := s.Session(ctx, []byte("nope")); ok || err != nil {
		t.Errorf("renewing made a session: %v", err)
	}
	if _, ok, err := s.Session(ctx, []byte("old")); ok || err != nil {
		t.Errorf("an expired session works: %v", err)
	}
	if got, ok, err := s.DeleteSession(ctx, []byte("a")); !same(got, user, later) || !ok || err != nil {
		t.Errorf("deleted %+v, %t, %v", got, ok, err)
	}
	if _, ok, err := s.DeleteSession(ctx, []byte("a")); ok || err != nil {
		t.Errorf("deleted twice: %v", err)
	}
	if _, ok, err := s.Session(ctx, []byte("a")); ok || err != nil {
		t.Errorf("a deleted session works: %v", err)
	}
}
