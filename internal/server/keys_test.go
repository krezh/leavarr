package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/signin"
	"github.com/krezh/leavarr/internal/store"
)

// keyring keeps one key.
type keyring struct{ name, hash string }

func (k *keyring) APIKeys(context.Context) ([]store.APIKey, error) {
	if k.name == "" {
		return nil, nil
	}
	return []store.APIKey{{ID: 7, Name: k.name}}, nil
}

func (k *keyring) CreateAPIKey(_ context.Context, name string, hash []byte) (bool, error) {
	if k.name != "" {
		return false, nil
	}
	k.name, k.hash = name, string(hash)
	return true, nil
}

func (k *keyring) DeleteAPIKey(_ context.Context, id int64) (bool, error) {
	if id != 7 || k.name == "" {
		return false, nil
	}
	k.name, k.hash = "", ""
	return true, nil
}

func (k *keyring) UseAPIKey(_ context.Context, hash []byte) (bool, error) {
	return k.hash != "" && k.hash == string(hash), nil
}

func TestKeys(t *testing.T) {
	cfg, err := config.Parse([]byte(fake.Config("http://fake", "/key")))
	if err != nil {
		t.Fatal(err)
	}
	since := time.Now().AddDate(0, 0, -20).Truncate(time.Second)
	title := func(id int, days int) *media.Title {
		return &media.Title{
			Key: "x", Kind: media.Movie, Name: "Movie", Year: 2002,
			Library:  []media.LibraryItem{{Server: "plex/main", Kind: media.Movie, IDs: media.IDs{TMDB: id, IMDB: "tt5"}, Libraries: []string{"Movies"}, Size: 100}},
			Managed:  []media.ManagedItem{{Manager: "radarr/main", HasFiles: true, Size: 100}},
			Plays:    []media.TitlePlay{{Server: "plex/main", By: media.Person{ID: "plex:1", Name: "secret_sam"}, At: time.Now().AddDate(0, 0, -days)}},
			Requests: []media.TitleRequest{{By: media.Person{ID: "plex:1", Name: "secret_sam"}, At: time.Now().AddDate(0, 0, -days)}},
			Since:    map[string]time.Time{cfg.Rules[0].Name: since},
		}
	}
	state := services.State{Snapshot: &media.Snapshot{
		Covered: map[string]bool{"plex/main": true}, Libraries: map[string][]string{"plex/main": {"Movies"}},
		Titles: []*media.Title{title(5, 900), title(6, 1)},
	}, Statuses: []services.Status{{Name: "plex/main", OK: true}}}
	session, stored := &one{user: store.User{Account: "plex:42"}}, &keyring{}
	handler, err := New(Options{
		Assets: fstest.MapFS{"index.html": {}}, Rules: cfg.Rules, State: func() services.State { return state }, Keys: stored,
		People: &people{}, Access: &people{}, SignIn: signin.New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, session),
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body, authorization string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if authorization == "" {
			request.AddCookie(&http.Cookie{Name: "leavarr-session", Value: "x"})
		} else {
			request.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		return rec
	}
	for path, method := range map[string]string{"": "GET", "/create": "POST", "/delete": "POST"} {
		if rec := send(method, "/api/keys"+path, `{"name":"x","id":7}`, ""); rec.Code != 403 {
			t.Errorf("%s by someone who isn't an admin: %d", path, rec.Code)
		}
	}
	session.user.Admin = true
	if body := send("GET", "/api/keys", "", "").Body.String(); body != "[]\n" {
		t.Errorf("no keys: %s", body)
	}
	for _, name := range []string{"", " ", strings.Repeat("x", 51), `a\nb`} {
		if rec := send("POST", "/api/keys/create", `{"name":"`+name+`"}`, ""); rec.Code != 400 {
			t.Errorf("name %q: %d", name, rec.Code)
		}
	}
	var created struct{ Key string }
	if err := json.Unmarshal(send("POST", "/api/keys/create", `{"name":" Dashboard "}`, "").Body.Bytes(), &created); err != nil || len(created.Key) < 30 || !strings.HasPrefix(created.Key, "leavarr_") {
		t.Fatalf("created %+v, %v", created, err)
	}
	if strings.Contains(stored.hash, created.Key) || stored.name != "Dashboard" {
		t.Errorf("stored = %+v", stored)
	}
	if rec := send("POST", "/api/keys/create", `{"name":"Dashboard"}`, ""); rec.Code != 409 {
		t.Errorf("same name: %d", rec.Code)
	}
	if body := send("GET", "/api/keys", "", "").Body.String(); body != `[{"id":7,"name":"Dashboard"}]`+"\n" {
		t.Errorf("keys = %s", body)
	}

	// A session is no key, and a key is no session.
	for _, authorization := range []string{"", "Bearer", "Bearer leavarr_x", "Basic " + created.Key, "Bearer " + created.Key + "x", created.Key} {
		if rec := send("GET", "/api/v1/leaving", "", authorization); rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%q: %d", authorization, rec.Code)
		}
	}
	for _, path := range []string{"/api/titles", "/api/keys", "/api/people", "/api/inbox"} {
		if rec := send("GET", path, "", "Bearer "+created.Key); rec.Code != 401 {
			t.Errorf("%s with a key: %d", path, rec.Code)
		}
	}
	leaves, _ := json.Marshal(since.AddDate(0, 0, 60).UTC())
	want := `{"titles":[{"title":"Movie","year":2002,"kind":"movie","ids":{"tmdb":5,"imdb":"tt5"},"rule":"Movies","leavesAt":` + string(leaves) + `,"size":100}]}` + "\n"
	if rec := send("GET", "/api/v1/leaving", "", "Bearer "+created.Key); rec.Code != 200 || rec.Body.String() != want || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("leaving = %d %s, want %s", rec.Code, rec.Body, want)
	}
	state.Statuses[0].OK = false
	if rec := send("GET", "/api/v1/leaving", "", "Bearer "+created.Key); rec.Code != 503 {
		t.Errorf("with a failed connection: %d", rec.Code)
	}

	if rec := send("POST", "/api/keys/delete", `{"id":8}`, ""); rec.Code != 404 {
		t.Errorf("unknown key: %d", rec.Code)
	}
	if rec := send("POST", "/api/keys/delete", `{"id":7}`, ""); rec.Code != 204 {
		t.Errorf("delete: %d", rec.Code)
	}
	if rec := send("GET", "/api/v1/leaving", "", "Bearer "+created.Key); rec.Code != 401 {
		t.Errorf("a deleted key: %d", rec.Code)
	}
}
