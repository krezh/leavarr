package rules_test

import (
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

func TestCountdown(t *testing.T) {
	list, err := parseRules([]byte(settings+"{ field: last_watched, is: empty }"), connections)
	if err != nil {
		t.Fatal(err)
	}
	name := list[0].Name
	now := time.Now().Truncate(time.Second)
	earlier, later := now.AddDate(0, 0, -50), now.AddDate(0, 0, -10)
	var countdowns map[media.RuleKey]time.Time
	// step counts again and returns since when the rule matches.
	step := func(change func(*media.Title)) time.Time {
		t.Helper()
		title := &media.Title{
			Kind:    media.Movie,
			Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}}},
			Managed: []media.ManagedItem{{Manager: "radarr/main", HasFiles: true}},
		}
		if change != nil {
			change(title)
		}
		snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: map[string]bool{"plex/main": true}}
		countdowns = rules.Count(list, snapshot, countdowns, now)
		rules.SetSince(list, snapshot, countdowns, now)
		match, _ := list[0].Check(title, snapshot, now)
		since := title.Since[name]
		if (match.State == rules.Leaving) == match.Leaves.IsZero() || (match.State == rules.Leaving && !match.Leaves.After(since)) {
			t.Errorf("%s leaves at %v, since %v", match.State, match.Leaves, since)
		}
		return since
	}
	protect := func(state media.ProtectionState) func(*media.Title) {
		return func(title *media.Title) { title.Protections = []media.Protection{{State: state}} }
	}
	started := func() {
		step(nil)
		for key := range countdowns {
			countdowns[key] = earlier
		}
	}

	if got := step(nil); !got.Equal(now) {
		t.Errorf("a new match started at %v", got)
	}
	for what, change := range map[string]func(*media.Title){
		"nothing":       nil,
		"added again":   func(title *media.Title) { title.Library[0].ID = "2" },
		"waiting":       protect(media.Pending),
		"denied":        protect(media.Denied),
		"other TMDB ID": func(title *media.Title) { title.Library[0].IDs.TMDB = 6 },
	} {
		started()
		if got := step(change); !got.Equal(earlier) {
			t.Errorf("%s: since %v, want %v", what, got, earlier)
		}
		if got := step(change); !got.Equal(earlier) {
			t.Errorf("%s twice: since %v, want %v", what, got, earlier)
		}
	}
	for what, change := range map[string]func(*media.Title){
		"watched":   func(title *media.Title) { title.Plays = []media.TitlePlay{{Server: "plex/main", At: now}} },
		"protected": protect(media.Approved),
		"left out":  func(title *media.Title) { title.Managed = nil },
	} {
		started()
		if got := step(change); !got.IsZero() || len(countdowns) != 0 {
			t.Errorf("%s: still counting since %v", what, got)
		}
		if got := step(nil); !got.Equal(now) {
			t.Errorf("after %s: since %v, want a new start", what, got)
		}
	}
	countdowns = nil
	if got := step(protect(media.Pending)); !got.IsZero() {
		t.Errorf("started while waiting: %v", got)
	}
	started()
	for key := range countdowns {
		countdowns[key] = later
		break
	}
	if got := step(nil); !got.Equal(later) {
		t.Errorf("two starts: since %v, want the latest", got)
	}
	started()
	list[0].Name = "Renamed"
	name = "Renamed"
	if got := step(nil); !got.Equal(now) {
		t.Errorf("another rule: since %v, want a new start", got)
	}
}
