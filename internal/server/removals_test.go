package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/signin"
	"github.com/krezh/leavarr/internal/store"
)

type remover struct {
	paused   bool
	approved []string
}

func (r *remover) Status(context.Context) (services.RemovalStatus, error) {
	return services.RemovalStatus{
		Limit: services.Limit{Titles: 5, Size: 100}, Paused: r.paused, TooMany: true,
		Due:     []services.Due{{Title: &media.Title{Key: "k", Name: "Film"}, Match: rules.Match{Rule: "Movies", Size: 7}}},
		History: []media.Removal{{ID: 1, Name: "Gone", Steps: nil}},
	}, nil
}
func (r *remover) Paused(context.Context) (bool, error)       { return r.paused, nil }
func (r *remover) Pause(_ context.Context, paused bool) error { r.paused = paused; return nil }
func (r *remover) CanRequest(removal media.Removal) bool      { return removal.ID == 1 }
func (r *remover) RequestAgain(_ context.Context, id int64) error {
	if id != 1 {
		return services.Refusal("Not now.")
	}
	return nil
}
func (r *remover) Approve(keys []string) { r.approved = keys }

func TestRemovals(t *testing.T) {
	session, removals, refreshed := &one{user: store.User{Account: "sso:z", Admin: true}}, &remover{}, 0
	build := func(r Removals) func(method, path, body string) (int, string) {
		handler, err := New(Options{
			Assets: fstest.MapFS{"index.html": {}}, Removals: r, Refresh: func() { refreshed++ },
			State:  func() services.State { return services.State{} },
			SignIn: signin.New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, session),
		})
		if err != nil {
			t.Fatal(err)
		}
		return func(method, path, body string) (int, string) {
			request := httptest.NewRequest(method, path, strings.NewReader(body))
			request.AddCookie(&http.Cookie{Name: "leavarr-session", Value: "x"})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, request)
			return rec.Code, rec.Body.String()
		}
	}
	send := build(removals)
	expect := func(code, want int, body string) {
		t.Helper()
		if code != want {
			t.Errorf("status %d, want %d: %s", code, want, body)
		}
	}

	code, body := send("GET", "/api/removals", "")
	expect(code, 200, body)
	for _, want := range []string{`"enabled":true`, `"tooMany":true`, `"key":"k#`, `"limit":{"titles":5,"size":100}`, `"steps":[]`, `"skipped":[]`, `"problems":[]`, `"canRequest":true,"requestedAgain":false`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s is missing in %s", want, body)
		}
	}
	code, body = send("POST", "/api/removals/approve", `{"keys":["k"]}`)
	expect(code, 202, body)
	if !slices.Equal(removals.approved, []string{"k"}) || refreshed != 1 {
		t.Errorf("approved %v, refreshed %d", removals.approved, refreshed)
	}
	for path, bad := range map[string]string{"/api/removals/approve": `{"keys":[]}`, "/api/removals/pause": "{}"} {
		code, body = send("POST", path, bad)
		expect(code, 400, body)
	}
	code, body = send("POST", "/api/removals/pause", `{"paused":true}`)
	expect(code, 204, body)
	code, body = send("POST", "/api/removals/approve", `{"keys":["k"]}`)
	expect(code, 409, body)
	if !removals.paused || refreshed != 1 {
		t.Errorf("paused %v, refreshed %d", removals.paused, refreshed)
	}

	code, body = send("POST", "/api/removals/request", `{"id":1}`)
	expect(code, 204, body)
	if code, body = send("POST", "/api/removals/request", `{"id":2}`); code != 409 || body != "Not now.\n" {
		t.Errorf("refused: %d %q", code, body)
	}

	session.user.Admin = false
	for _, request := range [][3]string{{"GET", "/api/removals", ""}, {"POST", "/api/removals/pause", `{"paused":false}`}, {"POST", "/api/removals/approve", `{"keys":["k"]}`}, {"POST", "/api/removals/request", `{"id":1}`}} {
		code, body = send(request[0], request[1], request[2])
		expect(code, 403, body)
	}

	session.user.Admin = true
	off := build(nil)
	if code, body = off("GET", "/api/removals", ""); code != 200 || !strings.Contains(body, `"enabled":false`) {
		t.Errorf("off: %d %s", code, body)
	}
	code, body = off("POST", "/api/removals/approve", `{"keys":["k"]}`)
	expect(code, 400, body)
}
