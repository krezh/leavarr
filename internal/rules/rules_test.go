package rules_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

// parseRules reads and validates a rules section.
func parseRules(data []byte, connections []string) ([]rules.Rule, error) {
	var section struct{ Rules []rules.Rule }
	if err := yaml.Load(data, &section, yaml.WithKnownFields()); err != nil {
		return nil, err
	}
	if problems := rules.Validate(section.Rules, connections); len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	return section.Rules, nil
}

var connections = []string{"plex/main", "radarr/main", "sonarr/main", "jellyfin/main", "qbittorrent/main", "seerr/main"}

func TestSeedingNeedsQBittorrent(t *testing.T) {
	_, err := parseRules([]byte(fake.Rules), connections[:4])
	if err == nil || !strings.Contains(err.Error(), "without a qbittorrent connection") {
		t.Errorf("err = %v", err)
	}
}

const settings = `rules:
  - name: Test
    for: movies
    servers: [plex/main]
    libraries: { include: ["*"] }
    manager: radarr/main
    grace_period: 1mo
    missing_watch_data: skip
    not_in_manager: skip
    still_seeding: ignore
    steps: [delete]
    when: `

func TestValidate(t *testing.T) {
	if _, err := parseRules([]byte(fake.Rules), connections); err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct{ rules, want string }{
		"every setting": {"rules: [{ name: Empty }]", "servers is missing; "},
		"no name":       {"rules: [{}]", "rule number 1: name is missing"},
		"kind":          {strings.Replace(settings, "movies", "shows", 1) + "{ field: monitored, is: equals, value: true }", "for must be one of: movies, series, seasons, episodes"},
		"server":        {strings.Replace(settings, "plex/main", "plex/x", 1) + "{ field: monitored, is: equals, value: true }", "servers may only have these connections"},
		"no condition":  {settings, "when is missing"},
		"empty group":   {settings + "{ all: [] }", "at least one condition"},
		"two kinds":     {settings + "{ any: [], field: monitored }", "exactly one of"},
		"field":         {settings + "{ field: hunter2, is: empty }", "unknown field"},
		"is":            {settings + "{ field: added, is: hunter2 }", "added: is must be one of: after, before"},
		"other":         {settings + "{ field: added, is: before, other: hunter2 }", "added: other has an unknown field"},
		"field of kind": {settings + "{ field: episodes_watched, is: equals, value: 1 }", "doesn't work with this kind of media"},
		"comparison":    {settings + "{ field: monitored, is: older_than, value: 1d }", "doesn't work with a yes/no"},
		"no value":      {settings + "{ field: added, is: older_than }", "needs a value"},
		"period":        {settings + "{ field: added, is: older_than, value: 30 }", "a length of time"},
		"size":          {settings + "{ field: size, is: more_than, value: 50 }", "a size such as 50 GB"},
		"person":        {settings + "{ field: watched_by, is: contains_any, value: hunter2 }", "people can't be named"},
		"nobody":        {settings + "{ field: watched_by, is: contains_any }", "needs either other or group"},
		"group of text": {settings + "{ field: genre, is: contains_any, group: hunter2 }", "only fields with people"},
		"two operands":  {settings + "{ field: watched_by, is: contains_any, other: requested_by, group: hunter2 }", "only one of other and group"},
		"useless group": {settings + "{ field: watched_by, is: empty, group: hunter2 }", "takes no value"},
		"lone group":    {settings + "{ group: hunter2 }", "unknown field"},
		"other type":    {settings + "{ field: added, is: before, other: genre }", "can't be compared with genre"},
		"extra key":     {settings + "{ field: added, is: empty, nope: 1 }", "nope"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := parseRules([]byte(tt.rules), connections)
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestConditions(t *testing.T) {
	now := time.Now()
	alex, sam := media.Person{ID: "plex:1", Name: "Alex"}, media.Person{ID: "plex:2", Name: "Sam"}
	title := &media.Title{
		Kind: media.Movie, Name: "Film", Year: 2000,
		Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}, Added: now.AddDate(0, 0, -100), Genres: []string{"Drama", "Crime"}}},
		Managed: []media.ManagedItem{{Manager: "radarr/main", HasFiles: true, Size: 5e9, Monitored: true, QualityProfile: "HD"}},
		Plays: []media.TitlePlay{
			{Server: "plex/main", By: alex, At: now.AddDate(0, 0, -10), Watched: true},
			{Server: "plex/other", By: sam, At: now, Watched: true},
			{Server: "plex/main", By: media.Person{Name: "unknown"}, At: now.AddDate(0, 0, -20), Watched: true},
		},
		Requests: []media.TitleRequest{{By: sam}, {By: media.Person{Name: "unknown"}}},
	}
	tests := map[string]rules.Result{
		"{ field: added, is: older_than, value: 99d }":                                                          rules.Yes,
		"{ field: added, is: newer_than, value: 99d }":                                                          rules.No,
		"{ field: added, is: before, value: 2000-01-31 }":                                                       rules.No,
		"{ field: added, is: after, value: 2000-01-31 }":                                                        rules.Yes,
		"{ field: added, is: before, other: last_watched }":                                                     rules.Yes,
		"{ field: play_count, is: equals, value: 2 }":                                                           rules.Yes,
		"{ field: watched_by, is: not_empty }":                                                                  rules.Yes,
		"{ field: watched_by, is: contains_any, other: requested_by }":                                          rules.No,
		"{ field: watched_by, is: contains_any, group: family }":                                                rules.Yes,
		"{ field: watched_by, is: contains_all, group: family }":                                                rules.No,
		"{ field: watched_by, is: contains_all, group: Alex's }":                                                rules.Yes,
		"{ field: watched_by, is: contains_any, group: Sam's }":                                                 rules.No,
		"{ field: requested_by, is: contains_any, group: family }":                                              rules.Yes,
		"{ field: requested_by, is: contains_any, group: Alex's }":                                              rules.No,
		"{ not: { field: watched_by, is: contains_any, group: Sam's } }":                                        rules.Yes,
		"{ field: watched_by, is: contains_any, group: empty }":                                                 rules.Unknown,
		"{ not: { field: watched_by, is: contains_any, group: empty } }":                                        rules.Unknown,
		"{ not: { field: watched_by, is: contains_any, group: missing } }":                                      rules.Unknown,
		"{ field: watched_by, is: contains_all, group: Family }":                                                rules.Unknown,
		"{ field: genre, is: contains_all, value: [drama, CRIME] }":                                             rules.Yes,
		"{ field: genre, is: contains_any, value: Comedy }":                                                     rules.No,
		"{ field: labels, is: contains_all, other: collections }":                                               rules.No,
		"{ field: size, is: more_than, value: 4.5 GB }":                                                         rules.Yes,
		"{ field: quality_profile, is: equals, value: hd }":                                                     rules.Yes,
		"{ field: quality_profile, is: not_equals, value: hd }":                                                 rules.No,
		"{ field: rating, is: less_than, value: 5 }":                                                            rules.Unknown,
		"{ field: seeding, is: equals, value: false }":                                                          rules.Unknown,
		"{ not: { field: rating, is: less_than, value: 5 } }":                                                   rules.Unknown,
		"{ not: { field: monitored, is: equals, value: true } }":                                                rules.No,
		"{ any: [{ field: rating, is: less_than, value: 5 }, { field: requested, is: equals, value: true }] }":  rules.Yes,
		"{ all: [{ field: rating, is: less_than, value: 5 }, { field: requested, is: equals, value: true }] }":  rules.Unknown,
		"{ all: [{ field: rating, is: less_than, value: 5 }, { field: requested, is: equals, value: false }] }": rules.No,
	}
	snapshot := &media.Snapshot{
		Covered: map[string]bool{"plex/main": true},
		Groups:  map[string][]media.Person{"family": {alex, sam}, "Alex's": {alex}, "Sam's": {sam}, "empty": {}},
	}
	for when, want := range tests {
		t.Run(when, func(t *testing.T) {
			list, err := parseRules([]byte(settings+when), connections)
			if err != nil {
				t.Fatal(err)
			}
			match, ok := list[0].Check(title, snapshot, now)
			if !ok || match.Trace.Result != want {
				t.Errorf("trace = %+v, want %s", match.Trace, want)
			}
		})
	}
}

// A title that was removed and added again is new, whoever watched it before.
func TestAddedAgain(t *testing.T) {
	now := time.Now()
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	alex := media.Person{ID: "plex:1", Name: "Alex"}
	episode := media.EpisodeKey{Season: 1, Episode: 1}
	series := strings.NewReplacer("for: movies", "for: series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:").Replace(settings)
	for _, unit := range []string{"series", "seasons", "episodes"} {
		for when, want := range map[string][2]rules.State{
			"{ field: last_watched, is: older_than, value: 60d }":          {rules.Stays, rules.Leaving},
			"{ field: watched_by, is: contains_any, other: requested_by }": {rules.Stays, rules.Leaving},
			"{ field: play_count, is: equals, value: 0 }":                  {rules.Leaving, rules.Stays},
		} {
			text := series
			if unit != "series" {
				text = strings.NewReplacer("for: series", "for: "+unit, "    returning_series: ignore\n", "").Replace(series)
			}
			list, err := parseRules([]byte(text+when), connections)
			if err != nil {
				t.Fatal(err)
			}
			for i, added := range []time.Time{ago(10), ago(500)} {
				title := &media.Title{
					Kind:    media.Series,
					Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Shows"}}},
					Managed: []media.ManagedItem{{
						Manager: "sonarr/main", HasFiles: true, Status: "ended", Added: added,
						Episodes: map[media.EpisodeKey]bool{episode: true}, Known: map[media.EpisodeKey]bool{episode: true},
						Files: map[media.EpisodeKey]media.EpisodeFile{episode: {ID: 1, Size: 1, Added: ago(9)}},
					}},
					Plays:    []media.TitlePlay{{Server: "plex/main", By: alex, At: ago(400), Watched: true, Episode: episode}},
					Requests: []media.TitleRequest{{By: alex}},
				}
				match, _ := list[0].Check(title, &media.Snapshot{Covered: map[string]bool{"plex/main": true}}, now)
				if match.State != want[i] {
					t.Errorf("%s added %s, %s: %s, want %s", unit, added.Format(time.DateOnly), when, match.State, want[i])
				}
				facts := rules.Describe(title, now).Facts
				old := slices.Contains(facts, rules.Setting{Label: "Not counted", Value: "1 view from before it was added to Sonarr, last 13 months ago"})
				if old != (i == 0) || unit == "series" && match.LastWatched.IsZero() != old {
					t.Errorf("facts = %v, last watched %v", facts, match.LastWatched)
				}
			}
		}
	}
}

func TestReturningSeries(t *testing.T) {
	now := time.Now()
	series := strings.NewReplacer("for: movies", "for: series", "radarr", "sonarr").Replace(settings) + "{ field: last_watched, is: empty }"
	with := func(value string) string {
		return strings.Replace(series, "    steps:", "    returning_series: "+value+"\n    steps:", 1)
	}
	for _, bad := range []string{series, with("skip"), strings.NewReplacer("for: series", "for: movies", "sonarr", "radarr").Replace(with("wait"))} {
		if _, err := parseRules([]byte(bad), connections); err == nil || !strings.Contains(err.Error(), "returning_series") {
			t.Errorf("err = %v", err)
		}
	}
	for _, tt := range []struct {
		setting, status string
		next            time.Time
		state           rules.State
	}{
		{"wait", "continuing", time.Time{}, rules.LeftOut},
		{"wait", "upcoming", time.Time{}, rules.LeftOut},
		{"wait", "", time.Time{}, rules.LeftOut},
		{"wait", "ended", now.AddDate(0, 0, 7), rules.LeftOut},
		{"wait", "ended", now.AddDate(0, 0, -7), rules.Leaving},
		{"wait", "ended", time.Time{}, rules.Leaving},
		{"ignore", "continuing", now.AddDate(0, 0, 7), rules.Leaving},
	} {
		list, err := parseRules([]byte(with(tt.setting)), connections)
		if err != nil {
			t.Fatal(err)
		}
		title := &media.Title{
			Kind:    media.Series,
			Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Shows"}}},
			Managed: []media.ManagedItem{{Manager: "sonarr/main", HasFiles: true, Status: tt.status, NextEpisode: tt.next}},
		}
		match, _ := list[0].Check(title, &media.Snapshot{Covered: map[string]bool{"plex/main": true}}, now)
		if match.State != tt.state || (tt.state == rules.LeftOut) != (match.Reason == "More episodes are coming") {
			t.Errorf("%+v: %s, %q", tt, match.State, match.Reason)
		}
	}
}

func TestLeftOut(t *testing.T) {
	now := time.Now()
	library := []media.LibraryItem{{Server: "plex/main", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}, Added: now.AddDate(-1, 0, 0)}}
	unknown := []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}}}
	radarr := []media.ManagedItem{{Manager: "radarr/main", HasFiles: true}}
	unwatched := "{ field: last_watched, is: empty }"
	covered := map[string]bool{"plex/main": true}
	tests := map[string]struct {
		title   media.Title
		covered map[string]bool
		replace []string
		result  rules.Result
		reason  string
	}{
		"matches":          {media.Title{Library: library, Managed: radarr}, covered, nil, rules.Yes, ""},
		"no watch data":    {media.Title{Library: library, Managed: radarr}, nil, nil, rules.Unknown, "Missing watch data"},
		"counts as unseen": {media.Title{Library: library, Managed: radarr}, nil, []string{"missing_watch_data: skip", "missing_watch_data: count_as_unwatched"}, rules.Yes, ""},
		"not on a server":  {media.Title{Managed: radarr}, covered, nil, rules.Unknown, "Not in any library"},
		"unknown library":  {media.Title{Library: []media.LibraryItem{{Server: "plex/main"}}, Managed: radarr}, covered, nil, rules.Yes, "Unknown library"},
		"not in Radarr":    {media.Title{Library: library}, covered, nil, rules.Yes, "Not in Radarr"},
		"delete anyway":    {media.Title{Library: library}, covered, []string{"not_in_manager: skip", "not_in_manager: delete_from_server"}, rules.Yes, ""},
		"without an ID":    {media.Title{Library: unknown}, covered, []string{"not_in_manager: skip", "not_in_manager: delete_from_server"}, rules.Yes, "Not known whether it is in Radarr"},
		"in another Radarr": {
			media.Title{Library: library, Managed: []media.ManagedItem{{Manager: "radarr/4k", HasFiles: true}}}, covered,
			[]string{"not_in_manager: skip", "not_in_manager: delete_from_server"}, rules.Yes, "Not in Radarr, but in Radarr (4k)",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			text := strings.NewReplacer(tt.replace...).Replace(settings) + unwatched
			list, err := parseRules([]byte(text), connections)
			if err != nil {
				t.Fatal(err)
			}
			tt.title.Kind = media.Movie
			match, ok := list[0].Check(&tt.title, &media.Snapshot{Covered: tt.covered}, now)
			if !ok || match.Trace.Result != tt.result || match.Reason != tt.reason {
				t.Errorf("result = %s, reason = %q, want %s, %q", match.Trace.Result, match.Reason, tt.result, tt.reason)
			}
		})
	}
}
