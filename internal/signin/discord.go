package signin

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
)

// ErrNotConnected means that someone didn't finish connecting Discord.
var ErrNotConnected = errors.New("connecting Discord wasn't finished")

// Discord finds out which Discord account someone has. Its token is used once
// and never stored.
type Discord struct {
	service  *Service
	settings config.DiscordUsers
	url      string
	http     *http.Client
}

// agent adds the User-Agent that Discord requires.
type agent struct{ http.RoundTripper }

func (a agent) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", config.DiscordAgent)
	return a.RoundTripper.RoundTrip(r)
}

// Discord returns what connects Discord accounts of people who are signed in.
func (s *Service) Discord(settings config.DiscordUsers) *Discord {
	client := *s.http
	client.Transport = agent{http.DefaultTransport}
	return &Discord{s, settings, config.DiscordURL, &client}
}

func (d *Discord) client() (*oauth2.Config, error) {
	secret, err := d.settings.ClientSecret.Read()
	if err != nil {
		return nil, fmt.Errorf("discord: %w", err)
	}
	return &oauth2.Config{
		ClientID: d.settings.ClientID, ClientSecret: secret,
		Endpoint:    oauth2.Endpoint{AuthURL: d.url + "/oauth2/authorize", TokenURL: d.url + "/api/oauth2/token", AuthStyle: oauth2.AuthStyleInHeader},
		RedirectURL: d.service.url + "/api/discord/callback", Scopes: []string{"identify"},
	}, nil
}

// Start sends someone who is signed in with the account to Discord.
func (d *Discord) Start(w http.ResponseWriter, r *http.Request, account string) error {
	client, err := d.client()
	if err != nil {
		return err
	}
	started := attempt{Method: "discord", Account: account, State: rand.Text(), Verifier: oauth2.GenerateVerifier()}
	return d.service.leave(w, r, client.AuthCodeURL(started.State, oauth2.S256ChallengeOption(started.Verifier)), started)
}

// Finish returns the Discord account of someone who comes back from Discord. It
// returns ErrNotConnected if they changed their mind or took too long.
func (d *Discord) Finish(w http.ResponseWriter, r *http.Request, account string) (media.DiscordUser, error) {
	d.service.clearAttempt(w)
	started, err := d.service.take(r, "discord")
	if errors.Is(err, errExpired) {
		return media.DiscordUser{}, ErrNotConnected
	}
	if err != nil {
		return media.DiscordUser{}, err
	}
	query := r.URL.Query()
	if started.Account != account || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(started.State)) != 1 {
		return media.DiscordUser{}, ErrNotConnected
	}
	switch problem := query.Get("error"); problem {
	case "":
	case "access_denied":
		return media.DiscordUser{}, ErrNotConnected
	default:
		return media.DiscordUser{}, fmt.Errorf("discord: it answered with the error %q", problem)
	}

	client, err := d.client()
	if err != nil {
		return media.DiscordUser{}, err
	}
	token, err := client.Exchange(context.WithValue(r.Context(), oauth2.HTTPClient, d.http), query.Get("code"), oauth2.VerifierOption(started.Verifier))
	if err != nil {
		// The text of this error can contain the whole response.
		if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
			return media.DiscordUser{}, fmt.Errorf("discord: it refused the code: %q", cmp.Or(refused.ErrorCode, "unknown error"))
		}
		return media.DiscordUser{}, fmt.Errorf("discord: %w", err)
	}
	defer d.revoke(context.WithoutCancel(r.Context()), client, token.AccessToken)
	var user struct{ ID, Username string }
	if err := d.service.call(r.Context(), http.MethodGet, d.url+"/api/v10/users/@me", http.Header{
		"Authorization": {"Bearer " + token.AccessToken}, "User-Agent": {config.DiscordAgent},
	}, nil, &user); err != nil {
		return media.DiscordUser{}, err
	}
	if user.ID == "" {
		return media.DiscordUser{}, errors.New("discord: it didn't say who this is")
	}
	return media.DiscordUser{ID: user.ID, Account: account, Name: cmp.Or(user.Username, user.ID)}, nil
}

// revoke ends a token that isn't needed any more.
func (d *Discord) revoke(ctx context.Context, client *oauth2.Config, token string) {
	form := url.Values{"token": {token}, "token_type_hint": {"access_token"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url+"/api/oauth2/token/revoke", strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetBasicAuth(client.ClientID, client.ClientSecret)
	response, err := d.http.Do(request)
	if err != nil {
		slog.Warn("can't end the Discord token", "error", err)
		return
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		slog.Warn("can't end the Discord token", "status", response.StatusCode)
	}
}
