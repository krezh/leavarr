package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/store"
)

// keyPrefix shows what a key is for if someone finds it.
const keyPrefix = "leavarr_"

// Keys keeps the keys that other programs read with.
type Keys interface {
	APIKeys(ctx context.Context) ([]store.APIKey, error)
	CreateAPIKey(ctx context.Context, name string, hash []byte) (bool, error)
	DeleteAPIKey(ctx context.Context, id int64) (bool, error)
	UseAPIKey(ctx context.Context, hash []byte) (bool, error)
}

type apiKey struct {
	ID     int64     `json:"id"`
	Name   string    `json:"name"`
	UsedAt time.Time `json:"usedAt,omitzero"`
}

func hashKey(key string) []byte {
	sum := sha256.Sum256([]byte(key))
	return sum[:]
}

func (s *server) keys(w http.ResponseWriter, r *http.Request) {
	stored, err := s.Keys.APIKeys(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	list := []apiKey{}
	for _, key := range stored {
		list = append(list, apiKey(key))
	}
	writeJSON(w, list)
}

// createKey answers with the key, which can't be shown again.
func (s *server) createKey(w http.ResponseWriter, r *http.Request) {
	name, ok := readName(w, r)
	if !ok {
		return
	}
	key := keyPrefix + rand.Text()
	created, err := s.Keys.CreateAPIKey(r.Context(), name, hashKey(key))
	switch {
	case err != nil:
		internalError(w, err)
	case !created:
		http.Error(w, "There is already a key with this name.", http.StatusConflict)
	default:
		slog.Info("created an API key", "name", name)
		writeJSON(w, map[string]string{"key": key})
	}
}

func (s *server) deleteKey(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID int64 }
	if readJSON(w, r, &body) {
		found, err := s.Keys.DeleteAPIKey(r.Context(), body.ID)
		changedIfFound(w, r, found, err)
	}
}

// withKey only lets programs through that send a key.
func (s *server) withKey(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		ok := strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(key, keyPrefix)
		if ok {
			var err error
			if ok, err = s.Keys.UseAPIKey(r.Context(), hashKey(key)); err != nil {
				internalError(w, err)
				return
			}
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// leaving lists what the rules remove when its time is up, the soonest first.
func (s *server) leaving(w http.ResponseWriter, _ *http.Request) {
	snapshot := s.reliable()
	if snapshot == nil {
		http.Error(w, "Not every connection works, so it isn't sure what leaves.", http.StatusServiceUnavailable)
		return
	}
	list, now := []services.LeavingItem{}, time.Now()
	for _, title := range snapshot.Titles {
		list = append(list, s.leavingOf(title, snapshot, now)...)
	}
	slices.SortStableFunc(list, func(a, b services.LeavingItem) int { return a.LeavesAt.Compare(b.LeavesAt) })
	writeJSON(w, map[string]any{"titles": list})
}

// leavingOf names nothing twice if several rules match.
func (s *server) leavingOf(title *media.Title, snapshot *media.Snapshot, now time.Time) []services.LeavingItem {
	var list []services.LeavingItem
	seen := map[media.Part]bool{}
	for _, match := range rules.Decide(s.Rules, title, snapshot, now) {
		if match.State != rules.Leaving {
			continue
		}
		plan := rules.RuleOf(s.Rules, match).Plan(title, snapshot, now)
		for _, item := range services.LeavingItems(title, match, plan) {
			if item.Part == nil {
				return append(list, item)
			}
			if !seen[*item.Part] {
				seen[*item.Part] = true
				list = append(list, item)
			}
		}
	}
	return list
}
