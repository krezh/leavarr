package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAPIKeys(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	if ok, err := s.CreateAPIKey(ctx, "Dashboard", []byte("one")); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := s.CreateAPIKey(ctx, "dashboard", []byte("two")); err != nil || ok {
		t.Errorf("same name: %t, %v", ok, err)
	}
	keys, err := s.APIKeys(ctx)
	if err != nil || len(keys) != 1 || keys[0].Name != "Dashboard" || !keys[0].UsedAt.IsZero() {
		t.Fatalf("keys = %+v, %v", keys, err)
	}
	if ok, err := s.UseAPIKey(ctx, []byte("two")); err != nil || ok {
		t.Errorf("unknown key: %t, %v", ok, err)
	}
	if ok, err := s.UseAPIKey(ctx, []byte("one")); err != nil || !ok {
		t.Errorf("known key: %t, %v", ok, err)
	}
	if keys, _ := s.APIKeys(ctx); time.Since(keys[0].UsedAt) > time.Minute {
		t.Errorf("used at %s", keys[0].UsedAt)
	}
	if ok, err := s.DeleteAPIKey(ctx, keys[0].ID); err != nil || !ok {
		t.Errorf("delete: %t, %v", ok, err)
	}
	if ok, _ := s.DeleteAPIKey(ctx, keys[0].ID); ok {
		t.Error("deleted twice")
	}
	if ok, _ := s.UseAPIKey(ctx, []byte("one")); ok {
		t.Error("a deleted key works")
	}
}

func TestDeliveries(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(s.AddDelivery(ctx, []string{"a", "b"}, []byte("first")))
	check(s.AddDelivery(ctx, []string{"a"}, []byte("second")))
	var got string
	keep := errors.New("down")
	send := func(answer error) func([]byte) error {
		return func(body []byte) error { got = string(body); return answer }
	}
	first, err := s.Deliver(ctx, "a", 0, send(keep))
	if first == 0 || !errors.Is(err, keep) || got != "first" {
		t.Fatal(first, err, got)
	}
	// While one copy sends a message, another one skips it.
	_, err = s.Deliver(ctx, "a", 0, func([]byte) error {
		_, err := s.Deliver(ctx, "a", 0, send(keep))
		if got != "second" {
			t.Errorf("got %s", got)
		}
		return err
	})
	if !errors.Is(err, keep) {
		t.Error(err)
	}
	if id, err := s.Deliver(ctx, "a", first, send(nil)); id <= first || err != nil || got != "second" {
		t.Error(id, err, got)
	}
	if id, err := s.Deliver(ctx, "a", first, send(nil)); id != 0 || err != nil {
		t.Error(id, err)
	}
	if count, err := s.DropDeliveries(ctx, []string{"a"}, time.Now().Add(-time.Hour)); err != nil || count != 1 {
		t.Error(count, err)
	}
	if count, err := s.DropDeliveries(ctx, []string{"a"}, time.Now().Add(time.Hour)); err != nil || count != 1 {
		t.Error(count, err)
	}
}
