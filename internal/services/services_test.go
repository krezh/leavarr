package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/store"
)

// memory is a Cache without a database.
type memory struct {
	votes   []media.Vote
	mu      sync.Mutex
	key     string
	data    []byte
	plays   map[string]map[string]media.Play
	syncs   map[string]store.Sync
	posters map[string]store.Image
	links   map[string]string
	broken  error
	kept    []media.Protection
	since   map[media.RuleKey]time.Time
	groups  []store.Group
	deleted []media.Removal
	// removals has what was removed, or is nil.
	removals *removals
	// saves counts how often the countdowns were stored.
	saves int
	*drawnPosters
}

func (m *memory) Deleted(context.Context) ([]media.Removal, error) {
	list := slices.Clone(m.deleted)
	if m.removals != nil {
		for _, removal := range m.removals.list {
			if removal.Deleted {
				list = append(list, removal)
			}
		}
	}
	return list, nil
}

func (m *memory) Groups(context.Context) ([]store.Group, error) { return m.groups, nil }

func (m *memory) Countdowns(context.Context) (map[media.RuleKey]time.Time, error) {
	return m.since, nil
}

func (m *memory) SaveCountdowns(_ context.Context, since map[media.RuleKey]time.Time) error {
	m.since = since
	m.saves++
	return nil
}

func (m *memory) Protections(context.Context) ([]media.Protection, error) {
	return slices.Clone(m.kept), nil
}

func (m *memory) AddProtection(_ context.Context, p media.Protection, markers map[media.RuleKey]time.Time, _ ...string) ([]media.Protection, error) {
	p.ID = int64(len(m.kept) + 1)
	for k, since := range markers {
		if p.State == media.Pending {
			k.Key += p.PendingSuffix()
		}
		m.since[k] = since
	}
	m.kept = append(m.kept, p)
	return nil, nil
}

func (m *memory) DecideProtection(_ context.Context, p media.Protection) (bool, error) {
	for i, old := range m.kept {
		if old.ID == p.ID && old.State == media.Pending {
			m.kept[i] = p
			if p.State == media.Approved {
				for key, since := range m.since {
					if kept, ok := strings.CutSuffix(key.Key, p.PendingSuffix()); ok {
						key.Key = kept
						m.since[key] = since
					}
				}
			}
			return true, nil
		}
	}
	return false, nil
}

func (m *memory) EndProtection(_ context.Context, id int64) error {
	m.kept = slices.DeleteFunc(m.kept, func(p media.Protection) bool { return p.ID == id })
	return nil
}

func (m *memory) Votes(context.Context) ([]media.Vote, error) {
	for i := range m.votes {
		m.votes[i].ID = int64(i + 1)
	}
	return slices.Clone(m.votes), nil
}

func (m *memory) AddVote(_ context.Context, v media.Vote) error {
	m.votes = append(m.votes, v)
	return nil
}

func (m *memory) RemoveVotes(_ context.Context, keys, accounts []string) error {
	m.votes = slices.DeleteFunc(m.votes, func(v media.Vote) bool {
		return slices.Contains(accounts, v.Account) && slices.ContainsFunc(v.Keys, func(key string) bool { return slices.Contains(keys, key) })
	})
	return nil
}

func (m *memory) ClearVotes(_ context.Context, ids []int64) error {
	m.votes = slices.DeleteFunc(m.votes, func(v media.Vote) bool { return slices.Contains(ids, v.ID) })
	return nil
}

func newMemory() *memory {
	return &memory{plays: map[string]map[string]media.Play{}, syncs: map[string]store.Sync{}, posters: map[string]store.Image{}, links: map[string]string{}, drawnPosters: &drawnPosters{}}
}

func (m *memory) Accounts(context.Context) (signedIn, links []media.Account, err error) {
	people := map[string][]string{}
	for key, person := range m.links {
		people[person] = append(people[person], key)
	}
	for _, keys := range people {
		links = append(links, media.Account{Keys: keys})
	}
	return []media.Account{{Keys: []string{"sso:kim"}, Name: "Kim"}, {Keys: []string{"plex:42"}, Name: "alexplex"}}, links, m.broken
}

func (m *memory) Link(_ context.Context, keys []string) error {
	person := fmt.Sprint(time.Now().UnixNano())
	for _, key := range keys {
		m.links[key] = person
	}
	return nil
}

func (m *memory) Unlink(_ context.Context, keys []string) error {
	for _, key := range keys {
		delete(m.links, key)
	}
	return nil
}

func (m *memory) LastLoad(context.Context) (string, []byte, error) { return m.key, m.data, nil }

func (m *memory) SaveLoad(_ context.Context, key string, data []byte, _ []string) error {
	m.key, m.data = key, data
	return nil
}

func (m *memory) Plays(_ context.Context, source string) (map[string]media.Play, store.Sync, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	plays := map[string]media.Play{}
	maps.Copy(plays, m.plays[source])
	return plays, m.syncs[source], nil
}

func (m *memory) SavePlays(_ context.Context, source string, plays map[string]media.Play, sync store.Sync, replace bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.plays[source] == nil || replace {
		m.plays[source] = map[string]media.Play{}
	}
	maps.Copy(m.plays[source], plays)
	m.syncs[source] = sync
	return nil
}

func (m *memory) Poster(_ context.Context, id string) (store.Image, bool, error) {
	image, ok := m.posters[id]
	return image, ok, nil
}

func (m *memory) SavePoster(_ context.Context, id string, image store.Image) error {
	m.posters[id] = image
	return nil
}

func load(t *testing.T, handler http.Handler, key string) (*config.Config, State) {
	t.Helper()
	cfg, loader := newLoader(t, handler, key, newMemory())
	loader.Load(context.Background())
	return cfg, loader.State()
}

func newLoader(t *testing.T, handler http.Handler, key string, cache Cache) (*config.Config, *Loader) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte(fake.Config(server.URL, path)))
	if err != nil {
		t.Fatal(err)
	}
	return cfg, NewLoader(cfg.Connections.All(), cfg.Rules, cache)
}

func TestLoadAndPreview(t *testing.T) {
	cfg, state := load(t, fake.Handler(), fake.Key)
	for _, status := range state.Statuses {
		if !status.OK || len(status.Warnings) > 0 {
			t.Errorf("%+v", status)
		}
	}
	if state.Snapshot.UnplacedPlays != 1 {
		t.Errorf("UnplacedPlays = %d, want 1", state.Snapshot.UnplacedPlays)
	}

	titles := map[string]*media.Title{}
	for _, title := range state.Snapshot.Titles {
		if titles[title.Name] != nil {
			t.Errorf("%s is listed twice", title.Name)
		}
		titles[title.Name] = title
	}
	old := titles["Old Movie"]
	if len(old.Library) != 2 || len(old.Managed) != 1 || len(old.Plays) != 1 || len(old.Requests) != 0 {
		t.Errorf("Old Movie = %+v", old)
	}
	if item := old.Library[0]; item.Rating != 7.5 || item.Resolution != "2160p" || !slices.Equal(item.Genres, []string{"Drama"}) {
		t.Errorf("Old Movie on Plex = %+v", item)
	}
	seeding := titles["Seeding Movie"]
	if item := seeding.Library[0]; !slices.Equal(item.Labels, []string{"Keep"}) || !slices.Equal(item.Collections, []string{"Favourites"}) {
		t.Errorf("Seeding Movie on Plex = %+v", item)
	}
	if len(seeding.Torrents) != 1 || !seeding.Torrents[0].Seeding || old.Torrents[0].Seeding {
		t.Errorf("torrents = %+v, %+v", seeding.Torrents, old.Torrents)
	}
	if show := titles["Some Show"]; show.Managed[0].OnDisk != "some show" || !slices.Equal(show.Library[0].OnDisk, []string{"some show"}) {
		t.Errorf("folders = %q, %q", show.Managed[0].OnDisk, show.Library[0].OnDisk)
	}
	if len(titles["Some Show"].Managed[0].Episodes) != 2 {
		t.Errorf("Some Show = %+v", titles["Some Show"].Managed[0])
	}

	describe := func(rule rules.Rule) string {
		var list []string
		for _, title := range state.Snapshot.Titles {
			if match, ok := rule.Check(title, state.Snapshot, time.Now()); ok {
				list = append(list, fmt.Sprintf("%s: %s %s", title.Name, match.State, match.Reason))
			}
		}
		return strings.Join(list, ", ")
	}
	if got := describe(cfg.Rules[0]); got != "Old Movie: stays , Seeding Movie: leftOut Still seeding, Seen Movie: leaving , Unmanaged Movie: leftOut Not in Radarr" {
		t.Errorf("movies = %q", got)
	}
	if got := describe(cfg.Rules[1]); got != "Some Show: leaving " {
		t.Errorf("series = %q", got)
	}
	some, _ := cfg.Rules[1].Check(titles["Some Show"], state.Snapshot, time.Now())
	if got := some.Trace.Children[2].Result; got != rules.Yes {
		t.Errorf("requester watched every episode = %s", got)
	}
}

func TestEpisodeNumbers(t *testing.T) {
	services := fake.New()
	services.Shift()
	cfg, state := load(t, services, fake.Key)
	for _, title := range state.Snapshot.Titles {
		if title.Name != "Some Show" {
			continue
		}
		some, _ := cfg.Rules[1].Check(title, state.Snapshot, time.Now())
		if got := some.Trace.Children[2].Result; len(title.Library[0].Episodes) != 3 || got != rules.Unknown {
			t.Errorf("episodes = %v, requester watched every episode = %s", title.Library[0].Episodes, got)
		}
	}

	_, loader := newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("includeItemTypes") {
		case "Movie,Series":
			_, _ = fmt.Fprint(w, `{"TotalRecordCount":1,"Items":[{"Id":"S-1","Type":"Series","Name":"Some Show"}]}`)
		case "Episode":
			_, _ = fmt.Fprint(w, `{"TotalRecordCount":5,"Items":[
				{"Id":"1","SeriesId":"s1","ParentIndexNumber":1,"IndexNumber":1,"LocationType":"FileSystem","MediaSources":[{"Id":"1","Size":10},{"Id":"9","Size":20}]},
				{"Id":"2","SeriesId":"s1","ParentIndexNumber":1,"IndexNumber":2,"IndexNumberEnd":3},
				{"Id":"3","SeriesId":"s1","ParentIndexNumber":1,"IndexNumber":4,"LocationType":"Virtual"},
				{"Id":"4","SeriesId":"s1"},
				{"Id":"5","SeriesId":"s2","ParentIndexNumber":1,"IndexNumber":1}]}`)
		default:
			services.ServeHTTP(w, r)
		}
	}), fake.Key, newMemory())
	index := slices.IndexFunc(loader.connections, func(c config.NamedConnection) bool { return c.Kind == "jellyfin" })
	loaded, err := loadJellyfin(t.Context(), "jellyfin/main", loader.connections[index].Connection, env{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]media.EpisodeKey{"1": {{Season: 1, Episode: 1}}, "2": {{Season: 1, Episode: 2}, {Season: 1, Episode: 3}}, "4": {{Season: media.NoNumber, Episode: media.NoNumber}}}
	if episodes := loaded.library[0].Episodes; !reflect.DeepEqual(episodes, want) {
		t.Errorf("episodes = %v", episodes)
	}
	check := func(loaded *part) {
		t.Helper()
		if sizes := loaded.library[0].EpisodeSizes["1"]; !slices.Equal(sizes, []int64{10, 20}) {
			t.Errorf("sizes = %v", sizes)
		}
		if len(loaded.orphans) != 1 || loaded.orphans[0].ID != "s2" || !reflect.DeepEqual(loaded.orphans[0].Episodes, map[string][]media.EpisodeKey{"5": {{Season: 1, Episode: 1}}}) {
			t.Errorf("orphans = %+v", loaded.orphans)
		}
	}
	check(loaded)

	_, loader = newLoader(t, onPlex(services, func() string { return `{"ratingKey":"s1","title":"Some Show"}` }, func() string {
		return `{"ratingKey":"1","grandparentRatingKey":"s1","parentIndex":1,"index":1,"Media":[{"Part":[{"id":1,"size":10}]},{"Part":[{"id":2,"size":20}]}]},
			{"ratingKey":"5","grandparentRatingKey":"s2","parentIndex":1,"index":1}`
	}), fake.Key, newMemory())
	index = slices.IndexFunc(loader.connections, func(c config.NamedConnection) bool { return c.Kind == "plex" })
	loaded, err = loadPlex(t.Context(), "plex/main", loader.connections[index].Connection, env{})
	if err != nil {
		t.Fatal(err)
	}
	loaded.library = slices.DeleteFunc(loaded.library, func(item media.LibraryItem) bool { return item.ID != "s1" })
	check(loaded)
}

// A load without a server says so.
func TestPartial(t *testing.T) {
	down := false
	services := fake.Handler()
	_, loader := newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down && strings.HasPrefix(r.URL.Path, "/plex/") {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		services.ServeHTTP(w, r)
	}), fake.Key, newMemory())
	for _, down = range []bool{false, true, false} {
		loader.Load(t.Context())
		link, ok := loader.State().Snapshot.Links["item/plex/main/11"]["movie/tmdb/101"]
		if !ok || !link.Until.IsZero() {
			t.Errorf("down = %t: %+v, %t", down, link, ok)
		}
	}
}

// onPlex answers for the series and episodes on Plex, and leaves the rest to the
// other handler.
func onPlex(services http.Handler, series func() string, episodes func() string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		list := ""
		if r.URL.Path == "/plex/library/sections/2/all" {
			switch query := r.URL.Query(); {
			case query.Get("type") == "2" && len(query) <= 4 && series != nil:
				list = series()
			case query.Get("type") == "4":
				list = episodes()
			}
		}
		if list == "" {
			services.ServeHTTP(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"MediaContainer":{"totalSize":%d,"Metadata":[%s]}}`, strings.Count(list, `"ratingKey"`), list)
	})
}

// The numbers match again after Plex made the first episode a special, but the
// new first one wasn't watched.
func TestMovedEpisode(t *testing.T) {
	const same = `{"ratingKey":"21","grandparentRatingKey":"20","parentIndex":1,"index":1},{"ratingKey":"22","grandparentRatingKey":"20","parentIndex":1,"index":2}`
	const moved = `{"ratingKey":"21","grandparentRatingKey":"20","parentIndex":0,"index":1},{"ratingKey":"23","grandparentRatingKey":"20","parentIndex":1,"index":1},{"ratingKey":"22","grandparentRatingKey":"20","parentIndex":1,"index":2}`
	for _, unit := range []string{"series", "seasons", "episodes"} {
		t.Run(unit, func(t *testing.T) {
			leaves := same
			cache := newMemory()
			cfg, loader := newLoader(t, onPlex(fake.Handler(), nil, func() string { return leaves }), fake.Key, cache)
			rule := &loader.rules[1]
			rule.For, rule.When = unit, &rules.Condition{Field: "watched_every_episode", Is: "not_empty"}
			if unit != "series" {
				rule.ReturningSeries = ""
			}
			if unit == "episodes" {
				rule.When = &rules.Condition{Field: "last_watched", Is: "not_empty"}
			}
			check := func(want rules.State) {
				t.Helper()
				loader.Load(t.Context())
				state := loader.State()
				for _, title := range state.Snapshot.Titles {
					if title.Name != "Some Show" {
						continue
					}
					match, _ := rule.Check(title, state.Snapshot, time.Now())
					got := match.State
					for _, part := range match.Parts {
						if part.Season == 1 && part.Episode <= 1 {
							got = part.State
						}
					}
					if got != want {
						t.Errorf("%s, want %s: %q %+v", got, want, match.Reason, match.Parts)
					}
				}
			}
			check(rules.Leaving)
			leaves = moved
			check(rules.LeftOut)

			// It stays that way when Plex doesn't list the special any more.
			leaves = strings.SplitN(moved, "},", 2)[1]
			loader = NewLoader(cfg.Connections.All(), loader.rules, cache)
			check(rules.LeftOut)
		})
	}
}

// An episode can be of another series, or another one can have its number.
func TestEpisodeOfAnotherSeries(t *testing.T) {
	const other = `{"ratingKey":"20","title":"Some Show","year":2010,"Guid":[{"id":"tvdb://200"}]},{"ratingKey":"40","title":"Other Show","year":2011,"Guid":[{"id":"tvdb://400"}]}`
	episode := func(id, series string, season, number int) string {
		return fmt.Sprintf(`{"ratingKey":%q,"grandparentRatingKey":%q,"parentIndex":%d,"index":%d}`, id, series, season, number)
	}
	first, second, replaced := episode("21", "20", 1, 1), episode("22", "20", 1, 2), episode("23", "20", 1, 1)
	for what, tt := range map[string]struct {
		loads []string
		want  rules.State
		// other is true if the other series could have been watched.
		other bool
	}{
		"other series and number": {[]string{episode("21", "40", 0, 1) + "," + replaced + "," + second, replaced + "," + second}, rules.LeftOut, true},
		"other series":            {[]string{episode("21", "40", 1, 1) + "," + replaced + "," + second, replaced + "," + second}, rules.LeftOut, true},
		"was a special":           {[]string{first + "," + episode("23", "20", 0, 1) + "," + second, replaced + "," + second, replaced + "," + second}, rules.LeftOut, false},
		"was another number":      {[]string{first + "," + second + "," + episode("23", "20", 1, 3), replaced + "," + second}, rules.LeftOut, false},
		"new file":                {[]string{first + "," + second, replaced + "," + second, replaced + "," + second}, rules.LeftOut, false},
		"two files":               {[]string{first + "," + episode("23", "20", 0, 1) + "," + second, first + "," + replaced + "," + second}, rules.LeftOut, false},
		"same files":              {[]string{first + "," + second, first + "," + second}, rules.Leaving, false},
	} {
		episodes, cache := "", newMemory()
		cfg, loader := newLoader(t, onPlex(fake.Handler(), func() string { return other }, func() string { return episodes }), fake.Key, cache)
		rule := &loader.rules[1]
		rule.When = &rules.Condition{Field: "watched_every_episode", Is: "not_empty"}
		check := func(when string) {
			state, checked := loader.State(), 0
			for _, title := range state.Snapshot.Titles {
				switch title.Name {
				case "Some Show":
					checked++
					if match, _ := rule.Check(title, state.Snapshot, time.Now()); match.State != tt.want {
						t.Errorf("%s, %s: %s %q", what, when, match.State, match.Reason)
					}
				case "Other Show":
					checked++
					if (len(title.Plays) > 0) != tt.other || slices.ContainsFunc(title.Plays, func(play media.TitlePlay) bool { return !play.Unclear }) {
						t.Errorf("%s, %s: other plays = %+v", what, when, title.Plays)
					}
				}
			}
			if checked != 2 {
				t.Errorf("%s, %s: %d series", what, when, checked)
			}
		}
		for _, episodes = range tt.loads {
			loader.Load(t.Context())
		}
		check("after all loads")
		loader = NewLoader(cfg.Connections.All(), loader.rules, cache)
		loader.Load(t.Context())
		check("with only the history")
	}
}

// What was deleted is still known when something else gets its place.
func TestRememberRemoved(t *testing.T) {
	_, loader := newLoader(t, fake.Handler(), fake.Key, newMemory())
	loader.Load(t.Context())
	named := func(title *media.Title) bool { return title.Name == "Seen Movie" }
	titles := loader.State().Snapshot.Titles
	title := titles[slices.IndexFunc(titles, named)]
	if err := loader.removed(t.Context(), title, &rules.Plan{Whole: true, Managed: &title.Managed[0], Actions: []rules.Action{{Kind: rules.Delete}}}); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(loader.State().Snapshot.Titles, named) {
		t.Error("still listed")
	}
	if former := loader.loaded.Former["item/plex/main/11"]; !slices.Equal(former, []media.IDs{{TMDB: 101}}) {
		t.Errorf("former = %+v", former)
	}
	if links := loader.loaded.Links["item/plex/main/11"]; links["movie/tmdb/101"].Until.IsZero() {
		t.Errorf("links = %+v", links)
	}
}

// A refreshed history entry can say less, or something else, than before.
func TestHistoryKeepsTitle(t *testing.T) {
	old := media.Play{Kind: media.Movie, Server: "s", ItemID: "a", IDs: media.IDs{TMDB: 5, IMDB: "tt5"}}
	less := withHistory(old, media.Play{Kind: media.Movie, Server: "s", IDs: media.IDs{IMDB: "tt5"}})
	if less.ItemID != "a" || less.IDs != old.IDs || len(less.Earlier) != 0 {
		t.Errorf("with less: %+v", less)
	}
	other := media.Play{Kind: media.Movie, Server: "s", ItemID: "b", IDs: media.IDs{TMDB: 6}}
	changed := withHistory(old, withHistory(less, other))
	changed = withHistory(changed, other)
	if changed.ItemID != "b" || changed.IDs != other.IDs || len(changed.Earlier) != 1 || changed.Earlier[0].ItemID != "a" || changed.Earlier[0].IDs != old.IDs {
		t.Errorf("with something else: %+v", changed)
	}

	film := func(server, id string, tmdb int) media.LibraryItem {
		return media.LibraryItem{Server: server, ID: id, Kind: media.Movie, Title: fmt.Sprint("Film ", tmdb), IDs: media.IDs{TMDB: tmdb}}
	}
	for _, title := range media.Build(media.Sources{Library: []media.LibraryItem{film("p", "1", 5), film("s", "b", 6)}, Plays: []media.Play{changed}}).Titles {
		if len(title.Plays) != 1 || !title.Plays[0].Unclear {
			t.Errorf("%s: plays = %+v", title.Name, title.Plays)
		}
	}
}

func TestPlayingWhatWasLinked(t *testing.T) {
	b := newBench(t, plenty)
	snapshot := b.loader.State().Snapshot
	index := slices.IndexFunc(snapshot.Titles, func(title *media.Title) bool { return title.Name == "Some Show" })
	title := snapshot.Titles[index]
	b.services.Play("10")
	for linked, want := range map[bool]string{false: "", true: "Someone is watching something on Plex that could be the same title"} {
		snapshot.Past = map[string]string{}
		if linked {
			snapshot.Past["item/plex/main/10"] = title.Key
		}
		if got, err := b.remover.beingWatched(t.Context(), title); err != nil || got != want {
			t.Errorf("linked = %t: %q, %v", linked, got, err)
		}
	}
}

func TestSecondLoad(t *testing.T) {
	ctx := context.Background()
	cache := newMemory()
	var mu sync.Mutex
	var queries []string
	services := fake.Handler()
	cfg, first := newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if query := r.URL.Query(); strings.HasSuffix(r.URL.Path, "/public/history") {
			queries = append(queries, query.Get("since"))
		}
		mu.Unlock()
		services.ServeHTTP(w, r)
	}), fake.Key, cache)
	first.Load(ctx)
	if want := []string{""}; !slices.Equal(queries, want) {
		t.Fatalf("the first load asked for %q, want %q", queries, want)
	}

	// After a restart, the last load is there before anything is loaded.
	second := NewLoader(cfg.Connections.All(), cfg.Rules, cache)
	if err := second.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	want, got := first.State(), second.State()
	if got.Snapshot == nil || !got.LoadedAt.Equal(want.LoadedAt) || !reflect.DeepEqual(got.Statuses, want.Statuses) || len(got.Snapshot.Titles) != len(want.Snapshot.Titles) {
		t.Fatalf("restored %+v, want %+v", got, want)
	}
	for i, title := range got.Snapshot.Titles {
		for _, rule := range cfg.Rules {
			now := time.Now()
			a, _ := rule.Check(title, got.Snapshot, now)
			b, _ := rule.Check(want.Snapshot.Titles[i], want.Snapshot, now)
			a.LastWatched, b.LastWatched = time.Time{}, time.Time{}
			// As text, because equal times can have different locations.
			if a, b := fmt.Sprintf("%+v", a), fmt.Sprintf("%+v", b); a != b {
				t.Errorf("%s: restored %s, want %s", title.Name, a, b)
			}
		}
	}

	// The next load only asks for new plays, and still has the old ones.
	queries = nil
	second.Load(ctx)
	since := time.Now().Add(-playOverlap)
	for _, query := range queries {
		if date(query).Before(since.Add(-time.Minute)) {
			t.Errorf("the second load asked for %q", query)
		}
	}
	if len(queries) != 1 || second.State().UnplacedPlays != 1 {
		t.Errorf("queries = %q, unplaced = %d", queries, second.State().UnplacedPlays)
	}

	// Other connections must not use this load.
	other := cfg.Connections.All()
	other[0].URL += "/other"
	third := NewLoader(other, cfg.Rules, cache)
	if err := third.Restore(ctx); err != nil || third.State().Snapshot != nil {
		t.Errorf("restored a load of other connections, err = %v", err)
	}
	// What the items were is still known.
	third.Load(ctx)
	if former := third.State().Snapshot.Former; len(former) == 0 {
		t.Error("forgot what isn't listed any more")
	}
}

func TestFirstFetchContinues(t *testing.T) {
	ctx := context.Background()
	cache := newMemory()
	play := func(id string, at time.Time) map[string]media.Play {
		return map[string]media.Play{id: {Title: id, At: at}}
	}
	var asked []position
	views := 0
	run := func(fetch fetchPlays) (map[string]media.Play, error) {
		asked = nil
		return updatePlays(ctx, env{Cache: cache, progress: func(n int) { views = n }}, "source", func(from position, page func(map[string]media.Play, string) error) error {
			asked = append(asked, from)
			return fetch(from, page)
		})
	}

	// The connection breaks after the first page.
	broken := errors.New("broken")
	_, err := run(func(_ position, page func(map[string]media.Play, string) error) error {
		if err := page(play("a", time.Now()), "second"); err != nil {
			return err
		}
		return broken
	})
	if !errors.Is(err, broken) || cache.syncs["source"].Cursor != "second" || len(cache.plays["source"]) != 1 {
		t.Fatalf("err = %v, stored %+v", err, cache)
	}

	// Two days later, it continues and also gets what is new since then.
	sync := cache.syncs["source"]
	sync.Since = sync.Since.Add(-48 * time.Hour)
	cache.syncs["source"] = sync
	plays, err := run(func(from position, page func(map[string]media.Play, string) error) error {
		if from.cursor != "" {
			return page(play("b", time.Now()), "")
		}
		return page(play("c", time.Now()), "")
	})
	if want := []position{{cursor: "second"}, {since: sync.Since}}; err != nil || len(plays) != 3 || views != 3 || !slices.Equal(asked, want) {
		t.Errorf("plays = %v, views = %d, asked for %+v, err = %v", plays, views, asked, err)
	}
	if got := cache.syncs["source"]; got.Cursor != "" || got.FullAt.IsZero() || len(cache.plays["source"]) != 3 {
		t.Errorf("stored sync = %+v, plays = %v", got, cache.plays["source"])
	}

	// A position that the service no longer knows starts over.
	cache.syncs["source"] = store.Sync{Since: time.Now().Add(-playOverlap), Cursor: "old"}
	_, err = run(func(from position, page func(map[string]media.Play, string) error) error {
		if from.cursor != "" {
			return fmt.Errorf("history: %w", statusError{http.StatusBadRequest})
		}
		return page(play("a", time.Now()), "")
	})
	if err != nil || len(asked) < 2 || asked[1] != (position{}) {
		t.Errorf("asked for %+v, err = %v", asked, err)
	}

	// The weekly fetch forgets plays that are gone, but only once it finished.
	cache.syncs["source"] = store.Sync{Since: time.Now(), FullAt: time.Now().Add(-2 * fullInterval)}
	if _, err := run(func(position, func(map[string]media.Play, string) error) error { return broken }); !errors.Is(err, broken) || len(cache.plays["source"]) != 3 {
		t.Errorf("a failed fetch changed the plays: %v, err = %v", cache.plays["source"], err)
	}
	if plays, err := run(func(_ position, page func(map[string]media.Play, string) error) error {
		return page(play("a", time.Now()), "")
	}); err != nil || len(plays) != 1 || len(cache.plays["source"]) != 1 || asked[0] != (position{}) {
		t.Errorf("plays = %v, stored %v, err = %v", plays, cache.plays["source"], err)
	}
}

func TestProgress(t *testing.T) {
	services := fake.Handler()
	var loader *Loader
	var during State
	_, loader = newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/public/history") {
			during = loader.State()
		}
		services.ServeHTTP(w, r)
	}), fake.Key, newMemory())
	loader.Load(context.Background())
	if !during.Loading || len(during.Progress) != 7 || during.Progress[0].Label != "Plex" {
		t.Errorf("while loading: %+v", during)
	}
	if after := loader.State(); after.Loading || after.Progress != nil {
		t.Errorf("after loading: %+v", after)
	}
}

func TestMergePlay(t *testing.T) {
	now := time.Now()
	old := media.Play{Title: "Old name", At: now, Percent: 95, Watched: true}
	got := mergePlay(old, media.Play{Title: "New name", At: now.Add(-time.Hour), Percent: 5})
	if want := (media.Play{Title: "New name", At: now, Percent: 95, Watched: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	old.Start = now.Add(-3 * time.Hour)
	for _, start := range []time.Time{{}, now.Add(-time.Hour)} {
		if got := mergePlay(old, media.Play{Start: start, At: now}); !got.Start.Equal(old.Start) {
			t.Errorf("start = %v, want %v", got.Start, old.Start)
		}
	}
}

func TestPoster(t *testing.T) {
	ctx := context.Background()
	fetched := 0
	services := fake.Handler()
	_, loader := newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/plex/photo") {
			fetched++
		}
		services.ServeHTTP(w, r)
	}), fake.Key, newMemory())
	loader.Load(ctx)
	id := ""
	for _, title := range loader.State().Snapshot.Titles {
		id += PosterID(title, func(media.LibraryItem) bool { return true })
	}
	for range 2 {
		image, final, err := loader.Poster(ctx, id)
		if err != nil || !final || image.Type != "image/png" || string(image.Data) != fake.Poster {
			t.Errorf("poster = %+v, %v", image, err)
		}
	}
	if fetched != 1 {
		t.Errorf("fetched %d times, want once", fetched)
	}
	if _, _, err := loader.Poster(ctx, "nope"); !errors.Is(err, ErrNoPoster) {
		t.Errorf("err = %v, want ErrNoPoster", err)
	}
}

func TestRejectedKey(t *testing.T) {
	_, state := load(t, fake.Handler(), "hunter2")
	if len(state.Failed()) != 7 {
		t.Errorf("failed = %v, want all", state.Failed())
	}
	for _, status := range state.Statuses {
		if strings.Contains(status.Error, "hunter2") || !strings.Contains(status.Error, "rejected") {
			t.Errorf("%s: %s", status.Name, status.Error)
		}
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("followed a redirect with headers %v", r.Header)
	}))
	defer other.Close()
	_, state := load(t, http.RedirectHandler(other.URL, http.StatusFound), "hunter2")
	if len(state.Failed()) != 7 {
		t.Errorf("failed = %v, want all", state.Failed())
	}
}

func TestSlowsDownWhenAsked(t *testing.T) {
	limited := false
	services := fake.Handler()
	_, state := load(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tracearr/api/v2/public/history" && !limited {
			limited = true
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		services.ServeHTTP(w, r)
	}), fake.Key)
	if !limited || len(state.Failed()) != 0 {
		t.Errorf("limited = %t, failed = %v", limited, state.Failed())
	}
}

func TestRepeatedCursor(t *testing.T) {
	for _, next := range []map[string]string{{"": "a", "a": "a"}, {"": "a", "a": "b", "b": "a"}} {
		asked := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked++
			_, _ = fmt.Fprintf(w, `{"data":[],"meta":{"nextCursor":%q}}`, next[r.URL.Query().Get("cursor")])
		}))
		c := &client{base: server.URL, http: newHTTP()}
		err := tracearrList(t.Context(), c, "history", url.Values{}, func([]tracearrPlay, string) error { return nil })
		if !errors.Is(err, errUnexpectedPage) || asked != len(next) {
			t.Errorf("asked %d times, err = %v", asked, err)
		}
		server.Close()
	}
}

func TestUnknownWatchServer(t *testing.T) {
	services := fake.Handler()
	cfg, state := load(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tracearr/api/v2/public/servers" {
			_, _ = w.Write([]byte(`{"tracearr_version":"3.0","data":[{"server_id":"s2","server_name":"One","server_type":"plex"},{"server_id":"s3","server_name":"Two","server_type":"plex"}]}`))
			return
		}
		services.ServeHTTP(w, r)
	}), fake.Key)
	if state.Snapshot.Covered["plex/main"] {
		t.Error("plex/main counts as covered")
	}
	for _, title := range state.Snapshot.Titles {
		if match, _ := cfg.Rules[0].Check(title, state.Snapshot, time.Now()); match.State == rules.Leaving {
			t.Errorf("%s is leaving without watch data", title.Name)
		}
	}
}

func TestInvalidStop(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Second)
	for _, stop := range []string{"broken", "0001-01-01T00:00:00Z", start.Add(-time.Hour).Format(time.RFC3339)} {
		h := tracearrPlay{StartedAt: start.Format(time.RFC3339), StoppedAt: stop}
		if got := h.play("tracearr/main", "plex"); !got.At.Equal(start) || !got.Open {
			t.Errorf("stop %q: %+v", stop, got)
		}
	}
}

func TestRefreshEpisodeID(t *testing.T) {
	for _, full := range []bool{false, true} {
		cache := newMemory()
		now := time.Now()
		previous := media.Play{Kind: media.Series, Server: "s", ItemID: "20", EpisodeID: "21", Episode: media.EpisodeKey{Season: 1, Episode: 1}, At: now.AddDate(0, 0, -7)}
		cache.plays["source"] = map[string]media.Play{"old": previous}
		sync := store.Sync{FullAt: now}
		if full {
			sync.FullAt = now.Add(-2 * fullInterval)
		}
		cache.syncs["source"] = sync
		fresh := previous
		fresh.Episode.Episode = 2
		fresh.At = now
		previous.EpisodeID = ""
		plays, err := updatePlays(t.Context(), env{Cache: cache, progress: func(int) {}}, "source", func(_ position, page func(map[string]media.Play, string) error) error {
			return page(map[string]media.Play{"old": previous, "new": fresh}, "")
		})
		if err != nil {
			t.Fatal(err)
		}
		if plays["old"].EpisodeID != "21" || cache.plays["source"]["old"].EpisodeID != "21" {
			t.Errorf("full=%v: lost episode ID", full)
		}
		title := media.Build(media.Sources{Library: []media.LibraryItem{{Server: "s", ID: "20", Kind: media.Series}}, Plays: []media.Play{plays["old"], plays["new"]}}).Titles[0]
		if len(title.Plays) != 2 || slices.ContainsFunc(title.Plays, func(p media.TitlePlay) bool { return p.Episode.Numbered() }) {
			t.Errorf("full=%v: renumbered plays %+v", full, title.Plays)
		}
	}
}

func TestConflictingEpisodeRefresh(t *testing.T) {
	old := media.Play{Kind: media.Series, Server: "plex/main", ItemID: "20", EpisodeID: "21", Episode: media.EpisodeKey{Season: 1, Episode: 1}, At: time.Now()}
	for _, change := range []func(*media.Play){
		func(p *media.Play) { p.EpisodeID = "22" },
		func(p *media.Play) { p.Episode.Episode = 2 },
	} {
		current := old
		change(&current)
		refreshed := mergePlay(mergePlay(old, current), current)
		title := media.Build(media.Sources{Library: []media.LibraryItem{{Server: "plex/main", ID: "20", Kind: media.Series}}, Plays: []media.Play{refreshed}}).Titles[0]
		if len(title.Plays) != 1 || title.Plays[0].Episode.Numbered() {
			t.Errorf("conflicting episode: %+v", title.Plays)
		}
	}
}

func TestIncompleteRenumberedHistory(t *testing.T) {
	b := newPartBench(t, plenty, "episodes", "delete")
	rule := &b.loader.rules[0]
	rule.When = &rules.Condition{Field: "play_count", Is: "more_than", Value: 0}
	snapshot := b.loader.State().Snapshot
	var show media.Title
	for _, title := range snapshot.Titles {
		if title.Name == "Some Show" {
			show = *title
		}
	}
	for _, full := range []bool{false, true} {
		for _, omit := range []string{"season", "episode", "parent changed", "new episode ID"} {
			cache := newMemory()
			now := time.Now()
			first := media.Play{Kind: media.Series, Server: "plex/main", ItemID: "20", Title: "Show", EpisodeID: "21", Episode: media.EpisodeKey{Season: 1, Episode: 1}, At: now.Add(-40 * time.Hour), Watched: true, By: media.Account{Keys: []string{"plex:42"}}}
			second := first
			second.Episode.Episode = 2
			second.At = now.Add(-20 * time.Hour)
			cache.plays["source"] = map[string]media.Play{"first": first, "second": second}
			sync := store.Sync{FullAt: now}
			if full {
				sync.FullAt = now.Add(-2 * fullInterval)
			}
			cache.syncs["source"] = sync
			switch omit {
			case "season":
				first.Episode.Season = media.NoNumber
			case "episode":
				first.Episode.Episode = media.NoNumber
			case "new episode ID":
				first.EpisodeID = "31"
			case "parent changed":
				first.ItemID, first.EpisodeID = "30", ""
			}
			plays, err := updatePlays(t.Context(), env{Cache: cache, progress: func(int) {}}, "source", func(_ position, page func(map[string]media.Play, string) error) error {
				return page(map[string]media.Play{"first": first, "second": second}, "")
			})
			if err != nil {
				t.Fatal(err)
			}
			title := media.Build(media.Sources{Library: []media.LibraryItem{{Server: "plex/main", ID: "20", Kind: media.Series, Title: "Show"}}, Plays: []media.Play{plays["first"], plays["second"]}}).Titles[0]
			if len(title.Plays) != 2 || slices.ContainsFunc(title.Plays, func(p media.TitlePlay) bool { return p.Episode.Numbered() }) {
				t.Errorf("%s full=%v: attributed a view to a specific episode: %+v", omit, full, title.Plays)
			}
			if !cache.plays["source"]["second"].Renumbered {
				t.Errorf("%s full=%v: surviving row lost its conflict", omit, full)
			}
			show.Plays = title.Plays
			match, _ := rule.Check(&show, snapshot, now)
			if len(match.Parts) != 2 || slices.ContainsFunc(match.Parts, func(part rules.PartMatch) bool { return part.State != rules.LeftOut }) {
				t.Errorf("%s full=%v: parts %+v", omit, full, match.Parts)
			}
		}
	}
}

func TestRenumberedAcrossTrackers(t *testing.T) {
	for _, keys := range []string{"shared", "one missing", "both missing"} {
		for _, pruned := range []string{"archive", "main"} {
			t.Run(keys+"/"+pruned, func(t *testing.T) {
				ctx := t.Context()
				cache := newMemory()
				handler := fake.Handler()
				var prune bool
				start := time.Now().UTC().Add(-48 * time.Hour)
				_, loader := newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					archive := strings.HasPrefix(r.URL.Path, "/archive/")
					if archive {
						r.URL.Path = strings.Replace(r.URL.Path, "/archive/", "/tracearr/", 1)
					}
					if r.URL.Path != "/tracearr/api/v2/public/history" {
						handler.ServeHTTP(w, r)
						return
					}
					if prune && archive == (pruned == "archive") {
						_, _ = fmt.Fprint(w, `{"data":[]}`)
						return
					}
					number := 2
					if archive {
						number = 1
					}
					at := start
					key := "21"
					if keys == "shared" {
						at = at.Add(-time.Duration(number) * 24 * time.Hour)
					} else if archive || keys == "both missing" {
						key = ""
					}
					_, _ = fmt.Fprintf(w, `{"data":[{"id":"same","server_id":"s2","media_type":"episode","show_title":"Some Show","season_number":1,"episode_number":%d,"rating_key":%q,"grandparent_rating_key":"20","watched":true,"started_at":%q,"stopped_at":%q,"user":{"id":"u1"}}]}`, number, key, at.Format(time.RFC3339), at.Add(42*time.Minute).Format(time.RFC3339))
				}), fake.Key, cache)
				for _, c := range loader.connections {
					if c.Kind == "tracearr" {
						c.Name = "archive"
						c.URL = strings.TrimSuffix(c.URL, "/tracearr") + "/archive"
						loader.connections = append(loader.connections, c)
						break
					}
				}
				loader.rules = loader.rules[1:]
				rule := &loader.rules[0]
				rule.For, rule.ReturningSeries = "episodes", ""
				rule.When = &rules.Condition{Field: "play_count", Is: "more_than", Value: 0}
				for _, want := range []int{2, 1} {
					loader.Load(ctx)
					state := loader.State()
					if !state.usable() {
						t.Fatal(state.Failed())
					}
					found := false
					for _, title := range state.Snapshot.Titles {
						if title.Name != "Some Show" {
							continue
						}
						found = true
						match, _ := rule.Check(title, state.Snapshot, time.Now())
						if len(title.Plays) != want || len(match.Parts) != 2 || slices.ContainsFunc(match.Parts, func(p rules.PartMatch) bool { return p.State != rules.LeftOut }) {
							t.Errorf("after pruning=%t: %d plays, parts %+v", prune, len(title.Plays), match.Parts)
						}
					}
					if !found {
						t.Fatal("missing series")
					}
					prune = true
					for key, sync := range cache.syncs {
						sync.FullAt = time.Now().Add(-2 * fullInterval)
						cache.syncs[key] = sync
					}
				}
			})
		}
	}
}
