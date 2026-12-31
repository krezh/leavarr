package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/signin"
	"github.com/krezh/leavarr/internal/store"
)

// sessions has a session for the tokens "admin", "user" and "broken".
type sessions struct{ signin.Store }

func (sessions) Session(_ context.Context, hash []byte) (store.Session, bool, error) {
	is := func(token string) bool { sum := sha256.Sum256([]byte(token)); return string(sum[:]) == string(hash) }
	switch {
	case is("admin"):
		return store.Session{User: store.User{Name: "Alex", Admin: true}}, true, nil
	case is("user"):
		return store.Session{User: store.User{Name: "Sam"}}, true, nil
	case is("broken"):
		return store.Session{}, false, errors.New("hunter2")
	}
	return store.Session{}, false, nil
}

func TestAccess(t *testing.T) {
	options := Options{
		Assets:  fstest.MapFS{"index.html": {}},
		State:   func() services.State { return services.State{} },
		Refresh: func() {},
		Poster: func(context.Context, string) (store.Image, bool, error) {
			return store.Image{Type: "image/png"}, true, nil
		},
		People: &people{},
		Access: &people{},
	}
	off, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	options.SignIn = signin.New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, sessions{})
	on, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	send := func(handler http.Handler, host, token, method, path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader("{}"))
		request.Host = host
		if token != "" {
			request.AddCookie(&http.Cookie{Name: "leavarr-session", Value: token})
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		return rec
	}

	for _, page := range []struct {
		method, path string
		users        bool
	}{
		{"GET", "/api/status", false},
		{"GET", "/api/titles", true},
		{"GET", "/api/title?key=a", true},
		{"GET", "/api/posters/a", true},
		{"POST", "/api/protections/add", true},
		{"POST", "/api/protections/end", true},
		{"GET", "/api/requests", false},
		{"POST", "/api/requests/decide", false},
		{"GET", "/api/rules/blocks", false},
		{"POST", "/api/rules/try?rule=a", false},
		{"POST", "/api/refresh", false},
		{"GET", "/api/people", false},
		{"POST", "/api/people/link", false},
		{"POST", "/api/people/separate", false},
		{"POST", "/api/people/access", false},
		{"POST", "/api/groups/create", false},
		{"POST", "/api/groups/permissions", false},
		{"POST", "/api/groups/delete", false},
		{"GET", "/api/rules", true},
	} {
		for token, want := range map[string]int{"": 401, "guess": 401, "user": 403, "broken": 500, "admin": 0} {
			rec := send(on, "leavarr", token, page.method, page.path)
			if token == "admin" || (token == "user" && page.users) {
				if rec.Code == 401 || rec.Code == 403 {
					t.Errorf("%s as %s: status %d", page.path, token, rec.Code)
				}
			} else if rec.Code != want || strings.Contains(rec.Body.String(), "hunter2") {
				t.Errorf("%s as %q: status %d %q, want %d", page.path, token, rec.Code, rec.Body, want)
			}
		}
		for host, allowed := range map[string]bool{"127.0.0.1:8080": true, "localhost:5173": true, "[::1]:8080": true, "[::1]": true, "localhost": true, "evil.example:8080": false, "localhost.evil.example": false} {
			if rec := send(off, host, "", page.method, page.path); (rec.Code != 401) != allowed {
				t.Errorf("sign-in off, %s at %s: status %d", page.path, host, rec.Code)
			}
		}
	}

	for token, want := range map[string]string{
		"":      `{"user":null,"signIn":{`,
		"user":  `{"user":{"name":"Sam","admin":false},"signIn":{`,
		"admin": `{"user":{"name":"Alex","admin":true},"signIn":{`,
	} {
		if rec := send(on, "leavarr", token, "GET", "/api/session"); !strings.HasPrefix(rec.Body.String(), want) {
			t.Errorf("session of %q = %s", token, rec.Body)
		}
	}
	if rec := send(off, "localhost", "", "GET", "/api/session"); strings.TrimSpace(rec.Body.String()) != `{"user":{"name":"","admin":true},"signIn":null}` {
		t.Errorf("session with sign-in off = %s", rec.Body)
	}
}
