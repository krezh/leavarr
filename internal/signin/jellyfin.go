package signin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/store"
)

const (
	maxFailures   = 5
	failureWindow = 5 * time.Minute
)

// errPassword means that the username or password is wrong.
var errPassword = errors.New("wrong username or password")

// failures counts wrong passwords, to slow down guessing.
type failures struct {
	mu    sync.Mutex
	times map[string][]time.Time
}

// allow reports whether another password can be tried. It counts as wrong until
// forget is called, so that many at once don't get through.
func (f *failures) allow(key string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.times == nil {
		f.times = map[string][]time.Time{}
	}
	for other, times := range f.times {
		if now.Sub(times[len(times)-1]) > failureWindow {
			delete(f.times, other)
		}
	}
	if len(f.times[key]) >= maxFailures {
		return false
	}
	f.times[key] = append(f.times[key], now)
	return true
}

func (f *failures) forget(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.times, key)
}

func (s *Service) signInJellyfin(w http.ResponseWriter, r *http.Request) {
	var form struct{ Server, Username, Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxForm)).Decode(&form); err != nil || form.Username == "" {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	for _, server := range s.jellyfin {
		if server.FullName() != form.Server {
			continue
		}
		key := string(hash(form.Server + "\n" + strings.ToLower(form.Username)))
		if !s.failures.allow(key, time.Now()) {
			http.Error(w, "limited", http.StatusTooManyRequests)
			return
		}
		user, err := s.checkJellyfin(r.Context(), server, form.Username, form.Password)
		if errors.Is(err, errPassword) {
			http.Error(w, "password", http.StatusForbidden)
			return
		}
		s.failures.forget(key)
		if err == nil {
			err = s.open(w, r, store.Session{User: user})
		}
		if err != nil {
			http.Error(w, reason(err), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
}

func (s *Service) checkJellyfin(ctx context.Context, connection config.NamedConnection, username, password string) (store.User, error) {
	id, err := s.store.ClientID(ctx)
	if err != nil {
		return store.User{}, err
	}
	base := strings.TrimRight(connection.URL, "/")
	header := http.Header{"Authorization": {fmt.Sprintf(`MediaBrowser Client="Leavarr", Device="Leavarr", DeviceId="%s", Version="1"`, id)}}
	var result struct {
		AccessToken string
		User        jellyfinUser
	}
	err = s.call(ctx, http.MethodPost, base+"/Users/AuthenticateByName", header, map[string]string{"Username": username, "Pw": password}, &result)
	if status, ok := errors.AsType[statusError](err); ok && (status.code == http.StatusUnauthorized || status.code == http.StatusForbidden) {
		return store.User{}, errPassword
	}
	if err != nil {
		return store.User{}, err
	}
	if result.User.ID == "" || result.AccessToken == "" {
		return store.User{}, errors.New("jellyfin: unexpected response, check the url")
	}

	header.Set("Authorization", fmt.Sprintf(`%s, Token="%s"`, header.Get("Authorization"), result.AccessToken))
	logout, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	if err := s.call(logout, http.MethodPost, base+"/Sessions/Logout", header, nil, nil); err != nil {
		slog.Warn("can't end the Jellyfin session that was used to sign in", "error", err)
	}
	return store.User{
		Account: jellyfinAccount + plainID(result.User.ID), Name: cmp.Or(result.User.Name, username),
		Libraries: result.User.libraries(connection),
	}, nil
}

// jellyfinAccount is what the accounts of Jellyfin start with.
const jellyfinAccount = "jellyfin:"

type jellyfinUser struct {
	ID, Name string
	Policy   struct {
		IsDisabled, EnableAllFolders        bool
		EnabledFolders, BlockedMediaFolders []string
	}
}

// libraries returns what the user can open on a server.
func (u jellyfinUser) libraries(connection config.NamedConnection) []string {
	if u.Policy.EnableAllFolders && len(u.Policy.BlockedMediaFolders) == 0 {
		return []string{connection.FullName() + "/*"}
	}
	var list []string
	for _, id := range u.Policy.EnabledFolders {
		if !slices.ContainsFunc(u.Policy.BlockedMediaFolders, func(blocked string) bool { return plainID(blocked) == plainID(id) }) {
			list = append(list, connection.FullName()+"/"+plainID(id))
		}
	}
	return list
}

// renewJellyfin asks the server what someone can open now, with the key of
// Leavarr because it doesn't keep theirs.
func (s *Service) renewJellyfin(ctx context.Context, session store.Session) (store.User, error) {
	id := strings.TrimPrefix(session.Account, jellyfinAccount)
	for _, server := range s.jellyfin {
		on := func(library string) bool { return strings.HasPrefix(library, server.FullName()+"/") }
		if len(session.Libraries) > 0 && !slices.ContainsFunc(session.Libraries, on) {
			continue
		}
		key, err := server.APIKey.Read()
		if err != nil {
			return store.User{}, err
		}
		header := http.Header{"Authorization": {fmt.Sprintf(`MediaBrowser Token="%s"`, key)}}
		var found jellyfinUser
		err = s.call(ctx, http.MethodGet, strings.TrimRight(server.URL, "/")+"/Users/"+url.PathEscape(id), header, nil, &found)
		if status, ok := errors.AsType[statusError](err); ok && status.code == http.StatusNotFound {
			continue
		}
		if err != nil {
			return store.User{}, err
		}
		if plainID(found.ID) != id {
			return store.User{}, errors.New("jellyfin: unexpected response, check the url")
		}
		if found.Policy.IsDisabled {
			return store.User{}, errDenied
		}
		return store.User{Account: session.Account, Name: cmp.Or(found.Name, session.Name), Libraries: found.libraries(server)}, nil
	}
	return store.User{}, errDenied
}

func plainID(id string) string { return strings.ToLower(strings.ReplaceAll(id, "-", "")) }
