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

// one is signed in as a single user, whoever asks.
type one struct {
	signin.Store
	user store.User
}

func (o *one) Session(context.Context, []byte) (store.Session, bool, error) {
	return store.Session{User: o.user, Policy: signin.Policy(config.SignIn{})}, true, nil
}

func TestProtections(t *testing.T) {
	cfg, err := config.Parse([]byte(fake.Config("http://fake", "/key")))
	if err != nil {
		t.Fatal(err)
	}
	title := func(key string, kind media.Kind, sections ...string) *media.Title {
		item := media.LibraryItem{Server: "plex/main", ID: key, Kind: kind, Sections: sections, Poster: "/" + key}
		for _, section := range sections {
			item.Libraries = append(item.Libraries, "Library "+section)
		}
		return &media.Title{
			Key: key, Kind: kind, Name: "Title " + key, Library: []media.LibraryItem{item},
			Plays: []media.TitlePlay{{Server: "plex/main", By: media.Person{ID: "x", Name: "Secret Sam"}, At: time.Now().AddDate(-3, 0, 0)}},
		}
	}
	shared, private, both, show := title("shared", media.Movie, "1"), title("private", media.Movie, "2"), title("both", media.Movie, "1", "2"), title("show", media.Series, "1")
	show.Managed = []media.ManagedItem{{Files: map[media.EpisodeKey]media.EpisodeFile{{Season: 1, Episode: 2}: {ID: 1}, {Season: 0, Episode: 1}: {ID: 2}}}}
	shared.Protections = []media.Protection{
		{ID: 1, Account: "sso:a:b", By: "Alex", State: media.Approved},
		{ID: 2, Account: "plex:9", By: "Secret Sam", State: media.Approved}, {ID: 3, Until: time.Now().Add(-time.Hour)},
		{ID: 5, Account: "sso:a:b", State: media.Denied, Reason: "No space"},
	}
	shared.Votes = []media.TitleVote{{By: media.Person{ID: "x", Name: "Secret Sam"}, Account: "plex:9"}, {By: media.Person{ID: "plex:42", Name: "Alex"}, Account: "sso:a:b"}}
	private.Protections = []media.Protection{{ID: 4, Account: "plex:9"}}
	first, specials := 1, 0
	show.Protections = []media.Protection{
		{ID: 6, Season: &first, Account: "plex:5", State: media.Denied},
		{ID: 7, Season: &specials, Account: "plex:5", State: media.Dismissed},
	}
	// Not everyone can open the first copy.
	hidden := title("z-copy", media.Movie, "2").Library[0]
	shared.Library = append([]media.LibraryItem{hidden}, shared.Library...)
	snapshot := &media.Snapshot{Titles: []*media.Title{shared, private, both, show}, Covered: map[string]bool{"plex/main": true}}
	session := &one{}
	known := &people{}
	for _, title := range snapshot.Titles {
		for _, p := range title.Protections {
			p.Keys = title.Keys()
			known.stored = append(known.stored, p)
		}
	}
	handler, err := New(Options{
		Assets: fstest.MapFS{"index.html": {}}, Rules: cfg.Rules, Durations: []string{"30d", "6mo"},
		State: func() services.State { return services.State{Snapshot: snapshot} },
		Poster: func(context.Context, string) (store.Image, bool, error) {
			return store.Image{Type: "image/png"}, true, nil
		},
		People: known, Access: known,
		SignIn: signin.New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, session),
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string) *httptest.ResponseRecorder {
		if !strings.Contains(body, `"identity"`) {
			for _, title := range snapshot.Titles {
				key := `"key":"` + title.Key + `"`
				body = strings.Replace(body, key, key+`,"identity":"`+identityOf(title)+`"`, 1)
			}
		}
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.AddCookie(&http.Cookie{Name: "leavarr-session", Value: "x"})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		return rec
	}
	// The stand-in people have Alex with this account, who may protect for a
	// limited time through a group and forever themselves.
	alex := store.User{Account: "plex:42", Name: "Alex", Libraries: []string{"plex/main/1"}}
	nobody := store.User{Account: "plex:5", Name: "Kim", Libraries: []string{"plex/main/1"}}
	member := store.User{Account: "plex:1", Name: "Lou", Libraries: []string{"plex/main/*"}}
	admin := store.User{Account: "sso:z", Name: "Admin", Admin: true}
	const all = "shared private both show"

	for _, tt := range []struct {
		user              store.User
		titles, libraries string
		asks, seen, own   int
	}{
		{alex, "shared both show", "Library 1", 0, 3, 2},
		{nobody, "shared both show", "Library 1", 3, 2, 0},
		{member, all, "Library 1,Library 2", 1, 2, 0},
		{admin, all, "Library 1,Library 2", 0, 2, 0},
		{store.User{Account: "plex:5"}, "", "", 3, 0, 0},
		{store.User{Account: "plex:5", Libraries: []string{"plex/other/1", "plex/main/11"}}, "", "", 3, 0, 0},
	} {
		session.user = tt.user
		rec := send("GET", "/api/titles", "")
		var list struct {
			Titles    []Title
			Durations []choice
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(rec.Body.String(), "Secret Sam") != tt.user.Admin {
			t.Errorf("%s sees or misses names: %s", tt.user.Name, rec.Body)
		}
		if !tt.user.Admin && strings.Contains(rec.Body.String(), `"way"`) {
			t.Errorf("%s sees how titles match: %s", tt.user.Name, rec.Body)
		}
		var keys []string
		asks := 0
		for _, duration := range list.Durations {
			if duration.Ask {
				asks++
			}
		}
		for _, title := range list.Titles {
			keys = append(keys, title.Key)
			if title.Key == "both" && strings.Join(title.Libraries, ",") != tt.libraries {
				t.Errorf("%s sees the libraries %q", tt.user.Name, title.Libraries)
			}
			if title.LastWatched.IsZero() == tt.user.Admin {
				t.Errorf("%s: last watched = %v", tt.user.Name, title.LastWatched)
			}
			if title.Key != "shared" {
				continue
			}
			sees, code := shared.Library[1], http.StatusNotFound
			if tt.titles == all {
				sees, code = hidden, http.StatusOK
			}
			if title.Poster != services.ItemPosterID(sees) {
				t.Errorf("%s gets the poster of the wrong copy", tt.user.Name)
			}
			if rec := send("GET", "/api/posters/"+services.ItemPosterID(hidden)+".jpg", ""); rec.Code != code {
				t.Errorf("%s asks for the poster of another library: %d", tt.user.Name, rec.Code)
			}
			if v := title.Votes; v == nil || v.Count != 2 || v.Mine != (tt.user.Name == "Alex") || (len(v.By) == 2) != tt.user.Admin {
				t.Errorf("%s: votes = %+v", tt.user.Name, title.Votes)
			}
			own := 0
			for _, p := range title.Protections {
				if p.Mine {
					own++
				}
			}
			if len(title.Protections) != tt.seen || own != tt.own {
				t.Errorf("%s: protections = %+v", tt.user.Name, title.Protections)
			}
		}
		if got := strings.Join(keys, " "); got != tt.titles || len(list.Durations) != 3 || asks != tt.asks {
			t.Errorf("%s sees %q, durations %+v", tt.user.Name, got, list.Durations)
		}
		for _, title := range snapshot.Titles {
			want := http.StatusNotFound
			if strings.Contains(" "+tt.titles+" ", " "+title.Key+" ") {
				want = http.StatusOK
			}
			rec := send("GET", "/api/title?key="+title.Key, "")
			if rec.Code != want || (!tt.user.Admin && (strings.Contains(rec.Body.String(), "Secret Sam") || strings.Contains(rec.Body.String(), "trace"))) {
				t.Errorf("%s asks for %s: %d %s", tt.user.Name, title.Key, rec.Code, rec.Body)
			}
			if rec := send("GET", "/api/posters/"+services.ItemPosterID(title.Library[len(title.Library)-1])+".jpg", ""); rec.Code != want {
				t.Errorf("%s asks for the poster of %s: %d", tt.user.Name, title.Key, rec.Code)
			}
		}
		if rec := send("GET", "/api/rules", ""); strings.Contains(rec.Body.String(), `"Covers"`) != tt.user.Admin {
			t.Errorf("%s sees or misses the libraries of the rules: %s", tt.user.Name, rec.Body)
		}
	}

	for _, tt := range []struct {
		user       store.User
		path, body string
		status     int
	}{
		{alex, "add", `{"key":"shared","duration":"30d"}`, 204},
		{alex, "add", `{"key":"show","season":1,"episode":2,"duration":"forever"}`, 204},
		{alex, "add", `{"key":"show","season":0,"duration":"forever"}`, 204},
		{alex, "add", `{"key":"show","season":3,"duration":"forever"}`, 400},
		{alex, "add", `{"key":"show","episode":2,"duration":"forever"}`, 400},
		{alex, "add", `{"key":"shared","season":1,"duration":"forever"}`, 400},
		{alex, "add", `{"key":"shared","duration":"99y"}`, 400},
		{alex, "add", `{"key":"shared"}`, 400},
		// The page showed another title with this key.
		{alex, "add", `{"key":"shared","identity":"old","duration":"30d"}`, 409},
		{alex, "add", `{"key":"private","duration":"30d"}`, 404},
		{nobody, "add", `{"key":"shared","duration":"30d"}`, 204},
		{nobody, "add", `{"key":"private","duration":"30d"}`, 404},
		{member, "add", `{"key":"shared","duration":"forever"}`, 204},
		{admin, "add", `{"key":"private","duration":"6mo"}`, 204},
		{alex, "end", `{"id":1}`, 204},
		{alex, "end", `{"id":2}`, 404},
		{nobody, "end", `{"id":1}`, 404},
		{admin, "end", `{"id":4}`, 204},
		// Asking again for what was denied would keep it.
		{nobody, "add", `{"key":"show","season":1,"duration":"30d"}`, 409},
		{nobody, "add", `{"key":"show","season":1,"episode":2,"duration":"30d"}`, 409},
		{nobody, "add", `{"key":"show","season":0,"duration":"30d"}`, 409},
		{nobody, "add", `{"key":"show","duration":"30d"}`, 204},
	} {
		session.user = tt.user
		if rec := send("POST", "/api/protections/"+tt.path, tt.body); rec.Code != tt.status {
			t.Errorf("%s: %s %s = %d, want %d", tt.user.Name, tt.path, tt.body, rec.Code, tt.status)
		}
	}
	if got := strings.Join(known.changes, ", "); got != "replace 5, end 1, end 4" {
		t.Errorf("changes = %s", got)
	}
	known.changes = nil
	for _, tt := range []struct {
		user   store.User
		body   string
		status int
	}{
		{alex, `{"key":"both","vote":true}`, 204},
		{alex, `{"key":"shared","vote":false}`, 204},
		{alex, `{"key":"private","vote":true}`, 404},
		{alex, `{"key":"both"}`, 400},
		{alex, `{"key":"both","identity":"old","vote":true}`, 409},
		{admin, `{"key":"private","vote":true}`, 204},
	} {
		session.user = tt.user
		if rec := send("POST", "/api/votes", tt.body); rec.Code != tt.status {
			t.Errorf("%s: vote %s = %d, want %d", tt.user.Name, tt.body, rec.Code, tt.status)
		}
	}
	const voted = "vote item/plex/main/both plex:42 Alex, take back item/plex/main/shared[plex:42 seerr/4k:3 sso:a:b], vote item/plex/main/private sso:z Admin"
	if got := strings.Join(known.changes, ", "); got != voted {
		t.Errorf("votes = %s", got)
	}
	if len(known.protected) != 7 {
		t.Fatalf("protected = %+v", known.protected)
	}
	for i, want := range []media.ProtectionState{media.Approved, media.Approved, media.Approved, media.Pending, media.Pending, media.Approved, media.Pending} {
		if p := known.protected[i]; p.State != want || (want == media.Pending && !p.Until.IsZero()) {
			t.Errorf("protection %d = %+v, want %s", i, p, want)
		}
	}
	limited, episode := known.protected[0], known.protected[1]
	if days := time.Until(limited.Until).Hours() / 24; days < 29 || days > 31 || limited.By != "Alex" || limited.Account != "plex:42" || limited.Season != nil {
		t.Errorf("limited = %+v", limited)
	}
	if !episode.Until.IsZero() || *episode.Season != 1 || *episode.Episode != 2 || episode.Keys[0] != "item/plex/main/show" {
		t.Errorf("episode = %+v", episode)
	}
}

// A protection that is surely for one title only ends there. If that isn't sure,
// people have to say that they know that.
func TestUnsureProtection(t *testing.T) {
	session, known := &one{user: store.User{Account: "sso:z", Name: "Admin", Admin: true}}, &people{}
	title := func(key string, list ...media.Protection) *media.Title {
		return &media.Title{Key: key, Kind: media.Movie, Name: "Film", Library: []media.LibraryItem{{Server: "plex/main", ID: key, Kind: media.Movie, Sections: []string{"1"}}}, Protections: list}
	}
	at := func(id int64, unsure bool) media.Protection {
		return media.Protection{ID: id, Name: "Film", State: media.Pending, Unsure: unsure}
	}
	snapshot := &media.Snapshot{Titles: []*media.Title{title("a", at(1, true), at(2, true)), title("b", at(1, false), at(2, true))}}
	known.stored = []media.Protection{at(1, false), at(2, false)}
	handler, err := New(Options{
		Assets: fstest.MapFS{"index.html": {}}, People: known, Access: known,
		State:  func() services.State { return services.State{Snapshot: snapshot} },
		SignIn: signin.New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, session),
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.AddCookie(&http.Cookie{Name: "leavarr-session", Value: "x"})
		handler.ServeHTTP(rec, request)
		return rec
	}
	var list struct{ Titles []Title }
	if err := json.Unmarshal(send("GET", "/api/titles", "").Body.Bytes(), &list); err != nil || len(list.Titles) != 2 {
		t.Fatalf("titles = %+v, %v", list, err)
	}
	for _, title := range list.Titles {
		for _, p := range title.Protections {
			unsure := title.Key == "a" || p.ID == 2
			if p.Unsure != unsure || (p.Of == "Film") != unsure || p.Elsewhere != (unsure && p.ID == 1) {
				t.Errorf("%s: %+v", title.Key, p)
			}
		}
	}
	if got := send("GET", "/api/requests", "").Body.String(); strings.Count(got, `"title"`) != 1 {
		t.Errorf("requests = %s", got)
	}
	for _, tt := range []struct {
		body   string
		status int
	}{{`{"id":1,"unsure":true}`, 409}, {`{"id":2}`, 409}, {`{"id":1}`, 204}, {`{"id":2,"unsure":true}`, 204}} {
		if rec := send("POST", "/api/protections/end", tt.body); rec.Code != tt.status {
			t.Errorf("%s = %d, want %d", tt.body, rec.Code, tt.status)
		}
	}
}

func TestRequests(t *testing.T) {
	known := &people{stored: []media.Protection{
		{ID: 1, Name: "Movie", Duration: "30d", By: "Alex", State: media.Pending},
		{ID: 2, Name: "Gone", Duration: "forever", By: "Kim", State: media.Pending},
		{ID: 3, Name: "Other", State: media.Approved},
		{ID: 4, Name: "Other", State: media.Denied},
	}}
	snapshot := &media.Snapshot{Titles: []*media.Title{{Name: "Movie", Year: 2001, Protections: known.stored[:1]}}}
	handler, err := New(Options{
		Assets: fstest.MapFS{"index.html": {}}, People: known, Access: known,
		State:  func() services.State { return services.State{Snapshot: snapshot} },
		SignIn: signin.New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, &one{user: store.User{Account: "sso:z", Name: "Admin", Admin: true}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.AddCookie(&http.Cookie{Name: "leavarr-session", Value: "x"})
		handler.ServeHTTP(rec, request)
		return rec
	}
	const want = `[{"id":1,"name":"Movie","duration":"30 days","by":"Alex","title":{"year":2001}},{"id":2,"name":"Gone","duration":"Forever","by":"Kim"}]`
	if got := strings.TrimSpace(send("GET", "/api/requests", "").Body.String()); got != want {
		t.Errorf("requests = %s", got)
	}
	for body, status := range map[string]int{
		`{"id":3,"approve":true}`: 404, `{"id":4,"approve":true}`: 404, `{"id":9}`: 404,
		`{"id":1,"reason":"` + strings.Repeat("x", maxReason+1) + `"}`: 400,
	} {
		if rec := send("POST", "/api/requests/decide", body); rec.Code != status {
			t.Errorf("%.40s = %d, want %d", body, rec.Code, status)
		}
	}
	for _, body := range []string{`{"id":1,"approve":true}`, `{"id":2,"reason":" No space "}`} {
		if rec := send("POST", "/api/requests/decide", body); rec.Code != 204 {
			t.Errorf("%s = %d", body, rec.Code)
		}
	}
	if len(known.decided) != 2 {
		t.Fatalf("decided = %+v", known.decided)
	}
	approved, denied := known.decided[0], known.decided[1]
	if days := time.Until(approved.Until).Hours() / 24; approved.State != media.Approved || days < 29 || days > 31 || approved.DecidedBy != "Admin" {
		t.Errorf("approved = %+v", approved)
	}
	if denied.State != media.Denied || denied.Reason != "No space" || !denied.Until.IsZero() {
		t.Errorf("denied = %+v", denied)
	}
}
