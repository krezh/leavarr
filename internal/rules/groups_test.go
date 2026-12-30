package rules_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

func TestGroupProblems(t *testing.T) {
	const unwatched, family = "{ field: last_watched, is: empty }", "{ not: { field: watched_by, is: contains_any, group: family } }"
	kim := media.Person{ID: "plex:1", Name: "Kim"}
	for what, tt := range map[string]struct {
		when    string
		groups  map[string][]media.Person
		state   rules.State
		problem string
	}{
		"fine":             {"{ all: [" + unwatched + ", " + family + "] }", map[string][]media.Person{"family": {kim}}, rules.Leaving, ""},
		"missing":          {family, nil, rules.LeftOut, `there is no group "family"`},
		"other case":       {family, map[string][]media.Person{"Family": {kim}}, rules.LeftOut, `there is no group "family"`},
		"empty":            {family, map[string][]media.Person{"family": {}}, rules.LeftOut, `the group "family" is empty`},
		"another way":      {"{ any: [" + unwatched + ", " + family + "] }", nil, rules.LeftOut, `there is no group "family"`},
		"stays either way": {"{ all: [{ field: monitored, is: equals, value: true }, " + family + "] }", nil, rules.Stays, `there is no group "family"`},
	} {
		list, err := parseRules([]byte(settings+tt.when), connections)
		if err != nil {
			t.Fatal(err)
		}
		title := &media.Title{
			Kind:    media.Movie,
			Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}}},
			Managed: []media.ManagedItem{{Manager: "radarr/main", HasFiles: true}},
		}
		snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: map[string]bool{"plex/main": true}, Groups: tt.groups}
		match, _ := list[0].Check(title, snapshot, time.Now())
		if match.State != tt.state || (tt.state == rules.LeftOut && !strings.EqualFold(match.Reason, tt.problem)) {
			t.Errorf("%s: %s, %q", what, match.State, match.Reason)
		}
		var want []string
		if tt.problem != "" {
			want = []string{tt.problem}
		}
		if got := list[0].Problems(snapshot); !slices.Equal(got, want) {
			t.Errorf("%s: problems = %q", what, got)
		}
	}
}

func TestGroupEpisodes(t *testing.T) {
	kim, sam := media.Person{ID: "plex:1", Name: "Kim"}, media.Person{ID: "plex:2", Name: "Sam"}
	first, second := media.EpisodeKey{Season: 1, Episode: 1}, media.EpisodeKey{Season: 1, Episode: 2}
	title := &media.Title{
		Kind:    media.Series,
		Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Shows"}, Episodes: map[string][]media.EpisodeKey{"e1": {first, second}}}},
		Managed: []media.ManagedItem{{Manager: "sonarr/main", HasFiles: true, Episodes: map[media.EpisodeKey]bool{first: true, second: true}}},
		Plays: []media.TitlePlay{
			{Server: "plex/main", By: kim, At: time.Now(), Watched: true, Episode: first, EpisodeID: "e1"},
			{Server: "plex/main", By: kim, At: time.Now(), Watched: true, Episode: second, EpisodeID: "e1"},
			{Server: "plex/main", By: sam, At: time.Now(), Watched: true, Episode: second, EpisodeID: "e1"},
		},
	}
	series := strings.NewReplacer("movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:").Replace(settings)
	snapshot := &media.Snapshot{Covered: map[string]bool{"plex/main": true}, Groups: map[string][]media.Person{"family": {kim, sam}}}
	for is, want := range map[string]struct {
		result rules.Result
		text   string
	}{
		"contains_any": {rules.Yes, "Someone in family has watched every episode"},
		"contains_all": {rules.No, "Everyone in family has watched every episode"},
	} {
		list, err := parseRules([]byte(series+"{ field: watched_every_episode, is: "+is+", group: family }"), connections)
		if err != nil {
			t.Fatal(err)
		}
		match, _ := list[0].Check(title, snapshot, time.Now())
		if match.Trace.Result != want.result || match.Trace.Text != want.text || match.Trace.Actual != "every episode watched by Kim" {
			t.Errorf("%s: %+v", is, match.Trace)
		}
	}
}
