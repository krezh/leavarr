package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

func TestProtections(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	two := 2
	later := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	whole := media.Protection{Keys: []string{"a", "b"}, Name: "Movie", Account: "plex:42", By: "Alex", Duration: "forever", State: media.Pending}
	part := media.Protection{Keys: []string{"c"}, Name: "Show", Season: &two, Episode: &two, Until: later, Account: "plex:42", By: "Alex", Duration: "30d", State: media.Approved}
	ended := part
	ended.Until = time.Now().Add(-time.Hour)
	for _, p := range []media.Protection{whole, ended, part} {
		if _, err := s.AddProtection(ctx, p, nil); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.Protections(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("protections = %+v, %v", list, err)
	}
	whole.ID, part.ID = list[0].ID, list[1].ID
	if !list[1].Until.Equal(later) {
		t.Errorf("until = %v, want %v", list[1].Until, later)
	}
	list[1].Until = later
	if want := []media.Protection{whole, part}; !reflect.DeepEqual(list, want) {
		t.Errorf("protections = %+v, want %+v", list, want)
	}
	whole.State, whole.DecidedBy, whole.Reason, whole.Until = media.Denied, "Kim", "No space", later
	for _, want := range []bool{true, false} {
		if found, err := s.DecideProtection(ctx, whole); err != nil || found != want {
			t.Errorf("decided = %v, %v, want %v", found, err, want)
		}
	}
	if found, err := s.DecideProtection(ctx, part); err != nil || found {
		t.Errorf("decided an approved one: %v, %v", found, err)
	}
	list, err = s.Protections(ctx)
	if err != nil || len(list) != 2 || !list[0].Until.Equal(later) {
		t.Fatalf("after deciding: %+v, %v", list, err)
	}
	list[0].Until = later
	if !reflect.DeepEqual(list[0], whole) {
		t.Errorf("denied = %+v, want %+v", list[0], whole)
	}
	// A denied one stays, so that asking again doesn't work.
	for range 2 {
		if err := s.EndProtection(ctx, whole.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EndProtection(ctx, part.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Protections(ctx); err != nil || len(list) != 1 || list[0].ID != whole.ID || list[0].State != media.Dismissed {
		t.Errorf("after ending both: %+v, %v", list, err)
	}
}

func TestReplaceProtection(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	first := media.Protection{Keys: []string{"a", "b"}, Account: "plex:42", Duration: "30d", State: media.Pending}
	other := first
	other.Account = "plex:9"
	for _, p := range []media.Protection{first, other} {
		if replaced, err := s.AddProtection(ctx, p, nil, p.Account); err != nil || len(replaced) != 0 {
			t.Fatalf("replaced = %+v, %v", replaced, err)
		}
	}
	// The same person can have another account now.
	longer := media.Protection{Keys: []string{"b", "c"}, Account: "sso:a", Duration: "forever", State: media.Pending}
	if replaced, err := s.AddProtection(ctx, longer, nil, "sso:a", "plex:42"); err != nil || len(replaced) != 1 || replaced[0].Account != "plex:42" {
		t.Errorf("replaced = %+v, %v", replaced, err)
	}
	list, err := s.Protections(ctx)
	if err != nil || len(list) != 2 || list[0].Account != "plex:9" || list[1].Duration != "forever" {
		t.Fatalf("protections = %+v, %v", list, err)
	}
	// It is denied, whatever this copy of Leavarr has loaded.
	denied := list[1]
	denied.State = media.Denied
	if found, err := s.DecideProtection(ctx, denied); err != nil || !found {
		t.Fatalf("decided = %v, %v", found, err)
	}
	if _, err := s.AddProtection(ctx, first, nil, "sso:a", "plex:42"); !errors.Is(err, media.ErrDenied) {
		t.Errorf("asking again: %v", err)
	}
	if list, err := s.Protections(ctx); err != nil || len(list) != 2 {
		t.Errorf("after asking again: %+v, %v", list, err)
	}
}

func TestApprovalPreservesCountdown(t *testing.T) {
	for _, state := range []media.ProtectionState{media.Approved, media.Pending} {
		t.Run(string(state), func(t *testing.T) {
			ctx, s := t.Context(), open(t)()
			season, episode := 1, 2
			p := media.Protection{Keys: []string{"series/tvdb/200"}, State: state, Season: &season, Episode: &episode}
			key := media.RuleKey{Rule: "Series", Key: "managed/sonarr/main/5/200/kept/s1e2"}
			since := time.Now().Truncate(time.Second)
			if _, err := s.AddProtection(ctx, p, map[media.RuleKey]time.Time{key: since}); err != nil {
				t.Fatal(err)
			}
			list, err := s.Protections(ctx)
			if err != nil || len(list) != 1 {
				t.Fatal(list, err)
			}
			p = list[0]
			if state == media.Pending {
				counts, err := s.Countdowns(ctx)
				if err != nil || !counts[key].IsZero() {
					t.Fatal(counts, err)
				}
				p.State = media.Approved
				if found, err := s.DecideProtection(ctx, p); err != nil || !found {
					t.Fatal(found, err)
				}
			}
			if err := s.EndProtection(ctx, p.ID); err != nil {
				t.Fatal(err)
			}
			counts, err := s.Countdowns(ctx)
			if err != nil || !counts[key].Equal(since) {
				t.Fatal(counts, err)
			}
		})
	}
}
