package server

import (
	"net/http"
	"time"
)

type inbox struct {
	// Enabled is false if the config shows no notifications in Leavarr.
	Enabled bool        `json:"enabled"`
	Items   []inboxItem `json:"items"`
	// Discord is nil if nobody can connect it.
	Discord *discordState `json:"discord,omitempty"`
}

type inboxItem struct {
	ID      int64     `json:"id"`
	Kind    string    `json:"kind"`
	Heading string    `json:"heading"`
	Text    string    `json:"text"`
	Title   string    `json:"title,omitempty"`
	At      time.Time `json:"at"`
	// SettledAt is when it was over, if it is.
	SettledAt time.Time `json:"settledAt,omitzero"`
	New       bool      `json:"new"`
}

func (s *server) inbox(w http.ResponseWriter, r *http.Request) {
	result := inbox{Enabled: s.Inbox != nil, Items: []inboxItem{}}
	if s.Inbox == nil {
		writeJSON(w, result)
		return
	}
	v, err := s.viewer(r)
	if err != nil {
		internalError(w, err)
		return
	}
	items, err := s.Inbox.Inbox(r.Context(), v.keys, v.Admin)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, i := range items {
		result.Items = append(result.Items, inboxItem{i.ID, i.Kind, i.Heading, i.Text, i.Title, i.At, i.SettledAt, i.New})
	}
	if s.Discord != nil {
		user, err := s.discordOf(r.Context(), v.keys)
		if err != nil {
			internalError(w, err)
			return
		}
		result.Discord = &discordState{}
		if user != nil {
			result.Discord = &discordState{true, user.Name, user.Refused}
		}
	}
	writeJSON(w, result)
}

// seeInbox remembers the newest notification that someone has seen.
func (s *server) seeInbox(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID int64 }
	if !readJSON(w, r, &body) {
		return
	}
	if s.Inbox == nil || body.ID < 1 {
		badRequest(w)
		return
	}
	changed(w, s.Inbox.SeeInbox(r.Context(), currentUser(r).Account, body.ID))
}
