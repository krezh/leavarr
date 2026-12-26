package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/services"
)

const maxApproval = 4 << 20

type removals struct {
	// Enabled is false if the config doesn't let Leavarr remove anything.
	Enabled  bool               `json:"enabled"`
	Paused   bool               `json:"paused"`
	Running  bool               `json:"running"`
	Approved bool               `json:"approved"`
	TooMany  bool               `json:"tooMany"`
	Limit    services.Limit     `json:"limit"`
	Due      []due              `json:"due"`
	Skipped  []services.Skipped `json:"skipped"`
	Problems []string           `json:"problems"`
	History  []removal          `json:"history"`
}

type due struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Year   int    `json:"year,omitempty"`
	Poster string `json:"poster,omitempty"`
	Rule   string `json:"rule"`
	// What names the parts of a series if only those are due.
	What string `json:"what,omitempty"`
	Size int64  `json:"size"`
	// SizeKnown is false if the size of some of its files isn't known.
	SizeKnown bool `json:"sizeKnown"`
	// Deletes is false if the rule only does something else, such as add a tag.
	Deletes bool `json:"deletes"`
	// Kept says which parts stay because of a protection, if any do.
	Kept string `json:"kept,omitempty"`
	// Steps says what happens, in order.
	Steps []string `json:"steps"`
}

type removal struct {
	ID    int64      `json:"id"`
	Name  string     `json:"name"`
	Year  int        `json:"year,omitempty"`
	Kind  media.Kind `json:"kind"`
	Rule  string     `json:"rule"`
	Why   string     `json:"why,omitempty"`
	Size  int64      `json:"size"`
	Steps []string   `json:"steps"`
	Error string     `json:"error,omitempty"`
	At    time.Time  `json:"at"`
	// CanRequest is true if there is a button to request it again.
	CanRequest     bool `json:"canRequest"`
	RequestedAgain bool `json:"requestedAgain"`
	// InSeerr is true while Leavarr keeps trying to remove it from Seerr.
	InSeerr bool `json:"inSeerr"`
}

func (s *server) removals(w http.ResponseWriter, r *http.Request) {
	result := removals{Due: []due{}, Skipped: []services.Skipped{}, Problems: []string{}, History: []removal{}}
	if s.Removals == nil {
		writeJSON(w, result)
		return
	}
	status, err := s.Removals.Status(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	result.Enabled, result.Paused, result.Running = true, status.Paused, status.Running
	result.Approved, result.TooMany, result.Limit = status.Approved, status.TooMany, status.Limit
	result.Problems = append(result.Problems, status.Problems...)
	result.Skipped = append(result.Skipped, status.Skipped...)
	for _, d := range status.Due {
		result.Due = append(result.Due, due{d.Key(), d.Title.Name, d.Title.Year, services.PosterID(d.Title, everything), d.Match.Rule, d.Match.What, d.Match.Size, d.Match.SizeKnown, d.Deletes(), d.Match.Kept, d.Steps()})
	}
	for _, h := range status.History {
		result.History = append(result.History, removal{h.ID, h.Name, h.Year, h.Kind, h.Rule, h.Why, h.Size, append([]string{}, h.Steps...), h.Error, h.At, s.Removals.CanRequest(h), !h.RequestedAgain.IsZero(), h.InSeerr})
	}
	writeJSON(w, result)
}

func (s *server) pauseRemovals(w http.ResponseWriter, r *http.Request) {
	var body struct{ Paused *bool }
	if !readJSON(w, r, &body) {
		return
	}
	if body.Paused == nil || s.Removals == nil {
		badRequest(w)
		return
	}
	changed(w, s.Removals.Pause(r.Context(), *body.Paused))
}

// requestAgain answers with why it isn't possible, if it isn't.
func (s *server) requestAgain(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID int64 }
	if !readJSON(w, r, &body) {
		return
	}
	if s.Removals == nil {
		badRequest(w)
		return
	}
	err := s.Removals.RequestAgain(r.Context(), body.ID)
	if refusal, ok := errors.AsType[services.Refusal](err); ok {
		http.Error(w, refusal.Error(), http.StatusConflict)
		return
	}
	changed(w, err)
}

// approveRemovals lets Leavarr remove exactly the titles that the admin saw. It
// loads everything again first.
func (s *server) approveRemovals(w http.ResponseWriter, r *http.Request) {
	var body struct{ Keys []string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxApproval)).Decode(&body); err != nil || len(body.Keys) == 0 || s.Removals == nil {
		badRequest(w)
		return
	}
	paused, err := s.Removals.Paused(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	if paused {
		http.Error(w, "Removal is paused.", http.StatusConflict)
		return
	}
	s.Removals.Approve(body.Keys)
	s.Refresh()
	w.WriteHeader(http.StatusAccepted)
}

// removalState says whether titles are removed: off, paused or on.
func (s *server) removalState(r *http.Request) (string, error) {
	if s.Removals == nil {
		return "off", nil
	}
	paused, err := s.Removals.Paused(r.Context())
	if paused {
		return "paused", err
	}
	return "on", err
}
