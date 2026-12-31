package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/store"
)

// removals is a RemovalStore without a database.
type removals struct {
	paused, locked, lost bool
	// held is true while nobody else can change anything.
	held       bool
	beforeHold func()
	// onHeld is called when the lock is checked, with how often that was.
	onHeld    func(count int)
	heldCount int
	list      []media.Removal
	collected []media.Owned
	sent      []string
	inbox     []media.InboxItem
	discord   []media.DiscordUser
	drawnPosters
}

func (r *removals) SetRequestedAgain(_ context.Context, id int64) error {
	r.list[id-1].RequestedAgain = time.Now()
	return nil
}

func (r *removals) StillInSeerr(context.Context) ([]media.Removal, error) {
	return slices.DeleteFunc(slices.Clone(r.list), func(m media.Removal) bool { return !m.InSeerr }), nil
}

func (r *removals) ForgottenBySeerr(_ context.Context, id int64, step string) error {
	m := &r.list[id-1]
	m.InSeerr, m.Error, m.Steps = false, "", append(m.Steps, step)
	return nil
}

func (r *removals) Collected(context.Context) ([]media.Owned, error) {
	return slices.Clone(r.collected), nil
}

func (r *removals) AddCollected(_ context.Context, c media.Owned) error {
	r.collected = append(r.collected, c)
	return nil
}

func (r *removals) RemoveCollected(_ context.Context, c media.Collected) error {
	r.collected = slices.DeleteFunc(r.collected, func(o media.Owned) bool { return o.Collected == c })
	return nil
}

func (r *removals) LockRemovals(context.Context) (store.RemovalLock, error) {
	if r.locked {
		return nil, nil
	}
	return r, nil
}

func (r *removals) Held(context.Context) error {
	if r.heldCount++; r.onHeld != nil {
		r.onHeld(r.heldCount)
	}
	if r.lost {
		return fmt.Errorf("lost")
	}
	return nil
}

func (r *removals) HoldChanges(context.Context) (func(), error) {
	if r.beforeHold != nil {
		r.beforeHold()
	}
	r.held = true
	return func() { r.held = false }, nil
}
func (r *removals) Release()                                  {}
func (r *removals) Paused(context.Context) (bool, error)      { return r.paused, nil }
func (r *removals) SetPaused(_ context.Context, p bool) error { r.paused = p; return nil }
func (r *removals) AddRemoval(_ context.Context, m media.Removal) (int64, error) {
	m.At, m.ID = time.Now(), int64(len(r.list)+1)
	r.list = append(r.list, m)
	return m.ID, nil
}

func (r *removals) FailedInSeerr(_ context.Context, id int64, problem string) error {
	r.list[id-1].Error = problem
	return nil
}
func (r *removals) Removals(context.Context, int) ([]media.Removal, error) { return r.list, nil }
func (r *removals) Finished(context.Context) (map[string][]media.Finished, error) {
	finished := map[string][]media.Finished{}
	for _, m := range r.list {
		if m.Error == "" || m.InSeerr {
			finished[m.Rule] = append(finished[m.Rule], media.Finished{Keys: m.Keys, Manager: m.Manager, At: m.At})
		}
	}
	return finished, nil
}

type bench struct {
	*testing.T
	services *fake.Services
	cache    *memory
	store    *removals
	loader   *Loader
	remover  *Remover
}

// newBench has loaded everything, and the grace period of every title is over.
func newBench(t *testing.T, limit Limit, edits ...string) *bench {
	t.Helper()
	b := &bench{T: t, services: fake.New(), cache: newMemory(), store: &removals{}}
	_, b.loader = newLoader(t, b.services, fake.Key, b.cache)
	for i := range b.loader.rules {
		rule := &b.loader.rules[i]
		for _, edit := range edits {
			switch name, value, _ := strings.Cut(edit, "="); name {
			case "steps":
				rule.Steps = nil
				for step := range strings.SplitSeq(value, ",") {
					name, value, _ := strings.Cut(step, ":")
					rule.Steps = append(rule.Steps, rules.RuleStep{Name: name, Value: value})
				}
			case "still_seeding":
				rule.StillSeeding = value
			case "not_in_manager":
				rule.NotInManager = value
			}
		}
	}
	b.loader.Load(t.Context())
	if len(b.cache.since) == 0 {
		t.Fatal("nothing is leaving")
	}
	b.expire()
	b.remover = NewRemover(b.loader, b.store, limit, nil)
	b.cache.drawnPosters, b.cache.removals = &b.store.drawnPosters, b.store
	return b
}

// base is the address of the stand-ins.
func (b *bench) base() string { return strings.TrimSuffix(b.loader.connections[0].URL, "/plex") }

func (b *bench) secretFile(content string) config.SecretRef {
	b.Helper()
	path := filepath.Join(b.TempDir(), "value")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		b.Fatal(err)
	}
	return config.SecretRef{File: path}
}

func (b *bench) expire() {
	since := time.Now().AddDate(0, 0, -100)
	for key := range b.cache.since {
		b.cache.since[key] = since
	}
}

func (b *bench) load() { b.loader.Load(b.Context()) }

func (b *bench) expect(want ...string) {
	b.Helper()
	if got := b.services.Changes(); !slices.Equal(got, want) {
		b.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (b *bench) names() []string {
	var names []string
	for _, title := range b.loader.State().Snapshot.Titles {
		names = append(names, title.Name)
	}
	return names
}

var plenty = Limit{Titles: 10, Size: 1e12}

func TestRemove(t *testing.T) {
	b := newBench(t, plenty, "steps=remove_from_seerr,delete,add_import_exclusion", "still_seeding=remove_torrent", "not_in_manager=delete_from_server")
	b.cache.votes = []media.Vote{{Keys: []string{"series/tvdb/200"}, Account: "a", At: time.Now()}, {Keys: []string{"movie/tmdb/100"}, Account: "a"}}
	b.load()
	if got := strings.Join(b.services.Changes(), "\n"); strings.Contains(got, "seerr DELETE") || len(b.cache.votes) != 2 || slices.Contains(b.names(), "Some Show") {
		t.Errorf("before the next load: votes = %v, titles = %v, changes:\n%s", b.cache.votes, b.names(), got)
	}
	b.load()
	got := b.services.Changes()
	t.Log(strings.Join(got, "\n"))
	for _, removal := range b.store.list {
		t.Logf("%+v", removal)
		if removal.Error != "" || removal.Why == "" || strings.HasPrefix(removal.Steps[0], " ") || len(removal.Steps) == 0 {
			t.Errorf("removal = %+v", removal)
		}
	}
	last := func(part string) int {
		return slices.IndexFunc(got, func(change string) bool { return strings.Contains(change, part) })
	}
	order := []int{
		last(`sonarr POST /api/v3/importlistexclusion {"title":"Some Show","tvdbId":200}`),
		last("sonarr DELETE /api/v3/series/5?deleteFiles=true"), last("seerr DELETE /api/v1/media/1555"),
	}
	if slices.Contains(order, -1) || !slices.IsSorted(order) {
		t.Errorf("order = %v", order)
	}
	if last("qbittorrent POST /api/v2/torrents/delete deleteFiles=true&hashes=") < 0 {
		t.Error("the torrent stays")
	}
	if len(b.cache.votes) != 1 || slices.Contains(b.names(), "Some Show") {
		t.Errorf("votes = %v, titles = %v", b.cache.votes, b.names())
	}
	// Everything that was due is gone, so nothing happens again.
	b.load()
	b.expect(got...)
}

func TestRemoveNothing(t *testing.T) {
	tests := map[string]func(b *bench){
		"paused":                 func(b *bench) { b.store.paused = true },
		"another copy":           func(b *bench) { b.store.locked = true },
		"lost lock":              func(b *bench) { b.store.lost = true },
		"grace period":           func(b *bench) { clear(b.cache.since) },
		"too many":               func(b *bench) { b.remover.limit.Titles = 0 },
		"too large":              func(b *bench) { b.remover.limit.Size = 1e9 },
		"watched now":            func(b *bench) { b.services.Play("20") },
		"files can't be deleted": func(b *bench) { b.services.Break("sonarr DELETE") },
		"asked to slow down":     func(b *bench) { b.services.Delay("sonarr DELETE") },
		"lost lock meanwhile":    func(b *bench) { b.store.beforeHold = func() { b.store.lost = true } },
		"loaded meanwhile": func(b *bench) {
			b.store.beforeHold = func() {
				b.loader.mu.Lock()
				defer b.loader.mu.Unlock()
				b.loader.state.mixed = true
			}
		},
		"protected": func(b *bench) {
			b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, State: media.Approved}}
		},
		"waits for approval": func(b *bench) {
			b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, State: media.Pending}}
		},
	}
	for name, prepare := range tests {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, plenty)
			b.loader.rules = b.loader.rules[1:]
			prepare(b)
			b.load()
			b.expect()
			if !slices.Contains(b.names(), "Some Show") {
				t.Errorf("titles = %v", b.names())
			}
		})
	}
}

func TestRemoveAfterFailedLoad(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.connections[0].URL += "/nope"
	b.load()
	b.remover.Run(t.Context())
	b.expect()
}

// A file that was replaced after the load isn't the one that was checked.
func TestRemoveChangedFiles(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.loader.afterLoad = []func(context.Context, bool){func(ctx context.Context, _ bool) {
		b.services.Forget("sonarr", 3)
		b.remover.Run(ctx)
	}}
	b.load()
	b.expect()
	if status, err := b.remover.Status(t.Context()); err != nil || len(status.Skipped) != 1 || !strings.Contains(status.Skipped[0].Reason, "changed") {
		t.Errorf("status = %+v, %v", status, err)
	}
}

func TestRemovePart(t *testing.T) {
	b := newBench(t, plenty, "steps=delete,remove_from_seerr,add_import_exclusion")
	b.loader.rules = b.loader.rules[1:]
	season := 1
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, Season: &season, State: media.Approved}}
	b.load()
	first := []string{
		`sonarr PUT /api/v3/episode/monitor {"episodeIds":[51],"monitored":false}`,
		`sonarr DELETE /api/v3/episodefile/bulk {"episodeFileIds":[1]}`,
	}
	b.expect(first...)
	b.expire()
	b.load()
	b.expect(first...)
	// The rest leaves once the protection ends.
	b.cache.kept = nil
	b.load()
	b.expire()
	b.load()
	b.load()
	if got := b.services.Changes(); len(got) != 5 || got[3] != "sonarr DELETE /api/v3/series/5?deleteFiles=true" || !strings.HasPrefix(got[4], "seerr DELETE") {
		t.Errorf("changes = %q", got)
	}
}

func TestRemoveApproved(t *testing.T) {
	b := newBench(t, Limit{Titles: 1, Size: 1e12}, "still_seeding=ignore")
	b.load()
	b.expect()
	status, err := b.remover.Status(t.Context())
	if err != nil || !status.TooMany || len(status.Due) < 2 {
		t.Fatalf("status = %+v, %v", status, err)
	}
	b.remover.Approve([]string{status.Due[0].Key()})
	b.load()
	if len(b.store.list) != 1 || b.store.list[0].Name != status.Due[0].Title.Name {
		t.Errorf("removals = %+v", b.store.list)
	}
	// An approval counts once, and pausing takes it back.
	b.remover.Approve([]string{status.Due[1].Key()})
	if err := b.remover.Pause(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if status, err = b.remover.Status(t.Context()); err != nil || status.Approved || !status.Paused {
		t.Errorf("status = %+v, %v", status, err)
	}
}

func TestRemoveFailure(t *testing.T) {
	b := newBench(t, plenty, "steps=add_import_exclusion,delete")
	b.loader.rules = b.loader.rules[1:]
	b.services.Break("sonarr DELETE")
	b.load()
	if len(b.store.list) != 1 || !strings.Contains(b.store.list[0].Error, "HTTP 500") || b.store.list[0].Size != 0 || len(b.store.list[0].Steps) != 1 {
		t.Fatalf("removals = %+v", b.store.list)
	}
	b.services.Break("")
	b.load()
	if len(b.store.list) != 2 || b.store.list[1].Error != "" || b.store.list[1].Size == 0 {
		t.Errorf("removals = %+v", b.store.list)
	}
}

// Without the lock, nothing more happens to a title.
func TestLostLockBetweenSteps(t *testing.T) {
	b := newBench(t, plenty, "steps=add_import_exclusion,delete")
	b.loader.rules = b.loader.rules[1:]
	// The first check is for the run, and the second one for the exclusion.
	b.store.onHeld = func(count int) { b.store.lost = count > 2 }
	b.load()
	b.expect(`sonarr POST /api/v3/importlistexclusion {"title":"Some Show","tvdbId":200}`)
	if len(b.store.list) != 1 || !strings.Contains(b.store.list[0].Error, "lost the lock") || b.store.list[0].Deleted {
		t.Errorf("removals = %+v", b.store.list)
	}
}

// Leavarr doesn't wait for Seerr when it stops, but the files are gone.
func TestStopBeforeSeerr(t *testing.T) {
	const remove, forget = "radarr DELETE /api/v3/movie/2?deleteFiles=true", "seerr DELETE /api/v1/media/1101"
	b := newBench(t, plenty, "steps=delete,remove_from_seerr")
	b.loader.rules = b.loader.rules[:1]
	ctx, stop := context.WithCancel(t.Context())
	b.load()
	b.expect(remove)
	b.store.heldCount = 0
	b.store.onHeld = func(count int) {
		if count == 2 {
			stop()
		}
	}
	b.loader.Load(ctx)
	b.expect(remove)
	if len(b.store.list) != 1 || !b.store.list[0].Deleted || !b.store.list[0].InSeerr || b.store.list[0].Error != "" {
		t.Fatalf("removals = %+v", b.store.list)
	}
	b.load()
	b.expect(remove, forget)
}

// If only some of the copies are deleted, the others are still there.
func TestRemoveSomeCopies(t *testing.T) {
	title := &media.Title{Name: "Film", Kind: media.Movie, Library: []media.LibraryItem{
		{Server: "plex/main", ID: "1", Size: 5}, {Server: "jellyfin/main", ID: "2", Size: 7},
	}}
	plan := &rules.Plan{Whole: true, Actions: []rules.Action{
		{Kind: rules.DeleteFromServer, Service: "plex/main", Item: "1"},
		{Kind: rules.DeleteFromServer, Service: "jellyfin/main", Item: "2"},
		{Kind: rules.RemoveFromSeerr},
	}}
	for actions, want := range map[int]struct {
		size  int64
		whole bool
		left  int
	}{1: {5, false, 1}, 2: {12, true, 0}, 3: {12, true, 0}} {
		due := Due{Title: title, Match: rules.Match{Size: 12}, plan: plan}
		done := due.done(actions)
		left := 0
		if rest := afterPlan(title, done); rest != nil {
			left = len(rest.Library)
		}
		if due.Match.Size != want.size || done.Whole != want.whole || left != want.left {
			t.Errorf("%d actions: %d bytes, whole %t, %d left, want %+v", actions, due.Match.Size, done.Whole, left, want)
		}
	}
	if len(plan.Actions) != 3 || !plan.Whole {
		t.Errorf("the plan has changed: %+v", plan)
	}
}

// An approval is only for exactly what the admin saw.
func TestDueKey(t *testing.T) {
	due := func(change func(*media.Title)) string {
		title := &media.Title{Key: "k", Name: "Film", Kind: media.Movie, Library: []media.LibraryItem{
			{Server: "plex/main", ID: "1", Title: "Film", IDs: media.IDs{TMDB: 5}}, {Server: "plex/main", ID: "2", Title: "Film", IDs: media.IDs{TMDB: 5}},
		}}
		change(title)
		return (&Due{Title: title, plan: &rules.Plan{}}).Key()
	}
	same := due(func(*media.Title) {})
	if due(func(title *media.Title) { slices.Reverse(title.Library) }) != same {
		t.Error("the order changes the key")
	}
	for what, change := range map[string]func(*media.Title){
		"name":  func(title *media.Title) { title.Name = "Other" },
		"match": func(title *media.Title) { title.Library[0].IDs.TMDB = 6 },
		"size":  func(title *media.Title) { title.Library[0].Size = 6 },
		"file":  func(title *media.Title) { title.Library[0].Files = []string{"7:6"} },
		"date":  func(title *media.Title) { title.Library[0].Added = time.Now() },
		"shelf": func(title *media.Title) { title.Library[0].Libraries = []string{"Kids"} },
		"copy":  func(title *media.Title) { title.Library = title.Library[:1] },
	} {
		if due(change) == same {
			t.Errorf("another %s has the same key", what)
		}
	}
}

func TestApprovalEndsWithFailedLoad(t *testing.T) {
	b := newBench(t, Limit{Titles: 0, Size: 1e12})
	b.remover.Approve([]string{"k"})
	url := b.loader.connections[0].URL
	b.loader.connections[0].URL += "/nope"
	b.load()
	b.loader.connections[0].URL = url
	if status, err := b.remover.Status(t.Context()); err != nil || status.Approved {
		t.Errorf("status = %+v, %v", status, err)
	}
}

func TestSizeIfKnown(t *testing.T) {
	for want, sizes := range map[int64][]int64{5: {2, 3}, 0: {2, 0}} {
		if got := sizeIfKnown(sizes); got != want {
			t.Errorf("size of %v = %d, want %d", sizes, got, want)
		}
	}
}

// Without a torrent client, the managers don't have to list their history, and
// everything else is the same.
func TestHistoryOnlyForTorrents(t *testing.T) {
	load := func(client bool) (titles []*media.Title, history int64) {
		var requests atomic.Int64
		handler := fake.Handler()
		cfg, loader := newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/api/v3/history") {
				requests.Add(1)
			}
			handler.ServeHTTP(w, r)
		}), fake.Key, newMemory())
		if !client {
			loader = NewLoader(slices.DeleteFunc(cfg.Connections.All(), func(c config.NamedConnection) bool { return c.Kind == "qbittorrent" }), cfg.Rules, newMemory())
		}
		loader.Load(t.Context())
		state := loader.State()
		if failed := state.Failed(); len(failed) > 0 {
			t.Fatalf("failed: %+v", failed)
		}
		return state.Snapshot.Titles, requests.Load()
	}
	with, asked := load(true)
	without, unasked := load(false)
	if asked == 0 || unasked != 0 {
		t.Errorf("asked for the history %d times with a client and %d times without", asked, unasked)
	}
	if len(with) == 0 || len(with) != len(without) {
		t.Fatalf("%d titles with a client, %d without", len(with), len(without))
	}
	for i, title := range with {
		if len(without[i].Torrents) > 0 {
			t.Errorf("%s has torrents without a client", title.Name)
		}
		for j := range title.Managed {
			item, other := title.Managed[j], without[i].Managed[j]
			if other.DownloadsUnknown || other.Downloads != nil {
				t.Errorf("%s has downloads: %+v", title.Name, other)
			}
			item.Downloads = nil
			if !reflect.DeepEqual(item, other) {
				t.Errorf("%s = %+v, want %+v", title.Name, other, item)
			}
		}
	}
}

// A history that ends too early could hide that a torrent is shared.
func TestShortHistory(t *testing.T) {
	const one, two, three = `{"id":1,"movieId":1,"downloadId":"a"}`, `{"id":2,"movieId":1,"downloadId":"b"}`, `{"id":3,"movieId":1,"downloadId":"c"}`
	const none = `{"totalRecords":3,"records":[]}`
	const four = `{"id":4,"movieId":1,"downloadId":"d"}`
	// What comes before the second page, when that is asked for again.
	before := map[string]string{"ends too early": two, "short pages": one, "history changed": three}
	for want, pages := range map[string][]string{
		"history changed": {`{"totalRecords":3,"records":[` + one + `,` + two + `]}`, `{"totalRecords":3,"records":[` + four + `]}`},
		"too early":       {`{"totalRecords":1500,"records":[]}`},
		"ends too early":  {`{"totalRecords":3,"records":[` + one + `,` + two + `]}`, `{"totalRecords":3,"records":[` + two + `]}`, none},
		"short pages":     {`{"totalRecords":3,"records":[` + one + `]}`, `{"totalRecords":3,"records":[` + two + `,` + three + `]}`},
		"became shorter":  {`{"totalRecords":3,"records":[` + one + `]}`, `{"totalRecords":2,"records":[` + one + `]}`},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v3/history":
				if r.URL.Query().Get("pageSize") == "1" {
					_, _ = w.Write([]byte(`{"totalRecords":3,"records":[` + before[want] + `]}`))
					return
				}
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				_, _ = w.Write([]byte(pages[min(page, len(pages))-1]))
			case "/api/v3/system/status":
				_, _ = w.Write([]byte(`{}`))
			default:
				_, _ = w.Write([]byte(`[]`))
			}
		}))
		c := &client{base: server.URL, http: newHTTP()}
		info, err := c.arrInfo(t.Context(), true)
		if err != nil {
			t.Fatal(err)
		}
		// Everything else still loads, but what the torrents are for isn't known.
		item := (&arrCommon{ID: 1}).item("radarr/main", media.Movie, info)
		if want == "short pages" {
			if info.unknown != nil || item.DownloadsUnknown || len(item.Downloads) != 3 || len(info.warnings()) != 0 {
				t.Errorf("info = %+v", info)
			}
		} else if info.unknown == nil || !strings.Contains(info.unknown.Error(), want) || !item.DownloadsUnknown || len(info.warnings()) != 1 {
			t.Errorf("unknown = %v, want %q", info.unknown, want)
		}
		server.Close()
	}
}

// Imports of the same time can come in another order for every page. No page size
// must miss one, and an import since the page loaded counts too.
func TestHistoryOrder(t *testing.T) {
	const total = 1500
	for name, tt := range map[string]struct {
		// swapped has the page sizes with which two imports change places.
		swapped []int
		// grown is how many more there are when the boundary is checked.
		grown int
		want  bool
	}{
		"at the boundary": {[]int{1}, 0, false},
		"in one size":     {[]int{1000}, 0, true},
		"in every size":   {[]int{1000, 997, 991}, 0, false},
		"new import":      {nil, 1, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v3/history" {
				_, _ = w.Write([]byte(map[bool]string{true: `{}`, false: `[]`}[r.URL.Path == "/api/v3/system/status"]))
				return
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			size, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
			records, count := []string{}, total
			if size == 1 {
				count += tt.grown
			}
			for at := (page - 1) * size; at < min(page*size, total); at++ {
				id := at
				// The last one before a page comes again as the first one on it.
				if slices.Contains(tt.swapped, size) && size > 1 && at > 0 && at%size == 0 {
					id = at - 1
				}
				if slices.Contains(tt.swapped, size) && size == 1 {
					id = at + 1
				}
				records = append(records, fmt.Sprintf(`{"id":%d,"movieId":1,"downloadId":"%d"}`, id+1, id))
			}
			_, _ = fmt.Fprintf(w, `{"totalRecords":%d,"records":[%s]}`, count, strings.Join(records, ","))
		}))
		c := &client{base: server.URL, http: newHTTP()}
		records, err := c.allImports(t.Context(), "")
		if (err == nil) != tt.want || (tt.want && len(records) != total) {
			t.Errorf("%s: %d, %v", name, len(records), err)
		}
		server.Close()
	}
}

// If two imports are deleted and two others arrive, the total is the same.
func TestHistoryMoves(t *testing.T) {
	ids, asked := []int{1, 2, 3, 4}, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked++; asked == 2 {
			ids = []int{3, 4, 5, 6}
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
		var records []string
		for at := (page - 1) * size; at < min(page*size, len(ids)); at++ {
			records = append(records, fmt.Sprintf(`{"id":%d}`, ids[at]))
		}
		_, _ = fmt.Fprintf(w, `{"totalRecords":%d,"records":[%s]}`, len(ids), strings.Join(records, ","))
	}))
	defer server.Close()
	c := &client{base: server.URL, http: newHTTP()}
	if list, err := c.importsBy(t.Context(), 2, ""); !errors.Is(err, errHistory) {
		t.Errorf("list = %+v, %v", list, err)
	}
	if list, err := c.importsBy(t.Context(), 2, ""); err != nil || len(list) != 4 {
		t.Errorf("the second time: %+v, %v", list, err)
	}
}

// A rule that deletes nothing does its steps once.
func TestRemoveOnce(t *testing.T) {
	b := newBench(t, plenty, "steps=add_tag:old")
	b.loader.rules = b.loader.rules[1:]
	b.load()
	b.load()
	b.expect(`sonarr POST /api/v3/tag {"label":"old"}`, `sonarr PUT /api/v3/series/editor {"applyTags":"add","seriesIds":[5],"tags":[50]}`)
	if !slices.Contains(b.names(), "Some Show") {
		t.Error("the title is gone")
	}
}

func TestProfileAndTag(t *testing.T) {
	b := newBench(t, plenty, "steps=set_quality_profile:hd,add_tag:old")
	b.loader.rules = b.loader.rules[:1]
	b.load()
	b.load()
	b.expect(
		`radarr PUT /api/v3/movie/editor {"movieIds":[2],"qualityProfileId":4}`,
		`radarr POST /api/v3/tag {"label":"old"}`,
		`radarr PUT /api/v3/movie/editor {"applyTags":"add","movieIds":[2],"tags":[50]}`,
	)
	if len(b.store.list) != 1 || b.store.list[0].Error != "" || b.remover.CanRequest(b.store.list[0]) {
		t.Errorf("removals = %+v", b.store.list)
	}

	b = newBench(t, plenty, "steps=set_quality_profile:nope,add_tag:old")
	b.loader.rules = b.loader.rules[:1]
	b.load()
	b.expect()
	if len(b.store.list) != 1 || !strings.Contains(b.store.list[0].Error, "no such quality profile") {
		t.Errorf("removals = %+v", b.store.list)
	}
}

func TestCollection(t *testing.T) {
	b := newBench(t, plenty, "steps=add_to_collection:Leaving soon,delete", "still_seeding=ignore")
	b.loader.rules = b.loader.rules[:1]
	b.store.paused = true
	// Someone else put this one there, so it stays.
	b.services.Collect("plex Leaving soon", "13")
	expect := func(want ...string) {
		t.Helper()
		if got := b.services.Collected("plex Leaving soon"); !slices.Equal(got, want) {
			t.Errorf("collection = %v, want %v", got, want)
		}
	}
	b.load()
	expect("13", "11", "12")
	b.load()
	expect("13", "11", "12")
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"movie/tmdb/101"}, State: media.Approved}}
	b.load()
	expect("13", "12")
	if len(b.store.collected) != 1 || b.store.collected[0].Item != "12" {
		t.Errorf("collected = %v", b.store.collected)
	}
	b.store.locked, b.cache.kept = true, nil
	b.load()
	expect("13", "12")

	b.store.locked = false
	b.services.Break("plex PUT")
	b.load()
	if status, err := b.remover.Status(t.Context()); err != nil || len(status.Problems) != 1 || !strings.Contains(status.Problems[0], "Leaving soon on Plex") {
		t.Errorf("status = %+v, %v", status, err)
	}
	// Leavarr didn't add it, so when someone else does, it stays.
	b.services.Break("")
	b.services.Collect("plex Leaving soon", "11")
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"movie/tmdb/101"}, State: media.Approved}}
	b.load()
	expect("13", "12", "11")
}

// inCollection returns what Leavarr put in a collection.
func inCollection(at collection, id string, items ...string) (list []media.Owned) {
	for _, item := range items {
		list = append(list, media.Owned{Collected: media.Collected{Server: at.server, Collection: at.name, Item: item}, In: id, Keys: []string{"item/" + at.server + "/" + item}})
	}
	return list
}

// What was taken out isn't Leavarr's any more, also if the next one fails or the
// answer is unclear, since someone else could put it back.
func TestTakenOutOneByOne(t *testing.T) {
	for name, tt := range map[string]struct {
		prepare   func(b *bench)
		in        string
		left, own []string
	}{
		"works":              {func(*bench) {}, "91", []string{}, nil},
		"second is unclear":  {func(b *bench) { b.services.Break("plex DELETE /library/collections/91/items/12") }, "91", []string{"12"}, nil},
		"second is refused":  {func(b *bench) { b.services.Forbid("plex DELETE /library/collections/91/items/12") }, "91", []string{"12"}, []string{"12"}},
		"another collection": {func(*bench) {}, "90", []string{"11", "12"}, nil},
	} {
		b := newBench(t, plenty)
		at := collection{server: "plex/main", section: "1", name: "Leaving soon"}
		b.services.Collect("plex Leaving soon", "11", "12")
		b.store.collected = inCollection(at, tt.in, "11", "12")
		tt.prepare(b)
		err := b.remover.takeFrom(t.Context(), at, slices.Clone(b.store.collected))
		if (err != nil) != strings.HasPrefix(name, "second") {
			t.Errorf("%s: %v", name, err)
		}
		if got := b.services.Collected("plex Leaving soon"); !slices.Equal(got, tt.left) || !slices.Equal(itemsOf(b.store.collected), tt.own) {
			t.Errorf("%s: collection = %v, recorded = %v", name, got, b.store.collected)
		}
	}
}

// Plex can give the ID of an item to another title, which someone else put in
// the collection.
func TestCollectionOfOtherTitle(t *testing.T) {
	b := newBench(t, plenty)
	b.services.Collect("plex Leaving soon", "13")
	b.store.collected = inCollection(collection{server: "plex/main", name: "Leaving soon"}, "91", "13")
	b.store.collected[0].Keys = []string{"item/plex/main/13", "movie/tmdb/9999"}
	b.store.paused = true
	b.load()
	if got := b.services.Collected("plex Leaving soon"); !slices.Equal(got, []string{"13"}) || len(b.store.collected) != 0 {
		t.Errorf("collection = %v, recorded = %v", got, b.store.collected)
	}
}

// Leavarr later takes out what it added, also if the answer was an error, but
// not what someone else adds after it couldn't.
func TestCollectionUnclear(t *testing.T) {
	for _, tt := range []struct{ server, first, second string }{
		{"plex/main", "plex POST /library/collections", "plex PUT /library/collections"},
		{"jellyfin/main", "jellyfin POST /Collections", "jellyfin POST /Collections/c1/Items"},
	} {
		b := newBench(t, plenty)
		at := collection{server: tt.server, section: "1", name: "Leaving soon"}
		recorded := func(want ...string) {
			t.Helper()
			var got []string
			for _, item := range b.store.collected {
				got = append(got, item.Item)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: recorded = %v, want %v", tt.server, got, want)
			}
		}
		add := func(id string) {
			t.Helper()
			if err := b.remover.addTo(t.Context(), at, inCollection(at, "", id)); err == nil {
				t.Errorf("%s: no error", tt.server)
			}
		}
		b.services.Break(tt.first)
		add("11")
		recorded()
		b.services.Break("")
		b.services.Confuse(tt.first)
		add("11")
		recorded()
		b.services.Confuse(tt.second)
		add("12")
		recorded()
		b.services.Break(tt.second)
		add("13")
		recorded()
		// It adds what isn't there yet, and only that is its own.
		b.services.Break("")
		b.services.Confuse("")
		if err := b.remover.addTo(t.Context(), at, inCollection(at, "", "11", "13")); err != nil {
			t.Error(err)
		}
		recorded("13")
	}
}

// If Leavarr can't see whether it added something, it never takes it out.
func TestCollectionUnknown(t *testing.T) {
	b := newBench(t, plenty)
	at := collection{server: "plex/main", section: "1", name: "Leaving soon"}
	b.services.Collect("plex Leaving soon", "13")
	address := b.loader.connections[0].URL
	b.services.Break("plex PUT /library/collections")
	// The connection only works until the request.
	b.services.Before("plex PUT", func() { b.services.Fail("plex GET /library/sections") })
	if err := b.remover.addTo(t.Context(), at, inCollection(at, "", "11")); err == nil {
		t.Errorf("no error from %s", address)
	}
	if len(b.store.collected) != 0 {
		t.Errorf("recorded = %v", b.store.collected)
	}
}

// If someone took a title out of a collection, it isn't there because of Leavarr
// any more, also if adding it again fails.
func TestCollectionTakenOut(t *testing.T) {
	b := newBench(t, plenty, "steps=add_to_collection:Leaving soon", "still_seeding=ignore")
	b.loader.rules = b.loader.rules[:1]
	b.store.collected = inCollection(collection{server: "plex/main", name: "Leaving soon"}, "91", "11")
	b.services.Break("plex POST /library/collections")
	b.load()
	if len(b.store.collected) != 0 {
		t.Errorf("recorded = %v", b.store.collected)
	}
}

// What a rule did counts for the same title in the same manager, and not for
// another one that got the ID of its item.
func TestDoneForTheSameTitle(t *testing.T) {
	b := newBench(t, plenty, "steps=add_tag:old")
	rule := &b.loader.rules[1]
	snapshot := b.loader.State().Snapshot
	title := snapshot.Titles[slices.Index(b.names(), "Some Show")]
	for name, tt := range map[string]struct {
		done media.Finished
		want bool
	}{
		"same":          {media.Finished{Keys: title.Keys(), Manager: "sonarr/main", At: time.Now()}, true},
		"other manager": {media.Finished{Keys: title.Keys(), Manager: "sonarr/4k", At: time.Now()}, false},
		"other title":   {media.Finished{Keys: []string{"item/plex/main/20", "series/tvdb/201"}, Manager: "sonarr/main", At: time.Now()}, false},
		"not sure":      {media.Finished{Keys: []string{"item/plex/main/20"}, Manager: "sonarr/main", At: time.Now()}, false},
		"too long ago":  {media.Finished{Keys: title.Keys(), Manager: "sonarr/main", At: time.Now().AddDate(-1, 0, 0)}, false},
	} {
		title.Since = map[string]time.Time{rule.Name: time.Now().AddDate(0, 0, -100)}
		if got := b.remover.isDone(rule, title, snapshot, map[string][]media.Finished{rule.Name: {tt.done}}, time.Now()); got != tt.want {
			t.Errorf("%s: done = %t", name, got)
		}
	}
}

// A rule with only a collection never does anything else.
func TestOnlyCollection(t *testing.T) {
	b := newBench(t, plenty, "steps=add_to_collection:Leaving soon", "still_seeding=ignore")
	b.loader.rules = b.loader.rules[:1]
	b.load()
	if got := b.services.Collected("plex Leaving soon"); !slices.Equal(got, []string{"11", "12"}) || len(b.store.list) != 0 {
		t.Errorf("collection = %v, removals = %+v", got, b.store.list)
	}
}

func TestJellyfinCollection(t *testing.T) {
	b := newBench(t, plenty)
	at := collection{server: "jellyfin/main", name: "Leaving soon"}
	for _, ids := range [][]string{{"a", "b"}, {"c"}} {
		if err := b.remover.addTo(t.Context(), at, inCollection(at, "", ids...)); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.remover.takeFrom(t.Context(), at, b.store.collected[1:]); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(itemsOf(b.store.collected), []string{"a"}) {
		t.Errorf("recorded = %v", b.store.collected)
	}
	if got := b.services.Collected("jellyfin Leaving soon"); !slices.Equal(got, []string{"a"}) {
		t.Errorf("collection = %v", got)
	}
}

func TestRequestAgain(t *testing.T) {
	b := newBench(t, plenty)
	b.loader.rules = b.loader.rules[:1]
	b.load()
	if len(b.store.list) != 1 || !b.remover.CanRequest(b.store.list[0]) || b.store.list[0].RequestedFrom != "seerr/main" {
		t.Fatalf("removals = %+v", b.store.list)
	}
	ask := func(want string) {
		t.Helper()
		err := b.remover.RequestAgain(t.Context(), 1)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	// The run could remove the new request from Seerr.
	b.remover.running.Lock()
	ask("removing titles right now")
	b.remover.running.Unlock()
	b.store.locked = true
	ask("removing titles right now")
	b.store.locked = false
	ask("hasn't noticed")
	b.services.Notice()
	b.services.Before("seerr GET /api/v1/movie", func() { b.store.lost = true })
	ask("lost")
	b.store.lost = false
	b.services.Break("seerr POST")
	ask("HTTP 500")
	b.services.Break("")
	ask("")
	ask("can't be requested")
	if got := b.services.Changes(); got[len(got)-1] != `seerr POST /api/v1/request {"is4k":false,"mediaId":101,"mediaType":"movie"}` {
		t.Errorf("changes = %q", got)
	}
}

func TestSeriesCollection(t *testing.T) {
	b := newBench(t, plenty, "steps=add_to_collection:Leaving soon")
	b.loader.rules = b.loader.rules[1:]
	b.load()
	b.load()
	if got := b.services.Collected("plex shows"); !slices.Equal(got, []string{"20"}) || len(b.services.Changes()) != 1 {
		t.Errorf("collection = %v, changes = %q", got, b.services.Changes())
	}
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, State: media.Approved}}
	b.load()
	if got := b.services.Collected("plex shows"); len(got) != 0 || len(b.store.collected) != 0 {
		t.Errorf("collection = %v, collected = %v", got, b.store.collected)
	}
}

// An entry in Seerr is about every copy, so it stays while there is another.
func TestRemoveFromSeerr(t *testing.T) {
	b := newBench(t, plenty, "steps=delete,remove_from_seerr")
	b.loader.rules = b.loader.rules[:1]
	b.load()
	b.expect("radarr DELETE /api/v3/movie/2?deleteFiles=true")
	b.load()
	b.expect("radarr DELETE /api/v3/movie/2?deleteFiles=true", "seerr DELETE /api/v1/media/1101")
	// Seerr forgot it, so it takes a new request at once.
	if err := b.remover.RequestAgain(t.Context(), 1); err != nil {
		t.Error(err)
	}

	b = newBench(t, plenty, "steps=delete,remove_from_seerr")
	snapshot := b.loader.State().Snapshot
	index := slices.IndexFunc(snapshot.Titles, func(title *media.Title) bool { return title.Name == "Seen Movie" })
	title := *snapshot.Titles[index]
	kinds := func() (kinds []string) {
		for _, action := range b.loader.rules[0].Plan(&title, snapshot, time.Now()).Actions {
			kinds = append(kinds, action.Kind)
		}
		return kinds
	}
	if got := kinds(); !slices.Equal(got, []string{"delete", "remove_from_seerr"}) {
		t.Errorf("actions = %v", got)
	}
	managed, library := title.Managed, title.Library
	title.Managed = append(slices.Clone(managed), media.ManagedItem{Manager: "radarr/4k", HasFiles: true})
	if got := kinds(); !slices.Equal(got, []string{"delete"}) {
		t.Errorf("actions with another copy = %v", got)
	}
	title.Managed = managed
	title.Library = append(slices.Clone(library), media.LibraryItem{Server: "plex/other", ID: "7"})
	if got := kinds(); !slices.Equal(got, []string{"delete"}) {
		t.Errorf("actions with a copy that no rule covers = %v", got)
	}
}

// Seerr failing must not leave a deleted title behind there.
func TestRetrySeerr(t *testing.T) {
	const remove, forget = "radarr DELETE /api/v3/movie/2?deleteFiles=true", "seerr DELETE /api/v1/media/1101"
	start := func() *bench {
		b := newBench(t, plenty, "steps=delete,remove_from_seerr")
		b.loader.rules = b.loader.rules[:1]
		b.services.Break("seerr DELETE")
		b.load()
		b.load()
		b.expect(remove)
		if m := b.store.list[0]; !m.InSeerr || m.Size == 0 || !strings.Contains(m.Error, "Remove it from Seerr") {
			t.Fatalf("removal = %+v", m)
		}
		return b
	}

	b := start()
	b.load()
	b.expect(remove)
	if !b.store.list[0].InSeerr {
		t.Error("gave up")
	}
	b.services.Break("")
	b.store.paused = true
	b.load()
	b.expect(remove)
	b.store.paused = false
	b.load()
	b.load()
	b.expect(remove, forget)
	if m := b.store.list[0]; len(b.store.list) != 1 || m.InSeerr || m.Error != "" || !slices.Equal(m.Steps, []string{"Deleted it from Radarr with its file", "Removed it from Seerr"}) {
		t.Errorf("removals = %+v", b.store.list)
	}

	// Someone requested it since, which must not get lost.
	b = start()
	b.services.Break("")
	b.services.Request(101)
	b.load()
	b.expect(remove)
	if m := b.store.list[0]; m.InSeerr || m.Error != "" || m.Steps[1] != seerrKept {
		t.Errorf("removal = %+v", m)
	}

	// A title that failed before anything was deleted is tried as a whole.
	b = newBench(t, plenty, "steps=delete,remove_from_seerr")
	b.loader.rules = b.loader.rules[:1]
	b.services.Break("radarr DELETE")
	b.load()
	if b.store.list[0].InSeerr {
		t.Error("waits for Seerr although the files are there")
	}
}
