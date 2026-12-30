package signin

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/oauth2"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/store"
)

// memory is a Store without a database.
type memory struct {
	mu       sync.Mutex
	attempts map[string][]byte
	sessions map[string]store.Session
}

func (m *memory) ClientID(context.Context) (string, error) { return "client-1", nil }

func (m *memory) StartSignIn(_ context.Context, hash, data []byte, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.attempts[string(hash)] = data
	return nil
}

func (m *memory) TakeSignIn(_ context.Context, hash []byte) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, ok := m.attempts[string(hash)]
	delete(m.attempts, string(hash))
	return data, ok, nil
}

func (m *memory) SaveSession(_ context.Context, hash []byte, session store.Session, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[string(hash)] = session
	return nil
}

func (m *memory) RenewSession(_ context.Context, hash []byte, user store.User, renew, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[string(hash)]
	session.User, session.RenewAt = user, renew
	m.sessions[string(hash)] = session
	return nil
}

// expire makes every session due for renewal.
func (m *memory) expire() { m.renewAt(-time.Second) }

func (m *memory) renewAt(after time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for hash, session := range m.sessions {
		session.RenewAt = time.Now().Add(after)
		m.sessions[hash] = session
	}
}

func (m *memory) Session(_ context.Context, hash []byte) (store.Session, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[string(hash)]
	return session, ok, nil
}

func (m *memory) DeleteSession(_ context.Context, hash []byte) (store.Session, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[string(hash)]
	delete(m.sessions, string(hash))
	return session, ok, nil
}

// world has Leavarr and stand-ins for every service it signs in with.
type world struct {
	t       *testing.T
	service *Service
	store   *memory
	url     string
	browser *http.Client
	log     *bytes.Buffer

	// What the SSO provider says.
	claims, userInfo map[string]any
	challenge, nonce string
	// What plex.tv says.
	plexKeys  []jose.JSONWebKey
	plexIDs   []string
	pinToken  string
	resources string
	account   int
	// renewStatus is how plex.tv answers when a sign-in is renewed.
	renewStatus, renewals int
	// accountStatus and resourcesStatus are its answers to a renewed token, or 0.
	accountStatus, resourcesStatus int
	// sectionsStatus is how the Plex server answers when asked for libraries.
	sectionsStatus int
	// policy is what Jellyfin says about the user.
	policy map[string]any
	// userStatus is the answer about the user later on, and asked counts those.
	userStatus, asked int
	// keyAccount is the account that the server's API key belongs to.
	keyAccount int
	// ended has the sessions that Leavarr ended at the services.
	ended []string
}

const (
	secretToken  = "hunter2"
	renewedToken = "hunter2-renewed"
	serverKey    = "hunter2-server"
	sharedToken  = "hunter2-shared"
)

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, store: &memory{attempts: map[string][]byte{}, sessions: map[string]store.Session{}}, log: &bytes.Buffer{}, account: 42, renewStatus: http.StatusOK, sectionsStatus: http.StatusOK}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(w.log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	provider := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "k", Algorithm: oidc.RS256}}}
	var issuer string
	answer := func(rw http.ResponseWriter, value any) {
		rw.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(rw).Encode(value)
	}
	sso := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			answer(rw, map[string]any{
				"issuer": issuer, "jwks_uri": issuer + "/keys", "authorization_endpoint": issuer + "/authorize",
				"token_endpoint": issuer + "/get-token", "userinfo_endpoint": issuer + "/me",
				"id_token_signing_alg_values_supported": []string{"RS256"}, "scopes_supported": []string{"openid", "groups"},
			})
		case "/get-token":
			_, secret, _ := r.BasicAuth()
			if r.FormValue("code") != "good" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != w.challenge || secret != secretToken {
				rw.WriteHeader(http.StatusBadRequest)
				answer(rw, map[string]string{"error": "invalid_grant", "error_description": secretToken})
				return
			}
			claims := map[string]any{"iss": issuer, "aud": "leavarr", "sub": "s1", "nonce": w.nonce, "exp": time.Now().Add(time.Hour).Unix()}
			for name, value := range w.claims {
				claims[name] = value
			}
			text, _ := json.Marshal(claims)
			answer(rw, map[string]any{"access_token": secretToken, "token_type": "Bearer", "id_token": oidctest.SignIDToken(key, "k", oidc.RS256, string(text))})
		case "/me":
			answer(rw, w.userInfo)
		default:
			provider.ServeHTTP(rw, r)
		}
	}))
	t.Cleanup(sso.Close)
	issuer = sso.URL
	provider.SetIssuer(issuer)

	media := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Plex-Token")
		switch r.Method + " " + r.URL.Path {
		case "POST /plextv/api/v2/pins":
			var body struct {
				JWK    jose.JSONWebKey
				Strong bool
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !body.JWK.IsPublic() || !body.Strong || slices.Contains(append(w.plexIDs, ""), r.Header.Get("X-Plex-Client-Identifier")) {
				rw.WriteHeader(http.StatusBadRequest)
				return
			}
			w.plexKeys = append(w.plexKeys, body.JWK)
			w.plexIDs = append(w.plexIDs, r.Header.Get("X-Plex-Client-Identifier"))
			rw.WriteHeader(http.StatusCreated)
			answer(rw, map[string]any{"id": 77, "code": "pin code"})
		case "GET /plextv/api/v2/auth/nonce":
			answer(rw, map[string]string{"nonce": "n1"})
		case "GET /plextv/api/v2/pins/77":
			if !w.proves(r.FormValue("deviceJWT")) {
				rw.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			answer(rw, map[string]any{"id": 77, "authToken": w.pinToken})
		case "POST /plextv/api/v2/auth/token":
			w.renewals++
			var body struct{ JWT string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !w.proves(body.JWT) {
				rw.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			rw.WriteHeader(w.renewStatus)
			answer(rw, map[string]string{"auth_token": renewedToken})
		case "GET /plextv/api/v2/user":
			id := w.account
			if token == serverKey {
				id = w.keyAccount
			} else if token == renewedToken && w.accountStatus != 0 {
				rw.WriteHeader(w.accountStatus)
				return
			}
			answer(rw, map[string]any{"id": id, "title": "Alex", "username": "alex"})
		case "GET /plextv/api/v2/resources":
			if token == renewedToken && w.resourcesStatus != 0 {
				rw.WriteHeader(w.resourcesStatus)
				return
			}
			_, _ = io.WriteString(rw, w.resources)
		case "DELETE /plextv/api/v2/users/signout":
			w.ended = append(w.ended, "plex "+token)
			rw.WriteHeader(http.StatusNoContent)
		case "GET /plex/identity":
			_, _ = io.WriteString(rw, `{"MediaContainer":{"machineIdentifier":"my-server"}}`)
		case "GET /plex/library/sections":
			if token != sharedToken || w.sectionsStatus != http.StatusOK {
				rw.WriteHeader(cmp.Or(w.sectionsStatus, http.StatusUnauthorized))
				return
			}
			_, _ = io.WriteString(rw, `{"MediaContainer":{"Directory":[{"key":"1","title":"Movies"},{"key":"7","title":"Films"}]}}`)
		case "POST /jellyfin/Users/AuthenticateByName":
			var form struct{ Username, Pw string }
			_ = json.NewDecoder(r.Body).Decode(&form)
			if form.Pw != secretToken || !strings.Contains(r.Header.Get("Authorization"), `DeviceId="client-1"`) {
				rw.WriteHeader(http.StatusUnauthorized)
				return
			}
			answer(rw, map[string]any{"AccessToken": "jf", "User": map[string]any{"Id": "AAAA-1", "Name": "Sam", "Policy": w.policy}})
		case "GET /jellyfin/Users/aaaa1":
			w.asked++
			if r.Header.Get("Authorization") != `MediaBrowser Token="`+serverKey+`"` {
				rw.WriteHeader(http.StatusUnauthorized)
				return
			}
			if w.userStatus != 0 {
				rw.WriteHeader(w.userStatus)
				return
			}
			answer(rw, map[string]any{"Id": "AAAA-1", "Name": "Sam", "Policy": w.policy})
		case "POST /jellyfin/Sessions/Logout":
			if strings.HasSuffix(r.Header.Get("Authorization"), `, Token="jf"`) {
				w.ended = append(w.ended, "jellyfin")
			}
			rw.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(media.Close)

	mux := http.NewServeMux()
	app := httptest.NewServer(mux)
	t.Cleanup(app.Close)
	t.Setenv("SSO_SECRET", secretToken)
	t.Setenv("PLEX_KEY", serverKey)
	w.url = app.URL
	w.service = New(config.SignIn{
		URL: app.URL + "/", Session: "30d", Servers: []string{"plex/main", "jellyfin/main"},
		SSO: config.SSO{Name: "SSO", Issuer: issuer, ClientID: "leavarr", ClientSecret: config.SecretRef{Env: "SSO_SECRET"}, GroupsClaim: "groups", AdminGroup: "admins"},
	}, []config.NamedConnection{
		{Kind: "plex", Connection: config.Connection{Name: "main", URL: media.URL + "/plex", APIKey: config.SecretRef{Env: "PLEX_KEY"}}},
		{Kind: "plex", Connection: config.Connection{Name: "other", URL: media.URL + "/other"}},
		{Kind: "jellyfin", Connection: config.Connection{Name: "main", URL: media.URL + "/jellyfin/", APIKey: config.SecretRef{Env: "PLEX_KEY"}}},
	}, w.store)
	w.service.plexTV = media.URL + "/plextv"
	w.service.Register(mux)
	mux.HandleFunc("GET /who", func(rw http.ResponseWriter, r *http.Request) {
		user, ok, _ := w.service.User(rw, r)
		_, _ = fmt.Fprintf(rw, "%s %s %t %t", user.Account, user.Name, user.Admin, ok)
	})
	jar, _ := cookiejar.New(nil)
	w.browser = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return w
}

// proves reports whether the text was signed with the newest key.
func (w *world) proves(text string) bool {
	key := w.plexKeys[len(w.plexKeys)-1]
	var claims struct {
		Nonce string `json:"nonce"`
		Aud   string `json:"aud"`
		Iss   string `json:"iss"`
	}
	proof, err := jwt.ParseSigned(text, []jose.SignatureAlgorithm{jose.EdDSA})
	return err == nil && proof.Headers[0].KeyID == key.KeyID && proof.Claims(key, &claims) == nil &&
		claims.Nonce == "n1" && claims.Aud == "plex.tv" && claims.Iss == w.plexIDs[len(w.plexIDs)-1]
}

func (w *world) get(path string) (location, body string) {
	w.t.Helper()
	response, err := w.browser.Get(w.url + path)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	data, _ := io.ReadAll(response.Body)
	return response.Header.Get("Location"), string(data)
}

func (w *world) expect(want string) {
	w.t.Helper()
	if _, got := w.get("/who"); got != want {
		w.t.Errorf("signed in as %q, want %q; log: %s", got, want, w.log)
	}
	if strings.Contains(w.log.String(), secretToken) {
		w.t.Errorf("the log has a secret: %s", w.log)
	}
}

const nobody = "  false false"

// startSSO goes to the provider and returns the state.
func (w *world) startSSO() string {
	w.t.Helper()
	location, _ := w.get("/api/sign-in/sso")
	target, err := url.Parse(location)
	query := target.Query()
	if err != nil || query.Get("redirect_uri") != w.url+"/api/sign-in/sso/callback" || query.Get("scope") != "openid profile groups" || query.Get("code_challenge_method") != "S256" {
		w.t.Fatalf("sent to %q", location)
	}
	w.challenge, w.nonce = query.Get("code_challenge"), query.Get("nonce")
	return query.Get("state")
}

func TestSSO(t *testing.T) {
	for name, tt := range map[string]struct {
		claims, userInfo map[string]any
		query            string
		location         string
	}{
		"admin":                {claims: map[string]any{"groups": []string{"x", "admins"}}, location: "/"},
		"single group":         {claims: map[string]any{"groups": "admins"}, location: "/"},
		"groups in user info":  {userInfo: map[string]any{"sub": "s1", "groups": []string{"admins"}}, location: "/"},
		"other person's info":  {userInfo: map[string]any{"sub": "s2", "groups": []string{"admins"}}, location: "/?sign-in=failed"},
		"not in the group":     {claims: map[string]any{"groups": []string{"admins2"}}, location: "/?sign-in=denied"},
		"no groups":            {userInfo: map[string]any{"sub": "s1"}, location: "/?sign-in=denied"},
		"for another app":      {claims: map[string]any{"groups": "admins", "aud": "other"}, location: "/?sign-in=failed"},
		"old token":            {claims: map[string]any{"groups": "admins", "exp": 1}, location: "/?sign-in=failed"},
		"token of another try": {claims: map[string]any{"groups": "admins", "nonce": "x"}, location: "/?sign-in=expired"},
		"wrong code":           {claims: map[string]any{"groups": "admins"}, query: "code=bad", location: "/?sign-in=failed"},
		"cancelled":            {query: "error=access_denied", location: "/?sign-in=denied"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.claims, w.userInfo = map[string]any{"name": "Alex"}, tt.userInfo
			for claim, value := range tt.claims {
				w.claims[claim] = value
			}
			query := tt.query
			if query == "" {
				query = "code=good"
			}
			callback := "/api/sign-in/sso/callback?state=" + w.startSSO() + "&" + query
			if location, _ := w.get(callback); location != tt.location {
				t.Errorf("sent to %q, want %q; log: %s", location, tt.location, w.log)
			}
			if tt.location != "/" {
				w.expect(nobody)
				return
			}
			w.expect("sso:s1 Alex true true")
			if location, _ := w.get(callback); location != "/?sign-in=expired" {
				t.Errorf("the same answer worked twice: %q", location)
			}
		})
	}

	w := newWorld(t)
	w.claims = map[string]any{"groups": "admins"}
	w.startSSO()
	if location, _ := w.get("/api/sign-in/sso/callback?code=good&state=other"); location != "/?sign-in=expired" {
		t.Errorf("another state: %q", location)
	}
	state := w.startSSO()
	w.browser.Jar, _ = cookiejar.New(nil)
	if location, _ := w.get("/api/sign-in/sso/callback?code=good&state=" + state); location != "/?sign-in=expired" {
		t.Errorf("another browser: %q", location)
	}
	w.startSSO()
	w.pinToken, w.resources = secretToken, `[{"clientIdentifier":"my-server","accessToken":"hunter2-shared"}]`
	if location, _ := w.get("/api/sign-in/plex/callback"); location != "/?sign-in=expired" {
		t.Errorf("another way to sign in: %q", location)
	}
	w.expect(nobody)
}

// Whoever isn't in the admin group of the new settings must not stay an admin.
func TestSSOSettingsChange(t *testing.T) {
	w := newWorld(t)
	w.claims = map[string]any{"name": "Alex", "groups": "admins"}
	if location, _ := w.get("/api/sign-in/sso/callback?code=good&state=" + w.startSSO()); location != "/" {
		t.Fatalf("sent to %q; log: %s", location, w.log)
	}
	w.expect("sso:s1 Alex true true")
	w.service.settings.SSO.AdminGroup = "owners"
	w.expect(nobody)
	if len(w.store.sessions) != 0 {
		t.Error("the session is still there")
	}
}

func TestPlex(t *testing.T) {
	w := newWorld(t)
	w.pinToken, w.resources = secretToken, `[{"clientIdentifier":"player"},{"clientIdentifier":"my-server","accessToken":"hunter2-shared"}]`
	location, _ := w.get("/api/sign-in/plex")
	_, fragment, _ := strings.Cut(location, "https://app.plex.tv/auth#?")
	query, _ := url.ParseQuery(fragment)
	if query.Get("clientID") != w.plexIDs[0] || query.Get("code") != "pin code" || query.Get("forwardUrl") != w.url+"/api/sign-in/plex/callback" {
		t.Fatalf("sent to %q", location)
	}
	if location, _ := w.get("/api/sign-in/plex/callback"); location != "/" {
		t.Errorf("sent to %q; log: %s", location, w.log)
	}
	w.expect("plex:42 Alex false true")
	if len(w.ended) != 0 {
		t.Errorf("ended = %q", w.ended)
	}
	w.get("/api/sign-in/plex")
	if len(w.plexKeys) != 2 || w.plexKeys[0].KeyID == w.plexKeys[1].KeyID || w.plexIDs[0] == w.plexIDs[1] {
		t.Error("two sign-ins used the same key or ID")
	}
	w.pinToken = ""
	if location, _ := w.get("/api/sign-in/plex/callback"); location != "/?sign-in=unapproved" || !strings.Contains(w.log.String(), "the sign-in wasn't approved") {
		t.Errorf("without approval: sent to %q; log: %s", location, w.log)
	}
	for hash := range w.store.sessions {
		for _, cookie := range w.browser.Jar.Cookies(mustParse(t, w.url)) {
			if hash == cookie.Value {
				t.Error("the session is stored as it is in the cookie")
			}
		}
	}

	w = newWorld(t)
	w.pinToken, w.resources = secretToken, `[{"clientIdentifier":"someone-elses-server"}]`
	w.get("/api/sign-in/plex")
	if location, _ := w.get("/api/sign-in/plex/callback"); location != "/?sign-in=denied" || len(w.ended) != 1 {
		t.Errorf("without access: %q, ended %q", location, w.ended)
	}
	w.expect(nobody)
}

func TestPlexRenewal(t *testing.T) {
	const owned = `[{"clientIdentifier":"my-server","accessToken":"hunter2-shared","owned":true}]`
	start := func(t *testing.T) *world {
		t.Helper()
		w := newWorld(t)
		w.pinToken, w.resources, w.keyAccount = secretToken, owned, 42
		w.get("/api/sign-in/plex")
		w.get("/api/sign-in/plex/callback")
		w.expect("plex:42 Alex true true")
		if w.renewals != 0 {
			t.Error("a new session was renewed")
		}
		w.store.expire()
		return w
	}

	t.Run("renewed once", func(t *testing.T) {
		w := start(t)
		w.expect("plex:42 Alex true true")
		w.expect("plex:42 Alex true true")
		if w.renewals != 1 || len(w.plexIDs) != 1 || len(w.ended) != 0 {
			t.Errorf("%d renewals, %d IDs, ended %q", w.renewals, len(w.plexIDs), w.ended)
		}
	})
	t.Run("every hour", func(t *testing.T) {
		w := start(t)
		w.expect("plex:42 Alex true true")
		for _, session := range w.store.sessions {
			if left := time.Until(session.RenewAt); left > time.Hour || left < 59*time.Minute {
				t.Errorf("renewed again after %s", left)
			}
		}
		// An older version set it once per session.
		w.store.renewAt(20 * 24 * time.Hour)
		w.expect("plex:42 Alex true true")
		if w.renewals != 2 {
			t.Errorf("%d renewals", w.renewals)
		}
	})
	t.Run("not the owner anymore", func(t *testing.T) {
		w := start(t)
		w.resources = `[{"clientIdentifier":"my-server","accessToken":"hunter2-shared"}]`
		w.expect("plex:42 Alex false true")
	})
	for name, change := range map[string]func(w *world){
		"no access anymore": func(w *world) { w.resources = "[]" },
		"another account":   func(w *world) { w.account, w.keyAccount = 43, 43 },
		"refused":           func(w *world) { w.renewStatus = http.StatusUnauthorized },
		"account refused":   func(w *world) { w.accountStatus = http.StatusUnauthorized },
		"servers refused":   func(w *world) { w.resourcesStatus = http.StatusForbidden },
		"not the owner, and the libraries are unknown": func(w *world) {
			w.resources, w.sectionsStatus = `[{"clientIdentifier":"my-server","accessToken":"hunter2-shared"}]`, http.StatusBadGateway
		},
		"key of someone else, and the libraries are unknown": func(w *world) { w.keyAccount, w.sectionsStatus = 7, http.StatusBadGateway },
	} {
		t.Run(name, func(t *testing.T) {
			w := start(t)
			change(w)
			w.expect(nobody)
			if len(w.store.sessions) != 0 {
				t.Error("the session is still there")
			}
		})
	}
	t.Run("Plex is down", func(t *testing.T) {
		w := start(t)
		w.renewStatus = http.StatusBadGateway
		w.expect("plex:42 Alex true true")
		w.expect("plex:42 Alex true true")
		if w.renewals != 1 {
			t.Errorf("asked Plex %d times in a row", w.renewals)
		}
		w.store.renewAt(-25 * time.Hour)
		w.expect(nobody)
		w.service.plexAfter = time.Time{}
		w.expect(nobody)
		w.renewStatus, w.service.plexAfter = http.StatusOK, time.Time{}
		w.expect("plex:42 Alex true true")
	})
	t.Run("Plex is down, and the session is from before 0.1.1", func(t *testing.T) {
		w := start(t)
		w.accountStatus = http.StatusBadGateway
		w.store.renewAt(20 * 24 * time.Hour)
		w.expect("plex:42 Alex true true")
		for _, session := range w.store.sessions {
			if since := time.Since(session.RenewAt); since < 0 || since > time.Minute {
				t.Errorf("the grace period started %s ago", since)
			}
		}
	})
	t.Run("signed out", func(t *testing.T) {
		w := start(t)
		response, err := w.browser.Post(w.url+"/api/sign-out", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if len(w.ended) != 1 || w.ended[0] != "plex "+renewedToken || len(w.store.sessions) != 0 {
			t.Errorf("ended %q, %d sessions", w.ended, len(w.store.sessions))
		}
		w.expect(nobody)
	})
}

// libraries returns what the only session can open.
func (w *world) libraries() string {
	for _, session := range w.store.sessions {
		return strings.Join(session.Libraries, " ")
	}
	return "no session"
}

func TestPlexLibraries(t *testing.T) {
	const both = "plex/main/1 plex/main/7"
	w := newWorld(t)
	w.pinToken, w.resources = secretToken, `[{"clientIdentifier":"my-server"},{"clientIdentifier":"my-server","accessToken":"hunter2-shared"}]`
	w.get("/api/sign-in/plex")
	w.get("/api/sign-in/plex/callback")
	w.expect("plex:42 Alex false true")
	if got := w.libraries(); got != both {
		t.Errorf("libraries = %q", got)
	}
	w.store.expire()
	w.sectionsStatus = http.StatusBadGateway
	w.expect("plex:42 Alex false true")
	if got := w.libraries(); got != both {
		t.Errorf("while the server is down: %q", got)
	}
	w.sectionsStatus, w.service.plexAfter = http.StatusOK, time.Time{}
	w.expect("plex:42 Alex false true")

	// Anyone can register a device with the ID of the server.
	w = newWorld(t)
	w.pinToken, w.resources = secretToken, `[{"clientIdentifier":"my-server","accessToken":"made up"}]`
	w.sectionsStatus = http.StatusUnauthorized
	w.get("/api/sign-in/plex")
	if location, _ := w.get("/api/sign-in/plex/callback"); location != "/?sign-in=denied" {
		t.Errorf("a device that pretends to be the server: %q", location)
	}
	w.expect(nobody)
}

func TestJellyfinLibraries(t *testing.T) {
	for want, policy := range map[string]map[string]any{
		"":                   nil,
		"jellyfin/main/*":    {"EnableAllFolders": true, "EnabledFolders": []string{}},
		"jellyfin/main/aabb": {"EnabledFolders": []string{"AA-BB", "CC-DD"}, "BlockedMediaFolders": []string{"ccdd"}, "EnableAllFolders": true},
		"jellyfin/main/ccdd": {"EnabledFolders": []string{"CC-DD"}},
	} {
		w := newWorld(t)
		w.policy = policy
		response, err := w.browser.Post(w.url+"/api/sign-in/jellyfin", "application/json", strings.NewReader(`{"server":"jellyfin/main","username":"sam","password":"`+secretToken+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if got := w.libraries(); got != want {
			t.Errorf("libraries = %q, want %q", got, want)
		}
	}
}

func TestJellyfinRenewal(t *testing.T) {
	const sam = "jellyfin:aaaa1 Sam false true"
	start := func(t *testing.T) *world {
		t.Helper()
		w := newWorld(t)
		w.policy = map[string]any{"EnabledFolders": []string{"AA-BB", "CC-DD"}}
		response, err := w.browser.Post(w.url+"/api/sign-in/jellyfin", "application/json", strings.NewReader(`{"server":"jellyfin/main","username":"sam","password":"`+secretToken+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		w.expect(sam)
		if w.asked != 0 {
			t.Error("a new session was checked again")
		}
		w.store.expire()
		return w
	}

	t.Run("less access", func(t *testing.T) {
		w := start(t)
		w.policy = map[string]any{"EnabledFolders": []string{"CC-DD"}}
		w.expect(sam)
		w.expect(sam)
		if got := w.libraries(); got != "jellyfin/main/ccdd" || w.asked != 1 {
			t.Errorf("libraries = %q, asked %d times", got, w.asked)
		}
	})
	t.Run("no libraries, then some", func(t *testing.T) {
		w := start(t)
		w.policy = nil
		w.expect(sam)
		if got := w.libraries(); got != "" {
			t.Errorf("libraries = %q", got)
		}
		w.store.expire()
		w.policy = map[string]any{"EnableAllFolders": true}
		w.expect(sam)
		if got := w.libraries(); got != "jellyfin/main/*" {
			t.Errorf("libraries = %q", got)
		}
	})
	t.Run("from an older version", func(t *testing.T) {
		w := start(t)
		for hash, session := range w.store.sessions {
			session.RenewAt = time.Time{}
			w.store.sessions[hash] = session
		}
		w.expect(sam)
		if w.asked != 1 {
			t.Errorf("asked %d times", w.asked)
		}
	})
	for name, change := range map[string]func(w *world){
		"disabled":                func(w *world) { w.policy["IsDisabled"] = true },
		"deleted":                 func(w *world) { w.userStatus = http.StatusNotFound },
		"server not used anymore": func(w *world) { w.service.jellyfin = nil },
	} {
		t.Run(name, func(t *testing.T) {
			w := start(t)
			change(w)
			w.expect(nobody)
			if len(w.store.sessions) != 0 {
				t.Error("the session is still there")
			}
		})
	}
	for name, status := range map[string]int{"down": http.StatusBadGateway, "wrong key": http.StatusUnauthorized} {
		t.Run(name, func(t *testing.T) {
			w := start(t)
			w.userStatus = status
			w.expect(sam)
			w.expect(sam)
			if w.asked != 1 {
				t.Errorf("asked %d times in a row", w.asked)
			}
			w.store.renewAt(-25 * time.Hour)
			w.expect(nobody)
			w.userStatus, w.service.jellyfinAfter = 0, time.Time{}
			w.expect(sam)
		})
	}
}

func TestPlexOwner(t *testing.T) {
	const owned, shared = `[{"clientIdentifier":"my-server","accessToken":"hunter2-shared","owned":true}]`, `[{"clientIdentifier":"my-server","accessToken":"hunter2-shared","owned":false}]`
	for name, test := range map[string]struct {
		resources  string
		keyAccount int
		want       string
	}{
		"owner":                    {owned, 42, "plex:42 Alex true true"},
		"pretends to own it":       {owned, 7, "plex:42 Alex false true"},
		"key of a shared user":     {shared, 42, "plex:42 Alex false true"},
		"key without an account":   {owned, 0, "plex:42 Alex false true"},
		"owner of something else":  {`[{"clientIdentifier":"player","owned":true},{"clientIdentifier":"my-server","accessToken":"hunter2-shared"}]`, 42, "plex:42 Alex false true"},
		"only owns something else": {`[{"clientIdentifier":"player","owned":true}]`, 42, nobody},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.pinToken, w.resources, w.keyAccount = secretToken, test.resources, test.keyAccount
			w.get("/api/sign-in/plex")
			w.get("/api/sign-in/plex/callback")
			w.expect(test.want)
		})
	}
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestJellyfin(t *testing.T) {
	w := newWorld(t)
	send := func(server, username, password string) (int, string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"server": server, "username": username, "password": password})
		response, err := w.browser.Post(w.url+"/api/sign-in/jellyfin", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		text, _ := io.ReadAll(response.Body)
		return response.StatusCode, strings.TrimSpace(string(text))
	}
	if code, _ := send("plex/main", "sam", secretToken); code != http.StatusBadRequest {
		t.Errorf("another server: %d", code)
	}
	for i := range maxFailures {
		if code, text := send("jellyfin/main", "sam", "wrong"); code != http.StatusForbidden || text != "password" {
			t.Errorf("wrong password %d: %d %q", i, code, text)
		}
	}
	if code, text := send("jellyfin/main", "SAM", secretToken); code != http.StatusTooManyRequests || text != "limited" {
		t.Errorf("after many wrong passwords: %d %q", code, text)
	}
	w.expect(nobody)
	if code, text := send("jellyfin/main", "other", secretToken); code != http.StatusNoContent {
		t.Errorf("right password: %d %q", code, text)
	}
	w.expect("jellyfin:aaaa1 Sam false true")
	if len(w.ended) != 1 {
		t.Errorf("ended = %q", w.ended)
	}

	response, err := w.browser.Post(w.url+"/api/sign-out", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if len(w.store.sessions) != 0 {
		t.Error("signing out left the session")
	}
	w.expect(nobody)
}

func TestCookies(t *testing.T) {
	for address, want := range map[string]string{
		"https://leavarr.example": "__Host-leavarr-session=x; Path=/; HttpOnly; Secure; SameSite=Lax",
		"http://127.0.0.1:8080":   "leavarr-session=x; Path=/; HttpOnly; SameSite=Lax",
	} {
		rec := httptest.NewRecorder()
		New(config.SignIn{URL: address}, nil, nil).setCookie(rec, "session", "x", time.Time{})
		if got := rec.Header().Get("Set-Cookie"); got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
}
