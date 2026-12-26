package store

import (
	"context"
	"slices"
	"testing"
)

func TestNotices(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	claim := func(channel string, keys, want []string) {
		t.Helper()
		got, err := s.ClaimNotices(ctx, channel, keys)
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("claimed %v, %v, want %v", got, err, want)
		}
	}
	forget := func(channel string, keys ...string) {
		t.Helper()
		if err := s.ForgetNotices(ctx, channel, keys); err != nil {
			t.Error(err)
		}
	}
	claim("a", []string{"1", "2"}, []string{"1", "2"})
	claim("a", []string{"1", "2", "3"}, []string{"3"})
	claim("b", []string{"1"}, []string{"1"})
	forget("a", "1")
	claim("b", []string{"1"}, nil)
	claim("a", []string{"1"}, []string{"1"})
	forget("", "1")
	claim("a", []string{"1", "2"}, []string{"1"})
	claim("b", []string{"1"}, []string{"1"})
}
