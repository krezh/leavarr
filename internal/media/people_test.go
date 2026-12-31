package media

import (
	"maps"
	"testing"
	"time"
)

func TestRemovedPeople(t *testing.T) {
	first, last := time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 5, 0, 0, 0, 0, time.UTC)
	accounts := []Account{
		{Keys: []string{"tracearr/main:1", "plex:1", "jellyfin:1", "seerr/main:1"}},
		{Keys: []string{"tracearr/main:2", "plex:2", "jellyfin:2"}},
		{Keys: []string{"plex:3"}},
		{Keys: []string{"plex:4"}},
		{Keys: []string{"sso:4"}},
		{Keys: []string{"seerr/main:5"}},
	}
	snapshot := Build(Sources{Links: accounts, Status: []AccountStatus{
		{"tracearr/main:1", last}, {"plex:1", first}, {"jellyfin:1", last},
		{"tracearr/main:2", time.Time{}}, {"plex:2", first}, {"jellyfin:2", time.Time{}},
		// This one is still on another server.
		{"plex:3", first}, {"plex:3", time.Time{}}, {"plex:3", last},
		{"plex:4", first},
	}})
	got := map[string]time.Time{}
	for _, person := range People(accounts, []Account{{Keys: []string{"plex:4", "sso:4"}}}, snapshot.Removed) {
		for _, part := range person.Parts {
			for _, account := range part {
				got[account.Key] = person.Removed
				if want := snapshot.Removed[account.Key]; account.Removed != want {
					t.Errorf("%s was removed %s, want %s", account.Key, account.Removed, want)
				}
			}
		}
	}
	for key, want := range map[string]time.Time{"plex:1": last, "seerr/main:1": last, "plex:2": {}, "plex:3": {}, "plex:4": {}, "sso:4": {}, "seerr/main:5": {}} {
		if at, ok := got[key]; !ok || !at.Equal(want) {
			t.Errorf("the person with %s was removed %s, want %s", key, at, want)
		}
	}
	if want := (map[string]time.Time{"tracearr/main:1": last, "plex:1": first, "jellyfin:1": last, "plex:2": first, "plex:4": first}); !maps.Equal(snapshot.Removed, want) {
		t.Errorf("removed = %v, want %v", snapshot.Removed, want)
	}
}

func TestLinked(t *testing.T) {
	now := time.Now()
	loaded := Build(Sources{
		Library:  []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, Title: "Movie", IDs: IDs{TMDB: 1}}},
		Requests: []Request{{Kind: Movie, IDs: IDs{TMDB: 1}, By: Account{Keys: []string{"seerr/main:3"}, Name: "Alex"}}},
		Plays: []Play{
			{Server: "plex/main", ItemID: "1", Kind: Movie, By: Account{Keys: []string{"tracearr/main:1"}, Name: "alex"}, At: now},
			{Server: "plex/main", ItemID: "1", Kind: Movie, By: Account{Name: "guest"}, At: now},
		},
	})
	same := func(s *Snapshot) bool {
		requester := s.Titles[0].Requests[0].By
		for _, play := range s.Titles[0].Plays {
			if play.By == requester {
				return true
			}
		}
		return false
	}
	if same(loaded) {
		t.Error("equal names were linked")
	}
	linked := loaded.Linked([]Account{{Keys: []string{"tracearr/main:1", "seerr/main:3"}}})
	if !same(linked) {
		t.Errorf("not linked: %+v", linked.Titles[0])
	}
	if same(loaded) || same(loaded.Linked(nil)) {
		t.Error("linking changed the loaded snapshot")
	}
	if plays := linked.Titles[0].Plays; len(plays) != 2 || plays[0].By != (Person{Name: "guest"}) {
		t.Errorf("plays = %+v", plays)
	}
}
