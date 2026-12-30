package media

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPlaysOfReaddedTitles(t *testing.T) {
	now := time.Now()
	library := []LibraryItem{
		{Server: "plex/main", ID: "2", Kind: Movie, Title: "The Film", Year: 2000, IDs: IDs{TMDB: 1}},
		{Server: "plex/main", ID: "3", Kind: Movie, Title: "Twin", Year: 2000, IDs: IDs{TMDB: 2}},
		{Server: "plex/main", ID: "4", Kind: Movie, Title: "Twin", Year: 2000, IDs: IDs{TMDB: 3}},
		{Server: "plex/main", ID: "5", Kind: Movie, Title: "!!!", Year: 2001},
	}
	managed := []ManagedItem{{Manager: "radarr/main", Kind: Movie, Title: "Wanted", Year: 2000, IDs: IDs{TMDB: 7}}}
	tests := map[string]struct {
		play   Play
		placed bool
	}{
		"same item":      {Play{Server: "plex/main", ItemID: "2", Kind: Movie}, true},
		"other ID":       {Play{Server: "plex/main", ItemID: "1", Kind: Movie, IDs: IDs{TMDB: 1}}, true},
		"name":           {Play{Server: "plex/main", ItemID: "1", Kind: Movie, Title: "the film!", Year: 2000}, true},
		"unclear name":   {Play{Server: "plex/main", ItemID: "1", Kind: Movie, Title: "Twin", Year: 2000}, true},
		"other kind":     {Play{Server: "plex/main", ItemID: "1", Kind: Series, Title: "The Film"}, false},
		"other server":   {Play{Server: "plex/other", ItemID: "2", Kind: Movie}, false},
		"without an ID":  {Play{Server: "plex/main", Kind: Movie}, false},
		"wrong ID":       {Play{Server: "plex/main", ItemID: "1", Kind: Movie, Title: "The Film", Year: 2000, IDs: IDs{TMDB: 9}}, false},
		"more IDs":       {Play{Server: "plex/main", ItemID: "1", Kind: Movie, Title: "The Film", Year: 2000, IDs: IDs{IMDB: "tt1"}}, true},
		"name on other":  {Play{Server: "plex/other", ItemID: "1", Kind: Movie, Title: "The Film", Year: 2000}, true},
		"no letters":     {Play{Server: "plex/main", ItemID: "1", Kind: Movie, Title: "?!", Year: 2001}, false},
		"not on server":  {Play{Server: "plex/main", ItemID: "1", Kind: Movie, Title: "Wanted", Year: 2000}, true},
		"without a year": {Play{Server: "plex/main", ItemID: "1", Kind: Movie, Title: "The Film"}, true},
		"other year":     {Play{Server: "plex/main", ItemID: "1", Kind: Movie, Title: "The Film", Year: 1990}, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tt.play.At = now
			snapshot := Build(Sources{Library: library, Managed: managed, Plays: []Play{tt.play}})
			if placed := snapshot.UnplacedPlays == 0; placed != tt.placed {
				t.Errorf("placed = %t, want %t", placed, tt.placed)
			}
		})
	}
}

func TestPlaysOfChangedItems(t *testing.T) {
	for name, tt := range map[string]struct {
		play    Play
		unclear bool
	}{
		"same":       {Play{Kind: Movie, IDs: IDs{TMDB: 1}}, false},
		"without ID": {Play{Kind: Movie}, false},
		"other ID":   {Play{Kind: Movie, IDs: IDs{TMDB: 2}}, true},
		"other IMDb": {Play{Kind: Movie, IDs: IDs{TMDB: 1, IMDB: "tt2"}}, true},
		"other kind": {Play{Kind: Series}, true},
	} {
		tt.play.Server, tt.play.ItemID, tt.play.At = "plex/main", "1", time.Now()
		snapshot := Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, IDs: IDs{TMDB: 1, IMDB: "tt1"}}}, Plays: []Play{tt.play}})
		if plays := snapshot.Titles[0].Plays; len(plays) != 1 || plays[0].Item != "1" || plays[0].Unclear != tt.unclear {
			t.Errorf("%s: plays = %+v", name, plays)
		}
	}
}

// A view that could be of several titles belongs to all of them, but isn't sure
// for any.
func TestPlaysOfSeveralTitles(t *testing.T) {
	item := func(id, name string, kind Kind, ids IDs) LibraryItem {
		return LibraryItem{Server: "plex/main", ID: id, Title: name, Kind: kind, IDs: ids}
	}
	for name, tt := range map[string]struct {
		library []LibraryItem
		play    Play
	}{
		"item is another title now": {
			[]LibraryItem{item("1", "A", Movie, IDs{TMDB: 1}), item("2", "B", Movie, IDs{TMDB: 2})},
			Play{ItemID: "1", Kind: Movie, Title: "B", IDs: IDs{TMDB: 2}},
		},
		"IDs of two titles": {
			[]LibraryItem{item("1", "A", Movie, IDs{TMDB: 1}), item("2", "B", Movie, IDs{IMDB: "tt2"})},
			Play{ItemID: "9", Kind: Movie, IDs: IDs{TMDB: 1, IMDB: "tt2"}},
		},
		"another show has the item ID": {
			[]LibraryItem{item("1", "A", Series, IDs{TVDB: 1}), item("2", "B", Series, IDs{TVDB: 2})},
			Play{ItemID: "1", Kind: Series, Title: "B"},
		},
		"two shows with one name": {
			[]LibraryItem{item("1", "A", Series, IDs{TVDB: 1}), item("2", "A", Series, IDs{TVDB: 2})},
			Play{ItemID: "9", Kind: Series, Title: "A"},
		},
		"item of one of two shows with one name": {
			[]LibraryItem{item("1", "A", Series, IDs{TVDB: 1}), item("2", "A", Series, IDs{TVDB: 2})},
			Play{ItemID: "1", Kind: Series, Title: "A"},
		},
	} {
		tt.play.Server = "plex/main"
		for _, title := range Build(Sources{Library: tt.library, Plays: []Play{tt.play}}).Titles {
			if len(title.Plays) != 1 || !title.Plays[0].Unclear {
				t.Errorf("%s: plays of %s = %+v", name, title.Library[0].ID, title.Plays)
			}
		}
	}
}

// marked returns the plays of the first title as a rule sees them.
func marked(s *Snapshot) []TitlePlay {
	plays := slices.Clone(s.Titles[0].Plays)
	MarkRestarts(s.Titles[0].Kind, plays)
	return plays
}

// Without episode numbers, two views at one time can be of two episodes.
func TestPlaysWithoutNumbers(t *testing.T) {
	now := time.Now()
	library := []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series, Title: "A"}}
	for episode, want := range map[EpisodeKey]int{{}: 2, {Season: 1}: 2, {Season: 1, Episode: 1}: 1} {
		play := Play{Server: "plex/main", ItemID: "1", Kind: Series, Title: "A", Start: now.Add(-time.Hour), At: now, Episode: episode, Source: "a", By: Account{Keys: []string{"plex:42"}}}
		later := play
		later.At, later.Source = now.Add(4*time.Minute), "b"
		if plays := Build(Sources{Library: library, Plays: []Play{play, later}}).Titles[0].Plays; len(plays) != want {
			t.Errorf("plays of %v = %+v, want %d", episode, plays, want)
		}
	}
}

// A view without a number could be the same one that another source reports, or
// of another episode.
func TestMissingNumberIsUnclear(t *testing.T) {
	now := time.Now()
	library := []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series, Title: "A"}}
	missing := EpisodeKey{Season: NoNumber, Episode: NoNumber}
	for name, tt := range map[string]struct {
		episodes [2]EpisodeKey
		unclear  int
	}{
		"one is missing":  {[2]EpisodeKey{{Season: 0, Episode: 1}, missing}, 1},
		"both missing":    {[2]EpisodeKey{missing, missing}, 1},
		"no episode":      {[2]EpisodeKey{{Season: 1, Episode: 1}, {Season: 1, Episode: NoNumber}}, 1},
		"special and one": {[2]EpisodeKey{{Season: 0, Episode: 1}, {Season: 1, Episode: 1}}, 0},
	} {
		play := Play{Server: "plex/main", ItemID: "1", Kind: Series, Title: "A", At: now, Episode: tt.episodes[0]}
		later := play
		later.At, later.Episode = now.Add(time.Minute), tt.episodes[1]
		plays, unclear := marked(Build(Sources{Library: library, Plays: []Play{play, later}})), 0
		for _, play := range plays {
			if play.Unclear || play.Restart {
				unclear++
			}
		}
		if len(plays) != 2 || unclear != tt.unclear {
			t.Errorf("%s: plays = %+v", name, plays)
		}
	}
	for key, want := range map[EpisodeKey]bool{missing: false, {Season: 1, Episode: NoNumber}: false, {Season: 1}: false, {Season: 0, Episode: 1}: true} {
		if key.Numbered() != want {
			t.Errorf("%v: numbered = %t", key, !want)
		}
	}
}

// IDs that only Seerr knows identify a title everywhere in the same way.
func TestIDsFromRequests(t *testing.T) {
	snapshot := Build(Sources{
		Library:  []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, IDs: IDs{IMDB: "tt1"}, Added: time.Now().AddDate(0, 0, -9)}},
		Requests: []Request{{Server: "seerr/main", Kind: Movie, IDs: IDs{TMDB: 5, IMDB: "tt1"}}},
		Plays:    []Play{{Server: "plex/main", ItemID: "9", Kind: Movie, Title: "Otro nombre", IDs: IDs{TMDB: 5}, At: time.Now()}},
	})
	title, now := snapshot.Titles[0], time.Now()
	if len(title.Plays) != 1 || title.Plays[0].Unclear {
		t.Errorf("plays = %+v", title.Plays)
	}
	// The file was added again, so it has another ID on the server.
	keys := []string{"item/plex/main/9", "movie/tmdb/5"}
	snapshot.Protect([]Protection{{ID: 1, Keys: keys, State: Approved}})
	snapshot.SetVotes([]Vote{{Keys: keys, Account: "a", At: now}})
	snapshot.SetRemoved([]Removal{{Keys: keys, Deleted: true, At: now.AddDate(0, 0, -1)}})
	if len(title.Protections) != 1 || title.Protections[0].Unsure || snapshot.SurelyProtected()[1] != title {
		t.Errorf("protections = %+v", title.Protections)
	}
	if len(title.Votes) != 1 {
		t.Errorf("votes = %+v", title.Votes)
	}
	if len(title.Removed) != 1 || title.Removed[0].Unsure {
		t.Errorf("removed = %+v", title.Removed)
	}
	if title.TMDB() != 5 {
		t.Errorf("TMDB = %d", title.TMDB())
	}
}

// The item's ID can belong to another title by now.
func TestRecordsOfOtherTitles(t *testing.T) {
	title := &Title{Kind: Movie, Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, IDs: IDs{TMDB: 2, IMDB: "tt2"}, Added: time.Now().AddDate(0, 0, -9)}}}
	snapshot := &Snapshot{Titles: []*Title{title}}
	for name, tt := range map[string]struct {
		keys           []string
		votes, removed int
	}{
		"same":         {[]string{"item/plex/main/1", "movie/tmdb/2"}, 1, 1},
		"only item":    {[]string{"item/plex/main/1"}, 0, 1},
		"other title":  {[]string{"item/plex/main/1", "movie/tmdb/1"}, 0, 0},
		"other kind":   {[]string{"item/plex/main/1", "series/tvdb/1"}, 0, 0},
		"one other ID": {[]string{"movie/tmdb/2", "movie/imdb/tt1"}, 0, 1},
	} {
		snapshot.SetVotes([]Vote{{Keys: tt.keys, Account: "a", At: time.Now()}})
		snapshot.SetRemoved([]Removal{{Keys: tt.keys}})
		if len(title.Votes) != tt.votes || len(title.Removed) != tt.removed {
			t.Errorf("%s: votes = %+v, removed = %+v", name, title.Votes, title.Removed)
		}
		// Only what is surely of this title counts as a vote.
		if len(title.Removed) == 1 && title.Removed[0].Unsure != (tt.votes == 0) {
			t.Errorf("%s: removed = %+v", name, title.Removed)
		}
	}
}

// Two Seerrs that disagree could mean two titles.
func TestRequestsWithOtherIDs(t *testing.T) {
	snapshot := Build(Sources{
		Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, IDs: IDs{TMDB: 1}}},
		Requests: []Request{
			{Server: "seerr/a", Kind: Movie, IDs: IDs{TMDB: 1, IMDB: "tt1"}},
			{Server: "seerr/b", Kind: Movie, IDs: IDs{TMDB: 1, IMDB: "tt2"}},
		},
	})
	if !snapshot.Titles[0].MixedIDs() {
		t.Errorf("requests = %+v", snapshot.Titles[0].Requests)
	}
}

// A view that two sources report stays unclear if one of them isn't sure.
func TestUnclearDuplicate(t *testing.T) {
	now := time.Now()
	play := Play{Server: "plex/main", ItemID: "1", Kind: Movie, At: now, IDs: IDs{TMDB: 1}}
	other := play
	other.IDs = IDs{TMDB: 2}
	snapshot := Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, IDs: IDs{TMDB: 1}}}, Plays: []Play{play, other}})
	unclear := 0
	for _, play := range snapshot.Titles[0].Plays {
		if play.Unclear || play.Restart {
			unclear++
		}
	}
	if unclear != 1 {
		t.Errorf("plays = %+v", snapshot.Titles[0].Plays)
	}
}

// A request whose IDs are of two titles belongs to both, but neither is sure.
func TestRequestOfTwoTitles(t *testing.T) {
	snapshot := Build(Sources{
		Library:  []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series, IDs: IDs{TMDB: 1}}, {Server: "plex/main", ID: "2", Kind: Series, IDs: IDs{TVDB: 2}}},
		Requests: []Request{{Server: "seerr/main", Kind: Series, IDs: IDs{TMDB: 1, TVDB: 2}}},
	})
	if len(snapshot.Titles) != 2 {
		t.Fatalf("titles = %+v", snapshot.Titles)
	}
	for _, title := range snapshot.Titles {
		if len(title.Requests) != 1 || !title.Requests[0].Unclear || !title.MixedIDs() {
			t.Errorf("requests = %+v, mixed %t", title.Requests, title.MixedIDs())
		}
	}
}

func TestMixedIDs(t *testing.T) {
	item := func(id string, ids IDs) LibraryItem {
		return LibraryItem{Server: "plex/main", ID: id, Kind: Movie, IDs: ids}
	}
	for name, tt := range map[string]struct {
		library []LibraryItem
		managed IDs
		want    bool
	}{
		"same":          {[]LibraryItem{item("1", IDs{TMDB: 1})}, IDs{TMDB: 1}, false},
		"unknown":       {[]LibraryItem{item("1", IDs{IMDB: "tt1"})}, IDs{TMDB: 1, IMDB: "tt1"}, false},
		"manager":       {[]LibraryItem{item("1", IDs{TMDB: 2, IMDB: "tt1"})}, IDs{TMDB: 1, IMDB: "tt1"}, true},
		"other library": {[]LibraryItem{item("1", IDs{TMDB: 1, IMDB: "tt1"}), item("2", IDs{TMDB: 2, IMDB: "tt1"})}, IDs{TMDB: 1}, true},
	} {
		snapshot := Build(Sources{Library: tt.library, Managed: []ManagedItem{{Manager: "radarr/main", Kind: Movie, IDs: tt.managed}}})
		if len(snapshot.Titles) != 1 || snapshot.Titles[0].MixedIDs() != tt.want {
			t.Errorf("%s: %d titles, want mixed %t", name, len(snapshot.Titles), tt.want)
		}
	}
}

func TestSameTorrentTwice(t *testing.T) {
	snapshot := Build(Sources{
		Managed:  []ManagedItem{{Manager: "radarr/main", Kind: Movie, IDs: IDs{TMDB: 1}, Downloads: []string{"AB", "ab"}}},
		Torrents: []Torrent{{Server: "qbittorrent/a", Hash: "ab", Seeding: true}, {Server: "qbittorrent/b", Hash: "ab"}},
	})
	if got := snapshot.Titles[0].Torrents; len(got) != 2 || !got[0].Seeding {
		t.Errorf("torrents = %+v, want one of each client", got)
	}
}

func TestVotesForEarlierCopy(t *testing.T) {
	now := time.Now()
	title := &Title{Kind: Movie, Managed: []ManagedItem{{Manager: "radarr/main", Kind: Movie, IDs: IDs{TMDB: 1}, HasFiles: true, Downloaded: now.AddDate(0, 0, -5)}}}
	snapshot := &Snapshot{Titles: []*Title{title}}
	votes := []Vote{{Keys: title.Keys(), Account: "a", At: now.AddDate(0, 0, -9)}, {Keys: title.Keys(), Account: "b", At: now}}
	if snapshot.SetVotes(votes); len(title.Votes) != 1 || title.Votes[0].Account != "b" {
		t.Errorf("votes = %+v, want only the one for the new copy", title.Votes)
	}
	title.Managed = append(title.Managed, ManagedItem{Manager: "radarr/4k", Kind: Movie, IDs: IDs{TMDB: 1}, HasFiles: true, Downloaded: now.AddDate(0, 0, -50)})
	if snapshot.SetVotes(votes); len(title.Votes) != 2 {
		t.Errorf("votes = %+v, want those for the copy that is still there", title.Votes)
	}
	// The manager knew the title for longer than it has the files, and a media
	// server can still have the date of the file that was replaced.
	title.Managed = title.Managed[:1]
	title.Managed[0].Added = now.AddDate(0, 0, -50)
	title.Library = []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, IDs: IDs{TMDB: 1}, Added: now.AddDate(0, 0, -50)}}
	if snapshot.SetVotes(votes); len(title.Votes) != 1 || title.Votes[0].Account != "b" {
		t.Errorf("votes = %+v, want only the one for the new file", title.Votes)
	}
	// One episode is still from before the first vote.
	title.Managed[0].Downloaded = time.Time{}
	title.Managed[0].Files = map[EpisodeKey]EpisodeFile{{1, 1}: {ID: 1, Added: now.AddDate(0, 0, -20)}, {1, 2}: {ID: 2, Added: now.AddDate(0, 0, -5)}}
	if snapshot.SetVotes(votes); len(title.Votes) != 2 {
		t.Errorf("votes = %+v, want both", title.Votes)
	}
}

// Two sources can report one view of someone whose account on the server they
// don't know.
func TestSameViewFromTwoSources(t *testing.T) {
	now := time.Now()
	one, two := EpisodeKey{Season: 1, Episode: 1}, EpisodeKey{Season: 1, Episode: 2}
	missing := EpisodeKey{Season: NoNumber, Episode: NoNumber}
	for name, tt := range map[string]struct {
		episodes [2]EpisodeKey
		sources  [2]string
		later    time.Duration
		links    []Account
		unclear  int
	}{
		"same episode":     {episodes: [2]EpisodeKey{one, one}, sources: [2]string{"a", "b"}, unclear: 1},
		"without a number": {episodes: [2]EpisodeKey{missing, one}, sources: [2]string{"a", "b"}, unclear: 1},
		"other episode":    {episodes: [2]EpisodeKey{one, two}, sources: [2]string{"a", "b"}, unclear: 1},
		"other time":       {episodes: [2]EpisodeKey{one, one}, sources: [2]string{"a", "b"}, later: time.Hour},
		"one source":       {episodes: [2]EpisodeKey{one, one}, sources: [2]string{"a", "a"}},
		"one is known":     {episodes: [2]EpisodeKey{one, one}, sources: [2]string{"a", "b"}, links: []Account{{Keys: []string{"a:1", "plex:7"}}}, unclear: 1},
		"both are known":   {episodes: [2]EpisodeKey{one, one}, sources: [2]string{"a", "b"}, links: []Account{{Keys: []string{"a:1", "plex:7"}}, {Keys: []string{"b:2", "plex:8"}}}},
	} {
		play := Play{Server: "plex/main", ItemID: "1", Kind: Series, Start: now.Add(-40 * time.Minute), At: now, Episode: tt.episodes[0], Source: tt.sources[0], By: Account{Keys: []string{"a:1"}}}
		other := play
		other.Start = play.Start.Add(tt.later)
		other.At, other.Episode, other.Source, other.By = now.Add(tt.later), tt.episodes[1], tt.sources[1], Account{Keys: []string{"b:2"}}
		plays, unclear := Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series}}, Links: tt.links, Plays: []Play{play, other}}).Titles[0].Plays, 0
		for _, play := range plays {
			if play.Unclear || play.Restart {
				unclear++
			}
		}
		if len(plays) != 2 || unclear != tt.unclear {
			t.Errorf("%s: plays = %+v", name, plays)
		}
	}
}

// The same person's view is one, also if the sources don't know the same of it.
func TestOneViewFromTwoSources(t *testing.T) {
	now := time.Now()
	start := now.Add(-42 * time.Minute)
	full := Play{Server: "plex/main", ItemID: "1", Kind: Series, Title: "A", Start: start, At: now, Episode: EpisodeKey{Season: 1, Episode: 1}, Source: "a", Watched: true, By: Account{Keys: []string{"a:1"}}}
	for name, tt := range map[string]struct {
		change         func(play *Play)
		plays, unclear int
	}{
		"same":                  {func(*Play) {}, 1, 0},
		"without an end":        {func(play *Play) { play.At = start }, 1, 0},
		"without an item":       {func(play *Play) { play.ItemID = "" }, 1, 0},
		"without a start":       {func(play *Play) { play.Start = time.Time{} }, 1, 0},
		"without a number":      {func(play *Play) { play.Episode.Episode = NoNumber }, 2, 1},
		"only the end":          {func(play *Play) { play.Start, play.At = time.Time{}, now.Add(20*time.Minute) }, 2, 1},
		"after it":              {func(play *Play) { play.Start, play.At = now.Add(time.Hour), now.Add(2*time.Hour) }, 2, 0},
		"other episode":         {func(play *Play) { play.Episode.Episode = 2 }, 2, 1},
		"other episode and end": {func(play *Play) { play.Episode.Episode, play.At = 2, now.Add(8*time.Minute) }, 2, 1},
		"next episode": {func(play *Play) {
			play.Episode.Episode, play.Start, play.At = 2, now, now.Add(42*time.Minute)
		}, 2, 0},
	} {
		other := full
		other.Source, other.By = "b", Account{Keys: []string{"b:2"}}
		tt.change(&other)
		for _, plays := range [][]Play{{full, other}, {other, full}} {
			got, unclear := Build(Sources{
				Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series, Title: "A"}},
				Links:   []Account{{Keys: []string{"a:1", "plex:42"}}, {Keys: []string{"b:2", "plex:42"}}}, Plays: plays,
			}).Titles[0].Plays, 0
			for _, play := range got {
				if play.Unclear || play.Restart {
					unclear++
				}
			}
			if len(got) != tt.plays || unclear != tt.unclear || (tt.plays == 1 && (!got[0].At.Equal(now) || got[0].Item != "1")) {
				t.Errorf("%s: plays = %+v", name, got)
			}
		}
	}
}

// Two views from one source stay two, whatever another source knows of them.
func TestViewsCloseTogether(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 1, 12, minute, 0, 0, time.UTC) }
	type view struct {
		source   string
		from, to int
	}
	for name, tt := range map[string]struct {
		views          []view
		plays, unclear int
	}{
		"both":          {[]view{{"a", 0, 25}, {"a", 33, 55}, {"b", 0, 25}, {"b", 33, 55}}, 2, 0},
		"three sources": {[]view{{"a", 0, 25}, {"b", 1, 26}, {"c", 0, 0}, {"c", 33, 55}}, 3, 1},
		"no ends":       {[]view{{"a", 0, 25}, {"a", 33, 55}, {"b", 0, 0}, {"b", 33, 33}}, 2, 0},
		"no end":        {[]view{{"a", 0, 0}, {"a", 33, 55}}, 2, 1},
		// It could be one view with a short stop.
		"only the first":      {[]view{{"a", 0, 2}, {"b", 0, 2}, {"b", 4, 46}}, 2, 1},
		"only the second":     {[]view{{"a", 4, 46}, {"b", 0, 2}, {"b", 4, 46}}, 2, 1},
		"one each":            {[]view{{"a", 0, 2}, {"b", 4, 46}}, 2, 1},
		"one each, short":     {[]view{{"a", 0, 2}, {"b", 4, 6}}, 2, 1},
		"right after":         {[]view{{"a", 0, 46}, {"b", 46, 46}}, 2, 1},
		"restarted":           {[]view{{"a", 0, 2}, {"a", 4, 6}}, 2, 1},
		"restarted, with end": {[]view{{"a", 0, 4}, {"b", 0, 2}, {"b", 4, 8}}, 2, 1},
		"restarted twice":     {[]view{{"a", 0, 2}, {"a", 4, 6}, {"a", 8, 10}}, 3, 2},
		"restarted by both":   {[]view{{"a", 0, 2}, {"b", 4, 6}, {"a", 8, 10}}, 3, 2},
		"no end in both":      {[]view{{"a", 0, 0}, {"b", 1, 1}, {"a", 33, 55}}, 3, 2},
		"only ends":           {[]view{{"a", -1, 3}, {"b", -1, 6}}, 2, 1},
		"only starts":         {[]view{{"a", 0, 0}, {"b", 3, 3}}, 2, 1},
		"earlier unknown end": {[]view{{"a", 0, 0}, {"b", 3, 6}}, 2, 1},
		"later unknown start": {[]view{{"a", 0, 3}, {"b", -1, 6}}, 2, 1},
		"touching":            {[]view{{"a", 0, 2}, {"b", 2, 6}}, 2, 1},
		"no start":            {[]view{{"a", 0, 2}, {"a", -1, 46}}, 2, 1},
	} {
		for _, names := range []map[string]string{{"a": "a", "b": "b", "c": "c"}, {"a": "z", "b": "y", "c": "x"}} {
			var plays []Play
			for _, v := range tt.views {
				play := Play{Server: "plex/main", ItemID: "1", Kind: Series, Start: at(v.from), At: at(v.to), Episode: EpisodeKey{Season: 1, Episode: 1}, Source: names[v.source], By: Account{Keys: []string{"plex:42"}}}
				if v.from < 0 {
					play.Start = time.Time{}
				}
				plays = append(plays, play)
			}
			loaded := Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series, Title: "A"}}, Plays: plays})
			for _, snapshot := range []*Snapshot{loaded, loaded.Linked([]Account{{Keys: []string{"plex:42", "seerr/main:3"}}})} {
				got, unclear := marked(snapshot), 0
				for _, play := range got {
					if play.Unclear || play.Restart {
						unclear++
					}
				}
				if len(got) != tt.plays || unclear != tt.unclear {
					t.Errorf("%s: plays = %+v", name, got)
				}
			}
		}
	}
}

// Someone who stops shortly before the end has surely watched it.
func TestRestartKeepsWatched(t *testing.T) {
	now := time.Now()
	play := Play{Server: "plex/main", ItemID: "1", Kind: Movie, Start: now.Add(-time.Hour), At: now, Percent: 80, Source: "a", By: Account{Keys: []string{"plex:42"}}}
	rest := play
	rest.Start, rest.At, rest.Percent, rest.Watched = now.Add(time.Minute), now.Add(3*time.Minute), 100, true
	plays := marked(Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, Title: "A"}}, Plays: []Play{play, rest}}))
	if len(plays) != 2 || !plays[0].Restart || plays[1].Restart {
		t.Errorf("plays = %+v", plays)
	}

	// Also if the source doesn't know which episode it was.
	play.Kind, rest.Kind = Series, Series
	play.Episode, rest.Episode = EpisodeKey{Season: 1, Episode: 1}, EpisodeKey{Season: NoNumber, Episode: NoNumber}
	plays = marked(Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series, Title: "A"}}, Plays: []Play{play, rest}}))
	if len(plays) != 2 || !plays[0].Restart || plays[1].Restart {
		t.Errorf("plays = %+v", plays)
	}
}

// Episodes in a row are views of their own.
func TestEpisodesInARow(t *testing.T) {
	now := time.Now()
	var plays []Play
	for i := range 4 {
		start := now.Add(time.Duration(i) * 25 * time.Minute)
		plays = append(plays, Play{
			Server: "plex/main", ItemID: "1", Kind: Series, Start: start, At: start.Add(24 * time.Minute), Watched: true,
			Episode: EpisodeKey{Season: 1, Episode: i + 1}, Source: "a", By: Account{Keys: []string{"plex:42"}},
		})
	}
	got := marked(Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series, Title: "A"}}, Plays: plays}))
	if len(got) != 4 || slices.ContainsFunc(got, func(play TitlePlay) bool { return play.Restart || play.Unclear }) {
		t.Errorf("plays = %+v", got)
	}
}

// Two accounts that are linked by hand are one person, also for restarts.
func TestRestartOfLinkedPerson(t *testing.T) {
	now := time.Now()
	play := Play{Server: "plex/main", ItemID: "1", Kind: Movie, Start: now.Add(-2 * time.Minute), At: now, Source: "a", By: Account{Keys: []string{"plex:1"}}}
	other := play
	other.Start, other.At, other.By = now.Add(2*time.Minute), now.Add(4*time.Minute), Account{Keys: []string{"plex:2"}}
	loaded := Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, Title: "A"}}, Plays: []Play{play, other}})
	restarts := func(s *Snapshot) (count int) {
		for _, play := range marked(s) {
			if play.Restart {
				count++
			}
		}
		return count
	}
	if linked := loaded.Linked([]Account{{Keys: []string{"plex:1", "plex:2"}}}); restarts(linked) != 1 || restarts(loaded) != 0 {
		t.Errorf("plays = %+v", linked.Titles[0].Plays)
	}
}

// If an episode was numbered in another way later, it isn't known which of the
// numbers is right.
func TestRenumberedEpisode(t *testing.T) {
	now := time.Now()
	view := func(id string, number, days int, person string) Play {
		at := now.AddDate(0, 0, -days)
		return Play{Server: "plex/main", ItemID: "1", Kind: Series, Start: at.Add(-time.Hour), At: at, Episode: EpisodeKey{Season: 1, Episode: number}, EpisodeID: id, Source: "a", By: Account{Keys: []string{person}}}
	}
	plays := marked(Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Series, Title: "A"}}, Plays: []Play{
		view("21", 1, 9, "plex:1"), view("21", 2, 2, "plex:2"), view("23", 3, 1, "plex:1"), view("", 4, 4, "plex:1"),
	}}))
	numbered := 0
	for _, play := range plays {
		if play.Unclear || play.Restart {
			t.Errorf("play = %+v", play)
		}
		if play.Episode.Numbered() {
			numbered++
		}
	}
	if len(plays) != 4 || numbered != 2 {
		t.Errorf("plays = %+v", plays)
	}
}

// One Seerr can know an ID that links the request in another one to the title.
func TestRequestsByIDOfOtherRequest(t *testing.T) {
	requests := []Request{
		{Server: "seerr/a", Kind: Movie, IDs: IDs{TMDB: 2, IMDB: "tt2"}, By: Account{Keys: []string{"a"}}},
		{Server: "seerr/b", Kind: Movie, IDs: IDs{TMDB: 2}, By: Account{Keys: []string{"b"}}},
	}
	for range 2 {
		slices.Reverse(requests)
		title := Build(Sources{Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, IDs: IDs{IMDB: "tt2"}}}, Requests: requests}).Titles[0]
		if len(title.Requests) != 2 || title.MixedIDs() {
			t.Errorf("requests = %+v", title.Requests)
		}
	}
}

// An ID that a request has isn't sure if the request fits two titles, so the
// view could still be of a third one with its name.
func TestViewWithIDFromUnclearRequest(t *testing.T) {
	item := func(id, name string, ids IDs) LibraryItem {
		return LibraryItem{Server: "plex/main", ID: id, Title: name, Kind: Series, IDs: ids}
	}
	snapshot := Build(Sources{
		Library:  []LibraryItem{item("1", "A", IDs{TVDB: 1}), item("2", "B", IDs{IMDB: "tt2"}), item("3", "C", IDs{})},
		Requests: []Request{{Server: "seerr/main", Kind: Series, IDs: IDs{TMDB: 5, TVDB: 1, IMDB: "tt2"}}},
		Plays:    []Play{{Server: "plex/main", ItemID: "9", Kind: Series, Title: "C", IDs: IDs{TMDB: 5}, At: time.Now()}},
	})
	for _, title := range snapshot.Titles {
		if len(title.Plays) != 1 || !title.Plays[0].Unclear {
			t.Errorf("plays of %s = %+v", title.Name, title.Plays)
		}
	}
}

func TestRelate(t *testing.T) {
	for _, tt := range []struct {
		a, b []string
		want Relation
	}{
		{[]string{"item/plex/main/1"}, []string{"item/plex/main/1"}, SameTitle},
		{[]string{"item/plex/main/1"}, []string{"item/plex/main/2"}, Unrelated},
		{[]string{"item/plex/main/1"}, []string{"item/plex/main/1", "movie/tmdb/1"}, MaybeSame},
		{[]string{"item/plex/main/1", "movie/imdb/tt1"}, []string{"item/plex/main/1", "movie/tmdb/2"}, MaybeSame},
		{[]string{"item/plex/main/1", "movie/tmdb/1"}, []string{"item/plex/main/1", "movie/tmdb/2"}, Unrelated},
		{[]string{"item/plex/main/1", "movie/tmdb/1"}, []string{"item/plex/main/1", "series/tvdb/1"}, Unrelated},
		{[]string{"item/plex/main/1", "movie/tmdb/1"}, []string{"item/plex/main/2", "movie/tmdb/1"}, SameTitle},
		{[]string{"series/imdb/tt1", "series/tvdb/1"}, []string{"series/imdb/tt1", "series/tvdb/2"}, MaybeSame},
		{[]string{"movie/tmdb/1", "movie/tmdb/2"}, []string{"movie/tmdb/1"}, MaybeSame},
	} {
		if Relate(tt.a, tt.b) != tt.want || Relate(tt.b, tt.a) != tt.want {
			t.Errorf("%v and %v: %d and %d, want %d", tt.a, tt.b, Relate(tt.a, tt.b), Relate(tt.b, tt.a), tt.want)
		}
	}
}

func TestExactText(t *testing.T) {
	for want, parts := range map[string][]Part{
		"season 1 episodes 2 and 5":                    {{Season: 1, Episode: 5}, {Season: 1, Episode: 2}},
		"season 1 episodes 1 to 3; season 2 episode 4": {{Season: 1, Episode: 1}, {Season: 1, Episode: 2}, {Season: 1, Episode: 3}, {Season: 2, Episode: 4}},
		"seasons 1 to 3 and 5":                         {{Season: 1, Whole: true}, {Season: 2, Whole: true}, {Season: 3, Whole: true}, {Season: 5, Whole: true}},
	} {
		if got := ExactText(parts); got != want {
			t.Errorf("text = %q, want %q", got, want)
		}
	}
}

// Plex gave the item's ID to another movie, which only has the ID of another
// service.
func TestRecordsOfReusedItem(t *testing.T) {
	title := &Title{Kind: Movie, Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, IDs: IDs{TMDB: 2}}}}
	snapshot := &Snapshot{Titles: []*Title{title}}
	old := []string{"item/plex/main/1", "movie/imdb/tt1"}
	snapshot.SetVotes([]Vote{{Keys: old, Account: "a", At: time.Now()}})
	snapshot.Protect([]Protection{{Keys: old, State: Denied}, {Keys: old, State: Approved}})
	if len(title.Votes) != 0 || len(title.Protections) != 1 || title.Protections[0].State != Approved {
		t.Errorf("votes = %+v, protections = %+v", title.Votes, title.Protections)
	}
	request := Protection{Keys: title.Keys(), Account: "a", State: Pending}
	if replaced, err := request.Replaces([]Protection{{Keys: old, Account: "a", State: Denied}, {Keys: old, Account: "a", State: Pending}}, []string{"a"}); err != nil || len(replaced) != 0 {
		t.Errorf("replaced = %+v, %v", replaced, err)
	}
}

func TestPeopleAndDuplicates(t *testing.T) {
	now := time.Now()
	play := func(key, name string, at time.Time) Play {
		source, _, _ := strings.Cut(key, ":")
		return Play{Server: "plex/main", ItemID: "1", Kind: Movie, Start: now.Add(-time.Hour), At: at, Source: source, By: Account{Keys: []string{key}, Name: name}}
	}
	snapshot := Build(Sources{
		Library: []LibraryItem{{Server: "plex/main", ID: "1", Kind: Movie, Title: "Film"}},
		Links:   []Account{{Keys: []string{"tracearr/main:a", "plex:42"}, Name: "Alex"}},
		Plays: []Play{
			play("plex:42", "Alex", now),
			play("tracearr/main:a", "alex", now.Add(time.Minute)),
			play("plex:43", "Alex", now),
		},
	})
	plays := snapshot.Titles[0].Plays
	if len(plays) != 2 || plays[0].By.ID == plays[1].By.ID {
		t.Errorf("plays = %+v, want one by each of two people", plays)
	}
}
