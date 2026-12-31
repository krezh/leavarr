package services

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/store"
)

func TestPeople(t *testing.T) {
	ctx, cache := context.Background(), newMemory()
	_, loader := newLoader(t, fake.Handler(), fake.Key, cache)
	loader.Load(ctx)
	check := func(step, want string) {
		t.Helper()
		people, err := loader.People(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		gone := 0
		defer func() {
			if gone != 1 {
				t.Errorf("%s: %d people were removed, want 1", step, gone)
			}
		}()
		for _, person := range people {
			var parts []string
			for _, part := range person.Parts {
				parts = append(parts, strings.Join(keysOf(part), " "))
			}
			if !person.Removed.IsZero() {
				if text := strings.Join(parts, " + ") + person.Removed.Format(" 2006-01-02"); text != "jellyfin:cccc3 plex:77 tracearr/main:u3 2026-06-05" {
					t.Errorf("%s: removed %s", step, text)
				}
				gone++
				continue
			}
			texts = append(texts, strings.Join(parts, " + "))
		}
		if got := strings.Join(texts, "\n"); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", step, got, want)
		}
	}
	watcher := func() media.Person {
		for _, title := range loader.State().Snapshot.Titles {
			if title.Name == "Seen Movie" {
				return title.Plays[0].By
			}
		}
		return media.Person{}
	}
	const alex, other = "jellyfin:bbbb2 plex:42 seerr/main:3 tracearr/main:u1", "tracearr/main:u2"

	// The other Alex has the same name but no common ID.
	check("loaded", other+"\n"+alex+"\nsso:kim")
	before := watcher()

	for _, link := range [][2]string{{"plex:42", "sso:kim"}, {"sso:kim", other}} {
		if err := loader.Link(ctx, link[0], link[1]); err != nil {
			t.Fatal(err)
		}
	}
	check("linked", alex+" + sso:kim + "+other)
	if err := loader.Separate(ctx, "sso:kim"); err != nil {
		t.Fatal(err)
	}
	check("separated the middle one", alex+" + "+other+"\nsso:kim")
	loader.Load(ctx)
	check("loaded again", alex+" + "+other+"\nsso:kim")
	if err := loader.Separate(ctx, "seerr/main:3"); err != nil {
		t.Fatal(err)
	}
	check("separated", other+"\n"+alex+"\nsso:kim")
	if after := watcher(); after != before || after.ID == "" {
		t.Errorf("watched by %+v, before linking %+v", after, before)
	}

	if err := loader.Link(ctx, "plex:42", "plex:1"); !errors.Is(err, ErrNoAccount) {
		t.Errorf("linked to nobody: %v", err)
	}
	if err := loader.Separate(ctx, "plex:1"); !errors.Is(err, ErrNoAccount) {
		t.Errorf("separated nobody: %v", err)
	}

	loaded := loader.State().LoadedAt
	cache.broken = errors.New("no database")
	loader.Load(ctx)
	if state := loader.State(); state.Loading || !state.LoadedAt.Equal(loaded) {
		t.Errorf("used data without the links: %+v", state)
	}
}

func TestProtections(t *testing.T) {
	ctx, cache := context.Background(), newMemory()
	_, loader := newLoader(t, fake.Handler(), fake.Key, cache)
	loader.Load(ctx)
	find := func() *media.Title {
		for _, title := range loader.State().Snapshot.Titles {
			if title.Name == "Some Show" {
				return title
			}
		}
		t.Fatal("no title")
		return nil
	}
	files := find().Managed[0].Files
	if file := files[media.EpisodeKey{Season: 1, Episode: 2}]; len(files) != 3 || file.ID != 3 || file.Size != 3e9 || file.EpisodeID != 53 || file.Added.IsZero() {
		t.Errorf("files = %+v", files)
	}
	if item := find().Library[0]; len(item.Sections) != 1 || item.Sections[0] != "2" {
		t.Errorf("libraries = %+v", item)
	}
	if err := loader.Protect(ctx, media.Protection{Keys: find().Keys(), State: media.Pending}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"protected", "loaded again"} {
		if len(find().Protections) != 1 {
			t.Errorf("%s: %+v", step, find().Protections)
		}
		loader.Load(ctx)
	}
	decided := find().Protections[0]
	decided.State = media.Denied
	for _, want := range []bool{true, false} {
		if found, err := loader.DecideProtection(ctx, decided); err != nil || found != want || find().Protections[0].State != media.Denied {
			t.Errorf("denied: %v, %+v, %v", found, find().Protections, err)
		}
	}
	if err := loader.EndProtection(ctx, find().Protections[0].ID); err != nil || len(find().Protections) != 0 {
		t.Errorf("ended: %+v, %v", find().Protections, err)
	}
}

func TestVotes(t *testing.T) {
	ctx, cache := context.Background(), newMemory()
	_, loader := newLoader(t, fake.Handler(), fake.Key, cache)
	loader.Load(ctx)
	find := func() *media.Title {
		for _, title := range loader.State().Snapshot.Titles {
			if title.Name == "Seen Movie" {
				return title
			}
		}
		t.Fatal("no title")
		return nil
	}
	expect := func(step string, votes, voters int) {
		t.Helper()
		if title := find(); len(title.Votes) != votes || len(title.Voters()) != voters {
			t.Errorf("%s: %+v", step, title.Votes)
		}
	}
	for _, account := range []string{"plex:42", "sso:kim"} {
		if err := loader.Vote(ctx, media.Vote{Keys: find().Keys(), Account: account, By: "Someone"}); err != nil {
			t.Fatal(err)
		}
	}
	expect("voted", 2, 2)
	if voter := find().Votes[0].By; voter != find().Requests[0].By {
		t.Errorf("voter = %+v, requester = %+v", voter, find().Requests[0].By)
	}
	if err := loader.Link(ctx, "plex:42", "sso:kim"); err != nil {
		t.Fatal(err)
	}
	expect("linked", 2, 1)
	loader.Load(ctx)
	expect("loaded again", 2, 1)
	if err := loader.RemoveVotes(ctx, find().Keys(), []string{"plex:42", "sso:kim"}); err != nil {
		t.Fatal(err)
	}
	expect("taken back", 0, 0)
}

func TestCountdowns(t *testing.T) {
	ctx, cache := context.Background(), newMemory()
	services := fake.Handler()
	broken := false
	cfg, loader := newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken && strings.Contains(r.URL.Path, "/tracearr") {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		services.ServeHTTP(w, r)
	}), fake.Key, cache)
	rule := cfg.Rules[1].Name
	since := func(l *Loader) (*media.Title, time.Time) {
		for _, title := range l.State().Snapshot.Titles {
			if title.Name == "Some Show" {
				return title, title.Since[rule]
			}
		}
		t.Fatal("no title")
		return nil, time.Time{}
	}
	loader.Load(ctx)
	show, start := since(loader)
	if start.IsZero() {
		t.Fatal("no countdown")
	}
	earlier := start.AddDate(0, 0, -10)
	for key := range cache.since {
		cache.since[key] = earlier
	}

	// It survives loading again, a server that doesn't answer, and a restart.
	loader.Load(ctx)
	if _, got := since(loader); !got.Equal(earlier) {
		t.Errorf("loaded again: since %v, want %v", got, earlier)
	}
	broken = true
	loader.Load(ctx)
	if _, got := since(loader); !got.Equal(earlier) || len(loader.State().Failed()) == 0 {
		t.Errorf("a server is down: since %v, want %v", got, earlier)
	}
	for _, state := range []media.ProtectionState{media.Approved, media.Pending} {
		if err := loader.Protect(ctx, media.Protection{Keys: show.Keys(), State: state}); !errors.Is(err, media.ErrPartGone) || len(cache.kept) != 0 {
			t.Errorf("%s protection after failed refresh: %v, stored %+v", state, err, cache.kept)
		}
	}
	if _, got := since(loader); !got.Equal(earlier) {
		t.Errorf("after rejected protection: since %v, want %v", got, earlier)
	}
	second := NewLoader(cfg.Connections.All(), cfg.Rules, cache)
	if err := second.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if _, got := since(second); !got.Equal(earlier) {
		t.Errorf("restarted: since %v, want %v", got, earlier)
	}
	// What the last load says can be outdated, so it changes nothing.
	saves := cache.saves
	cache.kept = []media.Protection{{ID: 9, Keys: show.Keys(), State: media.Approved}}
	if err := second.Recount(ctx); err != nil || cache.saves != saves || len(cache.since) == 0 {
		t.Errorf("stored %d countdowns before anything was loaded, %v", len(cache.since), err)
	}
	cache.kept, broken = nil, false
	second.Load(ctx)
	if _, got := since(second); !got.Equal(earlier) {
		t.Errorf("loaded after a restart: since %v, want %v", got, earlier)
	}

	// Protecting it stops the countdown, and ending that starts a new one.
	if err := second.Protect(ctx, media.Protection{Keys: show.Keys(), State: media.Approved}); err != nil {
		t.Fatal(err)
	}
	if _, got := since(second); !got.IsZero() {
		t.Errorf("protected: since %v", got)
	}
	cache.kept = nil
	if err := second.Recount(ctx); err != nil {
		t.Fatal(err)
	}
	if _, got := since(second); got.Before(start) {
		t.Errorf("the protection ended: since %v, want a new start", got)
	}
}

func TestGroups(t *testing.T) {
	ctx, cache := context.Background(), newMemory()
	// The group has an SSO account, and the plays have a Plex account.
	cache.groups = []store.Group{{Name: "family", Members: []string{"sso:kim"}}, {Name: "nobody"}}
	_, loader := newLoader(t, fake.Handler(), fake.Key, cache)
	loader.Load(ctx)
	watched := func() bool {
		snapshot := loader.State().Snapshot
		for _, title := range snapshot.Titles {
			for _, play := range title.Plays {
				if len(snapshot.Groups["family"]) == 1 && play.By.ID == snapshot.Groups["family"][0].ID {
					return true
				}
			}
		}
		return false
	}
	if watched() {
		t.Error("the accounts aren't linked yet")
	}
	if err := loader.Link(ctx, "sso:kim", "plex:42"); err != nil {
		t.Fatal(err)
	}
	if !watched() {
		t.Errorf("groups = %+v", loader.State().Snapshot.Groups)
	}
	if members, ok := loader.State().Snapshot.Groups["nobody"]; !ok || len(members) != 0 {
		t.Errorf("the empty group is %v, %v", members, ok)
	}

	// Two accounts of one person count once.
	cache.groups = []store.Group{{Name: "family", Members: []string{"plex:42", "sso:kim"}}}
	if err := loader.Recount(ctx); err != nil {
		t.Fatal(err)
	}
	if groups := loader.State().Snapshot.Groups; len(groups) != 1 || len(groups["family"]) != 1 {
		t.Errorf("groups = %+v", groups)
	}
}
