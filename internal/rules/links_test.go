package rules_test

import (
	"slices"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

// loads builds one snapshot after the other, each a day later than the one
// before. The last one is of now.
func loads(t *testing.T, list ...media.Sources) *media.Snapshot {
	t.Helper()
	var last *media.Snapshot
	for i, src := range list {
		src.Before, src.At, src.Covered = last, time.Now().AddDate(0, 0, i+1-len(list)), covered
		if last = media.Build(src); i < len(list)-1 {
			last = stored(t, last)
		}
	}
	return last
}

// checked returns what the rule means for the title with this ID in the manager.
func checked(t *testing.T, rule *rules.Rule, snapshot *media.Snapshot, id int) rules.Match {
	t.Helper()
	for _, title := range snapshot.Titles {
		if slices.ContainsFunc(title.Managed, func(item media.ManagedItem) bool { return item.ID == id }) {
			match, _ := rule.Check(title, snapshot, time.Now())
			return match
		}
	}
	t.Fatal("no title")
	return rules.Match{}
}

func movie(server, id, name string, ids media.IDs, size, file string) media.LibraryItem {
	return media.LibraryItem{Server: server, ID: id, Kind: media.Movie, Title: name, Year: 2000, IDs: ids, Files: []string{"1:" + size}, OnDisk: []string{file}, Libraries: []string{"Movies"}}
}

func inRadarr(id int, name string, ids media.IDs) media.ManagedItem {
	return media.ManagedItem{Manager: "radarr/main", ID: id, Kind: media.Movie, Title: name, Year: 2000, IDs: ids, HasFiles: true}
}

func viewOf(server, id string, days int) media.Play {
	return media.Play{Server: server, ItemID: id, Kind: media.Movie, At: time.Now().AddDate(0, 0, -days), Watched: true}
}

// Two titles that were taken for each other for a while don't stay forever.
func TestMixUpEnds(t *testing.T) {
	first, second := media.IDs{TMDB: 5}, media.IDs{TMDB: 6}
	old := movie("jellyfin/main", "a", "The Film", first, "700", "old.mkv")
	right := movie("plex/main", "2", "The Film", second, "800", "new.mkv")
	right.Year = 2020
	wrong, unmatched := right, right
	wrong.IDs, unmatched.IDs, unmatched.Year = first, media.IDs{}, 0
	sameName, oldSameName := right, old
	sameName.OnDisk, oldSameName.OnDisk = []string{"movie.mkv"}, []string{"movie.mkv"}
	managed := []media.ManagedItem{inRadarr(1, "The Film", first), inRadarr(2, "The Film", second)}
	rule := oneRule(t, "{ field: last_watched, is: not_empty }", bothServers...)
	for what, before := range map[string][]media.LibraryItem{
		"wrong match":            {old, wrong},
		"not matched yet":        {old, unmatched},
		"files of the same name": {oldSameName, sameName},
	} {
		for _, tt := range []struct {
			play media.Play
			id   int
			want rules.State
		}{
			// The other copy was never mixed up.
			{viewOf("jellyfin/main", "a", 40), 1, rules.Leaving},
			{viewOf("jellyfin/main", "a", 0), 1, rules.Leaving},
			{viewOf("plex/main", "2", 0), 2, rules.Leaving},
			{viewOf("plex/main", "2", 40), 2, rules.LeftOut},
		} {
			if what == "files of the same name" {
				tt.want = rules.Leaving
			}
			now := media.Sources{Library: []media.LibraryItem{old, right}, Managed: managed, Plays: []media.Play{tt.play}}
			snapshot := loads(t, media.Sources{Library: before, Managed: managed}, now, now, now)
			if match := checked(t, rule, snapshot, tt.id); match.State != tt.want {
				t.Errorf("%s, %s %s: %s %q", what, tt.play.ItemID, tt.play.At.Format(time.DateOnly), match.State, match.Reason)
			}
		}
	}
}

// While a server is missing, a mix-up there can still be going on.
func TestMixUpWhileMissing(t *testing.T) {
	first, second := media.IDs{TMDB: 5}, media.IDs{TMDB: 6}
	other := movie("jellyfin/main", "a", "The Film", first, "700", "old.mkv")
	right := movie("plex/main", "2", "The Film", second, "800", "new.mkv")
	right.Year = 2020
	wrong, unmatched := right, right
	wrong.IDs, unmatched.IDs, unmatched.Year = first, media.IDs{}, 0
	managed := []media.ManagedItem{inRadarr(1, "The Film", first), inRadarr(2, "The Film", second)}
	rule := oneRule(t, "{ field: last_watched, is: not_empty }", bothServers...)
	for what, item := range map[string]media.LibraryItem{"wrong match": wrong, "not matched yet": unmatched} {
		for days, want := range map[int]rules.State{2: rules.LeftOut, 0: rules.Leaving} {
			missing := media.Sources{Library: []media.LibraryItem{other}, Managed: managed, Partial: true}
			now := media.Sources{Library: []media.LibraryItem{other, right}, Managed: managed, Plays: []media.Play{viewOf("plex/main", "2", days)}}
			before := media.Sources{Library: []media.LibraryItem{other, item}, Managed: managed}
			if match := checked(t, rule, loads(t, before, missing, missing, missing, now, now), 2); match.State != want {
				t.Errorf("%s, watched %d days ago: %s %q", what, days, match.State, match.Reason)
			}
		}
	}
}

// A view of a copy that wasn't listed in between, or that says little, is no
// surer than those of what is known.
func TestMixUpWithLittleKnown(t *testing.T) {
	second := media.IDs{TMDB: 6}
	right, other := movie("jellyfin/main", "b", "Second", second, "800", "b.mkv"), movie("plex/main", "2", "Second", second, "800", "b.mkv")
	managed := []media.ManagedItem{inRadarr(2, "Second", second)}
	rule := oneRule(t, "{ field: last_watched, is: not_empty }", bothServers...)
	for what, tt := range map[string]struct {
		first, wrong media.IDs
		item         string
		want         rules.State
	}{
		"known item":             {media.IDs{TMDB: 5}, second, "a", rules.LeftOut},
		"item never listed":      {media.IDs{TMDB: 5}, second, "a2", rules.LeftOut},
		"no item":                {media.IDs{TMDB: 5}, second, "", rules.LeftOut},
		"IDs of other services":  {media.IDs{IMDB: "tt5"}, second, "a", rules.LeftOut},
		"lost what tells it":     {media.IDs{IMDB: "tt5"}, media.IDs{TMDB: 6, IMDB: "tt6"}, "a", rules.LeftOut},
		"the copy that is right": {media.IDs{TMDB: 5}, second, "b", rules.Leaving},
	} {
		play := viewOf("jellyfin/main", tt.item, 10)
		play.IDs = second
		before := media.Sources{Library: []media.LibraryItem{
			movie("plex/main", "1", "First", tt.first, "700", "a.mkv"), other, right, movie("jellyfin/main", "a", "Second", tt.wrong, "700", "a.mkv"),
		}, Managed: managed}
		now := media.Sources{Library: []media.LibraryItem{other, right}, Managed: managed, Plays: []media.Play{play}}
		if match := checked(t, rule, loads(t, before, now, now), 2); match.State != tt.want {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
	}
}

// A view under the wrong title also holds the title whose file it was, even if
// the server never listed what was watched.
func TestGraceAfterViewAsAnother(t *testing.T) {
	first, second := media.IDs{TMDB: 5}, media.IDs{TMDB: 6}
	right, other := movie("plex/main", "1", "First", first, "700", "a.mkv"), movie("plex/main", "2", "Second", second, "800", "b.mkv")
	onJellyfin, wrong := movie("jellyfin/main", "b", "Second", second, "800", "b.mkv"), movie("jellyfin/main", "a", "Second", second, "700", "a.mkv")
	managed := []media.ManagedItem{inRadarr(1, "First", first), inRadarr(2, "Second", second)}
	rule := oneRule(t, "{ field: year, is: equals, value: 2000 }", bothServers...)
	for item, ready := range map[string]bool{"a": false, "a2": false, "": false, "b": true} {
		// Without an ID, only the name says what it is.
		for _, ids := range []media.IDs{second, {}} {
			play := viewOf("jellyfin/main", item, 0)
			play.IDs, play.Title, play.Year = ids, "Second", 2000
			snapshot := loads(t, media.Sources{Library: []media.LibraryItem{right, other, onJellyfin, wrong}, Managed: managed},
				media.Sources{Library: []media.LibraryItem{right, other, onJellyfin}, Managed: managed, Plays: []media.Play{play}})
			for _, title := range snapshot.Titles {
				title.Since = map[string]time.Time{rule.Name: time.Now().AddDate(0, 0, -100)}
			}
			if match := checked(t, rule, snapshot, 1); match.State != rules.Leaving || match.Ready != ready {
				t.Errorf("item %q with %+v: %s %q, ready = %t", item, ids, match.State, match.Reason, match.Ready)
			}
		}
	}
}

// A new file can be there together with the old one for a while.
func TestFileAddedThenReplaced(t *testing.T) {
	episode := media.EpisodeKey{Season: 1, Episode: 1}
	episodes := map[media.EpisodeKey]bool{episode: true}
	managed := []media.ManagedItem{{Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true, Episodes: episodes, Known: episodes}}
	play := media.Play{Server: "plex/main", ItemID: "1", Kind: media.Series, Title: "The Show", EpisodeID: "81", Episode: episode, At: time.Now().AddDate(0, 0, -40), Watched: true, By: media.Account{Keys: []string{"plex:1"}, Name: "Alex"}}
	for _, tt := range []struct {
		sizes [][]int64
		want  rules.State
	}{
		{[][]int64{{10}, {10, 30}, {10, 30}}, rules.Leaving},
		{[][]int64{{10}, {10, 30}, {10, 30}, {30}, {30}}, rules.LeftOut},
		{[][]int64{{10, 30}, {30}, {30}}, rules.LeftOut},
	} {
		var list []media.Sources
		for _, sizes := range tt.sizes {
			item := media.LibraryItem{Server: "plex/main", ID: "1", Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, Libraries: []string{"Shows"}, Episodes: map[string][]media.EpisodeKey{"81": {episode}}, EpisodeSizes: map[string][]int64{"81": sizes}}
			list = append(list, media.Sources{Library: []media.LibraryItem{item}, Managed: managed, Plays: []media.Play{play}})
		}
		if match := checked(t, seriesRule(t, "{ field: watched_every_episode, is: not_empty }"), loads(t, list...), 1); match.State != tt.want {
			t.Errorf("%v: %s %q", tt.sizes, match.State, match.Reason)
		}
	}
}

// A server can keep its ID of an episode when that gets another file, more
// numbers or another series.
func TestChangedEpisodes(t *testing.T) {
	first, second := media.EpisodeKey{Season: 1, Episode: 1}, media.EpisodeKey{Season: 1, Episode: 2}
	type list = map[string][]media.EpisodeKey
	type sizes = map[string][]int64
	show := func(id, name string, tvdb int, episodes list, files sizes) media.LibraryItem {
		return media.LibraryItem{Server: "plex/main", ID: id, Kind: media.Series, Title: name, IDs: media.IDs{TVDB: tvdb}, Libraries: []string{"Shows"}, Episodes: episodes, EpisodeSizes: files}
	}
	view := func(id string, episode media.EpisodeKey, days int) media.Play {
		return media.Play{Server: "plex/main", ItemID: "1", Kind: media.Series, Title: "The Show", EpisodeID: id, Episode: episode, At: time.Now().AddDate(0, 0, -days), Watched: true, By: media.Account{Keys: []string{"plex:1"}, Name: "Alex"}}
	}
	both := map[media.EpisodeKey]bool{first: true, second: true}
	managed := []media.ManagedItem{{Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true, Episodes: both, Known: both}}
	same := show("1", "The Show", 5, list{"81": {first}, "82": {second}}, sizes{"81": {10}, "82": {20}})
	for what, tt := range map[string]struct {
		before []media.LibraryItem
		now    media.LibraryItem
		// days is how long ago the first one was watched.
		days int
		want rules.State
	}{
		"same":                 {[]media.LibraryItem{same}, same, 40, rules.Leaving},
		"other file":           {[]media.LibraryItem{show("1", "The Show", 5, same.Episodes, sizes{"81": {15}, "82": {20}})}, same, 40, rules.LeftOut},
		"other file, new view": {[]media.LibraryItem{show("1", "The Show", 5, same.Episodes, sizes{"81": {15}, "82": {20}})}, same, 0, rules.Leaving},
		"one more version":     {[]media.LibraryItem{same}, show("1", "The Show", 5, same.Episodes, sizes{"81": {10, 40}, "82": {20}}), 40, rules.Leaving},
		"size not known":       {[]media.LibraryItem{show("1", "The Show", 5, same.Episodes, sizes{"81": {0}})}, same, 40, rules.Leaving},
		"more numbers":         {[]media.LibraryItem{same}, show("1", "The Show", 5, list{"81": {first, second}}, sizes{"81": {10}}), 40, rules.LeftOut},
		"of another series":    {[]media.LibraryItem{show("1", "The Show", 5, list{"80": {first}, "82": {second}}, nil), show("9", "Other", 6, list{"81": {first}}, nil)}, same, 40, rules.LeftOut},
	} {
		now := media.Sources{Library: []media.LibraryItem{tt.now}, Managed: managed, Plays: []media.Play{view("81", first, tt.days), view("82", second, 0)}}
		snapshot := loads(t, media.Sources{Library: tt.before, Managed: managed}, now, now)
		if match := checked(t, seriesRule(t, "{ field: watched_every_episode, is: not_empty }"), snapshot, 1); match.State != tt.want {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
	}

	// It moved to another series while the server was missing, and the view says
	// only what it is of now.
	was := show("1", "The Show", 5, list{"81": {first}}, nil)
	empty, without := show("9", "Other", 6, nil, nil), show("1", "The Show", 5, nil, nil)
	moved := show("9", "Other", 6, list{"81": {first}}, nil)
	missing := media.Sources{Managed: managed, Partial: true}
	watched := view("81", first, 2)
	watched.ItemID, watched.Title = "9", "Other"
	after := media.Sources{Library: []media.LibraryItem{without, moved}, Managed: managed, Plays: []media.Play{watched}}
	gap := loads(t, media.Sources{Library: []media.LibraryItem{was, empty}, Managed: managed}, missing, missing, missing, after, after)
	if match := checked(t, seriesRule(t, "{ field: episodes_watched, is: equals, value: 0 }"), gap, 1); match.State != rules.LeftOut {
		t.Errorf("moved while missing: %s %q", match.State, match.Reason)
	}

	// The server lists the episode, but not yet the series that it is of now.
	orphan := show("7", "", 0, list{"81": {first}}, nil)
	before := show("7", "The Show", 5, list{}, nil)
	play := view("81", first, 0)
	play.ItemID, play.Title = "9", "Other"
	other := show("9", "Other", 6, list{}, nil)
	onJellyfin := show("a", "The Show", 5, list{}, nil)
	onJellyfin.Server = "jellyfin/main"
	snapshot := loads(t, media.Sources{Library: []media.LibraryItem{before, other, onJellyfin}, Managed: managed},
		media.Sources{Library: []media.LibraryItem{other, onJellyfin}, Orphans: []media.LibraryItem{orphan}, Managed: managed, Plays: []media.Play{play}})
	if match := checked(t, seriesRule(t, "{ field: episodes_watched, is: equals, value: 0 }"), snapshot, 1); match.State != rules.LeftOut {
		t.Errorf("not listed: %s %q", match.State, match.Reason)
	}
}

// The grace period starts again when someone watches the title.
func TestGraceAfterView(t *testing.T) {
	now := time.Now()
	for what, tt := range map[string]struct {
		play  media.TitlePlay
		ready bool
	}{
		"long ago":     {media.TitlePlay{At: now.AddDate(0, 0, -40)}, true},
		"now":          {media.TitlePlay{At: now.AddDate(0, 0, -5), Watched: true}, false},
		"only started": {media.TitlePlay{At: now.AddDate(0, 0, -5), Percent: 2}, false},
		"maybe":        {media.TitlePlay{At: now.AddDate(0, 0, -5), Unclear: true}, false},
	} {
		rule := oneRule(t, "{ field: year, is: equals, value: 2000 }")
		tt.play.Server = "plex/main"
		title := &media.Title{
			Kind: media.Movie, Year: 2000, Library: []media.LibraryItem{movie("plex/main", "1", "The Film", media.IDs{TMDB: 5}, "700", "a.mkv")},
			Managed: []media.ManagedItem{inRadarr(1, "The Film", media.IDs{TMDB: 5})}, Plays: []media.TitlePlay{tt.play},
			Since: map[string]time.Time{rule.Name: now.AddDate(0, 0, -100)},
		}
		match, _ := rule.Check(title, &media.Snapshot{Titles: []*media.Title{title}, Covered: covered}, now)
		// Notices are told apart by the start.
		if match.State != rules.Leaving || match.Ready != tt.ready || !match.Since.Equal(tt.play.At) || match.Leaves.After(now) == tt.ready {
			t.Errorf("%s: %s %q, since %s, ready = %t, leaves %s", what, match.State, match.Reason, match.Since, match.Ready, match.Leaves)
		}
	}
}
