package server

import (
	"cmp"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

const forever = "forever"

type choice struct {
	Value string `json:"value"`
	Label string `json:"label"`
	// Ask is true if an admin has to approve it.
	Ask bool `json:"ask"`
}

// choices returns how long someone can protect a title for.
func (s *server) choices(v *viewer) []choice {
	list := []choice{}
	for _, text := range s.Durations {
		list = append(list, choice{text, durationText(text), !v.may[protectLimited]})
	}
	return append(list, choice{forever, "Forever", !v.may[protectForever]})
}

func durationText(text string) string {
	if period, ok := rules.ParsePeriod(text); ok {
		return period.String()
	}
	return "Forever"
}

// endOf returns when a protection ends that starts now, or zero for forever.
func endOf(duration string, now time.Time) time.Time {
	if period, ok := rules.ParsePeriod(duration); ok {
		return period.After(now)
	}
	return time.Time{}
}

type protection struct {
	ID      int64     `json:"id"`
	Season  *int      `json:"season,omitempty"`
	Episode *int      `json:"episode,omitempty"`
	Until   time.Time `json:"until,omitzero"`
	// By and DecidedBy are only there for admins.
	By        string                `json:"by,omitempty"`
	DecidedBy string                `json:"decidedBy,omitempty"`
	Mine      bool                  `json:"mine"`
	State     media.ProtectionState `json:"state"`
	Duration  string                `json:"duration,omitempty"`
	Reason    string                `json:"reason,omitempty"`
	// Unsure is true if it could be for another title, and Of is then the name of
	// the title that it was for.
	Unsure bool   `json:"unsure,omitempty"`
	Of     string `json:"of,omitempty"`
	// Elsewhere is true if it is surely for another title. It only ends there.
	Elsewhere bool `json:"elsewhere,omitempty"`
}

// protections returns what someone may see of the protections of a title. sure
// has the titles that they are surely for.
func protections(v *viewer, title *media.Title, sure map[int64]*media.Title, now time.Time) []protection {
	var list []protection
	for _, p := range title.Protections {
		mine := slices.Contains(v.keys, p.Account)
		if p.Ended(now) || p.State == media.Dismissed || (p.State == media.Denied && !mine) {
			continue
		}
		entry := protection{
			ID: p.ID, Season: p.Season, Episode: p.Episode, Until: p.Until, Mine: mine,
			State: p.State, Duration: durationText(p.Duration), Reason: p.Reason,
		}
		if p.Unsure {
			entry.Unsure, entry.Of, entry.Elsewhere = true, p.Name, sure[p.ID] != nil
		}
		if v.Admin {
			entry.By, entry.DecidedBy = p.By, p.DecidedBy
		}
		list = append(list, entry)
	}
	return list
}

type season struct {
	Season   int   `json:"season"`
	Episodes []int `json:"episodes"`
}

// seasons returns the episodes that have a file.
func seasons(title *media.Title) []season {
	found := map[int]map[int]bool{}
	for _, item := range title.Managed {
		for episode := range item.Files {
			if found[episode.Season] == nil {
				found[episode.Season] = map[int]bool{}
			}
			found[episode.Season][episode.Episode] = true
		}
	}
	list := []season{}
	for _, number := range slices.Sorted(maps.Keys(found)) {
		list = append(list, season{number, slices.Sorted(maps.Keys(found[number]))})
	}
	return list
}

func (s *server) protect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key, Identity   string
		Season, Episode *int
		Duration        string
	}
	if !readJSON(w, r, &body) {
		return
	}
	v, err := s.viewer(r)
	if err != nil {
		internalError(w, err)
		return
	}
	choices := s.choices(v)
	index := slices.IndexFunc(choices, func(c choice) bool { return c.Value == body.Duration })
	if index < 0 {
		badRequest(w)
		return
	}
	title := s.meant(w, r, v, body.Key, body.Identity)
	if title == nil {
		return
	}
	p := media.Protection{
		Keys: title.Keys(), Name: title.Name, Season: body.Season, Episode: body.Episode,
		Duration: body.Duration, Account: v.Account, By: cmp.Or(v.Name, "Admin"), State: media.Pending,
	}
	if !p.Exists(title) {
		badRequest(w)
		return
	}
	if !choices[index].Ask {
		p.State, p.Until = media.Approved, endOf(p.Duration, time.Now())
	}
	err = s.People.Protect(r.Context(), p, v.keys...)
	if errors.Is(err, media.ErrPartGone) {
		http.Error(w, "The library changed or could not be loaded. Refresh before protecting this title.", http.StatusConflict)
		return
	}
	if errors.Is(err, media.ErrDenied) {
		http.Error(w, "An admin has already denied this.", http.StatusConflict)
		return
	}
	changed(w, err)
}

// endProtection lets people end their own protections, and admins all. If it
// isn't sure which title one is for, they have to say that they know that.
func (s *server) endProtection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     int64
		Unsure bool
	}
	if !readJSON(w, r, &body) {
		return
	}
	v, err := s.viewer(r)
	if err != nil {
		internalError(w, err)
		return
	}
	if snapshot := s.reliable(); snapshot != nil {
		for _, title := range snapshot.Titles {
			for _, p := range title.Protections {
				if p.ID == body.ID && (v.Admin || slices.Contains(v.keys, p.Account)) {
					if unsure := snapshot.SurelyProtected()[p.ID] == nil; unsure != body.Unsure {
						http.Error(w, "It has changed which title this protects. Reload the page.", http.StatusConflict)
						return
					}
					changed(w, s.People.EndProtection(r.Context(), p.ID))
					return
				}
			}
		}
	}
	http.NotFound(w, r)
}
