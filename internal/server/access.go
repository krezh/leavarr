package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/krezh/leavarr/internal/signin"
	"github.com/krezh/leavarr/internal/store"
)

// session is what the frontend needs to know before anything else.
type session struct {
	User *sessionUser `json:"user"`
	// SignIn is nil if sign-in is off.
	SignIn *signin.Methods `json:"signIn"`
}

type sessionUser struct {
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
}

// user returns who sent the request. If sign-in is off, everyone who can reach
// Leavarr is an admin. That is only this computer, but another site could point
// its own name at it, so the name in the address must be local too.
func (s *server) user(w http.ResponseWriter, r *http.Request) (store.User, bool, error) {
	if s.SignIn == nil {
		return store.User{Admin: true}, localHost(r.Host), nil
	}
	return s.SignIn.User(w, r)
}

func localHost(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")
	}
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

func (s *server) session(w http.ResponseWriter, r *http.Request) {
	user, ok, err := s.user(w, r)
	if err != nil {
		internalError(w, err)
		return
	}
	var current session
	if ok {
		current.User = &sessionUser{user.Name, user.Admin}
	}
	if s.SignIn != nil {
		methods := s.SignIn.Methods()
		current.SignIn = &methods
	}
	writeJSON(w, current)
}

// signedIn only lets people through who are signed in.
func (s *server) signedIn(next http.HandlerFunc) http.HandlerFunc { return s.allow(false, next) }

// admin only lets admins through.
func (s *server) admin(next http.HandlerFunc) http.HandlerFunc { return s.allow(true, next) }

type userKey struct{}

// currentUser returns who sent a request that allow let through.
func currentUser(r *http.Request) store.User {
	user, _ := r.Context().Value(userKey{}).(store.User)
	return user
}

func (s *server) allow(onlyAdmins bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok, err := s.user(w, r)
		switch {
		case err != nil:
			internalError(w, err)
		case !ok:
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		case onlyAdmins && !user.Admin:
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		default:
			next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
		}
	}
}

func internalError(w http.ResponseWriter, err error) {
	slog.Error("request failed", "error", err)
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}
