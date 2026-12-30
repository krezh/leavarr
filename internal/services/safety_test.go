package services

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

// skippedFor expects that the only title that was left alone has this reason.
func (b *bench) skippedFor(reason string) {
	b.Helper()
	status, err := b.remover.Status(b.Context())
	if err != nil || len(status.Skipped) != 1 || !strings.Contains(status.Skipped[0].Reason, reason) {
		b.Errorf("skipped = %+v, %v, want %q", status.Skipped, err, reason)
	}
}

// afterLoad does something between a load and the removal.
func (b *bench) afterLoad(do func()) {
	b.loader.afterLoad = []func(context.Context, bool){func(ctx context.Context, _ bool) {
		do()
		b.remover.Run(ctx)
	}}
}

// An approval is only for what the admin saw.
func TestApprovalIsExact(t *testing.T) {
	b := newBench(t, Limit{Titles: 0, Size: 1e12})
	b.loader.rules = b.loader.rules[1:]
	key := func() string {
		t.Helper()
		status, err := b.remover.Status(t.Context())
		if err != nil || len(status.Due) != 1 {
			t.Fatalf("due = %+v, %v", status.Due, err)
		}
		return status.Due[0].Key()
	}
	b.load()
	seen := key()
	if again := key(); again != seen {
		t.Errorf("the key changed from %s to %s", seen, again)
	}
	for what, change := range map[string]func(){
		"files": func() { b.services.Forget("sonarr", 3) },
		"steps": func() {
			b.loader.rules[0].Steps = append(b.loader.rules[0].Steps, rules.RuleStep{Name: rules.RemoveFromSeerr})
		},
	} {
		b.load()
		seen = key()
		change()
		b.remover.Approve([]string{seen})
		b.load()
		b.expect()
		if key() == seen {
			t.Errorf("other %s have the same key", what)
		}
	}
	b.remover.Approve([]string{key()})
	b.load()
	if got := b.services.Changes(); len(got) == 0 {
		t.Error("the approved title stays")
	}
}

// Only the media server knows of the episode, and its date can be that of an old
// file.
func TestApprovalBeforeNewEpisode(t *testing.T) {
	b := newBench(t, Limit{Titles: 0, Size: 1e12}, "not_in_manager=delete_from_server")
	b.loader.rules = b.loader.rules[1:]
	b.loader.rules[0].ReturningSeries = "ignore"
	b.services.Leave("sonarr", 5)
	b.load()
	b.expire()
	b.load()
	approve := func() {
		t.Helper()
		status, err := b.remover.Status(t.Context())
		if err != nil || len(status.Due) != 1 {
			t.Fatalf("due = %+v, %v", status.Due, err)
		}
		b.remover.Approve([]string{status.Due[0].Key()})
	}
	approve()
	b.services.AddEpisode(time.Now().AddDate(-1, 0, 0))
	b.load()
	b.expect()
	approve()
	b.load()
	b.expect("plex DELETE /library/metadata/20")
}

func TestProtectedAtTheLastMoment(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.store.beforeHold = func() {
		b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, State: media.Pending}}
	}
	b.load()
	b.expect()
	b.skippedFor("isn't due any more")
	if b.store.held {
		t.Error("nobody can change anything any more")
	}
}

// What was loaded before a failure can be too old to delete anything.
func TestRetryRemovesNothing(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.loader.retryDelay = func(int) time.Duration { return time.Hour }
	address := b.loader.connections[0].URL
	b.loader.connections[0].URL += "/nope"
	b.load()
	b.loader.connections[0].URL = address
	b.loader.load(t.Context(), true)
	if failed := b.loader.State().Failed(); len(failed) != 0 {
		t.Fatalf("failed = %v", failed)
	}
	b.expect()
	b.load()
	b.expect("sonarr DELETE /api/v3/series/5?deleteFiles=true")
}

// A request from after the load is for another copy.
func TestNewRequestStays(t *testing.T) {
	b := newBench(t, plenty, "steps=delete,remove_from_seerr")
	b.loader.rules = b.loader.rules[:1]
	b.services.Before("radarr DELETE", func() { b.services.Request(101) })
	b.load()
	b.load()
	b.remover.Run(t.Context())
	b.expect("radarr DELETE /api/v3/movie/2?deleteFiles=true")
	if m := b.store.list[0]; m.InSeerr || !slices.Contains(m.Steps, seerrKept) {
		t.Errorf("removal = %+v", m)
	}
}

// What a rule goes by can change between the load and the removal.
func TestChangedSinceTheLoad(t *testing.T) {
	for _, tt := range []struct {
		rule   int
		change func(s *fake.Services)
		reason string
	}{
		{0, func(s *fake.Services) { s.Withdraw(1) }, "requests have changed in Seerr"},
		{0, func(s *fake.Services) { s.Request(101) }, "requests have changed in Seerr"},
		{1, func(s *fake.Services) { s.Continue() }, "more episodes are coming has changed"},
		{0, func(s *fake.Services) { s.Play("987") }, "wasn't there at the last load"},
		{1, func(s *fake.Services) { s.Play("987") }, "wasn't there at the last load"},
	} {
		b := newBench(t, plenty)
		b.loader.rules = b.loader.rules[tt.rule : tt.rule+1]
		b.afterLoad(func() { tt.change(b.services) })
		b.load()
		b.expect()
		b.skippedFor(tt.reason)
	}
}

func TestCouldBePlaying(t *testing.T) {
	for kind, want := range map[string][2]bool{
		"": {true, true}, "movie": {true, false}, "Movie": {true, false}, "Episode": {false, true}, "track": {}, "Audio": {},
	} {
		p := playing{kind: kind}
		if got := [2]bool{p.couldBe(media.Movie), p.couldBe(media.Series)}; got != want {
			t.Errorf("%q could be %v, want %v", kind, got, want)
		}
	}
}

// A server that didn't have the title at the last load can have it now.
func TestWatchedOnAnotherServer(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.afterLoad(func() { b.services.Fail("jellyfin GET /Sessions") })
	b.load()
	b.expect()
}

func TestSeveralSeerrs(t *testing.T) {
	const mixed = "Left it in Seerr, since someone requested it again there, and removed it from every other Seerr"
	for want, again := range map[string][2]bool{seerrDone: {}, seerrKept: {true, true}, mixed: {true, false}} {
		b := newBench(t, plenty)
		other := fake.New()
		server := httptest.NewServer(other)
		t.Cleanup(server.Close)
		index := slices.IndexFunc(b.loader.connections, func(c config.NamedConnection) bool { return c.Kind == "seerr" })
		second := b.loader.connections[index]
		second.Name, second.URL = "second", server.URL+"/seerr"
		b.loader.connections = append(slices.Clone(b.loader.connections), second)
		for i, services := range []*fake.Services{b.services, other} {
			if again[i] {
				services.Request(101)
			}
		}
		allowed := func(context.Context) error { return nil }
		step, err := b.remover.removeFromSeerr(t.Context(), nil, allowed, media.Movie, 101, time.Now())
		if err != nil || step != want {
			t.Errorf("step = %q, %v, want %q", step, err, want)
		}
	}
}

func TestDeleteFromServer(t *testing.T) {
	start := func() *bench {
		b := newBench(t, plenty, "not_in_manager=delete_from_server")
		b.loader.rules = b.loader.rules[:1]
		b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"movie/tmdb/101"}, State: media.Approved}}
		return b
	}
	b := start()
	b.load()
	b.expect("plex DELETE /library/metadata/13")
	if len(b.store.list) != 1 || b.store.list[0].Manager != "" || slices.Contains(b.names(), "Unmanaged Movie") {
		t.Errorf("removals = %+v, titles = %v", b.store.list, b.names())
	}

	b = start()
	b.afterLoad(func() { b.services.Add(9, 103) })
	b.load()
	b.expect()
	b.skippedFor("It is in Radarr now")

	b = start()
	b.afterLoad(func() {
		for _, title := range b.loader.loaded.Titles {
			if title.Name == "Unmanaged Movie" {
				title.Library[0].Title = "Another Movie"
			}
		}
	})
	b.load()
	b.expect()
	b.skippedFor("changed on Plex")
}

// Every deletion is checked again right before it.
func TestCheckedBeforeEveryDeletion(t *testing.T) {
	const exclusion = `sonarr POST /api/v3/importlistexclusion {"title":"Some Show","tvdbId":200}`
	start := func(edits ...string) *bench {
		b := newBench(t, plenty, edits...)
		b.loader.rules = b.loader.rules[1:]
		return b
	}
	b := start()
	b.store.beforeHold = func() { b.services.Play("20") }
	b.load()
	b.expect()
	b.skippedFor("watching")

	for what, change := range map[string]func(b *bench){
		"watching": func(b *bench) { b.services.Play("20") },
		"changed":  func(b *bench) { b.services.Forget("sonarr", 3) },
	} {
		b := start("steps=add_import_exclusion,delete")
		b.store.onHeld = func(count int) {
			// The second check is right before the exclusion.
			if count == 2 {
				change(b)
			}
		}
		b.load()
		b.expect(exclusion)
		if len(b.store.list) != 1 || b.store.list[0].Deleted || !strings.Contains(b.store.list[0].Error, what) {
			t.Errorf("%s: removals = %+v", what, b.store.list)
		}
	}

	// The lock can be lost while an action asks something first.
	b = start("steps=add_import_exclusion,delete")
	b.store.onHeld = func(count int) { b.store.lost = count > 1 }
	b.load()
	b.expect()
}

// The same IDs with other sizes are other files.
func TestReplacedFiles(t *testing.T) {
	for i := range 2 {
		b := newBench(t, plenty)
		b.loader.rules = b.loader.rules[i : i+1]
		b.afterLoad(func() {
			for _, title := range b.loader.loaded.Titles {
				for i := range title.Managed {
					item := &title.Managed[i]
					item.FileSize++
					for episode, file := range item.Files {
						file.Size++
						item.Files[episode] = file
					}
				}
			}
		})
		b.load()
		b.expect()
		b.skippedFor("files have changed")
	}
	for what, change := range map[string]func(*media.LibraryItem){
		"size":    func(item *media.LibraryItem) { item.Size++ },
		"file":    func(item *media.LibraryItem) { item.Files = []string{"7:1000000000"} },
		"library": func(item *media.LibraryItem) { item.Sections = []string{"7"} },
	} {
		b := newBench(t, plenty, "not_in_manager=delete_from_server")
		b.loader.rules = b.loader.rules[:1]
		b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"movie/tmdb/101"}, State: media.Approved}}
		b.afterLoad(func() {
			for _, title := range b.loader.loaded.Titles {
				if title.Name == "Unmanaged Movie" {
					change(&title.Library[0])
				}
			}
		})
		b.load()
		b.expect()
		if status, err := b.remover.Status(t.Context()); err != nil || len(status.Skipped) != 1 {
			t.Errorf("other %s: %+v, %v", what, status, err)
		}
	}
}

// An approval is only for a full load that starts after it.
func TestApprovalWaitsForNextLoad(t *testing.T) {
	b := newBench(t, Limit{Titles: 0, Size: 1e12})
	b.loader.rules = b.loader.rules[1:]
	b.load()
	status, err := b.remover.Status(t.Context())
	if err != nil || len(status.Due) != 1 {
		t.Fatalf("status = %+v, %v", status, err)
	}
	key := status.Due[0].Key()
	approved := func() bool {
		status, err := b.remover.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return status.Approved
	}
	b.remover.Approve([]string{key})
	b.remover.Run(t.Context())
	b.expect()
	if !approved() {
		t.Error("a run with older data used the approval")
	}
	// A load that does nothing doesn't end it either.
	b.loader.mu.Lock()
	b.loader.state.Loading = true
	b.loader.mu.Unlock()
	b.load()
	b.loader.mu.Lock()
	b.loader.state.Loading = false
	b.loader.mu.Unlock()
	if !approved() {
		t.Error("a load that didn't start ended the approval")
	}
	b.store.locked = true
	b.load()
	if approved() {
		t.Error("the approval outlives the load for it")
	}
	b.store.locked = false
	b.load()
	b.expect()
	b.remover.Approve([]string{key})
	b.load()
	b.expect("sonarr DELETE /api/v3/series/5?deleteFiles=true")
}

// What is asked for during a load starts after it.
func TestLoadAgain(t *testing.T) {
	b := newBench(t, plenty)
	loads := 0
	done := make(chan struct{})
	b.loader.afterLoad = []func(context.Context, bool){func(context.Context, bool) {
		if loads++; loads == 2 {
			close(done)
		}
	}}
	b.loader.mu.Lock()
	b.loader.again = true
	b.loader.mu.Unlock()
	b.loader.load(t.Context(), true)
	<-done
	b.loader.mu.Lock()
	again := b.loader.again
	b.loader.mu.Unlock()
	if loads != 2 || again {
		t.Errorf("%d loads, again %t", loads, again)
	}
}

// Seerr waits for a load that shows everything, and for new files nothing
// happens there.
func TestSeerrNeedsFullLoad(t *testing.T) {
	const remove, forget = "radarr DELETE /api/v3/movie/2?deleteFiles=true", "seerr DELETE /api/v1/media/1101"
	start := func() *bench {
		b := newBench(t, plenty, "steps=delete,remove_from_seerr")
		b.loader.rules = b.loader.rules[:1]
		b.services.Break("seerr DELETE")
		b.load()
		b.load()
		b.services.Break("")
		b.expect(remove)
		return b
	}
	b := start()
	mixed := func(is bool) {
		b.loader.mu.Lock()
		defer b.loader.mu.Unlock()
		b.loader.state.mixed = is
	}
	mixed(true)
	if err := b.remover.finishSeerr(t.Context(), b.store); err != nil {
		t.Fatal(err)
	}
	b.expect(remove)
	mixed(false)
	// It is mixed by the time that the request would be sent.
	b.store.heldCount = 0
	b.store.onHeld = func(count int) { mixed(count == 2) }
	if err := b.remover.finishSeerr(t.Context(), b.store); err != nil {
		t.Fatal(err)
	}
	b.expect(remove)
	if !b.store.list[0].InSeerr {
		t.Error("gave up")
	}
	b.store.onHeld = nil
	b.load()
	b.expect(remove, forget)

	b = start()
	b.loader.mu.Lock()
	b.loader.loaded.Titles = append(b.loader.loaded.Titles, &media.Title{
		Kind: media.Movie, Managed: []media.ManagedItem{{Manager: "radarr/main", Kind: media.Movie, IDs: media.IDs{TMDB: 101}, HasFiles: true}},
	})
	b.loader.mu.Unlock()
	if err := b.remover.finishSeerr(t.Context(), b.store); err != nil {
		t.Fatal(err)
	}
	b.expect(remove)
	if m := b.store.list[0]; m.InSeerr || m.Error != "" || !slices.Contains(m.Steps, seerrFiles) {
		t.Errorf("removal = %+v", m)
	}
}

// Seerr has one entry for all copies, so it waits until no media server lists
// the title.
func TestSeerrWaitsForMediaServers(t *testing.T) {
	const remove, forget = "radarr DELETE /api/v3/movie/2?deleteFiles=true", "seerr DELETE /api/v1/media/1101"
	b := newBench(t, plenty, "steps=delete,remove_from_seerr")
	b.loader.rules = b.loader.rules[:1]
	b.cache.votes = []media.Vote{{Keys: []string{"movie/tmdb/101"}, Account: "a", At: time.Now()}}
	b.services.Linger(true)
	b.load()
	b.load()
	b.expect(remove)
	if m := b.store.list[0]; !m.InSeerr || m.Error != "" || len(b.cache.votes) != 1 {
		t.Errorf("removal = %+v, votes = %v", m, b.cache.votes)
	}
	b.services.Linger(false)
	b.load()
	b.expect(remove, forget)

	b = newBench(t, plenty, "steps=delete,remove_from_seerr")
	b.loader.rules = b.loader.rules[:1]
	b.services.Linger(true)
	b.load()
	b.store.list[0].At = time.Now().Add(-maxSeerrWait - time.Hour)
	b.load()
	b.expect(remove)
	if m := b.store.list[0]; m.InSeerr || !slices.Contains(m.Steps, seerrListed) {
		t.Errorf("removal = %+v", m)
	}
}

// Without files to delete, nothing has to be gone first.
func TestOnlySeerr(t *testing.T) {
	b := newBench(t, plenty, "steps=add_tag:old,remove_from_seerr")
	b.loader.rules = b.loader.rules[1:]
	b.services.Break("seerr DELETE")
	b.load()
	if m := b.store.list[0]; !m.InSeerr || m.Deleted || !strings.Contains(m.Error, "HTTP 500") {
		t.Errorf("removal = %+v", m)
	}
	b.services.Break("")
	b.load()
	b.load()
	b.expect(`sonarr POST /api/v3/tag {"label":"old"}`, `sonarr PUT /api/v3/series/editor {"applyTags":"add","seriesIds":[5],"tags":[50]}`, "seerr DELETE /api/v1/media/1555")
	if m := b.store.list[0]; len(b.store.list) != 1 || m.InSeerr || m.Error != "" {
		t.Errorf("removals = %+v", b.store.list)
	}
}

// Seerr is tried again after a later load, and by then the title can have to
// stay.
func TestOnlySeerrProtected(t *testing.T) {
	b := newBench(t, plenty, "steps=add_tag:old,remove_from_seerr")
	b.loader.rules = b.loader.rules[1:]
	b.services.Break("seerr DELETE")
	b.load()
	b.services.Break("")
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, State: media.Approved}}
	b.load()
	if got := b.services.Changes(); slices.ContainsFunc(got, func(change string) bool { return strings.HasPrefix(change, "seerr DELETE") }) {
		t.Errorf("changes = %q", got)
	}
	if m := b.store.list[0]; m.InSeerr || !slices.Contains(m.Steps, seerrStays) {
		t.Errorf("removal = %+v", m)
	}
}

// Seerr is only tried again for exactly the same thing, and waits while someone
// has to decide first.
func TestOnlySeerrChanged(t *testing.T) {
	forgot := func(b *bench) bool {
		return slices.ContainsFunc(b.services.Changes(), func(change string) bool { return strings.HasPrefix(change, "seerr DELETE") })
	}
	protect := func(state media.ProtectionState) func(b *bench) {
		return func(b *bench) {
			b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, State: state}}
		}
	}
	for name, tt := range map[string]struct {
		change func(b *bench)
		waits  bool
	}{
		"other target": {func(b *bench) {
			keys := b.store.list[0].Keys
			keys[slices.Index(keys, "series/tmdb/555")] = "series/tmdb/777"
		}, false},
		"other manager": {func(b *bench) { b.store.list[0].Manager = "sonarr/4k" }, false},
		"deletes now": {func(b *bench) {
			b.loader.rules[0].Steps = []rules.RuleStep{{Name: rules.Delete}, {Name: rules.RemoveFromSeerr}}
		}, false},
		// This one is stored, but isn't in what is loaded.
		"protected":         {protect(media.Approved), false},
		"asks for approval": {protect(media.Pending), true},
		"paused":            {func(b *bench) { b.store.paused = true }, true},
		"paused meanwhile": {func(b *bench) {
			b.store.heldCount = 0
			// The second check is right before the change.
			b.store.onHeld = func(count int) { b.store.paused = count == 2 }
		}, true},
	} {
		b := newBench(t, plenty, "steps=add_tag:old,remove_from_seerr")
		b.loader.rules = b.loader.rules[1:]
		b.services.Break("seerr DELETE")
		b.load()
		b.services.Break("")
		tt.change(b)
		if err := b.remover.finishSeerr(t.Context(), b.store); err != nil {
			t.Fatal(err)
		}
		if m := b.store.list[0]; forgot(b) || m.InSeerr != tt.waits {
			t.Errorf("%s: removal = %+v, changes = %q", name, m, b.services.Changes())
		}
		if !tt.waits {
			continue
		}
		// It goes on once nothing is in the way any more.
		b.store.paused, b.store.onHeld, b.cache.kept = false, nil, nil
		if err := b.remover.finishSeerr(t.Context(), b.store); err != nil {
			t.Fatal(err)
		}
		if m := b.store.list[0]; !forgot(b) || m.InSeerr {
			t.Errorf("%s: later removal = %+v", name, m)
		}
	}

	// Nothing is done with what is loaded if a saved change can't be read.
	b := newBench(t, plenty, "steps=add_tag:old,remove_from_seerr")
	b.loader.rules = b.loader.rules[1:]
	b.services.Break("seerr DELETE")
	b.load()
	b.services.Break("")
	b.cache.broken = errors.New("no database")
	if err := b.remover.finishSeerr(t.Context(), b.store); err != nil || forgot(b) || !b.store.list[0].InSeerr {
		t.Errorf("removal = %+v, %v", b.store.list[0], err)
	}
}

// Another copy keeps the entry in Seerr, also if only a request tells that it is
// the same title.
func TestGoneFrom(t *testing.T) {
	now := time.Now()
	removal := media.Removal{Kind: media.Movie, Keys: []string{"item/plex/main/1", "movie/tmdb/1"}, At: now.Add(-time.Hour)}
	for name, tt := range map[string]struct {
		ids, request media.IDs
		want         error
	}{
		"same":              {media.IDs{TMDB: 1}, media.IDs{}, errListed},
		"only by a request": {media.IDs{IMDB: "tt1"}, media.IDs{TMDB: 1, IMDB: "tt1"}, errListed},
		"not sure":          {media.IDs{}, media.IDs{}, errListed},
		"another title":     {media.IDs{TMDB: 2}, media.IDs{}, nil},
	} {
		title := &media.Title{Kind: media.Movie, Library: []media.LibraryItem{{Server: "plex/main", ID: "1", Kind: media.Movie, IDs: tt.ids}}}
		if name == "only by a request" {
			title.Library[0].ID = "2"
			title.Requests = []media.TitleRequest{{IDs: tt.request}}
		}
		if err := goneFrom(State{Snapshot: &media.Snapshot{Titles: []*media.Title{title}}, since: now}, removal); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
}

// Something else can come from a torrent after the load.
func TestSharedTorrent(t *testing.T) {
	for reason, share := range map[string]func(b *bench){
		"":                          func(*bench) {},
		"Something else in Radarr":  func(b *bench) { b.services.Import("radarr", 2, "ABCDEF") },
		"Something else in Sonarr":  func(b *bench) { b.services.Import("sonarr", 5, "ABCDEF") },
		"torrent in Radarr: /api/v": func(b *bench) { b.services.Fail("radarr GET /api/v3/history") },
	} {
		b := newBench(t, plenty, "still_seeding=remove_torrent")
		b.loader.rules = b.loader.rules[:1]
		b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"movie/tmdb/101"}, State: media.Approved}}
		b.afterLoad(func() { share(b) })
		b.load()
		if reason == "" {
			b.expect("qbittorrent POST /api/v2/torrents/delete deleteFiles=true&hashes=abcdef", "radarr DELETE /api/v3/movie/3?deleteFiles=true")
			continue
		}
		b.expect()
		if strings.HasPrefix(reason, "Something") {
			b.skippedFor(reason)
		} else if len(b.store.list) != 1 || !strings.Contains(b.store.list[0].Error, reason) {
			t.Errorf("removals = %+v", b.store.list)
		}
	}
}

// Someone can start watching while the lock is checked, if that takes long.
func TestSlowLock(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.remover.maxCheckTime = time.Second
	b.store.onHeld = func(count int) {
		if count == 2 {
			b.services.Play("20")
			time.Sleep(b.remover.maxCheckTime + 100*time.Millisecond)
		}
	}
	b.load()
	b.expect()
	if len(b.store.list) != 1 || !strings.Contains(b.store.list[0].Error, "too much time") {
		t.Errorf("removals = %+v", b.store.list)
	}
}

// Radarr can still know a title of which the files are gone.
func TestClearVotesWithoutFiles(t *testing.T) {
	b := newBench(t, plenty)
	b.store.paused = true
	keys := []string{"movie/tmdb/104"}
	b.store.list = []media.Removal{{ID: 1, Keys: keys, Kind: media.Movie, Deleted: true, At: time.Now().AddDate(0, 0, -2)}}
	b.cache.votes = []media.Vote{{Keys: keys, Account: "a", At: time.Now().AddDate(0, 0, -3)}}
	if !slices.Contains(b.names(), "Wanted Movie") {
		t.Fatalf("titles = %v", b.names())
	}
	b.load()
	if len(b.cache.votes) != 0 {
		t.Errorf("votes = %+v", b.cache.votes)
	}
}

// A vote ends with the last copy, also if someone deleted that without Leavarr.
func TestClearOldVotes(t *testing.T) {
	b := newBench(t, plenty)
	before := time.Now().AddDate(0, 0, -3)
	b.cache.votes = []media.Vote{
		{Keys: []string{"item/plex/main/999", "movie/tmdb/9001"}, Account: "a", At: before},
		{Keys: []string{"item/plex/main/999", "movie/tmdb/9001"}, Account: "b", At: time.Now().Add(time.Hour)},
		{Keys: []string{"movie/tmdb/101"}, Account: "c", At: before},
		// Another title has the ID on the media server now.
		{Keys: []string{"item/plex/main/11", "movie/tmdb/9002"}, Account: "d", At: before},
	}
	b.remover.store.(*removals).paused = true
	b.load()
	if len(b.cache.votes) != 2 || b.cache.votes[0].Account != "b" || b.cache.votes[1].Account != "c" {
		t.Errorf("votes = %+v", b.cache.votes)
	}
}

// A torrent can start to seed again, or a title can get another one.
func TestTorrentsChange(t *testing.T) {
	const stopped, seeding = `[{"hash":"abcdef","state":"stoppedUP"}]`, `[{"hash":"abcdef","state":"stalledUP"}]`
	for name, tt := range map[string]struct {
		change  func(b *bench)
		skipped string
	}{
		"nothing":       {func(*bench) {}, ""},
		"seeds again":   {func(b *bench) { b.services.Torrents(seeding) }, "torrents have changed"},
		"another state": {func(b *bench) { b.services.Torrents(`[{"hash":"abcdef","state":"stoppedUP","ratio":3}]`) }, ""},
		"downloaded again": {func(b *bench) {
			b.services.Import("radarr", 3, "FEDCBA")
			b.services.Torrents(`[{"hash":"abcdef","state":"stoppedUP"},{"hash":"fedcba","state":"uploading"}]`)
		}, "torrents have changed"},
	} {
		b := newBench(t, plenty, "steps=delete")
		b.loader.rules = b.loader.rules[:1]
		b.services.Torrents(stopped)
		b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"movie/tmdb/101"}, State: media.Approved}}
		b.store.paused = true
		b.load()
		b.expire()
		b.store.paused = false
		b.afterLoad(func() { tt.change(b) })
		b.load()
		if tt.skipped == "" {
			b.expect("radarr DELETE /api/v3/movie/3?deleteFiles=true")
			continue
		}
		t.Log(name)
		b.expect()
		b.skippedFor(tt.skipped)
	}
}

// The torrents that Leavarr removed itself, for example from the first of two
// clients, are no change. The time that has passed isn't one either.
func TestOwnTorrentsRemoved(t *testing.T) {
	b := newBench(t, plenty, "still_seeding=remove_torrent")
	b.store.paused = true
	b.load()
	snapshot := b.loader.State().Snapshot
	due, ok := b.remover.dueTitle(snapshot.Titles[slices.Index(b.names(), "Seeding Movie")], snapshot, nil, time.Now())
	if !ok || due.plan.Actions[0].Kind != rules.RemoveTorrent {
		t.Fatalf("due = %+v", due)
	}
	check := func(done int, want string) {
		t.Helper()
		if reason, err := b.remover.check(t.Context(), due, due.plan.Actions[done:], done, false); err != nil || reason != want {
			t.Errorf("reason = %q, %v, want %q", reason, err, want)
		}
	}
	const changed = "Its torrents have changed since the last load"
	check(0, "")
	b.services.Torrents("[]")
	check(0, changed)
	check(1, "")
	// The rest is still checked, so a new torrent counts.
	b.services.Import("radarr", 3, "FEDCBA")
	b.services.Torrents(`[{"hash":"fedcba","state":"uploading"}]`)
	check(1, changed)
	// So does the removed one if it is back and seeds.
	rule := rules.RuleOf(b.loader.rules, due.Match)
	when := rule.When
	due.Title.Torrents[0].Seeding = false
	rule.When = &rules.Condition{All: []rules.Condition{*when, {Field: "seeding", Is: "equals", Value: false}}}
	b.services.Torrents("[]")
	check(1, "")
	b.services.Torrents(`[{"hash":"abcdef","state":"stoppedUP"}]`)
	check(1, "")
	b.services.Torrents(`[{"hash":"abcdef","state":"uploading"}]`)
	check(1, changed)
	rule.When = when
	b.services.Torrents("")
	due.at = due.at.AddDate(0, 0, -80)
	check(0, changed)
}

// While Leavarr removes the torrent from the first client, the one in the second
// client can start to seed again.
func TestSecondTorrentSeedsAgain(t *testing.T) {
	b := newBench(t, plenty, "still_seeding=remove_torrent")
	b.store.paused = true
	b.load()
	snapshot := b.loader.State().Snapshot
	title := snapshot.Titles[slices.Index(b.names(), "Seeding Movie")]
	due, ok := b.remover.dueTitle(title, snapshot, nil, time.Now())
	if !ok || due.plan.Actions[0].Kind != rules.RemoveTorrent {
		t.Fatalf("due = %+v", due)
	}
	rule := rules.RuleOf(b.loader.rules, due.Match)
	first := title.Torrents[0]
	first.Seeding = false
	second := first
	first.Server, second.Hash = "qbittorrent/first", "fedcba"
	title.Managed[0].Downloads = append(title.Managed[0].Downloads, "FEDCBA")
	title.Torrents = []media.Torrent{first, second}
	rule.When = &rules.Condition{All: []rules.Condition{*rule.When, {Field: "seeding", Is: "equals", Value: false}}}
	if due, ok = b.remover.dueTitle(title, snapshot, nil, time.Now()); !ok || len(due.plan.Actions) != 3 {
		t.Fatalf("due = %+v", due)
	}
	b.services.Import("radarr", 3, "FEDCBA")
	for state, want := range map[string]string{"stoppedUP": "", "uploading": "Its torrents have changed since the last load"} {
		b.services.Torrents(`[{"hash":"fedcba","state":"` + state + `"}]`)
		if reason, err := b.remover.sameTorrents(t.Context(), due, due.plan.Actions[:1]); err != nil || reason != want {
			t.Errorf("%s: reason = %q, %v, want %q", state, reason, err, want)
		}
	}
}

// Another Radarr can get the movie after the load, and still seed it.
func TestNewCopyInOtherManager(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[:1]
	b.afterLoad(func() { b.services.Add(9, 101) })
	b.load()
	b.expect()
	b.skippedFor("It is in Radarr now")
}

// The file that someone voted about can be in another manager, and be gone since
// the load.
func TestOtherManagerLosesFile(t *testing.T) {
	b := newBench(t, plenty)
	b.store.paused = true
	b.load()
	snapshot := b.loader.State().Snapshot
	title := *snapshot.Titles[slices.Index(b.names(), "Seen Movie")]
	due, ok := b.remover.dueTitle(&title, snapshot, nil, time.Now())
	if !ok {
		t.Fatal("not due")
	}
	managed := title.Managed
	for name, change := range map[string]func(item *media.ManagedItem){
		"other movie": func(item *media.ManagedItem) { item.ID = 3 },
		"gone":        func(item *media.ManagedItem) { item.ID = 99 },
		"other date":  func(item *media.ManagedItem) { item.Downloaded = item.Downloaded.Add(-time.Hour) },
	} {
		other := managed[0]
		change(&other)
		title.Managed = append(slices.Clone(managed), other)
		if reason, err := b.remover.check(t.Context(), due, nil, 0, false); err != nil || reason != "Its files have changed since the last load" {
			t.Errorf("%s: reason = %q, %v", name, reason, err)
		}
	}
}

// Someone can request it again while the other services are checked.
func TestRequestDuringCheck(t *testing.T) {
	b := newBench(t, plenty, "steps=add_tag:old,remove_from_seerr")
	b.loader.rules = b.loader.rules[1:]
	b.services.Break("seerr DELETE")
	b.load()
	b.services.Break("")
	changes := b.services.Changes()
	b.remover.maxCheckTime = time.Second
	b.services.Before("sonarr GET /api/v3/episode", func() {
		b.services.Request(555)
		time.Sleep(b.remover.maxCheckTime + 100*time.Millisecond)
	})
	// The check notices the request, and the next try sees that it is newer.
	for try := range 2 {
		if err := b.remover.finishSeerr(t.Context(), b.store); err != nil {
			t.Fatal(err)
		}
		b.expect(changes...)
		if m := b.store.list[0]; m.InSeerr != (try == 0) || slices.Contains(m.Steps, seerrKept) != (try == 1) {
			t.Errorf("try %d: removal = %+v", try, m)
		}
	}
}

// Asking Seerr can take so long that the check has to be made after it.
func TestOnlySeerrChecksLast(t *testing.T) {
	b := newBench(t, plenty, "steps=add_tag:old,remove_from_seerr")
	b.loader.rules = b.loader.rules[1:]
	b.services.Break("seerr DELETE")
	b.load()
	b.services.Break("")
	changes := b.services.Changes()
	b.services.Before("seerr GET /api/v1/tv", func() { b.services.Play("20") })
	if err := b.remover.finishSeerr(t.Context(), b.store); err != nil {
		t.Fatal(err)
	}
	b.expect(changes...)
	if m := b.store.list[0]; !m.InSeerr {
		t.Errorf("removal = %+v", m)
	}
}

// A title of which nothing is deleted also only leaves Seerr if that is still
// right, and is tried again otherwise.
func TestOnlySeerrChecksAgain(t *testing.T) {
	b := newBench(t, plenty, "steps=add_tag:old,remove_from_seerr")
	b.loader.rules = b.loader.rules[1:]
	b.services.Break("seerr DELETE")
	b.load()
	b.services.Break("")
	changes := b.services.Changes()
	b.afterLoad(func() { b.services.Play("20") })
	b.load()
	b.expect(changes...)
	if m := b.store.list[0]; !m.InSeerr {
		t.Errorf("removal = %+v", m)
	}
	b.afterLoad(func() { b.services.Play("") })
	b.load()
	b.expect(append(changes, "seerr DELETE /api/v1/media/1555")...)
}

// Titles that always fail don't stop a run before it tried enough, and every
// attempt is reported.
func TestSeerrFailures(t *testing.T) {
	b := newBench(t, plenty)
	b.services.Break("seerr DELETE")
	for id := range int64(5) {
		b.store.list = append(b.store.list, media.Removal{ID: id + 1, Kind: media.Movie, Keys: []string{fmt.Sprint("movie/tmdb/", 900+id)}, InSeerr: true, Deleted: true, At: time.Now().AddDate(0, 0, -1)})
	}
	if err := b.remover.finishSeerr(t.Context(), b.store); err != nil {
		t.Fatal(err)
	}
	failed := 0
	for _, m := range b.store.list {
		if m.Error != "" {
			failed++
		}
	}
	if failed != maxFailures {
		t.Errorf("%d failed, want %d", failed, maxFailures)
	}
}

// The check and the wait for the lock share the time.
func TestCheckTimeIsShared(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.remover.maxCheckTime = time.Second
	b.store.beforeHold = func() {
		b.services.Before("sonarr GET /api/v3/episode", func() { time.Sleep(600 * time.Millisecond) })
	}
	b.store.onHeld = func(count int) {
		if count == 2 {
			time.Sleep(600 * time.Millisecond)
		}
	}
	b.load()
	b.expect()
	if len(b.store.list) != 1 || !strings.Contains(b.store.list[0].Error, "too much time") {
		t.Errorf("removals = %+v", b.store.list)
	}
}

// The check looks at what is playing last, and starts again if it took long.
func TestSlowCheck(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.afterLoad(func() { b.services.Before("sonarr GET /api/v3/episode", func() { b.services.Play("20") }) })
	b.load()
	b.expect()
	b.skippedFor("watching")

	b = newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.remover.maxCheckTime = -1
	b.load()
	b.expect()
	if len(b.store.list) != 1 || !strings.Contains(b.store.list[0].Error, "too slowly") {
		t.Errorf("removals = %+v", b.store.list)
	}
}

// A series that got an episode since the load isn't what the rule looked at.
func TestNewEpisodeOnServer(t *testing.T) {
	b := newBench(t, plenty)
	b.store.paused = true
	b.load()
	title := &media.Title{Kind: media.Series, Library: slices.Clone(b.loader.State().Snapshot.Titles[slices.Index(b.names(), "Some Show")].Library)}
	plan := &rules.Plan{Actions: []rules.Action{{Kind: rules.DeleteFromServer, Service: "plex/main", Item: "20"}}}
	check := func(want string) {
		t.Helper()
		if reason, err := b.remover.sameItems(t.Context(), title, plan, 0, false); err != nil || reason != want {
			t.Errorf("reason = %q, %v, want %q", reason, err, want)
		}
	}
	const changed = "It has changed on Plex since the last load"
	check("")
	b.services.AddEpisode(time.Now().AddDate(-1, 0, 0))
	check(changed)
	title.Library[0].Files = []string{"26="}
	check("")
	// The date tells which votes and countdowns count.
	added := title.Library[0].Added
	title.Library[0].Added = added.Add(-time.Hour)
	check(changed)
	title.Library[0].Added = added
	title.Library[0].Files = []string{"unknown"}
	check(changed)
	// The episodes aren't loaded if nothing would be deleted.
	plan.Actions, title.Library[0].Files = nil, nil
	check("")
	c, kind, err := b.remover.client("jellyfin/main")
	if err != nil {
		t.Fatal(err)
	}
	if files, err := c.episodeFiles(t.Context(), kind, "s"); err != nil || !slices.Equal(files, []string{"e1="}) {
		t.Errorf("files = %v, %v", files, err)
	}
}

// The check before a deletion looks at every copy, so all episodes are loaded.
func TestEpisodesOfOtherCopies(t *testing.T) {
	b := newBench(t, plenty, "not_in_manager=delete_from_server")
	b.services.AddEpisode(time.Now().AddDate(-1, 0, 0))
	index := slices.IndexFunc(b.loader.rules, func(rule rules.Rule) bool { return rule.For == "series" })
	b.loader.rules = slices.Clone(b.loader.rules[index : index+1])
	b.loader.rules[0].NotInManager, b.loader.rules[0].Servers = rules.DeleteFromServer, []string{"plex/main"}
	title := &media.Title{Kind: media.Series, Library: []media.LibraryItem{
		{Server: "plex/main", ID: "20", Kind: media.Series, Libraries: []string{"TV"}},
		{Server: "jellyfin/main", ID: "s", Kind: media.Series, Libraries: []string{"TV"}},
	}}
	b.loader.addEpisodes(t.Context(), &media.Snapshot{Titles: []*media.Title{title}})
	if !slices.Equal(title.Library[0].Files, []string{"26="}) || !slices.Equal(title.Library[1].Files, []string{"e1="}) {
		t.Errorf("library = %+v", title.Library)
	}
}

// If the new data can't be used, the old data doesn't remove anything.
func TestFailedApply(t *testing.T) {
	b := newBench(t, Limit{Titles: 0, Size: 1e12})
	b.loader.retryDelay = func(int) time.Duration { return time.Hour }
	b.remover.Approve([]string{"k"})
	b.cache.broken = errors.New("no database")
	b.load()
	b.cache.broken = nil
	b.remover.limit = plenty
	b.remover.Run(t.Context())
	b.expect()
	status, err := b.remover.Status(t.Context())
	if err != nil || status.Approved || b.loader.State().usable() || len(b.names()) == 0 {
		t.Errorf("status = %+v, %v", status, err)
	}
}

// Radarr's sum of a movie's files can be outdated.
func TestMovieFileSize(t *testing.T) {
	b := newBench(t, plenty)
	b.services.Resize(2, 15e9)
	b.load()
	index := slices.IndexFunc(b.store.list, func(m media.Removal) bool { return m.Name == "Seen Movie" })
	if len(b.store.list) != 2 || index < 0 || b.store.list[index].Size != 15e9 {
		t.Errorf("removals = %+v", b.store.list)
	}
	b = newBench(t, plenty)
	b.loader.rules = b.loader.rules[:1]
	b.services.Resize(2, 0)
	b.load()
	b.expect()
	if status, err := b.remover.Status(t.Context()); err != nil || !status.TooMany {
		t.Errorf("status = %+v, %v", status, err)
	}
}

func TestServersWithTheSameName(t *testing.T) {
	connections := []config.NamedConnection{{Kind: "plex", Name: "Home"}}
	home, other := watchSource{kind: "plex", name: "home"}, watchSource{kind: "plex", name: "Other"}
	for want, siblings := range map[string][]watchSource{"plex/Home": {home, other}, "": {home, home}} {
		if got := findServer(home, siblings, connections); got != want {
			t.Errorf("server = %q, want %q", got, want)
		}
	}
	connections = append(connections, config.NamedConnection{Kind: "plex", Name: "HOME"})
	if got := findServer(home, []watchSource{home}, connections); got != "" {
		t.Errorf("server = %q, but two have the name", got)
	}
}

// A change in Seerr isn't sent twice, since someone could request the title in
// between.
func TestSeerrAsksToSlowDown(t *testing.T) {
	const remove, forget = "radarr DELETE /api/v3/movie/2?deleteFiles=true", "seerr DELETE /api/v1/media/1101"
	b := newBench(t, plenty, "steps=delete,remove_from_seerr")
	b.loader.rules = b.loader.rules[:1]
	b.services.Delay("seerr DELETE")
	b.load()
	b.load()
	b.expect(remove)
	if m := b.store.list[0]; !m.InSeerr || !strings.Contains(m.Error, "too many requests") {
		t.Errorf("removal = %+v", m)
	}
	b.load()
	b.expect(remove, forget)
}

// Someone who wants to change something doesn't wait longer than they want.
func TestWaitForChange(t *testing.T) {
	b := newBench(t, plenty)
	if err := b.loader.changing.lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if err := b.loader.Vote(ctx, media.Vote{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	b.loader.changing.unlock()
}

func TestUnknownSize(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.afterLoad(func() {
		for _, title := range b.loader.loaded.Titles {
			for i := range title.Managed {
				for episode, file := range title.Managed[i].Files {
					file.Size = 0
					title.Managed[i].Files[episode] = file
				}
			}
		}
		if err := b.loader.Recount(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
	b.load()
	b.expect()
	if status, err := b.remover.Status(t.Context()); err != nil || !status.TooMany {
		t.Errorf("status = %+v, %v", status, err)
	}
}

func TestRemovedEpisodesAreStored(t *testing.T) {
	b := newPartBench(t, plenty, "seasons", "delete")
	b.ago("/s1", 61)
	b.load()
	want := []media.EpisodeKey{{Season: 1, Episode: 1}, {Season: 1, Episode: 2}}
	if len(b.store.list) != 1 || b.store.list[0].Manager != "sonarr/main" || !slices.Equal(b.store.list[0].Episodes, want) || b.store.list[0].SeenAt.IsZero() {
		t.Errorf("removals = %+v", b.store.list)
	}
}

func TestOtherCopyStays(t *testing.T) {
	copies := &media.Title{
		Library: []media.LibraryItem{{Server: "plex/main", ID: "1"}, {Server: "jellyfin/main", ID: "2"}},
		Managed: []media.ManagedItem{{Manager: "radarr/main", ID: 1, HasFiles: true}, {Manager: "radarr/4k", ID: 1, HasFiles: true}},
	}
	plan := &rules.Plan{Managed: &copies.Managed[0], Whole: true, Actions: []rules.Action{{Kind: rules.Delete}}}
	left := afterPlan(copies, plan)
	if left == nil || len(left.Managed) != 1 || left.Managed[0].Manager != "radarr/4k" || len(left.Library) != 2 {
		t.Fatalf("left = %+v", left)
	}
	plan.Managed, plan.OtherCopies = &left.Managed[0], true
	if afterPlan(left, plan) == nil {
		t.Error("a title with a copy that the rule doesn't cover is gone")
	}
	plan.OtherCopies = false
	if left = afterPlan(left, plan); left != nil {
		t.Errorf("left = %+v, want nothing", left)
	}
	copies.Managed = nil
	plan = &rules.Plan{Whole: true, Actions: []rules.Action{{Kind: rules.DeleteFromServer, Service: "plex/main", Item: "1"}}}
	if left = afterPlan(copies, plan); left == nil || len(left.Library) != 1 {
		t.Fatalf("left = %+v", left)
	}
	plan.Actions[0] = rules.Action{Kind: rules.DeleteFromServer, Service: "jellyfin/main", Item: "2"}
	if left = afterPlan(left, plan); left != nil {
		t.Errorf("left = %+v, want nothing", left)
	}
}

// Other programs only hear of a title that is gone from every server.
func TestEventOfOneCopy(t *testing.T) {
	title := &media.Title{Name: "Film", Kind: media.Movie}
	plan := &rules.Plan{Actions: []rules.Action{{Kind: rules.DeleteFromServer}}}
	if list := LeavingItems(title, rules.Match{}, plan); len(list) != 0 {
		t.Errorf("items = %+v", list)
	}
	plan.Whole = true
	if list := LeavingItems(title, rules.Match{}, plan); len(list) != 1 {
		t.Errorf("items = %+v", list)
	}
}

// Leavarr finishes the title that it works on, and starts nothing new.
func TestStop(t *testing.T) {
	b := newBench(t, plenty, "steps=delete")
	b.loader.rules = b.loader.rules[1:]
	ctx, cancel := context.WithCancel(t.Context())
	started, goOn := make(chan struct{}), make(chan struct{})
	b.store.beforeHold = func() {
		close(started)
		cancel()
		<-goOn
	}
	go b.loader.Load(ctx)
	<-started
	short, done := context.WithTimeout(t.Context(), time.Millisecond)
	defer done()
	if b.loader.Stop(short) {
		t.Error("didn't wait for the removal")
	}
	close(goOn)
	if !b.loader.Stop(t.Context()) {
		t.Error("the removal didn't finish")
	}
	if len(b.services.Changes()) != len(b.store.list) {
		t.Errorf("changes = %v, stored %+v", b.services.Changes(), b.store.list)
	}
	changes := b.services.Changes()
	b.load()
	b.expect(changes...)
}

// A season of which an episode stays isn't gone, so only the rest is named.
func TestLeavingItemsOfSeason(t *testing.T) {
	b := newPartBench(t, plenty, "seasons", "delete")
	season, episode := 1, 2
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, Season: &season, Episode: &episode, State: media.Approved}}
	b.load()
	snapshot, rule, now := b.loader.State().Snapshot, &b.loader.rules[0], time.Now()
	for _, title := range snapshot.Titles {
		if title.Name != "Some Show" {
			continue
		}
		match, _ := rule.Check(title, snapshot, now)
		list := LeavingItems(title, match, rule.Plan(title, snapshot, now))
		if len(list) != 1 || list[0].Kind != "episode" || *list[0].Episode != 1 || list[0].Size != 2e9 {
			t.Errorf("items = %+v", list)
		}
	}
}

func TestProtectionAcrossIncompleteLoads(t *testing.T) {
	for _, scenario := range []string{"failed", "restored", "denied", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			b := newBench(t, plenty)
			ctx := t.Context()
			b.loader.rules = b.loader.rules[1:]
			rule := &b.loader.rules[0]
			rule.When = &rules.Condition{Field: "requested", Is: "equals", Value: true}
			if scenario == "restored" {
				if err := b.loader.Restore(ctx); err != nil || !b.loader.State().restored {
					t.Fatalf("restore: %v", err)
				}
			}
			season, episode := 1, 2
			p := media.Protection{Keys: []string{"series/tvdb/200"}, State: media.Pending, Season: &season, Episode: &episode}
			if err := b.loader.Protect(ctx, p); err != nil {
				t.Fatal(err)
			}
			p = b.cache.kept[0]
			b.services.Forget("sonarr", 3)
			b.loader.afterLoad = nil
			if scenario != "restored" {
				b.services.Fail("radarr GET")
			}
			b.load()
			if (len(b.loader.State().Failed()) > 0) != (scenario != "restored") {
				t.Fatal(b.loader.State().Failed())
			}
			if scenario != "cancelled" {
				p.State = media.Approved
				if scenario == "denied" {
					p.State = media.Denied
				}
				if found, err := b.loader.DecideProtection(ctx, p); err != nil || !found {
					t.Fatalf("decide: %v, %v", found, err)
				}
			}
			if scenario != "denied" {
				if err := b.loader.EndProtection(ctx, p.ID); err != nil {
					t.Fatal(err)
				}
			}
			b.services.Fail("")
			b.services.ReturnFile("sonarr", 3)
			b.load()
			if !b.loader.State().usable() {
				t.Fatal("load failed")
			}
			b.remover.Run(ctx)
			if scenario == "denied" || scenario == "cancelled" {
				b.expect("sonarr DELETE /api/v3/series/5?deleteFiles=true")
			} else {
				b.expect()
			}
		})
	}
}

func TestGrantOnRestore(t *testing.T) {
	for _, scope := range []string{"episode", "season", "series"} {
		t.Run(scope, func(t *testing.T) {
			b := newBench(t, plenty)
			ctx := t.Context()
			b.loader.rules = b.loader.rules[1:]
			if err := b.loader.Restore(ctx); err != nil || !b.loader.State().restored {
				t.Fatal(err)
			}
			season, episode := 1, 2
			p := media.Protection{Keys: []string{"series/tvdb/200"}, State: media.Approved}
			if scope != "series" {
				p.Season = &season
			}
			if scope == "episode" {
				p.Episode = &episode
			}
			if err := b.loader.Protect(ctx, p); err != nil {
				t.Fatal(err)
			}
			b.services.Fail("radarr GET")
			b.load()
			if len(b.loader.State().Failed()) == 0 {
				t.Fatal("expected failed load")
			}
			if err := b.loader.EndProtection(ctx, b.cache.kept[0].ID); err != nil {
				t.Fatal(err)
			}
			b.services.Fail("")
			b.load()
			if !b.loader.State().usable() {
				t.Fatal("load failed")
			}
			b.expect()
		})
	}
}

func TestProtectionAfterFileDisappears(t *testing.T) {
	b := newBench(t, plenty)
	b.store.paused = true
	season, episode := 1, 2
	p := media.Protection{Keys: []string{"series/tvdb/200"}, Season: &season, Episode: &episode, State: media.Pending}
	b.services.Forget("sonarr", 3)
	b.load()
	if err := b.loader.Protect(t.Context(), p); err == nil || len(b.cache.kept) > 0 {
		t.Fatalf("saved stale protection: %v, %v", b.cache.kept, err)
	}
}

// The selected title can disappear while a protection waits for a load.
func TestProtectionAfterTitleDisappears(t *testing.T) {
	b := newBench(t, plenty)
	b.store.paused = true
	b.services.Leave("sonarr", 5)
	b.services.Linger(false)
	b.load()
	if !b.loader.State().usable() || slices.Contains(b.names(), "Some Show") {
		t.Fatal(b.names())
	}
	for _, state := range []media.ProtectionState{media.Approved, media.Pending} {
		p := media.Protection{Keys: []string{"series/tvdb/200"}, State: state}
		if err := b.loader.Protect(t.Context(), p); !errors.Is(err, media.ErrPartGone) || len(b.cache.kept) != 0 {
			t.Errorf("%s protection for missing title: %v, stored %+v", state, err, b.cache.kept)
		}
	}
}
