// Package signin lets people sign in with SSO, Plex or Jellyfin. Tokens and
// passwords of these services are used once and never stored. A browser that is
// signed in with Plex has its own key, which can get a new token until it signs
// out.
package signin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/store"
)

const (
	// attemptTime is how long someone can take to sign in at another site.
	attemptTime    = 15 * time.Minute
	requestTimeout = 30 * time.Second
	// renewPause is how long nobody is renewed after that failed.
	renewPause = time.Minute
	// renewEvery is how often a media server is asked what someone can still open.
	renewEvery = time.Hour
	// renewGrace is how long someone stays signed in while it can't be asked.
	renewGrace   = 24 * time.Hour
	renewTimeout = 10 * time.Second
	maxResponse  = 4 << 20
	maxForm      = 4 << 10
)

// errDenied means that the account is valid but may not use Leavarr.
var errDenied = errors.New("the account has no access")

// errExpired means that a sign-in took too long or was started elsewhere.
var errExpired = errors.New("the sign-in expired")

// errUnapproved means that Plex sent someone back without approving the sign-in.
// Plex's page does that even if it shows an error.
var errUnapproved = errors.New("plex.tv: the sign-in wasn't approved")

// Store keeps sessions and unfinished sign-ins.
type Store interface {
	ClientID(ctx context.Context) (string, error)
	StartSignIn(ctx context.Context, hash, data []byte, expires time.Time) error
	TakeSignIn(ctx context.Context, hash []byte) ([]byte, bool, error)
	SaveSession(ctx context.Context, hash []byte, session store.Session, expires time.Time) error
	RenewSession(ctx context.Context, hash []byte, user store.User, renew, expires time.Time) error
	Session(ctx context.Context, hash []byte) (store.Session, bool, error)
	DeleteSession(ctx context.Context, hash []byte) (store.Session, bool, error)
}

// Service signs people in.
type Service struct {
	settings config.SignIn
	url      string
	length   rules.Period
	plex     []config.NamedConnection
	jellyfin []config.NamedConnection
	store    Store
	http     *http.Client
	plexTV   string
	failures failures

	mu       sync.Mutex
	provider *oidc.Provider

	renewing sync.Mutex
	// Those are when a service can be asked again after it couldn't be reached.
	plexAfter, jellyfinAfter time.Time
}

// attempt is a sign-in that isn't finished.
type attempt struct {
	Method   string
	PIN      int64  `json:",omitempty"`
	PlexID   string `json:",omitempty"`
	PlexKey  []byte `json:",omitempty"`
	State    string `json:",omitempty"`
	Nonce    string `json:",omitempty"`
	Verifier string `json:",omitempty"`
	// Account is who connects Discord.
	Account string `json:",omitempty"`
}

// Server is a media server that people can sign in to.
type Server struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// Methods has the ways to sign in.
type Methods struct {
	URL      string   `json:"url"`
	SSO      string   `json:"sso"`
	Plex     bool     `json:"plex"`
	Jellyfin []Server `json:"jellyfin"`
}

// New returns a Service. The settings must be valid.
func New(settings config.SignIn, connections []config.NamedConnection, store Store) *Service {
	s := &Service{
		settings: settings,
		url:      strings.TrimRight(settings.URL, "/"),
		store:    store,
		plexTV:   "https://clients.plex.tv",
		http: &http.Client{
			Timeout:       requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	s.length, _ = rules.ParsePeriod(settings.Session)
	for _, name := range settings.Servers {
		for _, connection := range connections {
			switch {
			case connection.FullName() != name:
			case connection.Kind == "plex":
				s.plex = append(s.plex, connection)
			case connection.Kind == "jellyfin":
				s.jellyfin = append(s.jellyfin, connection)
			}
		}
	}
	return s
}

// Methods returns the ways to sign in.
func (s *Service) Methods() Methods {
	methods := Methods{URL: s.url, SSO: s.settings.SSO.Name, Plex: len(s.plex) > 0, Jellyfin: []Server{}}
	for _, server := range s.jellyfin {
		methods.Jellyfin = append(methods.Jellyfin, Server{server.FullName(), media.ServiceName(server.FullName())})
	}
	return methods
}

// Register adds the pages that work without being signed in.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sign-in/sso", s.start(s.startSSO))
	mux.HandleFunc("GET /api/sign-in/sso/callback", s.finish("sso", s.finishSSO))
	if len(s.plex) > 0 {
		mux.HandleFunc("GET /api/sign-in/plex", s.start(s.startPlex))
		mux.HandleFunc("GET /api/sign-in/plex/callback", s.finish("plex", s.finishPlex))
	}
	if len(s.jellyfin) > 0 {
		mux.HandleFunc("POST /api/sign-in/jellyfin", s.signInJellyfin)
	}
	mux.HandleFunc("POST /api/sign-out", s.signOut)
}

// User returns who sent the request. It returns false if they aren't signed in.
func (s *Service) User(w http.ResponseWriter, r *http.Request) (store.User, bool, error) {
	cookie, err := r.Cookie(s.cookieName("session"))
	if err != nil {
		return store.User{}, false, nil
	}
	session, ok, err := s.store.Session(r.Context(), hash(cookie.Value))
	if err == nil && ok && s.outdated(session) {
		slog.Info("signed out, because the settings for SSO have changed", "account", session.Account)
		s.setCookie(w, "session", "", time.Time{})
		_, _, err := s.store.DeleteSession(r.Context(), hash(cookie.Value))
		return store.User{}, false, err
	}
	if err != nil || !ok || !due(session) {
		return session.User, ok, err
	}
	return s.renew(w, r, cookie.Value)
}

func due(session store.Session) bool {
	// Sessions from before 0.1.1 can have a time that is much later, and those of
	// Jellyfin have none.
	if session.RenewAt.IsZero() {
		return ofJellyfin(session)
	}
	return !session.RenewAt.After(time.Now()) || time.Until(session.RenewAt) > renewEvery
}

func ofJellyfin(session store.Session) bool {
	return strings.HasPrefix(session.Account, jellyfinAccount)
}

// unrenewed returns who has a session that can't be renewed now. After a while
// they aren't signed in, but the session stays, so it can work later.
func unrenewed(session store.Session) (store.User, bool, error) {
	if time.Since(session.RenewAt) > renewGrace {
		return store.User{}, false, nil
	}
	return session.User, true, nil
}

// renew signs someone in again without them noticing, with what they can open
// now.
func (s *Service) renew(w http.ResponseWriter, r *http.Request, token string) (store.User, bool, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), renewTimeout)
	defer cancel()
	s.renewing.Lock()
	defer s.renewing.Unlock()
	// Another request can have renewed or ended it by now.
	session, ok, err := s.store.Session(ctx, hash(token))
	if err != nil || !ok || !due(session) {
		return session.User, ok, err
	}
	if now := time.Now(); session.RenewAt.Sub(now) > renewEvery {
		// The grace period starts now, not at the time from before 0.1.1.
		session.RenewAt = now
		if err := s.store.RenewSession(ctx, hash(token), session.User, now, time.Time{}); err != nil {
			return store.User{}, false, err
		}
	}
	ask, after := s.renewPlex, &s.plexAfter
	if ofJellyfin(session) {
		ask, after = s.renewJellyfin, &s.jellyfinAfter
	}
	if time.Now().Before(*after) {
		return unrenewed(session)
	}
	user, err := ask(ctx, session)
	switch {
	case errors.Is(err, errDenied), errors.Is(err, errUnapproved):
		slog.Info("signed out, because the media server didn't renew the sign-in", "account", session.Account, "reason", err)
		s.setCookie(w, "session", "", time.Time{})
		_, _, err := s.store.DeleteSession(ctx, hash(token))
		return store.User{}, false, err
	case err != nil:
		slog.Warn("can't renew a sign-in", "account", session.Account, "error", err)
		*after = time.Now().Add(renewPause)
		return unrenewed(session)
	}
	renew, expires := s.renewTimes()
	if ofJellyfin(session) {
		// That didn't prove who they are, so it doesn't last longer.
		expires = time.Time{}
	}
	if err := s.store.RenewSession(ctx, hash(token), user, renew, expires); err != nil {
		return store.User{}, false, err
	}
	if !expires.IsZero() {
		s.setCookie(w, "session", token, expires)
	}
	return user, true, nil
}

// renewTimes returns when a new session must be renewed and when it is too late
// for that.
func (s *Service) renewTimes() (renew, expires time.Time) {
	now := time.Now()
	renew = now.Add(renewEvery)
	if end := s.length.After(now); end.Before(renew) {
		renew = end
	}
	return renew, s.length.After(renew)
}

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func (s *Service) secure() bool { return strings.HasPrefix(s.url, "https://") }

// cookieName returns the name of a cookie. Browsers only accept the __Host-
// prefix from the exact host and over HTTPS.
func (s *Service) cookieName(name string) string {
	if s.secure() {
		return "__Host-leavarr-" + name
	}
	return "leavarr-" + name
}

// setCookie sets a cookie, or removes it if the value is empty.
func (s *Service) setCookie(w http.ResponseWriter, name, value string, expires time.Time) {
	cookie := &http.Cookie{
		Name: s.cookieName(name), Value: value, Path: "/", Expires: expires,
		Secure: s.secure(), HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
	if value == "" {
		cookie.Expires, cookie.MaxAge = time.Time{}, -1
	}
	http.SetCookie(w, cookie)
}

// start sends the browser to another site to sign in there.
func (s *Service) start(begin func(ctx context.Context) (string, attempt, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		target, started, err := begin(r.Context())
		if err == nil {
			err = s.leave(w, r, target, started)
		}
		if err != nil {
			s.fail(w, r, err)
		}
	}
}

// leave remembers the attempt and sends the browser to the other site.
func (s *Service) leave(w http.ResponseWriter, r *http.Request, target string, started attempt) error {
	data, err := json.Marshal(started)
	if err != nil {
		return err
	}
	token, expires := rand.Text(), time.Now().Add(attemptTime)
	if err := s.store.StartSignIn(r.Context(), hash(token), data, expires); err != nil {
		return err
	}
	s.setCookie(w, "attempt", token, expires)
	redirect(w, r, target)
	return nil
}

func (s *Service) clearAttempt(w http.ResponseWriter) { s.setCookie(w, "attempt", "", time.Time{}) }

// finish handles the browser coming back from another site.
func (s *Service) finish(method string, end func(r *http.Request, started attempt) (store.Session, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.clearAttempt(w)
		started, err := s.take(r, method)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		session, err := end(r, started)
		if err == nil {
			err = s.open(w, r, session)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		redirect(w, r, "/")
	}
}

func (s *Service) take(r *http.Request, method string) (attempt, error) {
	cookie, err := r.Cookie(s.cookieName("attempt"))
	if err != nil {
		return attempt{}, errExpired
	}
	data, ok, err := s.store.TakeSignIn(r.Context(), hash(cookie.Value))
	if err != nil {
		return attempt{}, err
	}
	var started attempt
	if !ok || json.Unmarshal(data, &started) != nil || started.Method != method {
		return attempt{}, errExpired
	}
	return started, nil
}

// open starts a session. An earlier session of the same browser ends.
func (s *Service) open(w http.ResponseWriter, r *http.Request, session store.Session) error {
	if err := s.close(r); err != nil {
		return err
	}
	token, expires := rand.Text(), s.length.After(time.Now())
	switch {
	case session.PlexID != "":
		session.RenewAt, expires = s.renewTimes()
	case ofJellyfin(session):
		session.RenewAt, _ = s.renewTimes()
	}
	if err := s.store.SaveSession(r.Context(), hash(token), session, expires); err != nil {
		return err
	}
	s.setCookie(w, "session", token, expires)
	slog.Info("signed in", "account", session.Account, "admin", session.Admin)
	return nil
}

// close ends the session of the browser, also at Plex.
func (s *Service) close(r *http.Request) error {
	cookie, err := r.Cookie(s.cookieName("session"))
	if err != nil {
		return nil
	}
	session, ok, err := s.store.DeleteSession(r.Context(), hash(cookie.Value))
	if ok && session.PlexID != "" {
		s.endPlex(r.Context(), session)
	}
	return err
}

func (s *Service) signOut(w http.ResponseWriter, r *http.Request) {
	if err := s.close(r); err != nil {
		slog.Error("sign out failed", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	s.setCookie(w, "session", "", time.Time{})
	w.WriteHeader(http.StatusNoContent)
}

func redirect(w http.ResponseWriter, r *http.Request, target string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// reason returns the word that the sign-in page explains.
func reason(err error) string {
	switch {
	case errors.Is(err, errDenied):
		return "denied"
	case errors.Is(err, errExpired):
		return "expired"
	case errors.Is(err, errUnapproved):
		slog.Warn("sign-in failed", "error", err)
		return "unapproved"
	}
	slog.Error("sign-in failed", "error", err)
	return "failed"
}

func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	redirect(w, r, "/?sign-in="+reason(err))
}

// call sends a request and decodes the JSON response into out, unless that is
// nil. Errors have neither the headers nor the body, since these have secrets.
func (s *Service) call(ctx context.Context, method, target string, header http.Header, body, out any) error {
	var content io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		content = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, content)
	if err != nil {
		return err
	}
	request.Header = header.Clone()
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := s.http.Do(request)
	if err != nil {
		if urlError, ok := errors.AsType[*url.Error](err); ok {
			err = urlError.Err
		}
		return fmt.Errorf("%s: can't connect: %w", request.URL.Host, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return statusError{request.Method + " " + request.URL.Host + request.URL.Path, response.StatusCode}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxResponse)).Decode(out); err != nil {
		return fmt.Errorf("%s: unexpected response", request.URL.Host)
	}
	return nil
}

type statusError struct {
	request string
	code    int
}

func (e statusError) Error() string { return fmt.Sprintf("%s: HTTP %d", e.request, e.code) }
