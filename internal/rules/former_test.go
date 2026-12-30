package rules_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

// again returns what is left of a result after it was stored and read, and after
// a load without anything.
func again(t *testing.T, before *media.Snapshot) *media.Snapshot {
	t.Helper()
	return stored(t, media.Build(media.Sources{Before: before}))
}

// stored returns a result after it was stored and read.
func stored(t *testing.T, before *media.Snapshot) *media.Snapshot {
	t.Helper()
	data, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	var after media.Snapshot
	if err := json.Unmarshal(data, &after); err != nil {
		t.Fatal(err)
	}
	return &after
}

// A view counts for what the item was, could have been, or is now.
func TestViewsOfChangedItems(t *testing.T) {
	const unwatched = "{ field: last_watched, is: empty }"
	film := func(server, id, name string, ids media.IDs, size string) media.LibraryItem {
		return media.LibraryItem{Server: server, ID: id, Kind: media.Movie, Title: name, Year: 2000, IDs: ids, Files: []string{"1:" + size}, OnDisk: []string{server + size}, Libraries: []string{"Movies"}}
	}
	original := media.IDs{TMDB: 5}
	onPlex := film("plex/main", "1", "The Film", original, "700")
	view := media.Play{Server: "jellyfin/main", ItemID: "a", Kind: media.Movie, Title: "The Film", Year: 2000, At: time.Now(), Watched: true}
	with := func(name string, ids media.IDs) media.Play {
		play := view
		play.Title, play.IDs = name, ids
		return play
	}
	for what, tt := range map[string]struct {
		before media.LibraryItem
		now    []media.LibraryItem
		play   media.Play
		want   rules.State
	}{
		"matched to a remake":                 {film("jellyfin/main", "a", "The Film", original, "700"), []media.LibraryItem{film("jellyfin/main", "a", "The Film", media.IDs{TMDB: 6}, "800")}, view, rules.LeftOut},
		"matched to a remake, with its ID":    {film("jellyfin/main", "a", "The Film", original, "700"), []media.LibraryItem{film("jellyfin/main", "a", "The Film", media.IDs{TMDB: 6}, "800")}, with("The Film", media.IDs{TMDB: 6}), rules.LeftOut},
		"matched to something else":           {film("jellyfin/main", "a", "The Film", original, "700"), []media.LibraryItem{film("jellyfin/main", "a", "Other", media.IDs{TMDB: 6}, "800")}, with("Other", media.IDs{}), rules.LeftOut},
		"gone, view with another service's":   {film("jellyfin/main", "a", "Filmen", media.IDs{TMDB: 5, IMDB: "tt5"}, "700"), nil, with("Filmen", media.IDs{IMDB: "TT5"}), rules.LeftOut},
		"listed with less, same view":         {film("jellyfin/main", "a", "Filmen", media.IDs{TMDB: 5, IMDB: "tt5"}, "700"), []media.LibraryItem{film("jellyfin/main", "a", "Filmen", media.IDs{IMDB: "tt5"}, "800")}, with("Filmen", media.IDs{IMDB: "tt5"}), rules.LeftOut},
		"gone, only the same file":            {film("jellyfin/main", "a", "Filmen", media.IDs{}, "700"), nil, with("Filmen", media.IDs{}), rules.LeftOut},
		"gone, the same file and another ID":  {film("jellyfin/main", "a", "Filmen", media.IDs{IMDB: "tt9"}, "700"), nil, with("Filmen", media.IDs{IMDB: "tt9"}), rules.LeftOut},
		"gone, always something else":         {film("jellyfin/main", "a", "Other", media.IDs{TMDB: 6}, "800"), nil, with("Other", media.IDs{TMDB: 6}), rules.Leaving},
		"something else that is still listed": {film("jellyfin/main", "a", "Other", media.IDs{TMDB: 6}, "800"), []media.LibraryItem{film("jellyfin/main", "a", "Other", media.IDs{TMDB: 6}, "800")}, with("Other", media.IDs{TMDB: 6}), rules.Leaving},
	} {
		managed := []media.ManagedItem{{Manager: "radarr/main", ID: 1, Kind: media.Movie, Title: "The Film", Year: 2000, IDs: original, HasFiles: true, OnDisk: "plex/main700", FileSize: 700}}
		before := media.Build(media.Sources{Library: []media.LibraryItem{onPlex, tt.before}, Managed: managed})
		for loads, before := range []*media.Snapshot{before, again(t, before)} {
			match := matchOf(t, oneRule(t, unwatched, bothServers...), media.Sources{
				Library: append([]media.LibraryItem{onPlex}, tt.now...), Managed: managed, Plays: []media.Play{tt.play}, Before: before,
			})
			if match.State != tt.want {
				t.Errorf("%s, after %d loads: %s %q", what, loads, match.State, match.Reason)
			}
		}
	}
}

// What was watched as another title doesn't surely count for the new one.
func TestViewBeforeAnotherMatch(t *testing.T) {
	item := media.LibraryItem{Server: "plex/main", ID: "1", Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 5}, Libraries: []string{"Movies"}}
	before := media.Build(media.Sources{Library: []media.LibraryItem{item}})
	item.IDs.TMDB = 6
	src := media.Sources{
		Library: []media.LibraryItem{item}, Before: before,
		Managed: []media.ManagedItem{{Manager: "radarr/main", ID: 1, Kind: media.Movie, Title: "The Film", Year: 2000, IDs: item.IDs, HasFiles: true}},
		Plays:   []media.Play{{Server: "plex/main", ItemID: "1", Kind: media.Movie, Title: "The Film", Year: 2000, At: time.Now(), Watched: true}},
	}
	if match := matchOf(t, oneRule(t, "{ field: last_watched, is: not_empty }"), src); match.State != rules.LeftOut {
		t.Errorf("%s %q", match.State, match.Reason)
	}
	// More IDs of the same title change nothing.
	item.IDs = media.IDs{TMDB: 5, IMDB: "tt5"}
	src.Library[0], src.Managed[0].IDs = item, item.IDs
	if match := matchOf(t, oneRule(t, "{ field: last_watched, is: not_empty }"), src); match.State != rules.Leaving {
		t.Errorf("with more IDs: %s %q", match.State, match.Reason)
	}
}

// The same goes for an item that was only known by its file.
func TestViewBeforeFirstMatch(t *testing.T) {
	film := func(server, id, name string, ids media.IDs, size string) media.LibraryItem {
		return media.LibraryItem{Server: server, ID: id, Kind: media.Movie, Title: name, Year: 2000, IDs: ids, Files: []string{"1:" + size}, Libraries: []string{"Movies"}}
	}
	first, second := film("plex/main", "1", "First", media.IDs{TMDB: 5}, "700"), film("plex/main", "2", "Second", media.IDs{TMDB: 6}, "800")
	for what, tt := range map[string]struct {
		// size is that of the item on Jellyfin while it had no ID.
		size string
		want rules.State
	}{
		"was the other one": {"700", rules.LeftOut},
		"was the same one":  {"800", rules.Leaving},
		"was alone":         {"900", rules.Leaving},
	} {
		before := media.Build(media.Sources{Library: []media.LibraryItem{first, second, film("jellyfin/main", "a", "Filmen", media.IDs{}, tt.size)}})
		now, added := film("jellyfin/main", "a", "Filmen", media.IDs{TMDB: 6}, "800"), film("jellyfin/main", "b", "Filmen", media.IDs{TMDB: 6}, "800")
		for when, library := range map[string][]media.LibraryItem{
			"both listed":             {first, second, now},
			"first gone":              {second, now},
			"first gone, added again": {second, added},
		} {
			match := matchOf(t, oneRule(t, "{ field: last_watched, is: not_empty }", bothServers...), media.Sources{
				Library: library, Before: again(t, before),
				Managed: []media.ManagedItem{{Manager: "radarr/main", ID: 2, Kind: media.Movie, Title: "Second", Year: 2000, IDs: media.IDs{TMDB: 6}, HasFiles: true}},
				Plays:   []media.Play{{Server: "jellyfin/main", ItemID: "a", Kind: media.Movie, Title: "Filmen", Year: 2000, At: time.Now(), Watched: true}},
			})
			if match.State != tt.want {
				t.Errorf("%s, %s: %s %q", what, when, match.State, match.Reason)
			}
		}
	}
}

// A view of something with the file or an ID of another movie doesn't count for
// sure, also when that movie is gone.
func TestViewOfAnotherMovie(t *testing.T) {
	film := func(server, id, name string, ids media.IDs, size string) media.LibraryItem {
		return media.LibraryItem{Server: server, ID: id, Kind: media.Movie, Title: name, Year: 2000, IDs: ids, Files: []string{"1:" + size}, Libraries: []string{"Movies"}}
	}
	managed := func(id, tmdb int, name string) media.ManagedItem {
		return media.ManagedItem{Manager: "radarr/main", ID: id, Kind: media.Movie, Title: name, Year: 2000, IDs: media.IDs{TMDB: tmdb}, HasFiles: true}
	}
	first, second := film("plex/main", "1", "First", media.IDs{TMDB: 5, IMDB: "tt5"}, "700"), film("plex/main", "2", "Second", media.IDs{TMDB: 6}, "800")
	right := film("jellyfin/main", "b", "Second", media.IDs{TMDB: 6}, "800")
	for what, tt := range map[string]struct {
		before, now []media.LibraryItem
		want        rules.State
	}{
		"file of the first":              {[]media.LibraryItem{first, second, right, film("jellyfin/main", "a", "Second", media.IDs{TMDB: 6}, "700")}, []media.LibraryItem{second, right}, rules.LeftOut},
		"file of the first, now unknown": {[]media.LibraryItem{first, second, right, film("jellyfin/main", "a", "Second", media.IDs{TMDB: 6}, "700")}, []media.LibraryItem{second, right, film("jellyfin/main", "a", "Second", media.IDs{TMDB: 6}, "0")}, rules.LeftOut},
		"other ID of the first":          {[]media.LibraryItem{first, second, film("jellyfin/main", "a", "First", media.IDs{IMDB: "tt5"}, "700")}, []media.LibraryItem{second, film("jellyfin/main", "a", "Second", media.IDs{IMDB: "tt5", TMDB: 6}, "800")}, rules.LeftOut},
		"another file":                   {[]media.LibraryItem{first, second, right, film("jellyfin/main", "a", "Second", media.IDs{TMDB: 6}, "900")}, []media.LibraryItem{second, right}, rules.Leaving},
		"got an ID more":                 {[]media.LibraryItem{first, second, film("jellyfin/main", "a", "Second", media.IDs{TMDB: 6}, "800")}, []media.LibraryItem{second, film("jellyfin/main", "a", "Second", media.IDs{IMDB: "tt6", TMDB: 6}, "800")}, rules.Leaving},
		"lost an ID":                     {[]media.LibraryItem{first, second, film("jellyfin/main", "a", "Second", media.IDs{IMDB: "tt6", TMDB: 6}, "800")}, []media.LibraryItem{second, film("jellyfin/main", "a", "Second", media.IDs{TMDB: 6}, "800")}, rules.Leaving},
	} {
		before := media.Build(media.Sources{Library: tt.before, Managed: []media.ManagedItem{managed(1, 5, "First"), managed(2, 6, "Second")}})
		for range 2 {
			src := media.Sources{
				Library: tt.now, Managed: []media.ManagedItem{managed(2, 6, "Second")}, Before: again(t, before),
				Plays: []media.Play{{Server: "jellyfin/main", ItemID: "a", Kind: media.Movie, Title: "Second", Year: 2000, At: time.Now(), Watched: true}},
			}
			if match := matchOf(t, oneRule(t, "{ field: last_watched, is: not_empty }", bothServers...), src); match.State != tt.want {
				t.Errorf("%s: %s %q", what, match.State, match.Reason)
			}
			before = media.Build(src)
		}
	}
}

// A view of an episode that is gone loses its number once another episode has it,
// but not if that is only a new file.
func TestEpisodeNumberTaken(t *testing.T) {
	first, special := media.EpisodeKey{Season: 1, Episode: 1}, media.EpisodeKey{Season: 0, Episode: 1}
	show := func(id string, tvdb int, episodes map[string][]media.EpisodeKey) media.LibraryItem {
		return media.LibraryItem{Server: "plex/main", ID: id, Kind: media.Series, Title: "Show " + id, IDs: media.IDs{TVDB: tvdb}, Episodes: episodes}
	}
	type list = map[string][]media.EpisodeKey
	now := show("1", 5, list{"2": {first}})
	for what, tt := range map[string]struct {
		before []media.LibraryItem
		keeps  bool
	}{
		"was a special":              {[]media.LibraryItem{show("1", 5, list{"1": {first}, "2": {special}})}, false},
		"was of another series":      {[]media.LibraryItem{show("1", 5, list{"1": {first}}), show("9", 6, list{"2": {first}})}, false},
		"was of the same, added new": {[]media.LibraryItem{show("1", 5, list{"1": {first}}), show("9", 5, list{"2": {first}})}, true},
		"is new":                     {[]media.LibraryItem{show("1", 5, list{"1": {first}})}, true},
	} {
		snapshot := media.Build(media.Sources{
			Library: []media.LibraryItem{now}, Before: again(t, media.Build(media.Sources{Library: tt.before})),
			Plays: []media.Play{{Server: "plex/main", ItemID: "1", Kind: media.Series, Title: "Show 1", EpisodeID: "1", Episode: first, At: time.Now(), Watched: true}},
		})
		if plays := snapshot.Titles[0].Plays; len(plays) != 1 || plays[0].Episode.Numbered() != tt.keeps {
			t.Errorf("%s: %+v", what, plays)
		}
	}
}

// A view doesn't count for sure if it was once said to be of something else, even
// if nothing else is known about that.
func TestViewsWithEarlierTitle(t *testing.T) {
	film := media.LibraryItem{Server: "plex/main", ID: "11", Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 6}, Libraries: []string{"Movies"}}
	managed := []media.ManagedItem{{Manager: "radarr/main", ID: 2, Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 6}, HasFiles: true}}
	old := film
	old.ID = "9"
	before := media.Build(media.Sources{Library: []media.LibraryItem{old}, Managed: managed})
	for what, tt := range map[string]struct {
		earlier media.Earlier
		want    rules.State
	}{
		"another movie":         {media.Earlier{ItemID: "9", IDs: media.IDs{TMDB: 5}}, rules.LeftOut},
		"an unknown item":       {media.Earlier{ItemID: "8"}, rules.LeftOut},
		"the item before":       {media.Earlier{ItemID: "9"}, rules.Leaving},
		"the same movie":        {media.Earlier{ItemID: "8", IDs: media.IDs{TMDB: 6}}, rules.Leaving},
		"the item, now listed":  {media.Earlier{ItemID: "11"}, rules.Leaving},
		"another ID, same item": {media.Earlier{ItemID: "11", IDs: media.IDs{TMDB: 5}}, rules.LeftOut},
	} {
		play := media.Play{Server: "plex/main", ItemID: "11", Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 6}, At: time.Now(), Watched: true, Earlier: []media.Earlier{tt.earlier}}
		src := media.Sources{Library: []media.LibraryItem{film}, Managed: managed, Plays: []media.Play{play}, Before: again(t, before)}
		if match := matchOf(t, oneRule(t, "{ field: last_watched, is: not_empty }", bothServers...), src); match.State != tt.want {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
	}
}

// The history doesn't always say of which series an episode is.
func TestEpisodeWithoutSeries(t *testing.T) {
	first, second := media.EpisodeKey{Season: 1, Episode: 1}, media.EpisodeKey{Season: 1, Episode: 2}
	for _, server := range []string{"plex/main", "jellyfin/main"} {
		show := func(id, name string, tvdb int, episodes map[string][]media.EpisodeKey) media.LibraryItem {
			return media.LibraryItem{Server: server, ID: id, Kind: media.Series, Title: name, IDs: media.IDs{TVDB: tvdb}, Libraries: []string{"Shows"}, Episodes: episodes}
		}
		view := func(id string, episode media.EpisodeKey) media.Play {
			return media.Play{Server: server, Kind: media.Series, Title: "The Show", EpisodeID: id, Episode: episode, At: time.Now(), Watched: true, Source: "tracearr/main", HistoryID: id, By: media.Account{Keys: []string{"plex:1"}, Name: "Alex"}}
		}
		src := media.Sources{
			Library: []media.LibraryItem{show("1", "The Show", 5, map[string][]media.EpisodeKey{"83": {first}, "82": {second}}), show("2", "Other", 6, map[string][]media.EpisodeKey{"81": {first}})},
			Managed: []media.ManagedItem{{Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true, Episodes: map[media.EpisodeKey]bool{first: true, second: true}, Known: map[media.EpisodeKey]bool{first: true, second: true}}},
			Plays:   []media.Play{view("81", first), view("82", second)},
		}
		rule := seriesRule(t, "{ field: watched_every_episode, is: not_empty }")
		if match := matchOf(t, rule, src); match.State != rules.LeftOut {
			t.Errorf("%s, of the other: %s %q", server, match.State, match.Reason)
		}
		src.Plays[0] = view("83", first)
		if match := matchOf(t, rule, src); match.State != rules.Leaving {
			t.Errorf("%s, of this one: %s %q", server, match.State, match.Reason)
		}
	}
}

// Two copies stay linked after they lost what they had in common.
func TestCopiesThatWereOne(t *testing.T) {
	onPlex := media.LibraryItem{Server: "plex/main", ID: "1", Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 5, IMDB: "tt5"}, Files: []string{"1:700"}, Libraries: []string{"Movies"}}
	other := media.LibraryItem{Server: "jellyfin/main", ID: "a", Kind: media.Movie, Title: "Filmen", Year: 2000, IDs: media.IDs{IMDB: "tt5"}, Files: []string{"1:900"}, Libraries: []string{"Movies"}}
	managed := []media.ManagedItem{{Manager: "radarr/main", ID: 1, Kind: media.Movie, Title: "The Film", Year: 2000, IDs: media.IDs{TMDB: 5}, HasFiles: true}}
	joined := media.Build(media.Sources{Library: []media.LibraryItem{onPlex, other}, Managed: managed})
	if len(joined.Titles) != 1 {
		t.Fatal("not one title")
	}
	// Another case is that only the file was the same, and its size isn't known any more.
	split := onPlex
	split.IDs.IMDB = ""
	sameFile, noSize := other, other
	sameFile.Files, noSize.Files = []string{"1:700"}, []string{"1:0"}
	alike := media.Build(media.Sources{Library: []media.LibraryItem{split, sameFile}, Managed: managed})

	view := media.Play{Server: "jellyfin/main", ItemID: "a", Kind: media.Movie, Title: "Filmen", Year: 2000, IDs: other.IDs, At: time.Now(), Watched: true}
	protection := media.Protection{ID: 1, Keys: []string{"item/jellyfin/main/a", "movie/imdb/tt5"}, State: media.Approved}
	for what, tt := range map[string]struct {
		before *media.Snapshot
		now    []media.LibraryItem
	}{
		"were one, one is gone":       {joined, []media.LibraryItem{split}},
		"were one, both listed":       {joined, []media.LibraryItem{split, other}},
		"same file, one without size": {alike, []media.LibraryItem{split, noSize}},
	} {
		src := media.Sources{Library: tt.now, Managed: managed, Plays: []media.Play{view}, Before: again(t, tt.before)}
		if match := matchOf(t, oneRule(t, "{ field: last_watched, is: empty }", bothServers...), src); match.State != rules.LeftOut {
			t.Errorf("%s: %s %q", what, match.State, match.Reason)
		}
		snapshot := media.Build(src)
		snapshot.Protect([]media.Protection{protection})
		for _, title := range snapshot.Titles {
			if len(title.Managed) > 0 && (len(title.Protections) != 1 || len(title.Plays) != 1 || !title.Plays[0].Unclear || !snapshot.CouldBe(title, protection.Keys) || (len(tt.now) > 1) != (len(title.Doubles) > 0)) {
				t.Errorf("%s: %+v", what, title)
			}
		}
	}
}

// A protection of a copy keeps what could be the same title, also when the copy
// isn't listed any more.
func TestProtectionOfFormerCopy(t *testing.T) {
	show := func(server, id, name string, ids media.IDs, folder string) media.LibraryItem {
		return media.LibraryItem{Server: server, ID: id, Kind: media.Series, Title: name, IDs: ids, OnDisk: []string{folder}, Libraries: []string{"Shows"}}
	}
	onPlex := show("plex/main", "1", "The Show", media.IDs{TVDB: 5}, "the show")
	managed := []media.ManagedItem{{Manager: "sonarr/main", ID: 1, Kind: media.Series, Title: "The Show", IDs: media.IDs{TVDB: 5}, HasFiles: true, OnDisk: "the show"}}
	for what, tt := range map[string]struct {
		// before has what Jellyfin listed, one load after the other.
		before []media.LibraryItem
		kept   bool
	}{
		"same name":           {[]media.LibraryItem{show("jellyfin/main", "a", "The Show", media.IDs{IMDB: "tt5"}, "elsewhere")}, true},
		"same folder":         {[]media.LibraryItem{show("jellyfin/main", "a", "Serien", media.IDs{IMDB: "tt5"}, "the show")}, true},
		"same folder, no IDs": {[]media.LibraryItem{show("jellyfin/main", "a", "Serien", media.IDs{}, "the show")}, true},
		"got the ID later": {[]media.LibraryItem{
			show("jellyfin/main", "a", "Serien", media.IDs{IMDB: "tt5"}, "elsewhere"),
			show("jellyfin/main", "a", "Serien", media.IDs{IMDB: "tt5", TVDB: 5}, "elsewhere"),
		}, true},
		"another one": {[]media.LibraryItem{show("jellyfin/main", "a", "Other", media.IDs{TVDB: 6}, "other")}, false},
		// Its files could have been replaced, so that isn't sure.
		"has another ID now": {[]media.LibraryItem{
			show("jellyfin/main", "a", "Serien", media.IDs{}, "the show"),
			show("jellyfin/main", "a", "Serien", media.IDs{TVDB: 6}, "elsewhere"),
		}, true},
	} {
		var protection media.Protection
		var before *media.Snapshot
		for i, item := range tt.before {
			before = media.Build(media.Sources{Library: []media.LibraryItem{onPlex, item}, Managed: managed, Before: before})
			for _, title := range before.Titles {
				if i == 0 && len(title.Managed) == 0 {
					protection = media.Protection{ID: 1, Keys: title.Keys(), Name: title.Name, State: media.Approved}
				}
			}
		}
		for loads, before := range []*media.Snapshot{before, again(t, before)} {
			snapshot := media.Build(media.Sources{Library: []media.LibraryItem{onPlex}, Managed: managed, Before: before, Covered: covered})
			snapshot.Protect([]media.Protection{protection})
			title := snapshot.Titles[0]
			if got := len(title.Protections) == 1 && title.Protections[0].Unsure; got != tt.kept || len(snapshot.Titles) != 1 {
				t.Errorf("%s, after %d loads: protections = %+v", what, loads, title.Protections)
			}
			match, _ := seriesRule(t, "{ field: last_watched, is: empty }").Check(title, snapshot, time.Now())
			if (match.State != rules.Leaving) != tt.kept {
				t.Errorf("%s, after %d loads: %s %q", what, loads, match.State, match.Reason)
			}
		}
	}
}
