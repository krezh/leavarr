package server

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/services"
)

const maxReason = 300

type request struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Season   *int   `json:"season,omitempty"`
	Episode  *int   `json:"episode,omitempty"`
	Duration string `json:"duration"`
	By       string `json:"by"`
	// Title is there if the title still is.
	Title *requestTitle `json:"title,omitempty"`
}

type requestTitle struct {
	Year   int    `json:"year,omitempty"`
	Poster string `json:"poster,omitempty"`
}

// requests returns the protections that wait for approval, the oldest first.
func (s *server) requests(w http.ResponseWriter, r *http.Request) {
	all, err := s.People.Protections(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	sure := map[int64]*media.Title{}
	if snapshot := s.State().Snapshot; snapshot != nil {
		sure = snapshot.SurelyProtected()
	}
	list := []request{}
	for _, p := range all {
		if p.State != media.Pending {
			continue
		}
		entry := request{p.ID, p.Name, p.Season, p.Episode, durationText(p.Duration), p.By, nil}
		if title := sure[p.ID]; title != nil {
			entry.Title = &requestTitle{title.Year, services.PosterID(title, everything)}
		}
		list = append(list, entry)
	}
	writeJSON(w, list)
}

func (s *server) decide(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      int64
		Approve bool
		Reason  string
	}
	if !readJSON(w, r, &body) {
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if utf8.RuneCountInString(reason) > maxReason {
		badRequest(w)
		return
	}
	all, err := s.People.Protections(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	index := slices.IndexFunc(all, func(p media.Protection) bool { return p.ID == body.ID && p.State == media.Pending })
	if index < 0 {
		http.NotFound(w, r)
		return
	}
	p := all[index]
	p.State, p.Reason, p.DecidedBy = media.Denied, reason, cmp.Or(currentUser(r).Name, "Admin")
	if body.Approve {
		p.State, p.Reason, p.Until = media.Approved, "", endOf(p.Duration, time.Now())
	}
	found, err := s.People.DecideProtection(r.Context(), p)
	if err == nil && !found {
		http.NotFound(w, r)
		return
	}
	changed(w, err)
}
