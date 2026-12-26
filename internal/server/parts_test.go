package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/services"
)

const partRules = `rules:
  - name: Old seasons
    for: seasons
    servers: [plex/main]
    libraries: { include: ["*"] }
    manager: sonarr/main
    grace_period: 30d
    missing_watch_data: skip
    not_in_manager: skip
    still_seeding: ignore
    steps: [delete]
    when: { field: newer_seasons, is: more_than, value: 0 }
  - name: Old episodes
    for: episodes
    servers: [plex/main]
    libraries: { include: [Daily] }
    manager: sonarr/main
    grace_period: 30d
    missing_watch_data: skip
    not_in_manager: skip
    still_seeding: ignore
    steps: [delete]
    when: { field: newer_episodes, is: more_than, value: 2 }
`

func show(key, library string) *media.Title {
	item := media.ManagedItem{Manager: "sonarr/main", HasFiles: true, Size: 70, Files: map[media.EpisodeKey]media.EpisodeFile{}}
	for id := range 7 {
		// Specials, and three seasons of two episodes.
		at := media.EpisodeKey{Season: (id + 1) / 2, Episode: (id+1)%2 + 1}
		item.Files[at] = media.EpisodeFile{ID: id + 1, EpisodeID: id + 1, Size: 10}
	}
	return &media.Title{
		Key: key, Kind: media.Series, Name: key,
		Library: []media.LibraryItem{{Server: "plex/main", Kind: media.Series, Libraries: []string{library}}},
		Managed: []media.ManagedItem{item},
	}
}

func TestParts(t *testing.T) {
	cfg, err := config.Parse([]byte(strings.Replace(fake.Config("http://fake", "/key"), fake.Rules, partRules, 1)))
	if err != nil {
		t.Fatal(err)
	}
	since := time.Now().AddDate(0, 0, -20).Truncate(time.Second)
	series, daily := show("Show", "Shows"), show("Daily", "Daily")
	series.PartSince = map[media.RuleKey]time.Time{{Rule: "Old seasons", Key: "/s1"}: since}
	number := 2
	series.Protections = []media.Protection{{Season: &number}}
	snapshot := &media.Snapshot{
		Covered:   map[string]bool{"plex/main": true},
		Libraries: map[string][]string{"plex/main": {"Shows", "Daily"}},
		Titles:    []*media.Title{series, daily},
	}
	handler, err := New(Options{
		Assets: fstest.MapFS{"index.html": {}}, Connections: cfg.Connections.Names(), Rules: cfg.Rules, State: func() services.State { return services.State{Snapshot: snapshot} },
		People: &people{}, Access: &people{},
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string, out any) {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Host = "127.0.0.1:8080"
		request.Header.Set("Sec-Fetch-Site", "same-origin")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: %v", rec.Body, err)
		}
	}

	var list struct{ Titles []Title }
	send("GET", "/api/titles", "", &list)
	for _, title := range list.Titles {
		if title.Key != "Show" {
			continue
		}
		if got := title.Results[0]; got.What != "Season 1" || got.Count != 1 || got.Unit != "season" || title.Size != 20 || title.Total != 70 {
			t.Errorf("title = %+v", title)
		}
	}

	var detail struct{ States []seasonState }
	send("GET", "/api/title?key=Show", "", &detail)
	if len(detail.States) != 4 {
		t.Fatalf("states = %+v", detail.States)
	}
	for i, want := range []partState{
		{State: rules.Stays, Why: "The newest season"},
		{State: rules.LeftOut, Reason: "Protected"},
		{State: rules.Leaving, Leaves: since.AddDate(0, 0, 30)},
		{State: rules.Stays, Why: specialsStay},
	} {
		got := detail.States[i]
		if got.Season != 3-i || got.State != want.State || !got.Leaves.Equal(want.Leaves) || got.Reason != want.Reason || (want.Why != "" && got.Why != want.Why) || got.Episodes != nil {
			t.Errorf("state = %+v, want %+v", got, want)
		}
	}

	send("GET", "/api/title?key=Daily", "", &detail)
	got := detail.States[1]
	if len(detail.States) != 4 || len(got.Episodes) != 2 || got.Episodes[0].Episode != 2 || got.Episodes[0].State != rules.Leaving {
		t.Errorf("states = %+v", detail.States)
	}

	// The whole series leaves with another rule.
	whole := []rules.Match{{Rule: "Whole", State: rules.Leaving, Leaves: since}}
	matches := rules.Decide(cfg.Rules, series, snapshot, time.Now())
	for i, state := range seasonStates(&viewer{}, series, append(whole, matches...)) {
		if wantStay := i == 1; (state.State == rules.Leaving) == wantStay || (!wantStay && !state.Leaves.Equal(since)) || (state.Why != "" && state.Season != 0) {
			t.Errorf("state = %+v", state)
		}
	}

	var effect struct {
		Titles         int
		Ways           []int
		Added, Removed []change
	}
	text, _, _ := strings.Cut(strings.TrimPrefix(partRules, "rules:\n"), "  - name: Old episodes")
	text = strings.NewReplacer("  - name", "    name", "value: 0", "value: 1").Replace(text)
	send("POST", "/api/rules/try?rule=Old+seasons", text, &effect)
	if !slices.Equal(effect.Ways, []int{2}) || effect.Titles != 2 || len(effect.Added) != 0 || len(effect.Removed) != 1 || effect.Removed[0].Name != "Daily, season 2" {
		t.Errorf("effect = %+v", effect)
	}
}
