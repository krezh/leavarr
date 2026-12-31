// Package server serves Leavarr's web interface.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/signin"
	"github.com/krezh/leavarr/internal/store"
)

const contentSecurityPolicy = "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; object-src 'none'"

// Options is what the server needs to run.
type Options struct {
	// Assets is the built frontend, which must contain an index.html.
	Assets fs.FS
	// Connections has the full names of the configured connections.
	Connections []string
	// Rules are the rules of the config file.
	Rules []rules.Rule
	// DrawsTimeLeft is true if the config says how to show it on posters.
	DrawsTimeLeft bool
	// Durations has the lengths of time that a title can be protected for.
	Durations []string
	// State returns the last result of loading the connections.
	State func() services.State
	// Refresh starts loading the connections again, after a load that is
	// already running.
	Refresh func()
	// SignIn is nil if sign-in is off.
	SignIn *signin.Service
	// Poster returns the poster with an ID, and whether that stays the same.
	Poster func(ctx context.Context, id string) (image store.Image, final bool, err error)
	People People
	Access Access
	// Removals is nil if Leavarr may not remove anything.
	Removals Removals
	// Inbox is nil if the config shows no notifications in Leavarr.
	Inbox Inbox
	// Discord and DiscordSignIn are nil if nobody can connect Discord.
	Discord       Discord
	DiscordSignIn *signin.Discord
	Keys          Keys
}

// Inbox keeps the notifications that people see in Leavarr.
type Inbox interface {
	Inbox(ctx context.Context, accounts []string, admin bool) ([]media.InboxItem, error)
	SeeInbox(ctx context.Context, account string, id int64) error
}

// Removals removes titles when their grace period is over.
type Removals interface {
	Status(ctx context.Context) (services.RemovalStatus, error)
	Paused(ctx context.Context) (bool, error)
	Pause(ctx context.Context, paused bool) error
	Approve(keys []string)
	CanRequest(removal media.Removal) bool
	RequestAgain(ctx context.Context, id int64) error
}

// Access keeps the groups and what people may do.
type Access interface {
	Groups(ctx context.Context) ([]store.Group, error)
	CreateGroup(ctx context.Context, name string) (bool, error)
	SetGroupPermissions(ctx context.Context, name string, permissions []string) (bool, error)
	DeleteGroup(ctx context.Context, name string) (bool, error)
	Permissions(ctx context.Context) (map[string][]string, error)
	SetAccess(ctx context.Context, keys, groups, permissions []string) error
}

// People knows everyone with an account and can link their accounts.
type People interface {
	People(ctx context.Context) ([]media.KnownPerson, error)
	Link(ctx context.Context, a, b string) error
	Separate(ctx context.Context, key string) error
	// Protect replaces what the person with these accounts requested earlier.
	Protect(ctx context.Context, protection media.Protection, accounts ...string) error
	Protections(ctx context.Context) ([]media.Protection, error)
	DecideProtection(ctx context.Context, protection media.Protection) (bool, error)
	EndProtection(ctx context.Context, id int64) error
	Vote(ctx context.Context, vote media.Vote) error
	RemoveVotes(ctx context.Context, keys, accounts []string) error
	// Recount applies the rules again after the groups have changed.
	Recount(ctx context.Context) error
}

type server struct{ Options }

// New returns the HTTP handler.
func New(options Options) (http.Handler, error) {
	index, err := fs.ReadFile(options.Assets, "index.html")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("the frontend is not built, run `npm run build` in web/")
	}
	if err != nil {
		return nil, fmt.Errorf("read index.html: %w", err)
	}

	s := &server{options}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/session", s.session)
	if s.SignIn != nil {
		s.SignIn.Register(mux)
	}
	mux.HandleFunc("GET /api/status", s.admin(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, s.State()) }))
	mux.HandleFunc("GET /api/titles", s.signedIn(s.titles))
	mux.HandleFunc("GET /api/title", s.signedIn(s.title))
	mux.HandleFunc("GET /api/posters/{id}", s.signedIn(s.poster))
	mux.HandleFunc("GET /api/rules", s.signedIn(s.rules))
	mux.HandleFunc("GET /api/rules/blocks", s.admin(s.blocks))
	mux.HandleFunc("POST /api/rules/try", s.admin(s.try))
	mux.HandleFunc("POST /api/protections/add", s.signedIn(s.protect))
	mux.HandleFunc("POST /api/protections/end", s.signedIn(s.endProtection))
	mux.HandleFunc("POST /api/votes", s.signedIn(s.vote))
	mux.HandleFunc("GET /api/inbox", s.signedIn(s.inbox))
	mux.HandleFunc("POST /api/inbox/seen", s.signedIn(s.seeInbox))
	if s.Discord != nil {
		mux.HandleFunc("GET /api/discord/connect", s.signedIn(s.startDiscord))
		mux.HandleFunc("GET /api/discord/callback", s.signedIn(s.finishDiscord))
		mux.HandleFunc("POST /api/discord/test", s.signedIn(s.withDiscord(s.Discord.TestDiscord)))
		mux.HandleFunc("POST /api/discord/disconnect", s.signedIn(s.withDiscord(s.Discord.DisconnectDiscord)))
	}
	mux.HandleFunc("GET /api/requests", s.admin(s.requests))
	mux.HandleFunc("POST /api/requests/decide", s.admin(s.decide))
	mux.HandleFunc("GET /api/removals", s.admin(s.removals))
	mux.HandleFunc("POST /api/removals/pause", s.admin(s.pauseRemovals))
	mux.HandleFunc("POST /api/removals/request", s.admin(s.requestAgain))
	mux.HandleFunc("POST /api/removals/approve", s.admin(s.approveRemovals))
	mux.HandleFunc("GET /api/people", s.admin(s.people))
	mux.HandleFunc("POST /api/people/link", s.admin(s.link))
	mux.HandleFunc("POST /api/people/separate", s.admin(s.separate))
	mux.HandleFunc("POST /api/people/access", s.admin(s.setAccess))
	mux.HandleFunc("POST /api/groups/create", s.admin(s.createGroup))
	mux.HandleFunc("POST /api/groups/permissions", s.admin(s.setGroupPermissions))
	mux.HandleFunc("POST /api/groups/delete", s.admin(s.deleteGroup))
	mux.HandleFunc("GET /api/keys", s.admin(s.keys))
	mux.HandleFunc("POST /api/keys/create", s.admin(s.createKey))
	mux.HandleFunc("POST /api/keys/delete", s.admin(s.deleteKey))
	mux.HandleFunc("GET /api/v1/leaving", s.withKey(s.leaving))
	mux.HandleFunc("POST /api/refresh", s.admin(func(w http.ResponseWriter, _ *http.Request) {
		if !s.State().Loading {
			s.Refresh()
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	mux.Handle("/api/", http.NotFoundHandler())
	mux.Handle("/", frontend(options.Assets, index))
	return securityHeaders(http.NewCrossOriginProtection().Handler(mux)), nil
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Debug("write response", "error", err)
	}
}

// frontend serves the built files. Other paths get index.html, so the frontend
// can route them itself.
func frontend(assets fs.FS, index []byte) http.Handler {
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		hashed := strings.HasPrefix(name, "assets/")
		info, err := fs.Stat(assets, name)
		switch {
		case err == nil && !info.IsDir() && name != "index.html":
			if hashed {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
		case hashed:
			http.NotFound(w, r)
		default:
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
		}
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}
