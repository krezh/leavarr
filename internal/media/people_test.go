package media

import (
	"testing"
	"time"
)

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
