package rules_test

import (
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

const always = "{ field: requested, is: equals, value: false }"

func oneRule(t *testing.T, when string, replace ...string) *rules.Rule {
	t.Helper()
	list, err := parseRules([]byte(strings.NewReplacer(replace...).Replace(settings)+when), connections)
	if err != nil {
		t.Fatal(err)
	}
	return &list[0]
}

var covered = map[string]bool{"plex/main": true, "jellyfin/main": true}

func TestOnlyCoveredCopies(t *testing.T) {
	now := time.Now()
	rule := oneRule(t, always, `include: ["*"]`, "include: [Movies], exclude: [Kids]", "not_in_manager: skip", "not_in_manager: delete_from_server", "[plex/main]", "[plex/main, jellyfin/main]")
	copyIn := func(server, id, library string) media.LibraryItem {
		return media.LibraryItem{Server: server, ID: id, Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{library}, Size: 5}
	}
	title := &media.Title{Kind: media.Movie, Library: []media.LibraryItem{
		copyIn("plex/main", "1", "Movies"), copyIn("plex/main", "2", "Classics"), copyIn("jellyfin/main", "3", "Films"),
	}}
	snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
	plan := rule.Plan(title, snapshot, now)
	if plan == nil || len(plan.Actions) != 1 || plan.Actions[0].Item != "1" {
		t.Errorf("plan = %+v, want only the copy in Movies", plan)
	}
	if match, _ := rule.Check(title, snapshot, now); len(match.Items) != 1 || match.Size != 5 {
		t.Errorf("match = %+v", match)
	}
	title.Library[2] = copyIn("jellyfin/main", "3", "Kids")
	if _, ok := rule.Check(title, snapshot, now); ok {
		t.Error("a title with a copy in an excluded library is covered")
	}
}

func TestDeletingNeedsTheStep(t *testing.T) {
	for _, replace := range [][]string{
		{"not_in_manager: skip", "not_in_manager: delete_from_server"},
		{"still_seeding: ignore", "still_seeding: remove_torrent"},
	} {
		for steps, valid := range map[string]bool{"[delete]": true, "[show_time_left]": false} {
			text := strings.NewReplacer(append(replace, "[delete]", steps)...).Replace(settings) + always
			if _, err := parseRules([]byte(text), connections); (err == nil) != valid || (!valid && !strings.Contains(err.Error(), "needs the step delete")) {
				t.Errorf("%s with %s: %v", replace[1], steps, err)
			}
		}
	}
}

// Without watch data the title stays, also if another way matches.
func TestMissingWatchDataStays(t *testing.T) {
	title := &media.Title{
		Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}}},
		Managed: []media.ManagedItem{{Manager: "radarr/main", HasFiles: true, Monitored: true}},
	}
	when := "{ any: [{ field: last_watched, is: empty }, { field: monitored, is: equals, value: true }] }"
	if match, _ := oneRule(t, when).Check(title, &media.Snapshot{}, time.Now()); match.State != rules.LeftOut || match.Reason != "Missing watch data" {
		t.Errorf("match = %+v", match)
	}
	if match, _ := oneRule(t, always).Check(title, &media.Snapshot{}, time.Now()); match.State != rules.Leaving {
		t.Errorf("a rule that doesn't look at views: %+v", match)
	}
}

func TestUnknownStatusStays(t *testing.T) {
	rule := oneRule(t, always, "movies", "series", "radarr", "sonarr", "not_in_manager: skip", "not_in_manager: delete_from_server", "    steps:", "    returning_series: wait\n    steps:")
	title := &media.Title{Kind: media.Series, Library: []media.LibraryItem{{Server: "plex/main", Kind: media.Series, IDs: media.IDs{TVDB: 5}, Libraries: []string{"Shows"}}}}
	if match, _ := rule.Check(title, &media.Snapshot{Covered: covered}, time.Now()); match.State != rules.LeftOut {
		t.Errorf("match = %+v", match)
	}
}

func TestTorrentInTwoClients(t *testing.T) {
	rule := oneRule(t, always, "still_seeding: ignore", "still_seeding: remove_torrent")
	title := &media.Title{
		Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}}},
		Managed:  []media.ManagedItem{{Manager: "radarr/main", HasFiles: true, Downloads: []string{"A"}}},
		Torrents: []media.Torrent{{Server: "qbittorrent/main", Hash: "a"}},
	}
	snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
	if plan := rule.Plan(title, snapshot, time.Now()); plan == nil || plan.Actions[0].Kind != rules.RemoveTorrent {
		t.Errorf("plan = %+v", plan)
	}
	title.Torrents = append(title.Torrents, media.Torrent{Server: "qbittorrent/other", Hash: "A"})
	if match, _ := rule.Check(title, snapshot, time.Now()); match.State != rules.LeftOut {
		t.Errorf("match = %+v", match)
	}
}

func TestReplacedCopyStartsOver(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	list := []rules.Rule{*oneRule(t, always)}
	title := &media.Title{
		Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}}},
		Managed: []media.ManagedItem{{Manager: "radarr/main", HasFiles: true, Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Added: now.AddDate(0, 0, -100)}},
	}
	snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
	countdowns := rules.Count(list, snapshot, nil, now.AddDate(0, 0, -50))
	since := func() time.Time {
		countdowns = rules.Count(list, snapshot, countdowns, now)
		rules.SetSince(list, snapshot, countdowns, now)
		return title.Since["Test"]
	}
	title.Managed[0].Downloaded = now.AddDate(0, 0, -1)
	if got := since(); !got.Equal(now.AddDate(0, 0, -50)) {
		t.Errorf("after an upgrade: since %v", got)
	}
	title.Managed[0].Added = now.AddDate(0, 0, -1)
	rules.SetSince(list, snapshot, countdowns, now)
	if got, ok := title.Since["Test"]; ok {
		t.Errorf("added again, not counted yet: since %v", got)
	}
	if got := since(); !got.Equal(now) {
		t.Errorf("added again: since %v, want a new start", got)
	}
}

func TestUnclearViews(t *testing.T) {
	for when, want := range map[string]string{
		"{ field: play_count, is: more_than, value: 0 }":                                             "-oo",
		"{ field: play_count, is: equals, value: 0 }":                                                "+oo",
		"{ field: play_count, is: less_than, value: 5 }":                                             "---",
		"{ field: play_count, is: not_equals, value: 1 }":                                            "ooo",
		"{ field: last_watched, is: newer_than, value: 10d }":                                        "ooo",
		"{ field: last_watched, is: empty }":                                                         "+oo",
		"{ field: watched_by, is: contains_any, other: requested_by }":                               "-oo",
		"{ any: [{ field: size, is: more_than, value: 0 MB }, { field: last_watched, is: empty }] }": "---",
	} {
		b := newPartBench(t, "seasons", when)
		b.title.Requests = []media.TitleRequest{{By: media.Person{ID: "a", Name: "Alex"}}}
		b.watch(1, 1, 200)
		b.watch(9, 9, 1)
		var got strings.Builder
		match, _ := b.list[0].Check(b.title, b.snapshot, b.now)
		for _, part := range match.Parts {
			got.WriteString(map[rules.State]string{rules.Leaving: "-", rules.LeftOut: "o", rules.Stays: "+"}[part.State])
		}
		if got.String() != want {
			t.Errorf("%s: %s, want %s", when, got.String(), want)
		}
	}
}

// Any of the unclear views could be the last one that counts.
func TestUnclearLastWatched(t *testing.T) {
	b := newPartBench(t, "seasons", "{ not: { field: last_watched, is: older_than, value: 30d } }")
	b.watch(9, 8, 100)
	b.watch(9, 9, 1)
	b.check("ooo", "Seasons 1 to 3", "", 70)
	b = newPartBench(t, "seasons", "{ not: { field: watched_every_episode, is: contains_any, other: requested_by } }")
	b.title.Requests = []media.TitleRequest{{By: media.Person{ID: "a", Name: "Alex"}}}
	b.watch(1, 1, 10)
	b.watch(1, 99, 10)
	b.check("o--", "Seasons 2 and 3", "season 1", 40)
}

// A view of another copy, or of what the copy was before, may not count.
func TestViewsOfOtherCopies(t *testing.T) {
	now := time.Now()
	title := &media.Title{Kind: media.Movie, Library: []media.LibraryItem{
		{Server: "plex/main", ID: "1", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}, OnDisk: []string{"film.mkv"}, Files: []string{"1:5"}},
		{Server: "plex/main", ID: "2", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies 4K"}, OnDisk: []string{"film 4k.mkv"}, Files: []string{"2:9"}},
	}, Managed: []media.ManagedItem{{Manager: "radarr/main", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, HasFiles: true, OnDisk: "film 4k.mkv", FileSize: 9}}}
	snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
	check := func(what, when string, play media.TitlePlay, want rules.State) {
		t.Helper()
		play.Server, play.At, play.Watched = "plex/main", now, true
		title.Plays = []media.TitlePlay{play}
		if match, _ := oneRule(t, when, `include: ["*"]`, `include: ["Movies 4K"]`).Check(title, snapshot, now); match.State != want {
			t.Errorf("%s, %s: %s, want %s", what, when, match.State, want)
		}
	}
	const watched, never = "{ field: play_count, is: more_than, value: 0 }", "{ field: last_watched, is: empty }"
	for _, when := range []string{watched, never} {
		check("other copy", when, media.TitlePlay{Item: "1"}, rules.LeftOut)
		check("other title", when, media.TitlePlay{Item: "2", Unclear: true}, rules.LeftOut)
	}
	check("this copy", watched, media.TitlePlay{Item: "2"}, rules.Leaving)
	check("unknown copy", watched, media.TitlePlay{}, rules.LeftOut)
	title.Library[0].Libraries = []string{"Movies 4K"}
	check("unknown copy, all covered", watched, media.TitlePlay{}, rules.Leaving)
	title.Library[0].Server, title.Library[1].Server = "jellyfin/main", "jellyfin/main"
	check("no copy on its server", watched, media.TitlePlay{}, rules.LeftOut)
	title.Library[0].Server, title.Library[1].Server = "plex/main", "plex/main"
	title.Managed[0].IDs.TMDB = 6
	check("mixed IDs", watched, media.TitlePlay{Item: "2"}, rules.LeftOut)
}

// Two entries of one manager could be two titles.
func TestTwiceInManager(t *testing.T) {
	title := &media.Title{
		Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}}},
		Managed: []media.ManagedItem{{Manager: "radarr/main", ID: 1, HasFiles: true}, {Manager: "radarr/main", ID: 2}},
	}
	snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
	if match, _ := oneRule(t, always).Check(title, snapshot, time.Now()); match.State != rules.LeftOut || match.Reason != "It is in Radarr more than once" {
		t.Errorf("match = %+v", match)
	}
}

// Each side of a comparison can change with a view that may not count.
func TestUnclearSides(t *testing.T) {
	now := time.Now()
	alex, kim := media.Person{ID: "a", Name: "Alex"}, media.Person{ID: "k", Name: "Kim"}
	for when, want := range map[string]rules.State{
		"{ field: watched_by, is: contains_all, other: requested_by }":          rules.LeftOut,
		"{ field: requested_by, is: contains_all, other: watched_by }":          rules.LeftOut,
		"{ field: requested_by, is: contains_any, other: watched_by }":          rules.Leaving,
		"{ not: { field: requested_by, is: contains_all, other: watched_by } }": rules.LeftOut,
		"{ field: watched_by, is: not_empty }":                                  rules.Leaving,
		"{ field: play_count, is: more_than, value: 1 }":                        rules.LeftOut,
		"{ field: play_count, is: more_than, value: 2 }":                        rules.Stays,
		"{ field: play_count, is: less_than, value: 2 }":                        rules.LeftOut,
		"{ field: play_count, is: equals, value: 1 }":                           rules.LeftOut,
	} {
		title := &media.Title{
			Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Libraries: []string{"Movies"}}},
			Managed:  []media.ManagedItem{{Manager: "radarr/main", HasFiles: true}},
			Requests: []media.TitleRequest{{By: alex}, {By: kim}},
			Plays: []media.TitlePlay{
				{Server: "plex/main", Item: "1", At: now, Watched: true, By: alex},
				{Server: "plex/main", Item: "1", At: now, Watched: true, By: kim, Unclear: true},
			},
		}
		if strings.Contains(when, "requested_by, is") {
			title.Requests = title.Requests[:1]
		}
		snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
		if match, _ := oneRule(t, when).Check(title, snapshot, now); match.State != want {
			t.Errorf("%s: %s, want %s", when, match.State, want)
		}
	}
}

// Someone who starts again shortly after could still be in the same view. Only
// the views that the rule covers matter for that.
func TestRestarts(t *testing.T) {
	now := time.Now()
	alex := media.Person{ID: "a", Name: "Alex"}
	view := func(server, item string, from, to int) media.TitlePlay {
		at := func(minute int) time.Time { return now.Add(time.Duration(minute-300) * time.Minute) }
		return media.TitlePlay{Server: server, Item: item, Start: at(from), At: at(to), Watched: true, Percent: float64(to), By: alex}
	}
	first, second, later := view("plex/main", "1", 0, 50), view("plex/main", "1", 52, 90), view("plex/main", "1", 200, 290)
	other := view("jellyfin/main", "2", 52, 90)
	const once, twice, watched = "{ field: play_count, is: less_than, value: 2 }", "{ field: play_count, is: more_than, value: 1 }", "{ field: watched_by, is: not_empty }"
	for _, tt := range []struct {
		when  string
		plays []media.TitlePlay
		want  rules.State
	}{
		{once, []media.TitlePlay{first, second}, rules.LeftOut},
		{twice, []media.TitlePlay{first, second}, rules.LeftOut},
		{watched, []media.TitlePlay{first, second}, rules.Leaving},
		{twice, []media.TitlePlay{first, second, later}, rules.Leaving},
		{watched, []media.TitlePlay{first, other}, rules.Leaving},
		{once, []media.TitlePlay{first, other}, rules.Leaving},
	} {
		title := &media.Title{
			Kind: media.Movie, Plays: tt.plays, Managed: []media.ManagedItem{{Manager: "radarr/main", HasFiles: true}},
			Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Libraries: []string{"Movies"}}, {Server: "jellyfin/main", ID: "2", Libraries: []string{"Films"}}},
		}
		if match, _ := oneRule(t, tt.when).Check(title, &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}, now); match.State != tt.want {
			t.Errorf("%s with %d views: %s %q, want %s", tt.when, len(tt.plays), match.State, match.Reason, tt.want)
		}
	}
}

// If it isn't known when a title was added, it could be a new copy of one that
// Leavarr deleted.
func TestUndatedCopy(t *testing.T) {
	now := time.Now()
	for _, inRadarr := range []bool{true, false} {
		title := &media.Title{
			Kind:    media.Movie,
			Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}}},
			Plays:   []media.TitlePlay{{Server: "plex/main", Item: "1", At: now.AddDate(0, 0, -50), Watched: true, By: media.Person{ID: "a", Name: "Alex"}}},
		}
		if inRadarr {
			title.Managed = []media.ManagedItem{{Manager: "radarr/main", IDs: media.IDs{TMDB: 5}, HasFiles: true}}
		}
		snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
		rule := oneRule(t, "{ field: watched_by, is: not_empty }", "not_in_manager: skip", "not_in_manager: delete_from_server")
		if match, _ := rule.Check(title, snapshot, now); match.State != rules.Leaving {
			t.Errorf("before a removal: %+v", match)
		}
		title.Removed = []media.Removal{{At: now.AddDate(0, 0, -20)}}
		if match, _ := rule.Check(title, snapshot, now); match.State != rules.LeftOut {
			t.Errorf("after a removal: %+v", match)
		}
		if inRadarr {
			// Radarr can wait for the title since before the removal.
			title.Managed[0].Added = now.AddDate(0, 0, -60)
			if match, _ := rule.Check(title, snapshot, now); match.State != rules.LeftOut {
				t.Errorf("wanted before the removal: %+v", match)
			}
		}
	}
}

// A file without a date could be the newest one.
func TestUndatedEpisode(t *testing.T) {
	const old = "{ field: last_episode_added, is: older_than, value: 30d }"
	b := newPartBench(t, "seasons", old)
	key := media.EpisodeKey{Season: 2, Episode: 1}
	file := b.title.Managed[0].Files[key]
	file.Added = time.Time{}
	b.title.Managed[0].Files[key] = file
	b.check("-o-", "Seasons 1 and 3", "season 2", 40)
	if last := b.title.Managed[0].LastFileAdded(); !last.IsZero() {
		t.Errorf("last = %v", last)
	}
	// It can also be a new file of what Leavarr deleted.
	b = newPartBench(t, "episodes", "{ field: watched_by, is: not_empty }")
	b.watch(2, 1, 50)
	b.title.Managed[0].Files[key] = file
	b.title.Removed = []media.Removal{{Manager: "sonarr/main", At: b.now.AddDate(0, 0, -20), Episodes: []media.EpisodeKey{key}}}
	b.check("++o+++", "Season 2 episode 1", "", 70)
}

// An episode that Sonarr doesn't know could be one that was watched already.
func TestUnknownEpisodes(t *testing.T) {
	for when, want := range map[string]rules.State{
		"{ field: episodes_watched, is: more_than, value: 1 }":                        rules.LeftOut,
		"{ field: episodes_watched, is: more_than, value: 0 }":                        rules.Leaving,
		"{ field: play_count, is: more_than, value: 1 }":                              rules.Leaving,
		"{ field: watched_every_episode, is: contains_any, other: requested_by }":     rules.Stays,
		"{ not: { field: episodes_watched, is: less_than, value: 2 } }":               rules.LeftOut,
		"{ field: watched_by, is: contains_any, other: requested_by }":                rules.Leaving,
		"{ not: { field: last_watched, is: newer_than, value: 5d } }":                 rules.Leaving,
		"{ not: { field: last_watched, is: newer_than, value: 90d } }":                rules.Stays,
		"{ all: [{ field: episodes_watched, is: equals, value: 1 }, " + always + "]}": rules.LeftOut,
	} {
		if strings.Contains(when, "all:") {
			when = strings.ReplaceAll(when, always, "{ field: requested, is: equals, value: true }")
		}
		b := newPartBench(t, "seasons", always)
		b.list = []rules.Rule{*oneRule(t, when, "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:")}
		b.title.Requests = []media.TitleRequest{{By: media.Person{ID: "a", Name: "Alex"}}}
		b.watch(1, 1, 20)
		b.watch(9, 9, 10)
		if match, _ := b.list[0].Check(b.title, b.snapshot, b.now); match.State != want {
			t.Errorf("%s: %s, want %s, %+v", when, match.State, want, match.Trace)
		}
	}
}

// Two views without a number can be of two episodes, also of a series that only a
// media server has.
func TestViewsWithoutNumbers(t *testing.T) {
	now := time.Now()
	for episode, want := range map[media.EpisodeKey]rules.State{
		{Season: 1, Episode: 1}:                           rules.Leaving,
		{Season: 1, Episode: media.NoNumber}:              rules.LeftOut,
		{Season: media.NoNumber, Episode: media.NoNumber}: rules.LeftOut,
	} {
		rule := oneRule(t, "{ field: episodes_watched, is: less_than, value: 2 }", "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:", "not_in_manager: skip", "not_in_manager: delete_from_server")
		title := &media.Title{Kind: media.Series, Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Series, IDs: media.IDs{TVDB: 5}, Libraries: []string{"Shows"}, Size: 5}}}
		for days := range 2 {
			title.Plays = append(title.Plays, media.TitlePlay{Server: "plex/main", Item: "1", By: media.Person{ID: "a"}, Watched: true, Episode: episode, At: now.AddDate(0, 0, -20-days)})
		}
		if match, _ := rule.Check(title, &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}, now); match.State != want {
			t.Errorf("%v: %s, want %s, %+v", episode, match.State, want, match)
		}
	}
}

// Views of deleted episodes don't make the whole series leave.
func TestSeriesDownloadedAgain(t *testing.T) {
	b := newPartBench(t, "seasons", always)
	b.list = []rules.Rule{*oneRule(t, "{ field: play_count, is: more_than, value: 0 }", "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:")}
	b.watch(1, 1, 200)
	if match, _ := b.list[0].Check(b.title, b.snapshot, b.now); match.State != rules.Leaving {
		t.Errorf("match = %+v", match)
	}
	b.title.Removed = []media.Removal{{Manager: "sonarr/main", Episodes: []media.EpisodeKey{{Season: 1, Episode: 1}}, At: b.now.AddDate(0, 0, -150)}}
	if match, _ := b.list[0].Check(b.title, b.snapshot, b.now); match.State != rules.Stays {
		t.Errorf("match = %+v", match)
	}
}

// Only what the rule covers matters for how long it matches.
func TestReplacedUnmanagedCopy(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	list := []rules.Rule{*oneRule(t, always, "not_in_manager: skip", "not_in_manager: delete_from_server", `include: ["*"]`, "include: [Movies]")}
	copyIn := func(id, library string, added time.Time) media.LibraryItem {
		return media.LibraryItem{Server: "plex/main", ID: id, Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{library}, Added: added}
	}
	title := &media.Title{Kind: media.Movie, Library: []media.LibraryItem{copyIn("1", "Movies", ago(400)), copyIn("2", "Classics", ago(400))}}
	snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
	countdowns := rules.Count(list, snapshot, nil, ago(100))
	for what, tt := range map[string]struct{ movies, classics, want time.Time }{
		"nothing":      {ago(400), ago(400), ago(100)},
		"other copy":   {ago(400), ago(1), ago(100)},
		"covered copy": {ago(1), ago(400), now},
		"wrong date":   {now.AddDate(4, 0, 0), ago(400), ago(100)},
	} {
		title.Library = []media.LibraryItem{copyIn("1", "Movies", tt.movies), copyIn("2", "Classics", tt.classics)}
		rules.SetSince(list, snapshot, rules.Count(list, snapshot, countdowns, now), now)
		if got := title.Since["Test"]; !got.Equal(tt.want) {
			t.Errorf("%s replaced: since %v, want %v", what, got, tt.want)
		}
	}
}

// A new copy starts over, also if its date is wrong or older than the others.
func TestNewTargetsStartOver(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	list := []rules.Rule{*oneRule(t, always, "not_in_manager: skip", "not_in_manager: delete_from_server")}
	copyOf := func(id string, tmdb int, added time.Time) media.LibraryItem {
		return media.LibraryItem{Server: "plex/main", ID: id, Kind: media.Movie, IDs: media.IDs{TMDB: tmdb}, Libraries: []string{"Movies"}, Added: added}
	}
	for what, tt := range map[string]struct {
		library []media.LibraryItem
		want    time.Time
	}{
		"same":             {[]media.LibraryItem{copyOf("1", 5, ago(400))}, ago(100)},
		"another copy":     {[]media.LibraryItem{copyOf("1", 5, ago(400)), copyOf("2", 5, ago(400))}, now},
		"replaced":         {[]media.LibraryItem{copyOf("2", 5, ago(400))}, now},
		"another title":    {[]media.LibraryItem{copyOf("1", 6, ago(400))}, now},
		"date without use": {[]media.LibraryItem{copyOf("1", 5, ago(1)), copyOf("2", 5, now.AddDate(9, 0, 0))}, now},
	} {
		title := &media.Title{Kind: media.Movie, Library: []media.LibraryItem{copyOf("1", 5, ago(400))}}
		snapshot := &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}
		countdowns := rules.Count(list, snapshot, nil, ago(100))
		title.Library = tt.library
		rules.SetSince(list, snapshot, countdowns, now)
		if got, ok := title.Since["Test"]; ok != tt.want.Before(now) {
			t.Errorf("%s: since %v before it is counted", what, got)
		}
		rules.SetSince(list, snapshot, rules.Count(list, snapshot, countdowns, now), now)
		if got := title.Since["Test"]; !got.Equal(tt.want) {
			t.Errorf("%s: since %v, want %v", what, got, tt.want)
		}
	}

	b := newPartBench(t, "seasons", always)
	countdowns := rules.Count(b.list, b.snapshot, nil, ago(100))
	season := func(suffix string) time.Time {
		rules.SetSince(b.list, b.snapshot, rules.Count(b.list, b.snapshot, countdowns, now), now)
		return b.title.PartSince[media.RuleKey{Rule: b.list[0].Name, Key: suffix}]
	}
	files := b.title.Managed[0].Files
	files[media.EpisodeKey{Season: 1, Episode: 1}] = media.EpisodeFile{ID: 90, EpisodeID: 102, Size: 10}
	if got := season("/s1"); !got.Equal(ago(100)) {
		t.Errorf("a better file: since %v", got)
	}
	files[media.EpisodeKey{Season: 1, Episode: 3}] = media.EpisodeFile{ID: 91, EpisodeID: 191, Size: 10}
	if got := season("/s1"); !got.Equal(now) {
		t.Errorf("a new episode: since %v, want a new start", got)
	}
	if got := season("/s2"); !got.Equal(ago(100)) {
		t.Errorf("another season: since %v", got)
	}
}

// The time of what is protected doesn't run, also if the rest leaves meanwhile.
func TestProtectedPartStartsOver(t *testing.T) {
	kept := []media.Protection{{Season: number(1), Episode: number(2), State: media.Approved}, {Season: number(2), Episode: number(1), State: media.Approved}}
	for _, kind := range []string{"seasons", "series"} {
		b := newPartBench(t, "seasons", always)
		if kind == "series" {
			b.list = []rules.Rule{*oneRule(t, always, "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:")}
		}
		start := b.now.AddDate(0, 0, -100)
		since := func(countdowns map[media.RuleKey]time.Time, suffix string) time.Time {
			rules.SetSince(b.list, b.snapshot, countdowns, b.now)
			if kind == "series" {
				return b.title.Since[b.list[0].Name]
			}
			return b.title.PartSince[media.RuleKey{Rule: b.list[0].Name, Key: suffix}]
		}
		b.title.Protections = kept
		countdowns := rules.Count(b.list, b.snapshot, nil, start)
		if got := since(countdowns, "/s1"); !got.Equal(start) {
			t.Errorf("%s: since %v while a part is protected", kind, got)
		}
		// One ends and the other one stays.
		b.title.Protections = kept[1:]
		if got := since(countdowns, "/s1"); !got.IsZero() {
			t.Errorf("%s: since %v before it is counted", kind, got)
		}
		countdowns = rules.Count(b.list, b.snapshot, countdowns, b.now)
		if got := since(countdowns, "/s1"); !got.Equal(b.now) {
			t.Errorf("%s: since %v, want a new start", kind, got)
		}
		if got := since(rules.Count(b.list, b.snapshot, countdowns, b.now.AddDate(0, 0, 1)), "/s1"); !got.Equal(b.now) {
			t.Errorf("%s: since %v, want the same start", kind, got)
		}

		// A request that is denied changes nothing.
		b.title.Protections = nil
		countdowns = rules.Count(b.list, b.snapshot, nil, start)
		b.title.Protections = []media.Protection{{Season: number(1), Episode: number(2), State: media.Pending}}
		countdowns = rules.Count(b.list, b.snapshot, countdowns, b.now)
		b.title.Protections[0].State = media.Denied
		if got := since(countdowns, "/s1"); !got.Equal(start) {
			t.Errorf("%s: since %v after a denied request, want %v", kind, got, start)
		}
	}
}

// What waited for approval since before the countdown hasn't had one of its own.
func TestDeniedPartStartsOver(t *testing.T) {
	b := newPartBench(t, "seasons", always)
	b.list = []rules.Rule{*oneRule(t, always, "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:")}
	since := func(countdowns map[media.RuleKey]time.Time) time.Time {
		rules.SetSince(b.list, b.snapshot, countdowns, b.now)
		return b.title.Since[b.list[0].Name]
	}
	start := b.now.AddDate(0, 0, -100)
	b.title.Protections = []media.Protection{{Season: number(1), State: media.Pending}}
	countdowns := rules.Count(b.list, b.snapshot, nil, start)
	countdowns = rules.Count(b.list, b.snapshot, countdowns, start.AddDate(0, 0, 1))
	if got := since(countdowns); !got.Equal(start) {
		t.Errorf("since %v while a part waits, want %v", got, start)
	}
	b.title.Protections[0].State = media.Denied
	if got := since(countdowns); !got.IsZero() {
		t.Errorf("since %v right after the refusal", got)
	}
	if got := since(rules.Count(b.list, b.snapshot, countdowns, b.now)); !got.Equal(b.now) {
		t.Errorf("since %v, want a new start", got)
	}
}

// The file of a protected episode can be missing for a while.
func TestProtectedFileComesBack(t *testing.T) {
	b := newPartBench(t, "seasons", always)
	b.list = []rules.Rule{*oneRule(t, always, "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:")}
	start, episode := b.now.AddDate(0, 0, -100), media.EpisodeKey{Season: 1, Episode: 2}
	b.title.Protections = []media.Protection{{Season: number(1), Episode: number(2), State: media.Approved}}
	countdowns := rules.Count(b.list, b.snapshot, nil, start)
	files := b.title.Managed[0].Files
	file := files[episode]
	delete(files, episode)
	for day := range 3 {
		countdowns = rules.Count(b.list, b.snapshot, countdowns, start.AddDate(0, 0, day))
	}
	files[episode], b.title.Protections = file, nil
	countdowns = rules.Count(b.list, b.snapshot, countdowns, b.now)
	rules.SetSince(b.list, b.snapshot, countdowns, b.now)
	if got := b.title.Since[b.list[0].Name]; !got.Equal(b.now) {
		t.Errorf("since %v, want a new start", got)
	}
}

// If it isn't sure that a removal was of this title, neither is what was seen
// before it.
func TestUnsureRemoval(t *testing.T) {
	now := time.Now()
	title := &media.Title{
		Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}, Added: now.AddDate(0, 0, -10)}},
		Plays: []media.TitlePlay{{Server: "plex/main", At: now.AddDate(0, 0, -100), Watched: true, By: media.Person{ID: "a"}}},
	}
	for _, when := range []string{"{ field: last_watched, is: empty }", "{ field: play_count, is: more_than, value: 0 }"} {
		rule := oneRule(t, when, "not_in_manager: skip", "not_in_manager: delete_from_server")
		title.Removed = []media.Removal{{At: now.AddDate(0, 0, -50), Unsure: true}}
		if match, _ := rule.Check(title, &media.Snapshot{Covered: covered}, now); match.State != rules.LeftOut {
			t.Errorf("%s: %+v", when, match)
		}

		b := newPartBench(t, "episodes", when)
		b.watch(1, 1, 200)
		first := media.EpisodeKey{Season: 1, Episode: 1}
		b.title.Removed = []media.Removal{{Manager: "sonarr/main", Episodes: []media.EpisodeKey{first}, At: b.now.AddDate(0, 0, -150), Unsure: true}}
		match, _ := b.list[0].Check(b.title, b.snapshot, b.now)
		for _, part := range match.Parts {
			if part.Season == 1 && part.Episode == 1 && part.State != rules.LeftOut {
				t.Errorf("%s: part = %+v", when, part)
			}
		}
	}
}

// Nothing is left of what was seen in a deleted file, and a view without a known
// episode can be of one.
func TestViewsOfDeletedEpisodes(t *testing.T) {
	b := newPartBench(t, "seasons", "{ field: play_count, is: more_than, value: 0 }")
	b.title.Removed = []media.Removal{{Manager: "sonarr/main", Episodes: []media.EpisodeKey{{Season: 1, Episode: 1}}, At: b.now.AddDate(0, 0, -50)}}
	b.watch(1, 1, 60)
	delete(b.title.Managed[0].Files, media.EpisodeKey{Season: 1, Episode: 1})
	if match, _ := b.list[0].Check(b.title, b.snapshot, b.now); match.State != rules.Stays {
		t.Errorf("match = %+v", match)
	}
	b.list = []rules.Rule{*oneRule(t, "{ field: play_count, is: more_than, value: 0 }", "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:")}
	for days, want := range map[int]rules.State{60: rules.LeftOut, 40: rules.Leaving} {
		b.title.Plays = nil
		b.watch(1, 99, days)
		if match, _ := b.list[0].Check(b.title, b.snapshot, b.now); match.State != want {
			t.Errorf("seen %d days ago: %+v, want %s", days, match, want)
		}
	}
}

// Nothing tells whether copies of one size are the same files.
func TestSizeOfCopies(t *testing.T) {
	rule := oneRule(t, always, "not_in_manager: skip", "not_in_manager: delete_from_server", "[plex/main]", "[plex/main, jellyfin/main]")
	for jellyfin, want := range map[int64]int64{7: 13, 6: 12} {
		title := &media.Title{Kind: media.Movie, Library: []media.LibraryItem{
			{Server: "plex/main", ID: "1", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}, Size: 6},
			{Server: "jellyfin/main", ID: "2", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}, Size: jellyfin},
		}}
		if match, _ := rule.Check(title, &media.Snapshot{Covered: covered}, time.Now()); match.Size != want {
			t.Errorf("size = %d, want %d", match.Size, want)
		}
	}
}

// A season that Leavarr deleted and that was downloaded again is new.
func TestDownloadedAgain(t *testing.T) {
	b := newPartBench(t, "seasons", "{ field: watched_every_episode, is: contains_any, other: requested_by }")
	b.title.Requests = []media.TitleRequest{{By: media.Person{ID: "a", Name: "Alex"}}}
	b.watch(1, 1, 200)
	b.watch(1, 2, 200)
	b.check("-++", "Season 1", "seasons 2 and 3", 20)
	first := []media.EpisodeKey{{Season: 1, Episode: 1}, {Season: 1, Episode: 2}}
	b.title.Removed = []media.Removal{{Manager: "sonarr/main", Episodes: first, At: b.now.AddDate(0, 0, -150)}}
	b.check("+++", "", "", 70)
	b.watch(1, 1, 10)
	b.watch(1, 2, 10)
	b.check("-++", "Season 1", "seasons 2 and 3", 20)

	// Another manager's copy, and a file from before that, aren't new.
	b.title.Plays = b.title.Plays[:2]
	b.title.Removed[0].Manager = "sonarr/other"
	b.check("-++", "Season 1", "seasons 2 and 3", 20)
	b.title.Removed[0].Manager, b.title.Removed[0].At = "sonarr/main", b.now.AddDate(0, 0, -20)
	b.check("-++", "Season 1", "seasons 2 and 3", 20)
}

func TestUnmanagedAddedAgain(t *testing.T) {
	now := time.Now()
	rule := oneRule(t, "{ field: watched_by, is: not_empty }", "not_in_manager: skip", "not_in_manager: delete_from_server")
	title := &media.Title{
		Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}, Added: now.AddDate(0, 0, -10)}},
		Plays: []media.TitlePlay{{Server: "plex/main", At: now.AddDate(0, 0, -100), Watched: true, By: media.Person{ID: "a"}}},
	}
	for days, want := range map[int]rules.State{50: rules.Stays, 5: rules.Leaving, 200: rules.Leaving} {
		title.Removed = []media.Removal{{At: now.AddDate(0, 0, -days)}}
		if match, _ := rule.Check(title, &media.Snapshot{Covered: covered}, now); match.State != want {
			t.Errorf("deleted %d days ago: %s, want %s", days, match.State, want)
		}
	}
}

func TestLeavingSize(t *testing.T) {
	b := newPartBench(t, "seasons", always)
	b.list = []rules.Rule{*oneRule(t, always, "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:")}
	// Sonarr's own number can be outdated.
	b.title.Managed[0].Size = 30
	b.title.Protections = []media.Protection{{Season: number(1)}}
	match, _ := b.list[0].Check(b.title, b.snapshot, b.now)
	if match.State != rules.Leaving || match.Size != 50 || !match.SizeKnown {
		t.Errorf("%s, %d bytes, known %t, want 50 bytes", match.State, match.Size, match.SizeKnown)
	}
	key := media.EpisodeKey{Season: 2, Episode: 1}
	file := b.title.Managed[0].Files[key]
	file.Size = 0
	b.title.Managed[0].Files[key] = file
	if match, _ = b.list[0].Check(b.title, b.snapshot, b.now); match.SizeKnown {
		t.Error("the size counts as known without the size of a file")
	}
}

// A season with a protected episode only counts what leaves.
func TestSizeOfPart(t *testing.T) {
	b := newPartBench(t, "seasons", "{ field: newer_seasons, is: more_than, value: 0 }")
	b.title.Protections = []media.Protection{{Season: number(1), Episode: number(2)}}
	if match := b.check("--+", "Seasons 1 and 2", "season 3", 30); match.Parts[0].Size != 10 || match.Parts[1].Size != 20 {
		t.Errorf("parts = %+v", match.Parts)
	}

	// A file with episodes of both seasons counts once.
	b.title.Protections = nil
	files := b.title.Managed[0].Files
	files[media.EpisodeKey{Season: 2, Episode: 1}] = files[media.EpisodeKey{Season: 1, Episode: 2}]
	if match := b.check("--+", "Seasons 1 and 2", "season 3", 30); match.Parts[0].Size+match.Parts[1].Size != 30 {
		t.Errorf("parts = %+v", match.Parts)
	}
}

func TestDecisionWhileFileMissing(t *testing.T) {
	for _, decision := range []media.ProtectionState{media.Approved, media.Denied} {
		for _, season := range []bool{false, true} {
			b := newPartBench(t, "seasons", always)
			b.list = []rules.Rule{*oneRule(t, always, "movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:")}
			start := b.now.AddDate(0, 0, -100)
			counts := rules.Count(b.list, b.snapshot, nil, start)
			p := media.Protection{Season: number(1), State: media.Pending}
			if !season {
				p.Episode = number(2)
			}
			b.title.Protections = []media.Protection{p}
			count := func(day int) { counts = rules.Count(b.list, b.snapshot, counts, start.AddDate(0, 0, day)) }
			count(1)
			item := &b.title.Managed[0]
			key := media.EpisodeKey{Season: 1, Episode: 2}
			file := item.Files[key]
			delete(item.Files, key)
			delete(item.Known, key)
			count(2)
			b.title.Protections[0].State = decision
			b.title.Protections[0].Until = start.AddDate(0, 0, 5)
			count(3)
			count(6)
			item.Files[key], item.Known[key] = file, true
			count(100)
			rules.SetSince(b.list, b.snapshot, counts, b.now)
			want := start
			if decision == media.Approved {
				want = b.now
			}
			if got := b.title.Since[b.list[0].Name]; !got.Equal(want) {
				t.Errorf("%s season=%v: since %v, want %v", decision, season, got, want)
			}
			_, plan := b.list[0].Due(b.title, b.snapshot, b.now)
			if (plan != nil && plan.Deletes()) != (decision == media.Denied) {
				t.Errorf("%s season=%v: plan %+v", decision, season, plan)
			}
		}
	}
}

func TestPlayAcrossRemoval(t *testing.T) {
	now := time.Now()
	removed := now.AddDate(0, 0, -150)
	play := media.TitlePlay{Server: "plex/main", Start: removed.Add(-time.Hour), At: removed.Add(time.Hour), Watched: true, By: media.Person{ID: "a"}}
	for _, when := range []string{"{ field: watched_by, is: not_empty }", "{ field: last_watched, is: empty }", "{ field: play_count, is: more_than, value: 0 }"} {
		for _, unsure := range []bool{false, true} {
			title := &media.Title{Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}, Added: removed.Add(time.Minute)}}, Plays: []media.TitlePlay{play}, Removed: []media.Removal{{At: removed, Unsure: unsure}}}
			rule := oneRule(t, when, "not_in_manager: skip", "not_in_manager: delete_from_server")
			if match, _ := rule.Check(title, &media.Snapshot{Covered: covered}, now); match.State != rules.LeftOut {
				t.Errorf("%s unsure=%v: movie %s", when, unsure, match.State)
			}
			title.Managed = []media.ManagedItem{{Manager: "radarr/main", Kind: media.Movie, HasFiles: true, Added: removed.Add(time.Minute)}}
			title.Plays[0].Start = time.Time{}
			if match, _ := rule.Check(title, &media.Snapshot{Covered: covered}, now); match.State != rules.LeftOut {
				t.Errorf("%s unsure=%v: managed movie without a start %s", when, unsure, match.State)
			}
			b := newPartBench(t, "episodes", when)
			key := media.EpisodeKey{Season: 1, Episode: 2}
			b.title.Plays = []media.TitlePlay{play}
			b.title.Plays[0].Episode = key
			b.title.Removed = []media.Removal{{At: removed, Manager: "sonarr/main", Episodes: []media.EpisodeKey{key}, Unsure: unsure}}
			match, _ := b.list[0].Check(b.title, b.snapshot, b.now)
			found := false
			for _, part := range match.Parts {
				if part.Season == 1 && part.Episode == 2 {
					found = true
					if part.State != rules.LeftOut {
						t.Errorf("%s unsure=%v: episode %s", when, unsure, part.State)
					}
				}
			}
			if !found {
				t.Fatal("missing episode")
			}
		}
	}
}

func TestInferredOverlapDoesNotDecidePlayCount(t *testing.T) {
	now := time.Now()
	first := media.Play{Source: "a", Server: "plex/main", ItemID: "1", Kind: media.Movie, Start: now.Add(-46 * time.Minute), At: now.Add(-46 * time.Minute), Open: true, By: media.Account{Keys: []string{"plex:42"}}}
	second := first
	second.Source, second.Start, second.At, second.Open = "b", now.Add(-42*time.Minute), now, false
	snapshot := media.Build(media.Sources{
		Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}}},
		Managed: []media.ManagedItem{{Manager: "radarr/main", Kind: media.Movie, IDs: media.IDs{TMDB: 5}, HasFiles: true}},
		Plays:   []media.Play{first, second}, Covered: covered,
	})
	for _, when := range []string{"{ field: play_count, is: less_than, value: 2 }", "{ field: play_count, is: more_than, value: 1 }"} {
		if match, _ := oneRule(t, when).Check(snapshot.Titles[0], snapshot, now); match.State != rules.LeftOut {
			t.Errorf("%s: %s", when, match.State)
		}
	}
}
