package rules_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

// overviewText writes the ways of a rule with the strong part between stars.
func overviewText(rule *rules.Rule) []string {
	var ways []string
	for _, way := range rule.Overview().Ways {
		var checks []string
		for _, check := range way {
			text := check.Text
			if check.Strong != "" {
				text = strings.Replace(text, check.Strong, "*"+check.Strong+"*", 1)
			}
			checks = append(checks, check.Kind+": "+text)
		}
		ways = append(ways, strings.Join(checks, " | "))
	}
	return ways
}

func TestOverview(t *testing.T) {
	for when, want := range map[string]string{
		"{ field: watched_by, is: contains_any, group: family }":            "view: Watched by anyone in *family*",
		"{ not: { field: requested_by, is: contains_any, group: family } }": "who: Not requested by anyone in *family*",
		"{ field: genre, is: contains_any, value: [Drama, Crime] }":         "other: Genre has any of *Drama, Crime*",
		"{ field: size, is: more_than, value: 50 GB }":                      "other: Size is more than *50 GB*",
		"{ field: added, is: before, other: last_watched }":                 "time: Added before *last watched*",
		"{ field: request_date, is: newer_than, value: 2w }":                "time: Requested in the last *2 weeks*",
		"{ field: votes, is: more_than, value: 1 }":                         "who: More than *1* vote to remove it",
		"{ field: votes, is: less_than, value: 3 }":                         "who: Fewer than *3* votes to remove it",
		"{ field: votes, is: equals, value: 0 }":                            "who: *Nobody* voted to remove it",
		"{ field: voted_by, is: contains_all, other: watched_by }":          "who: *Everyone who watched it* voted to remove it",
		"{ field: voted_by, is: contains_any, group: family }":              "who: Someone in *family* voted to remove it",
		"{ not: { field: voted_by, is: contains_any, group: family } }":     "who: Nobody in *family* voted to remove it",
		"{ field: monitored, is: equals, value: true }":                     "other: Monitored",
		"{ any: [{ field: rating, is: less_than, value: 5 }] }":             "other: Rating is less than *5*",
		"{ all: [{ field: last_watched, is: empty }, { any: [{ field: rating, is: less_than, value: 5 }, { field: labels, is: empty }] }] }": "view: *Never* watched | other: Rating is less than 5 or no labels",
	} {
		list, err := parseRules([]byte(settings+when), connections)
		if err != nil {
			t.Fatal(err)
		}
		if got := overviewText(&list[0]); len(got) != 1 || got[0] != want {
			t.Errorf("%s = %q, want %q", when, got, want)
		}
	}

	series := strings.NewReplacer(
		"for: movies", "for: series", "radarr", "sonarr", "servers: [plex/main]", "servers: [plex/main, jellyfin/main]",
		`include: ["*"]`, `exclude: ["-*"]`, "still_seeding: ignore", "still_seeding: remove_torrent\n    returning_series: wait",
		"steps: [delete]", "steps: [delete, remove_from_seerr]",
	).Replace(settings) + "{ any: [{ field: last_episode_added, is: older_than, value: 60d }, { field: episodes_watched, is: equals, value: 0 }] }"
	list, err := parseRules([]byte(series), connections)
	if err != nil {
		t.Fatal(err)
	}
	if got := overviewText(&list[0]); !slices.Equal(got, []string{"time: Newest episode added over *60 days* ago", "view: *No* episode watched"}) {
		t.Errorf("ways = %q", got)
	}
	overview := list[0].Overview()
	if want := []rules.Step{{Kind: "delete", Text: "Delete it from Sonarr with its files"}, {Kind: "remove_from_seerr", Text: "Remove it from Seerr"}, {Kind: "remove_torrent", Text: "Remove the torrent"}}; !slices.Equal(overview.Steps, want) {
		t.Errorf("steps = %+v", overview.Steps)
	}
	if want := []rules.Setting{
		{Label: "Covers", Value: "All libraries except -* on Plex and Jellyfin"},
		{Label: "Always stays", Value: "Protected, not in Sonarr, missing watch data, or getting more episodes"},
	}; !slices.Equal(overview.Notes, want) {
		t.Errorf("notes = %+v", overview.Notes)
	}
}

func TestWays(t *testing.T) {
	list, err := parseRules([]byte(fake.Rules), connections)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := overviewText(&list[0]), []string{
		"who: Requested | view: Watched by *the requester* | time: Downloaded over *30 days* ago",
		"who: Requested | time: Downloaded over *60 days* ago | view: *Never* watched",
		"time: Last watched over *1 year* ago",
		"view: *Never* watched | time: Added over *1 year* ago",
	}; !slices.Equal(got, want) {
		t.Errorf("movies: %q", got)
	}
	overview := list[0].Overview()
	if overview.Wait != "60 days" || overview.Steps[0].Text == "" || !strings.HasPrefix(overview.Notes[1].Value, "Protected") {
		t.Errorf("overview = %+v", overview)
	}
	for when, want := range map[string]string{
		"{ field: size, is: more_than, value: 50 GB }":                    "Size is more than 50 GB",
		"{ field: genre, is: contains_any, value: [Drama, Crime] }":       "Genre has any of Drama, Crime",
		"{ field: added, is: newer_than, value: 2w }":                     "Added in the last 2 weeks",
		"{ field: added, is: before, other: last_watched }":               "Added before last watched",
		"{ field: monitored, is: not_equals, value: true }":               "Not monitored",
		"{ field: watched_by, is: contains_any, group: family }":          "Watched by anyone in family",
		"{ field: requested_by, is: contains_all, group: family }":        "Requested by everyone in family",
		"{ not: { field: watched_by, is: contains_any, group: family } }": "Not watched by anyone in family",
		"{ not: { field: labels, is: empty } }":                           "Not (no labels)",
		"{ all: [{ field: year, is: less_than, value: 1990 }, { any: [{ field: rating, is: less_than, value: 5 }, { field: last_watched, is: empty }] }] }": "Year is less than 1990 and (rating is less than 5 or never watched)",
	} {
		list, err := parseRules([]byte(settings+when), connections)
		if err != nil {
			t.Fatal(err)
		}
		if got := list[0].Describe(); got != want {
			t.Errorf("%s = %q, want %q", when, got, want)
		}
	}
}

func TestActualText(t *testing.T) {
	title := &media.Title{
		Kind:    media.Series,
		Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Shows"}}},
		Managed: []media.ManagedItem{{Manager: "sonarr/main", HasFiles: true, Episodes: map[media.EpisodeKey]bool{{Season: 1, Episode: 1}: true}}},
		Plays:   []media.TitlePlay{{Server: "plex/main", By: media.Person{ID: "1", Name: "Alex"}, At: time.Now(), Watched: true, Episode: media.EpisodeKey{Season: 1, Episode: 1}}},
	}
	series := strings.NewReplacer("movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:").Replace(settings)
	for when, want := range map[string]string{
		"{ field: watched_every_episode, is: contains_any, other: requested_by }": "not requested",
		"{ field: episodes_watched, is: equals, value: 0 }":                       "1 episode watched",
		"{ field: last_watched, is: empty }":                                      "1 view",
		"{ field: watched_by, is: contains_any, other: requested_by }":            "watched by Alex",
	} {
		list, err := parseRules([]byte(series+when), connections)
		if err != nil {
			t.Fatal(err)
		}
		match, _ := list[0].Check(title, &media.Snapshot{Covered: map[string]bool{"plex/main": true}}, time.Now())
		if match.Trace.Actual != want || match.Trace.Result != rules.No {
			t.Errorf("%s = %s, %q, want %q", when, match.Trace.Result, match.Trace.Actual, want)
		}
	}
}

func TestReasons(t *testing.T) {
	list, err := parseRules([]byte(fake.Rules), connections)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	alex, kim := media.Person{ID: "1", Name: "Alex"}, media.Person{ID: "2", Name: "Kim"}
	title := func(kind media.Kind, requested bool, watched int, by ...media.Person) *media.Title {
		manager := "radarr/main"
		if kind == media.Series {
			manager = "sonarr/main"
		}
		title := &media.Title{
			Kind:    kind,
			Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}, Added: ago(1000), Episodes: map[string][]media.EpisodeKey{"e1": {{Season: 1, Episode: 1}}}}},
			Managed: []media.ManagedItem{{
				Manager: manager, HasFiles: true, Downloaded: ago(70), LastEpisodeAdded: ago(300), Status: "ended",
				Episodes: map[media.EpisodeKey]bool{{Season: 1, Episode: 1}: true},
			}},
		}
		if requested {
			title.Requests = []media.TitleRequest{{By: alex}}
		}
		for _, person := range by {
			title.Plays = append(title.Plays, media.TitlePlay{
				Server: "plex/main", By: person, At: ago(watched), Watched: true, Episode: media.EpisodeKey{Season: 1, Episode: 1}, EpisodeID: "e1",
			})
		}
		return title
	}
	snapshot := &media.Snapshot{Covered: map[string]bool{"plex/main": true}}
	for _, tt := range []struct {
		title             *media.Title
		state             rules.State
		why, detail, fact string
		way               int
	}{
		{title(media.Movie, true, 5, alex, kim), rules.Leaving, "Alex requested it and has watched it", "Downloaded 70 days ago, limit is 30 days", "Watched by: Alex, Kim", 1},
		{title(media.Movie, true, 0), rules.Leaving, "Alex requested it, but nobody has watched it", "Downloaded 70 days ago, limit is 60 days", "Views: 0", 2},
		{title(media.Movie, false, 420, kim), rules.Leaving, "Last watched 14 months ago", "Limit is 1 year", "Last watched: 14 months ago", 3},
		{title(media.Movie, false, 0), rules.Leaving, "Never watched", "Added 3 years ago, limit is 1 year", "Requested by: nobody", 4},
		{title(media.Movie, false, 5, kim), rules.Stays, "", "", "Radarr: downloaded 70 days ago", 0},
		{title(media.Series, true, 71, kim), rules.Leaving, "Last watched 71 days ago", "Alex requested it, limit is 60 days", "Episodes watched: 1 of 1", 1},
		{title(media.Series, true, 0), rules.Leaving, "Alex requested it, but nobody has watched an episode", "Newest episode added 10 months ago, limit is 60 days", "Sonarr: newest episode 10 months ago", 2},
		{title(media.Series, true, 5, alex), rules.Leaving, "Alex requested it and has watched every episode", "1 of 1 episodes", "Added: 3 years ago", 3},
	} {
		rule := &list[0]
		if tt.title.Kind == media.Series {
			rule = &list[1]
		}
		match, ok := rule.Check(tt.title, snapshot, now)
		if (match.Way > 0) != (tt.state == rules.Leaving) || (tt.way > 0 && match.Way != tt.way) {
			t.Errorf("%s matched way %d, want %d", tt.why, match.Way, tt.way)
		}
		if !ok || match.State != tt.state || match.Why != tt.why || match.Detail != tt.detail {
			t.Errorf("got %s, %q, %q, want %s, %q, %q", match.State, match.Why, match.Detail, tt.state, tt.why, tt.detail)
		}
		var facts []string
		for _, fact := range match.Facts {
			facts = append(facts, fact.Label+": "+fact.Value)
		}
		if !slices.Contains(facts, tt.fact) {
			t.Errorf("facts = %s, want %q", strings.Join(facts, "; "), tt.fact)
		}
	}
}
