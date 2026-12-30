package rules_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

var bothServers = []string{"[plex/main]", "[plex/main, jellyfin/main]"}

func seriesRule(t *testing.T, when string, replace ...string) *rules.Rule {
	t.Helper()
	return oneRule(t, when, append(append([]string{
		"for: movies", "for: series", "radarr/main", "sonarr/main", "still_seeding: ignore", "still_seeding: ignore\n    returning_series: ignore",
	}, bothServers...), replace...)...)
}

// match returns what the rule means for the title in the manager.
func matchOf(t *testing.T, rule *rules.Rule, src media.Sources) rules.Match {
	t.Helper()
	if src.Covered == nil {
		src.Covered = covered
	}
	snapshot := media.Build(src)
	for _, title := range snapshot.Titles {
		if len(title.Managed) > 0 {
			match, ok := rule.Check(title, snapshot, time.Now())
			if !ok {
				t.Fatal("the rule isn't about the title")
			}
			return match
		}
	}
	t.Fatal("no title is managed")
	return rules.Match{}
}

// Without a common ID, the copies of two servers are two titles, and what
// happens with one isn't known of the other.
func TestDoubles(t *testing.T) {
	const could = "could be the same title"
	movie := func(name string, year int, ids media.IDs, file string, size string) media.LibraryItem {
		return media.LibraryItem{Kind: media.Movie, Title: name, Year: year, IDs: ids, OnDisk: []string{file}, Files: []string{"1:" + size}}
	}
	series := func(name string, ids media.IDs, folder string) media.LibraryItem {
		return media.LibraryItem{Kind: media.Series, Title: name, IDs: ids, OnDisk: []string{folder}}
	}
	for what, tt := range map[string]struct {
		jellyfin media.LibraryItem
		held     bool
	}{
		"movie without IDs":           {movie("The Film", 2000, media.IDs{}, "", "0"), true},
		"movie of the next year":      {movie("the film!", 2001, media.IDs{}, "", "0"), true},
		"movie without a year":        {movie("The Film", 0, media.IDs{}, "", "0"), true},
		"remake":                      {movie("The Film", 2020, media.IDs{}, "", "0"), false},
		"movie with another ID":       {movie("The Film", 2000, media.IDs{TMDB: 9}, "other.mkv", "7"), false},
		"file of the same name":       {movie("Le film", 0, media.IDs{}, "film.mkv", "0"), true},
		"file of the same size":       {movie("Le film", 0, media.IDs{}, "", "5"), true},
		"wrong ID for the same file":  {movie("Le film", 1990, media.IDs{TMDB: 9}, "film.mkv", "5"), true},
		"another movie":               {movie("Other", 2000, media.IDs{TMDB: 9}, "other.mkv", "7"), false},
		"series with other IDs":       {series("The Show", media.IDs{IMDB: "tt5"}, ""), true},
		"series in the same folder":   {series("Shingeki", media.IDs{}, "the show"), true},
		"another series":              {series("Other", media.IDs{}, "other"), false},
		"series with the same name":   {series("The Show", media.IDs{TVDB: 9}, "the show (us)"), false},
		"series with the wrong match": {series("Other", media.IDs{TVDB: 9}, "the show"), true},
	} {
		tt.jellyfin.Server, tt.jellyfin.ID, tt.jellyfin.Libraries = "jellyfin/main", "j", []string{"All"}
		rule := oneRule(t, always, bothServers...)
		plex := movie("The Film", 2000, media.IDs{TMDB: 5}, "film.mkv", "5")
		managed := media.ManagedItem{Manager: "radarr/main", ID: 1, Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 5}, HasFiles: true, OnDisk: "film.mkv", FileSize: 5}
		if tt.jellyfin.Kind == media.Series {
			rule = seriesRule(t, always)
			plex = series("The Show", media.IDs{TVDB: 5}, "the show")
			managed = media.ManagedItem{Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true, OnDisk: "the show"}
		}
		plex.Server, plex.ID, plex.Libraries = "plex/main", "p", []string{"All"}
		match := matchOf(t, rule, media.Sources{Library: []media.LibraryItem{plex, tt.jellyfin}, Managed: []media.ManagedItem{managed}})
		if held := match.State == rules.LeftOut && strings.Contains(match.Reason, "Jellyfin "+could); held != tt.held || (!held && match.State != rules.Leaving) {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
	}
}

// Sonarr deletes the files of a copy that the rule doesn't cover too.
func TestSharedWithOtherLibrary(t *testing.T) {
	for what, tt := range map[string]struct {
		folder  string
		library string
		covered map[string]bool
		reason  string
	}{
		"same folder":         {"the show", "Anime", covered, "It is also in a library on Jellyfin that the rule doesn't cover"},
		"unknown folder":      {"", "Anime", covered, "It is also in a library on Jellyfin that the rule doesn't cover"},
		"in both libraries":   {"the show", "Shows,Anime", covered, "It is also in a library on Jellyfin that the rule doesn't cover"},
		"own folder":          {"the show 4k", "Anime", covered, ""},
		"both covered":        {"the show", "Shows", covered, ""},
		"missing watch data":  {"the show 4k", "Anime", map[string]bool{"plex/main": true}, "Missing watch data"},
		"missing in included": {"the show", "Shows", map[string]bool{"plex/main": true}, "Missing watch data"},
	} {
		item := func(server, library, folder string) media.LibraryItem {
			return media.LibraryItem{Server: server, ID: "1", Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, Libraries: strings.Split(library, ","), OnDisk: []string{folder}}
		}
		rule := seriesRule(t, "{ field: last_watched, is: empty }", `include: ["*"]`, "include: [Shows]")
		match := matchOf(t, rule, media.Sources{
			Library: []media.LibraryItem{item("plex/main", "Shows", "the show"), item("jellyfin/main", tt.library, tt.folder)},
			Managed: []media.ManagedItem{{Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true, OnDisk: "the show"}},
			Covered: tt.covered,
		})
		if match.Reason != tt.reason || (match.State == rules.Leaving) != (tt.reason == "") {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
	}
}

// listed returns the episodes as a media server lists them.
func listed(episodes map[media.EpisodeKey]bool) map[string][]media.EpisodeKey {
	list := map[string][]media.EpisodeKey{}
	for episode := range episodes {
		list[fmt.Sprint(episode)] = []media.EpisodeKey{episode}
	}
	return list
}

// Two servers can give one episode two numbers.
func TestEpisodesOnTwoServers(t *testing.T) {
	const every = "{ field: watched_every_episode, is: not_empty }"
	play := func(server string, episode int) media.Play {
		return media.Play{
			Server: server, ItemID: "1", Kind: media.Series, By: media.Account{Keys: []string{"plex:1"}, Name: "Alex"},
			At: time.Now().AddDate(0, 0, -episode), Watched: true, Percent: 100, Episode: media.EpisodeKey{Season: 1, Episode: episode},
			EpisodeID: fmt.Sprint(media.EpisodeKey{Season: 1, Episode: episode}),
		}
	}
	plex, jellyfin := "plex/main", "jellyfin/main"
	for what, tt := range map[string]struct {
		when  string
		plays []media.Play
		want  rules.State
	}{
		"one on each":           {every, []media.Play{play(plex, 1), play(jellyfin, 2)}, rules.LeftOut},
		"both on one":           {every, []media.Play{play(plex, 1), play(plex, 2)}, rules.Leaving},
		"both, and one again":   {every, []media.Play{play(plex, 1), play(plex, 2), play(jellyfin, 1)}, rules.Leaving},
		"the same on each":      {every, []media.Play{play(plex, 1), play(jellyfin, 1)}, rules.Stays},
		"count, one on each":    {"{ field: episodes_watched, is: more_than, value: 1 }", []media.Play{play(plex, 1), play(jellyfin, 2)}, rules.LeftOut},
		"count, at least one":   {"{ field: episodes_watched, is: more_than, value: 0 }", []media.Play{play(plex, 1), play(jellyfin, 2)}, rules.Leaving},
		"count, both on one":    {"{ field: episodes_watched, is: more_than, value: 1 }", []media.Play{play(plex, 1), play(plex, 2)}, rules.Leaving},
		"count, nobody watched": {"{ field: episodes_watched, is: equals, value: 0 }", nil, rules.Leaving},
	} {
		src := media.Sources{Plays: tt.plays, Managed: []media.ManagedItem{{
			Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true,
			Episodes: map[media.EpisodeKey]bool{{Season: 1, Episode: 1}: true, {Season: 1, Episode: 2}: true},
			Known:    map[media.EpisodeKey]bool{{Season: 1, Episode: 1}: true, {Season: 1, Episode: 2}: true},
		}}}
		for _, server := range []string{plex, jellyfin} {
			src.Library = append(src.Library, media.LibraryItem{Server: server, ID: "1", Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, Libraries: []string{"Shows"}, Episodes: listed(src.Managed[0].Episodes)})
		}
		match := matchOf(t, seriesRule(t, tt.when), src)
		if match.State != tt.want || (tt.want == rules.LeftOut && !strings.HasPrefix(match.Reason, "Watched on several servers")) {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
	}
}

// Only views of the files that a server has now make sure that every episode was
// watched.
func TestEveryFileWatched(t *testing.T) {
	first, second, special := media.EpisodeKey{Season: 1, Episode: 1}, media.EpisodeKey{Season: 1, Episode: 2}, media.EpisodeKey{Season: 0, Episode: 1}
	both := map[media.EpisodeKey]bool{first: true, second: true}
	for what, tt := range map[string]struct {
		library []map[string][]media.EpisodeKey
		want    rules.State
	}{
		"same files":             {[]map[string][]media.EpisodeKey{{"1": {first}, "2": {second}}}, rules.Leaving},
		"and a special":          {[]map[string][]media.EpisodeKey{{"1": {first}, "2": {second}, "3": {special}}}, rules.Leaving},
		"another file":           {[]map[string][]media.EpisodeKey{{"9": {first}, "2": {second}}}, rules.LeftOut},
		"another file too":       {[]map[string][]media.EpisodeKey{{"1": {first}, "9": {first}, "2": {second}}}, rules.LeftOut},
		"special is in the file": {[]map[string][]media.EpisodeKey{{"1": {first}, "2": {second}, "3": {special, second}}}, rules.LeftOut},
		"copy with other files":  {[]map[string][]media.EpisodeKey{{"1": {first}, "2": {second}}, {"8": {first}, "9": {second}}}, rules.Leaving},
		"files in two copies":    {[]map[string][]media.EpisodeKey{{"1": {first}, "9": {second}}, {"8": {first}, "2": {second}}}, rules.LeftOut},
	} {
		src := media.Sources{Managed: []media.ManagedItem{{Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true, Episodes: both, Known: both}}}
		for i, episodes := range tt.library {
			src.Library = append(src.Library, media.LibraryItem{Server: "plex/main", ID: fmt.Sprint("s", i), Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, Libraries: []string{"Shows"}, Episodes: episodes})
		}
		for id, episode := range map[string]media.EpisodeKey{"1": first, "2": second} {
			src.Plays = append(src.Plays, media.Play{Server: "plex/main", ItemID: "s0", Kind: media.Series, By: media.Account{Keys: []string{"plex:1"}, Name: "Alex"}, At: time.Now(), Watched: true, Episode: episode, EpisodeID: id})
		}
		for _, is := range []string{"not_empty", "empty"} {
			want := tt.want
			if is == "empty" && want == rules.Leaving {
				want = rules.Stays
			}
			if match := matchOf(t, seriesRule(t, "{ field: watched_every_episode, is: "+is+" }"), src); match.State != want || (want == rules.LeftOut && match.Reason != "Plex has other files now than when it was watched") {
				t.Errorf("%s, %s: %s %q", what, is, match.State, match.Reason)
			}
		}
	}
}

// If a server has an episode more in a season, its numbers are of other episodes.
func TestEpisodesInAnotherOrder(t *testing.T) {
	episodes := func(numbers ...int) map[media.EpisodeKey]bool {
		list := map[media.EpisodeKey]bool{}
		for _, number := range numbers {
			list[media.EpisodeKey{Season: number / 100, Episode: number % 100}] = true
		}
		return list
	}
	for what, tt := range map[string]struct {
		onPlex map[media.EpisodeKey]bool
		want   rules.State
	}{
		"same":           {episodes(101, 102), rules.Leaving},
		"with a special": {episodes(1, 101, 102), rules.Leaving},
		"one more":       {episodes(101, 102, 103), rules.LeftOut},
		"other seasons":  {episodes(101, 102, 201), rules.LeftOut},
		"unknown":        {nil, rules.LeftOut},
	} {
		managed := media.ManagedItem{
			Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true,
			Episodes: episodes(101, 102), Known: episodes(1, 101, 102),
		}
		src := media.Sources{
			Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, Libraries: []string{"Shows"}, Episodes: listed(tt.onPlex)}},
			Managed: []media.ManagedItem{managed},
			// Someone also started one elsewhere.
			Plays: []media.Play{{Server: "jellyfin/main", ItemID: "1", Kind: media.Series, By: media.Account{Keys: []string{"plex:2"}, Name: "Kim"}, At: time.Now().AddDate(0, 0, -10), Percent: 10, Episode: media.EpisodeKey{Season: 1, Episode: 1}}},
		}
		src.Library = append(src.Library, media.LibraryItem{Server: "jellyfin/main", ID: "1", Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, Libraries: []string{"Shows"}})
		for number := range 2 {
			src.Plays = append(src.Plays, media.Play{
				Server: "plex/main", ItemID: "1", Kind: media.Series, By: media.Account{Keys: []string{"plex:1"}, Name: "Alex"},
				At: time.Now().AddDate(0, 0, -number), Watched: true, Percent: 100, Episode: media.EpisodeKey{Season: 1, Episode: number + 1},
				EpisodeID: fmt.Sprint(media.EpisodeKey{Season: 1, Episode: number + 1}),
			})
		}
		rule := seriesRule(t, "{ field: watched_every_episode, is: not_empty }")
		match := matchOf(t, rule, src)
		if match.State != tt.want || (tt.want == rules.LeftOut && match.Reason != "Plex and Sonarr don't have the same episodes") {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
	}
}

// The history of an episode has no IDs, and the server that lost the series can
// have called it something else, or have another one of the same name.
func TestViewsOfFormerItems(t *testing.T) {
	show := func(server, id, name string, tvdb int) media.LibraryItem {
		return media.LibraryItem{Server: server, ID: id, Kind: media.Series, Title: name, IDs: media.IDs{TVDB: tvdb}, Libraries: []string{"Shows"}}
	}
	managed := media.ManagedItem{Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Office", IDs: media.IDs{TVDB: 5}, HasFiles: true}
	play := media.Play{Server: "jellyfin/main", ItemID: "gone", Kind: media.Series, Title: "The Office", At: time.Now(), Watched: true, Episode: media.EpisodeKey{Season: 1, Episode: 1}}
	renamed := play
	renamed.Title = "Kontoret"
	former := media.Build(media.Sources{Library: []media.LibraryItem{show("jellyfin/main", "gone", "Any", 5)}})
	// It is remembered over several loads.
	former = media.Build(media.Sources{Before: former})

	for what, tt := range map[string]struct {
		play   media.Play
		former *media.Snapshot
		want   rules.State
		other  int
	}{
		"same name, not remembered":  {play, nil, rules.LeftOut, 1},
		"same name, remembered":      {play, former, rules.LeftOut, 0},
		"other name, remembered":     {renamed, former, rules.LeftOut, 0},
		"other name, not remembered": {renamed, nil, rules.Leaving, 0},
	} {
		src := media.Sources{
			Library: []media.LibraryItem{show("plex/main", "1", "The Office", 5), show("jellyfin/main", "2", "The Office", 6)},
			Managed: []media.ManagedItem{managed}, Plays: []media.Play{tt.play}, Before: tt.former,
		}
		if match := matchOf(t, seriesRule(t, "{ field: last_watched, is: empty }"), src); match.State != tt.want {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
		for _, title := range media.Build(src).Titles {
			if len(title.Managed) == 0 && (len(title.Plays) != tt.other || (tt.other > 0 && !title.Plays[0].Unclear)) {
				t.Errorf("%s: plays of the other series = %+v", what, title.Plays)
			}
		}
	}
}

// A recent view stays known when its server doesn't list the title any more.
func TestViewOnServerThatLostIt(t *testing.T) {
	for _, year := range []int{2000, 2001, 1999, 0} {
		match := matchOf(t, oneRule(t, "{ field: last_watched, is: empty }", bothServers...), media.Sources{
			Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}}},
			Managed: []media.ManagedItem{{Manager: "radarr/main", ID: 1, Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 5}, HasFiles: true}},
			Plays:   []media.Play{{Server: "jellyfin/main", ItemID: "gone", Kind: media.Movie, Title: "The Film", Year: year, At: time.Now(), Watched: true}},
		})
		if match.State != rules.LeftOut || match.Reason != "Not known which of its views count" {
			t.Errorf("year %d: %s %q", year, match.State, match.Reason)
		}
	}
}
