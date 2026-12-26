package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/signin"
)

// discordKey starts the key of a Discord account on the people page.
const discordKey = "discord:"

// Discord messages people who connected their Discord account.
type Discord interface {
	DiscordUsers(ctx context.Context) ([]media.DiscordUser, error)
	ConnectDiscord(ctx context.Context, accounts []string, user media.DiscordUser) error
	TestDiscord(ctx context.Context, id string) error
	DisconnectDiscord(ctx context.Context, id string) error
}

type discordState struct {
	Connected bool   `json:"connected"`
	Name      string `json:"name,omitempty"`
	// Refused is true if Discord doesn't let Leavarr message them.
	Refused bool `json:"refused,omitempty"`
}

// discordOf returns the Discord account of the person with these accounts, or
// nil if there is none.
func (s *server) discordOf(ctx context.Context, accounts []string) (*media.DiscordUser, error) {
	users, err := s.Discord.DiscordUsers(ctx)
	if err != nil {
		return nil, err
	}
	for _, user := range users {
		if slices.Contains(accounts, user.Account) {
			return &user, nil
		}
	}
	return nil, nil
}

func (s *server) startDiscord(w http.ResponseWriter, r *http.Request) {
	if err := s.DiscordSignIn.Start(w, r, currentUser(r).Account); err != nil {
		backFromDiscord(w, r, err)
	}
}

func (s *server) finishDiscord(w http.ResponseWriter, r *http.Request) {
	user, err := s.DiscordSignIn.Finish(w, r, currentUser(r).Account)
	if err == nil {
		var v *viewer
		if v, err = s.viewer(r); err == nil {
			err = s.Discord.ConnectDiscord(r.Context(), v.keys, user)
		}
	}
	backFromDiscord(w, r, err)
}

// backFromDiscord opens Leavarr with the word that the notifications explain.
func backFromDiscord(w http.ResponseWriter, r *http.Request, err error) {
	result := "connected"
	if errors.Is(err, signin.ErrNotConnected) {
		result = "cancelled"
	} else if err != nil {
		slog.Error("can't connect Discord", "error", err)
		result = "failed"
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/?discord="+result, http.StatusSeeOther)
}

// withDiscord changes the Discord account of who asks.
func (s *server) withDiscord(change func(ctx context.Context, id string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := s.viewer(r)
		if err != nil {
			internalError(w, err)
			return
		}
		user, err := s.discordOf(r.Context(), v.keys)
		if err == nil && user != nil {
			err = change(r.Context(), user.ID)
		}
		changed(w, err)
	}
}
