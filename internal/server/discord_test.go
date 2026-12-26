package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/signin"
	"github.com/krezh/leavarr/internal/store"
)

type discords struct {
	users   []media.DiscordUser
	changes []string
	err     error
}

func (d *discords) DiscordUsers(context.Context) ([]media.DiscordUser, error) { return d.users, nil }

func (d *discords) ConnectDiscord(context.Context, []string, media.DiscordUser) error { return nil }

func (d *discords) TestDiscord(_ context.Context, id string) error {
	d.changes = append(d.changes, "test "+id)
	return d.err
}

func (d *discords) DisconnectDiscord(_ context.Context, id string) error {
	d.changes = append(d.changes, "disconnect "+id)
	return nil
}

func TestDiscord(t *testing.T) {
	session, known := &one{user: store.User{Account: "plex:42"}}, &people{}
	list := &discords{users: []media.DiscordUser{{ID: "1", Account: "plex:9", Name: "secret_sam"}}}
	service := signin.New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, session)
	handler, err := New(Options{
		Assets: fstest.MapFS{"index.html": {}}, Inbox: &inboxes{}, People: known, Access: known, SignIn: service,
		Discord: list, DiscordSignIn: service.Discord(config.DiscordUsers{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string, signedIn bool) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if signedIn {
			request.AddCookie(&http.Cookie{Name: "leavarr-session", Value: "x"})
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		return rec
	}
	for path, method := range map[string]string{"connect": "GET", "callback": "GET", "test": "POST", "disconnect": "POST"} {
		if rec := send(method, "/api/discord/"+path, "", false); rec.Code != 401 {
			t.Errorf("%s signed out: %d", path, rec.Code)
		}
	}
	inbox := func(want string) {
		t.Helper()
		if body := send("GET", "/api/inbox", "", true).Body.String(); !strings.Contains(body, `"discord":`+want+`}`) || strings.Contains(body, "secret_sam") {
			t.Errorf("inbox = %s, want %s", body, want)
		}
	}
	inbox(`{"connected":false}`)
	send("POST", "/api/discord/test", "", true)
	send("POST", "/api/discord/disconnect", "", true)
	if len(list.changes) > 0 {
		t.Errorf("changes without an account: %q", list.changes)
	}

	// Connected with another account of the same person.
	list.users = append(list.users, media.DiscordUser{ID: "2", Account: "sso:a:b", Name: "alex_w"})
	inbox(`{"connected":true,"name":"alex_w"}`)
	list.users[1].Refused = true
	inbox(`{"connected":true,"name":"alex_w","refused":true}`)
	if rec := send("POST", "/api/discord/test", "", true); rec.Code != 204 {
		t.Errorf("test: %d", rec.Code)
	}
	list.err = errors.New("broken")
	if rec := send("POST", "/api/discord/test", "", true); rec.Code != 500 {
		t.Errorf("broken test: %d", rec.Code)
	}
	send("POST", "/api/discord/disconnect", "", true)

	if rec := send("POST", "/api/people/separate", `{"key":"discord:2"}`, true); rec.Code != 403 {
		t.Errorf("separated by someone who isn't an admin: %d", rec.Code)
	}
	session.user.Admin = true
	if body := send("GET", "/api/people", "", true).Body.String(); !strings.Contains(body, `{"key":"discord:2","accounts":[{"service":"Discord","name":"alex_w"}]}`) {
		t.Errorf("people = %s", body)
	}
	send("POST", "/api/people/separate", `{"key":"discord:2"}`, true)
	if got, want := strings.Join(list.changes, ", "), "test 2, test 2, disconnect 2, disconnect 2"; got != want || len(known.changes) > 0 {
		t.Errorf("changes = %s %q, want %s", got, known.changes, want)
	}

	if rec := send("GET", "/api/discord/connect", "", true); rec.Header().Get("Location") != "/?discord=failed" {
		t.Errorf("without a secret: %v", rec.Header())
	}
	if rec := send("GET", "/api/discord/callback?code=x", "", true); rec.Header().Get("Location") != "/?discord=cancelled" {
		t.Errorf("without a start: %v", rec.Header())
	}
}
