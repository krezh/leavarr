package server

import (
	"context"
	"fmt"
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

type inboxes struct{ asked []string }

func (i *inboxes) Inbox(_ context.Context, accounts []string, admin bool) ([]media.InboxItem, error) {
	i.asked = append(i.asked, fmt.Sprint(accounts, admin))
	return []media.InboxItem{{ID: 3, Key: "secret", Account: "plex:42", Kind: "leaving", Heading: "Film", Text: "Soon.", Title: "k", New: true}}, nil
}

func (i *inboxes) SeeInbox(_ context.Context, account string, id int64) error {
	i.asked = append(i.asked, fmt.Sprint("seen ", account, " ", id))
	return nil
}

func TestInbox(t *testing.T) {
	session, list, known := &one{user: store.User{Account: "plex:42"}}, &inboxes{}, &people{}
	build := func(i Inbox) func(method, path, body string, signedIn bool) (int, string) {
		handler, err := New(Options{
			Assets: fstest.MapFS{"index.html": {}}, Inbox: i, People: known, Access: known,
			SignIn: signin.New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, session),
		})
		if err != nil {
			t.Fatal(err)
		}
		return func(method, path, body string, signedIn bool) (int, string) {
			request := httptest.NewRequest(method, path, strings.NewReader(body))
			if signedIn {
				request.AddCookie(&http.Cookie{Name: "leavarr-session", Value: "x"})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, request)
			return rec.Code, strings.TrimSpace(rec.Body.String())
		}
	}
	send := build(list)
	if code, _ := send("GET", "/api/inbox", "", false); code != 401 {
		t.Errorf("signed out: %d", code)
	}
	if code, body := send("GET", "/api/inbox", "", true); code != 200 || body != `{"enabled":true,"items":[{"id":3,"kind":"leaving","heading":"Film","text":"Soon.","title":"k","at":"0001-01-01T00:00:00Z","new":true}]}` {
		t.Errorf("%d %s", code, body)
	}
	for body, want := range map[string]int{`{"id":3}`: 204, `{"id":0}`: 400, `x`: 400} {
		if code, _ := send("POST", "/api/inbox/seen", body, true); code != want {
			t.Errorf("seen %s: %d, want %d", body, code, want)
		}
	}
	session.user.Admin = true
	send("GET", "/api/inbox", "", true)
	const accounts = "[plex:42 seerr/4k:3 sso:a:b]"
	if got, want := strings.Join(list.asked, ", "), accounts+" false, seen plex:42 3, "+accounts+" true"; got != want {
		t.Errorf("asked %s, want %s", got, want)
	}

	send = build(nil)
	if code, body := send("GET", "/api/inbox", "", true); code != 200 || body != `{"enabled":false,"items":[]}` {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := send("POST", "/api/inbox/seen", `{"id":3}`, true); code != 400 {
		t.Errorf("seen without an inbox: %d", code)
	}
}
