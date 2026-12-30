package rules_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

func partRule(t *testing.T, kind, when string) []rules.Rule {
	t.Helper()
	list, err := parseRules([]byte(strings.NewReplacer("movies", kind, "radarr", "sonarr").Replace(settings)+when), connections)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

type partBench struct {
	*testing.T
	list     []rules.Rule
	title    *media.Title
	snapshot *media.Snapshot
	now      time.Time
}

// newPartBench has a series with specials and three seasons of two episodes,
// each with a file of its own of 10 bytes.
func newPartBench(t *testing.T, kind, when string) *partBench {
	now := time.Now().Truncate(time.Second)
	item := media.ManagedItem{Manager: "sonarr/main", HasFiles: true, Size: 70, Known: map[media.EpisodeKey]bool{}, Files: map[media.EpisodeKey]media.EpisodeFile{}, Episodes: map[media.EpisodeKey]bool{}}
	add := func(season, episode, id int) {
		key := media.EpisodeKey{Season: season, Episode: episode}
		item.Known[key], item.Episodes[key] = true, true
		item.Files[key] = media.EpisodeFile{ID: id, EpisodeID: 100 + id, Size: 10, Added: now.AddDate(0, 0, id-100)}
	}
	add(0, 1, 1)
	for season := 1; season <= 3; season++ {
		add(season, 1, season*2)
		add(season, 2, season*2+1)
	}
	title := &media.Title{
		Kind:    media.Series,
		Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Series, IDs: media.IDs{TVDB: 5}, Libraries: []string{"Shows"}, Episodes: listed(item.Known)}},
		Managed: []media.ManagedItem{item},
	}
	return &partBench{t, partRule(t, kind, when), title, &media.Snapshot{Titles: []*media.Title{title}, Covered: map[string]bool{"plex/main": true}}, now}
}

func (b *partBench) watch(season, episode, days int) {
	b.title.Plays = append(b.title.Plays, media.TitlePlay{
		Server: "plex/main", Episode: media.EpisodeKey{Season: season, Episode: episode}, At: b.now.AddDate(0, 0, -days), Watched: true, By: media.Person{ID: "a", Name: "Alex"},
		EpisodeID: fmt.Sprint(media.EpisodeKey{Season: season, Episode: episode}),
	})
}

func (b *partBench) check(states string, what, rest string, size int64) rules.Match {
	b.Helper()
	match, _ := b.list[0].Check(b.title, b.snapshot, b.now)
	var got []string
	for _, part := range match.Parts {
		got = append(got, map[rules.State]string{rules.Leaving: "-", rules.LeftOut: "o", rules.Stays: "+"}[part.State])
	}
	if text := strings.Join(got, ""); text != states || match.What != what || match.Rest != rest || match.Size != size {
		b.Errorf("%s: %q, rest %q, %d bytes, want %s: %q, rest %q, %d bytes\n%+v", text, match.What, match.Rest, match.Size, states, what, rest, size, match.Parts)
	}
	return match
}

func (b *partBench) due(ago map[string]int) (rules.Match, *rules.Plan) {
	countdowns := rules.Count(b.list, b.snapshot, nil, b.now)
	for key := range countdowns {
		for suffix, days := range ago {
			if strings.HasSuffix(key.Key, suffix) {
				countdowns[key] = b.now.AddDate(0, 0, -days)
			}
		}
	}
	rules.SetSince(b.list, b.snapshot, countdowns, b.now)
	return b.list[0].Due(b.title, b.snapshot, b.now)
}

func number(n int) *int { return &n }

func TestSeasons(t *testing.T) {
	b := newPartBench(t, "seasons", "{ field: newer_seasons, is: more_than, value: 0 }")
	match := b.check("--+", "Seasons 1 and 2", "season 3", 40)
	if match.Unit != "season" || match.Count != 2 || match.Why != "Seasons 1 and 2 leave" || match.Detail != "Season 3 stays" || match.Parts[2].Why != "The newest season" || !slices.Equal(match.Ways, []int{2}) {
		t.Errorf("match = %+v", match)
	}

	// A season without files isn't newer.
	for episode := range b.title.Managed[0].Files {
		if episode.Season == 3 {
			delete(b.title.Managed[0].Files, episode)
		}
	}
	b.check("-+", "Season 1", "season 2", 20)
	b.title.Managed[0].Files = nil
	b.check("", "", "", 70)

	b = newPartBench(t, "seasons", "{ not: { field: last_watched, is: newer_than, value: 30d } }")
	b.watch(1, 1, 200)
	b.watch(2, 2, 3)
	match = b.check("-+-", "Seasons 1 and 3", "season 2", 40)
	if match.Parts[1].Why != "Last watched 3 days ago" {
		t.Errorf("why = %q", match.Parts[1].Why)
	}
	// A view of an episode that Sonarr doesn't know could be of any season.
	b.watch(9, 9, 1)
	b.check("o+o", "Seasons 1 and 3", "", 70)
}

func TestEpisodes(t *testing.T) {
	b := newPartBench(t, "episodes", "{ field: newer_episodes, is: more_than, value: 2 }")
	match := b.check("---+++", "3 episodes", "3 episodes", 30)
	if match.Detail != "The newest 3 episodes stay" || match.Parts[5].Why != "The newest episode" || match.Parts[3].Why != "Only 2 newer episodes" {
		t.Errorf("match = %+v", match)
	}
	// An episode that shares its file with one that stays can't leave.
	files := b.title.Managed[0].Files
	files[media.EpisodeKey{Season: 2, Episode: 1}] = files[media.EpisodeKey{Season: 2, Episode: 2}]
	match = b.check("--o+++", "2 episodes", "4 episodes", 20)
	if match.Parts[2].Reason != "In one file with an episode that stays" {
		t.Errorf("reason = %q", match.Parts[2].Reason)
	}
}

func TestWatchedParts(t *testing.T) {
	b := newPartBench(t, "seasons", "{ field: watched_every_episode, is: contains_any, other: requested_by }")
	b.title.Requests = []media.TitleRequest{{By: media.Person{ID: "a", Name: "Alex"}}}
	b.watch(1, 1, 5)
	b.watch(1, 2, 5)
	b.watch(2, 1, 5)
	match := b.check("-++", "Season 1", "seasons 2 and 3", 20)
	if match.Parts[1].Why != "Alex has watched 1 of 2 episodes" || match.Parts[2].Why != "Alex has watched none of 2 episodes" {
		t.Errorf("parts = %+v", match.Parts)
	}
	// A view that fits nowhere could be of the episode that is missing.
	b.watch(0, 9, 1)
	b.check("-o+", "Season 1", "seasons 2 and 3", 20)
}

func TestProtectedParts(t *testing.T) {
	b := newPartBench(t, "seasons", "{ field: newer_seasons, is: more_than, value: 0 }")
	b.title.Protections = []media.Protection{{Season: number(1)}}
	match := b.check("o-+", "Season 2", "seasons 1 and 3", 20)
	if match.Parts[0].Reason != "Protected" {
		t.Errorf("reason = %q", match.Parts[0].Reason)
	}
	b.title.Protections = []media.Protection{{Season: number(1), Episode: number(2)}}
	match = b.check("--+", "Seasons 1 and 2", "season 3", 30)
	if match.Kept != "Season 1 episode 2 is protected and stays" {
		t.Errorf("kept = %q", match.Kept)
	}
	// Specials aren't part of any of the seasons.
	b.title.Protections = []media.Protection{{Season: number(0)}}
	b.check("--+", "Seasons 1 and 2", "season 3", 40)
	b.title.Protections = []media.Protection{{}}
	if match = b.check("oo+", "Seasons 1 and 2", "", 70); match.State != rules.LeftOut || match.Reason != "Protected" {
		t.Errorf("match = %+v", match)
	}
	b.title.Protections = nil
	b.title.Managed[0].Manager = "sonarr/other"
	if match = b.check("", "", "", 0); match.State != rules.LeftOut || !strings.HasPrefix(match.Reason, "Not in Sonarr") {
		t.Errorf("match = %+v", match)
	}
}

func TestDueParts(t *testing.T) {
	b := newPartBench(t, "seasons", "{ field: newer_seasons, is: more_than, value: 0 }")
	if _, plan := b.due(nil); plan != nil {
		t.Errorf("plan = %+v", plan)
	}
	match, plan := b.due(map[string]int{"/s1": 40, "/s2": 10})
	if plan == nil || match.What != "Season 1" || match.Count != 1 || match.Size != 20 || match.Suffix() != "/s1" || plan.Whole {
		t.Fatalf("match = %+v, plan = %+v", match, plan)
	}
	if got := fmt.Sprint(plan.Actions[0].Episodes, plan.Actions[1].Files, len(plan.Actions)); got != "[102 103] [2 3] 2" {
		t.Errorf("actions = %s", got)
	}
	// Season 2 has its own date, and the first one counts for the title.
	full, _ := b.list[0].Check(b.title, b.snapshot, b.now)
	if !full.Parts[1].Leaves.After(b.now) || !full.Leaves.Equal(full.Parts[0].Leaves) {
		t.Errorf("match = %+v", full)
	}
	if match, _ = b.due(map[string]int{"/s1": 40, "/s2": 40}); match.Suffix() != "/s1/s2" || match.What != "Seasons 1 and 2" {
		t.Errorf("match = %+v", match)
	}

	// The time starts over once a season stopped to match.
	countdowns := rules.Count(b.list, b.snapshot, nil, b.now.AddDate(0, 0, -20))
	b.title.Protections = []media.Protection{{Season: number(1)}}
	countdowns = rules.Count(b.list, b.snapshot, countdowns, b.now)
	for key, since := range countdowns {
		if strings.HasSuffix(key.Key, "/s1") || !since.Equal(b.now.AddDate(0, 0, -20)) {
			t.Errorf("%s since %v", key.Key, since)
		}
	}

	// A file with two episodes waits for both.
	b = newPartBench(t, "episodes", "{ field: newer_episodes, is: more_than, value: 2 }")
	files := b.title.Managed[0].Files
	files[media.EpisodeKey{Season: 1, Episode: 1}] = files[media.EpisodeKey{Season: 1, Episode: 2}]
	if match, plan = b.due(map[string]int{"/s1e1": 40}); plan != nil {
		t.Errorf("match = %+v, plan = %+v", match, plan)
	}
	if match, plan = b.due(map[string]int{"/s1e1": 40, "/s1e2": 40}); plan == nil || match.Size != 10 || len(plan.Actions[1].Files) != 1 {
		t.Errorf("match = %+v, plan = %+v", match, plan)
	}
}

func TestPartProblems(t *testing.T) {
	const when = "{ field: newer_seasons, is: more_than, value: 0 }"
	seasons := strings.NewReplacer("movies", "seasons", "radarr", "sonarr").Replace(settings)
	for name, tt := range map[string]struct{ old, replacement, want string }{
		"manager":   {"sonarr/main", "radarr/main", "manager must be one of: sonarr/main"},
		"returning": {"    steps:", "    returning_series: ignore\n    steps:", "returning_series"},
		"unmanaged": {"not_in_manager: skip", "not_in_manager: delete_from_server", "not_in_manager must be"},
		"torrents":  {"still_seeding: ignore", "still_seeding: remove_torrent", "still_seeding must be one of: wait, ignore"},
		"step":      {"[delete]", "[remove_from_seerr]", "the step remove_from_seerr doesn't work in a rule for seasons"},
		"field":     {when, "{ field: added, is: empty }", "added"},
		"other":     {when, "{ field: newer_episodes, is: more_than, value: 0 }", "newer_episodes"},
	} {
		_, err := parseRules([]byte(strings.Replace(seasons+when, tt.old, tt.replacement, 1)), connections)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPartTexts(t *testing.T) {
	for when, want := range map[string]string{
		"{ field: newer_seasons, is: more_than, value: 0 }":                       "other: Not the *newest* season",
		"{ field: newer_seasons, is: more_than, value: 2 }":                       "other: *3* or more newer seasons",
		"{ not: { field: last_watched, is: newer_than, value: 30d } }":            "view: Not watched in the last *30 days*",
		"{ field: watched_every_episode, is: contains_any, other: requested_by }": "view: Every episode watched by *the requester*",
	} {
		if got := overviewText(&partRule(t, "seasons", when)[0])[0]; got != want {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
}

func BenchmarkEpisodes(b *testing.B) {
	list, err := parseRules([]byte(strings.NewReplacer("movies", "episodes", "radarr", "sonarr").Replace(settings)+"{ field: newer_episodes, is: more_than, value: 2 }"), connections)
	if err != nil {
		b.Fatal(err)
	}
	item := media.ManagedItem{Manager: "sonarr/main", HasFiles: true, Files: map[media.EpisodeKey]media.EpisodeFile{}, Known: map[media.EpisodeKey]bool{}}
	title := &media.Title{Kind: media.Series, Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Shows"}}}}
	for i := range 2000 {
		key := media.EpisodeKey{Season: i/100 + 1, Episode: i%100 + 1}
		item.Files[key], item.Known[key] = media.EpisodeFile{ID: i, EpisodeID: i, Size: 1}, true
		title.Plays = append(title.Plays, media.TitlePlay{Server: "plex/main", Episode: key, Watched: true})
	}
	title.Managed = []media.ManagedItem{item}
	snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: map[string]bool{"plex/main": true}}
	for b.Loop() {
		list[0].Check(title, snapshot, time.Now())
	}
}
