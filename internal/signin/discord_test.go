package signin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/store"
)

func TestDiscord(t *testing.T) {
	services := fake.New()
	site := httptest.NewServer(services)
	defer site.Close()
	t.Setenv("DISCORD_SECRET", fake.Key)
	service := New(config.SignIn{URL: "http://leavarr", Session: "1d"}, nil, &memory{attempts: map[string][]byte{}, sessions: map[string]store.Session{}})
	discord := service.Discord(config.DiscordUsers{ClientID: "12", ClientSecret: config.SecretRef{Env: "DISCORD_SECRET"}})
	discord.url = site.URL + "/discord"

	start := func(account string) (string, *http.Cookie) {
		t.Helper()
		rec := httptest.NewRecorder()
		if err := discord.Start(rec, httptest.NewRequest("GET", "/api/discord/connect", nil), account); err != nil {
			t.Fatal(err)
		}
		return rec.Header().Get("Location"), rec.Result().Cookies()[0]
	}
	finish := func(account, query string, cookie *http.Cookie) (media.DiscordUser, error) {
		request := httptest.NewRequest("GET", "/api/discord/callback?"+query, nil)
		request.AddCookie(cookie)
		return discord.Finish(httptest.NewRecorder(), request, account)
	}
	state := func(location string) string {
		target, _ := url.Parse(location)
		return target.Query().Get("state")
	}

	location, cookie := start("plex:42")
	target, _ := url.Parse(location)
	query := target.Query()
	if target.Path != "/discord/oauth2/authorize" || query.Get("client_id") != "12" || query.Get("scope") != "identify" || query.Get("response_type") != "code" ||
		query.Get("code_challenge_method") != "S256" || query.Get("redirect_uri") != "http://leavarr/api/discord/callback" || strings.Contains(location, fake.Key) {
		t.Errorf("location = %s", location)
	}
	good := "code=discord-code&state=" + state(location)
	user, err := finish("plex:42", good, cookie)
	if want := (media.DiscordUser{ID: "900", Account: "plex:42", Name: "alex_w"}); err != nil || user != want {
		t.Errorf("user = %+v, %v", user, err)
	}
	if got := services.Changes(); !slices.Equal(got, []string{"discord revoke " + fake.DiscordToken}) {
		t.Errorf("changes = %q", got)
	}
	if _, err := finish("plex:42", good, cookie); !errors.Is(err, ErrNotConnected) {
		t.Errorf("used twice: %v", err)
	}

	for name, try := range map[string]struct{ account, query string }{
		"someone else": {"plex:43", "code=discord-code&state=STATE"},
		"other state":  {"plex:42", "code=discord-code&state=x"},
		"no state":     {"plex:42", "code=discord-code"},
		"cancelled":    {"plex:42", "error=access_denied&state=STATE"},
	} {
		location, cookie := start("plex:42")
		if _, err := finish(try.account, strings.Replace(try.query, "STATE", state(location), 1), cookie); !errors.Is(err, ErrNotConnected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	location, cookie = start("plex:42")
	if _, err := finish("plex:42", "code=wrong&state="+state(location), cookie); err == nil || errors.Is(err, ErrNotConnected) || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("wrong code: %v", err)
	}
	t.Setenv("DISCORD_SECRET", "hunter2")
	location, cookie = start("plex:42")
	if _, err := finish("plex:42", "code=discord-code&state="+state(location), cookie); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("wrong secret: %v", err)
	}
}
