package server

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/krezh/leavarr/internal/store"
)

func TestAPI(t *testing.T) {
	cfg, err := config.Parse([]byte(fake.Config("http://fake", "/key")))
	if err != nil {
		t.Fatal(err)
	}
	movie := func(key string, days int) *media.Title {
		return &media.Title{
			Key: key, Kind: media.Movie, Name: "Movie " + key,
			Library: []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}, Size: 100}},
			Managed: []media.ManagedItem{{Manager: "radarr/main", HasFiles: true}},
			Plays:   []media.TitlePlay{{Server: "plex/main", At: time.Now().AddDate(0, 0, -days)}},
		}
	}
	since := time.Now().AddDate(0, 0, -20).Truncate(time.Second)
	old := movie("old", 900)
	old.Since = map[string]time.Time{cfg.Rules[0].Name: since}
	other := movie("other", 900)
	other.Library[0].Libraries = []string{"Elsewhere"}
	snapshot := &media.Snapshot{
		Covered:   map[string]bool{"plex/main": true},
		Libraries: map[string][]string{"plex/main": {"Movies", "Films"}},
		Titles:    []*media.Title{old, movie("newer", 300), other, {Key: "wanted", Kind: media.Movie}},
	}
	ok := services.State{Snapshot: snapshot, Statuses: []services.Status{{Name: "plex/main", OK: true}}}
	state, refreshed := ok, false
	handler, err := New(Options{
		Assets:      fstest.MapFS{"index.html": {}},
		Connections: cfg.Connections.Names(),
		Rules:       cfg.Rules,
		State:       func() services.State { return state },
		Refresh:     func() { refreshed = true },
		People:      &people{},
		Access:      &people{},
		Poster: func(_ context.Context, id string) (store.Image, bool, error) {
			switch id {
			case "good", "changing":
				return store.Image{Type: "image/png", Data: []byte("image")}, id == "good", nil
			case "broken":
				return store.Image{}, false, errors.New("hunter2")
			}
			return store.Image{}, false, services.ErrNoPoster
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body, site string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Host = "127.0.0.1:8080"
		request.Header.Set("Sec-Fetch-Site", site)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		return rec
	}
	read := func(rec *httptest.ResponseRecorder, out any) {
		t.Helper()
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%v: %s", err, rec.Body)
		}
	}

	var list struct {
		Ready  bool
		Titles []Title
	}
	read(send("GET", "/api/titles", "", "same-origin"), &list)
	if !list.Ready || len(list.Titles) != 3 {
		t.Fatalf("titles = %+v", list)
	}
	for i, want := range []rules.State{rules.Leaving, rules.Stays, rules.Stays} {
		if got := list.Titles[i]; got.Results[0].State != want || (got.Results[0].Way > 0) != (want == rules.Leaving) || (got.Results[0].Rule == "") != (got.Key == "other") {
			t.Errorf("title = %+v, want %s", got, want)
		}
	}

	var detail struct {
		Facts []rules.Setting
		Rules []struct {
			Rule   string
			Leaves time.Time
			Trace  rules.Trace
		}
	}
	read(send("GET", "/api/title?key=old", "", "same-origin"), &detail)
	if len(detail.Facts) == 0 || len(detail.Rules) != 1 || detail.Rules[0].Trace.Result != rules.Yes || !detail.Rules[0].Leaves.Equal(since.AddDate(0, 0, 60)) {
		t.Errorf("detail = %+v", detail)
	}
	if rec := send("GET", "/api/title?key=nope", "", "same-origin"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown title: status %d", rec.Code)
	}

	var infos []ruleInfo
	read(send("GET", "/api/rules", "", "same-origin"), &infos)
	if len(infos) != 2 || len(infos[0].Ways) != 4 || len(infos[0].Notes) == 0 || infos[0].Source == nil || len(infos[0].Source.When.Any) != 4 {
		t.Fatalf("rules = %+v", infos)
	}
	tryAs := func(name, text string) Effect {
		t.Helper()
		var effect Effect
		read(send("POST", "/api/rules/try?rule="+name, text, "same-origin"), &effect)
		return effect
	}
	try := func(text string) Effect { return tryAs("Movies", text) }
	text, _, _ := strings.Cut(strings.TrimPrefix(fake.Rules, "rules:\n"), "  - name: Series")
	text = strings.Replace(text, "  - name", "    name", 1)
	if got := try(text); !got.Valid || len(got.Problems) != 0 || got.Titles != 1 || !slices.Equal(got.Ways, []int{0, 0, 1, 0}) || len(got.Added)+len(got.Removed) != 0 {
		t.Errorf("unchanged rule: %+v from:\n%s", got, text)
	}
	if got := tryAs("", strings.Replace(text, "name: Movies", "name: New", 1)); !got.Valid || got.Titles != 1 || len(got.Added) != 1 || got.Added[0].Key != "old" {
		t.Errorf("new rule: %+v", got)
	}
	if got := tryAs("", text); got.Valid || len(got.Problems) != 1 {
		t.Errorf("new rule with the name of another: %+v", got)
	}
	if got := try(strings.Replace(text, "older_than, value: 1y", "older_than, value: 6mo", 1)); got.Titles != 2 || got.Size != 200 || len(got.Added) != 1 || got.Added[0].Key != "newer" {
		t.Errorf("shorter limit: %+v", got)
	}
	if got := try(strings.Replace(text, "older_than, value: 1y", "older_than, value: 5y", 1)); got.Titles != 0 || len(got.Removed) != 1 {
		t.Errorf("longer limit: %+v", got)
	}
	if got := try(strings.Replace(text, "name: Movies", "name: Series", 1)); got.Valid || len(got.Problems) != 1 {
		t.Errorf("name of another rule: %+v", got)
	}

	var blocks struct {
		Servers  []blockServer
		Managers []blockManager
		Groups   []string
		Fields   map[string]rules.Field
		Steps    map[string][]string
		Torrents bool
	}
	read(send("GET", "/api/rules/blocks", "", "same-origin"), &blocks)
	if len(blocks.Servers) != 2 || !slices.Equal(blocks.Servers[0].Movies, []string{"Elsewhere", "Movies"}) || len(blocks.Servers[0].Series) != 0 || len(blocks.Managers) != 2 || len(blocks.Groups) != 2 || !blocks.Torrents {
		t.Errorf("blocks = %+v", blocks)
	}
	if got := blocks.Fields["downloaded"]; got.Type != "date" || !slices.Equal(got.For, []string{"movies", "episodes"}) {
		t.Errorf("field = %+v", got)
	}
	if blocks.Steps[rules.ShowTimeLeft] != nil || len(blocks.Steps[rules.Delete]) != 4 || len(blocks.Steps[rules.RemoveFromSeerr]) != 2 {
		t.Errorf("steps = %+v", blocks.Steps)
	}

	for _, bad := range []services.State{{}, {Snapshot: snapshot, Statuses: []services.Status{{Label: "Plex"}}}} {
		state = bad
		read(send("GET", "/api/titles", "", "same-origin"), &list)
		if list.Ready || len(list.Titles) != 0 || len(try(text).Problems) != 1 {
			t.Errorf("shows a preview without reliable data: %+v", list)
		}
	}
	state = ok

	for _, path := range []string{"/api/posters/good.jpg", "/api/posters/good"} {
		if rec := send("GET", path, "", "same-origin"); rec.Body.String() != "image" || rec.Header().Get("Content-Type") != "image/png" {
			t.Errorf("%s = %+v", path, rec)
		}
	}
	for id, want := range map[string]string{"good": "private, max-age=31536000, immutable", "changing": "no-store"} {
		if got := send("GET", "/api/posters/"+id+".jpg", "", "same-origin").Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control = %q, want %q", id, got, want)
		}
	}
	if rec := send("GET", "/api/posters/broken", "", "same-origin"); rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "hunter2") {
		t.Errorf("broken poster = %+v", rec)
	}
	if rec := send("GET", "/api/posters/nope", "", "same-origin"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown poster: status %d", rec.Code)
	}
	if rec := send("POST", "/api/refresh", "", "cross-site"); rec.Code != http.StatusForbidden || refreshed {
		t.Errorf("refresh from another site: status %d", rec.Code)
	}
	if rec := send("POST", "/api/refresh", "", "same-origin"); rec.Code != http.StatusAccepted || !refreshed {
		t.Errorf("refresh: status %d", rec.Code)
	}
}
