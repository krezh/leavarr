package server

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/services"
)

const maxRuleSize = 1 << 20

// Title is a title in the list.
type Title struct {
	Key string `json:"key"`
	// Identity changes if the key becomes that of another title.
	Identity string `json:"identity"`

	Name string     `json:"name"`
	Year int        `json:"year,omitempty"`
	Kind media.Kind `json:"kind"`
	// Size is what gets free if it leaves, and Total its whole size if that
	// isn't the same.
	Size        int64     `json:"size"`
	Total       int64     `json:"total,omitempty"`
	Libraries   []string  `json:"libraries"`
	Poster      string    `json:"poster,omitempty"`
	LastWatched time.Time `json:"lastWatched,omitzero"`
	// Results has the rules that cover the title, the deciding one first.
	Results     []rules.Match `json:"results"`
	Protections []protection  `json:"protections,omitempty"`
	Votes       *votes        `json:"votes,omitempty"`
}

// canOpen reports whether someone can open the item on the media server.
func (v *viewer) canOpen(item media.LibraryItem) bool {
	return v.Admin || slices.Contains(v.Libraries, item.Server+"/*") || slices.ContainsFunc(item.Sections, func(id string) bool {
		return slices.Contains(v.Libraries, item.Server+"/"+id)
	})
}

// everything is what an admin can open.
func everything(media.LibraryItem) bool { return true }

func (v *viewer) canSee(title *media.Title) bool {
	return v.Admin || slices.ContainsFunc(title.Library, v.canOpen)
}

// find returns a title that someone can see, or nil.
func (s *server) find(v *viewer, key string) *media.Title {
	if snapshot := s.reliable(); snapshot != nil {
		for _, title := range snapshot.Titles {
			if title.Key == key && v.canSee(title) {
				return title
			}
		}
	}
	return nil
}

func identityOf(title *media.Title) string {
	sum := sha256.Sum256([]byte(title.Identity()))
	return hex.EncodeToString(sum[:8])
}

// meant returns the title that someone wants to change, or nil after an error.
// The page can be so old that the key is now that of another title.
func (s *server) meant(w http.ResponseWriter, r *http.Request, v *viewer, key, identity string) *media.Title {
	title := s.find(v, key)
	if title == nil {
		http.NotFound(w, r)
		return nil
	}
	if identityOf(title) != identity {
		http.Error(w, "This title has changed. Reload the page.", http.StatusConflict)
		return nil
	}
	return title
}

// visible removes what only admins can see, such as who watched something.
func (v *viewer) visible(matches []rules.Match) []rules.Match {
	if v.Admin {
		return matches
	}
	list := make([]rules.Match, len(matches))
	for i, m := range matches {
		list[i] = rules.Match{
			Rule: m.Rule, State: m.State, Reason: m.Reason, Kept: m.Kept, Leaves: m.Leaves, Size: m.Size,
			Unit: m.Unit, Count: m.Count, What: m.What, Rest: m.Rest, Parts: m.Parts,
		}
		if m.Unit != "" {
			list[i].Why, list[i].Detail = m.Why, m.Detail
		}
	}
	return list
}

// check applies the rules to a title. If no rule covers the title, it returns
// one match without a rule.
func check(list []rules.Rule, title *media.Title, snapshot *media.Snapshot, now time.Time) []rules.Match {
	if matches := rules.Decide(list, title, snapshot, now); len(matches) > 0 {
		return matches
	}
	return []rules.Match{rules.Describe(title, now)}
}

func (v *viewer) libraries(title *media.Title) []string {
	list := []string{}
	for _, item := range title.Library {
		all := v.Admin || slices.Contains(v.Libraries, item.Server+"/*")
		for i, name := range item.Libraries {
			known := all || (i < len(item.Sections) && slices.Contains(v.Libraries, item.Server+"/"+item.Sections[i]))
			if known && !slices.Contains(list, name) {
				list = append(list, name)
			}
		}
	}
	return list
}

func present(title *media.Title) bool {
	return len(title.Library) > 0 || slices.ContainsFunc(title.Managed, func(m media.ManagedItem) bool { return m.HasFiles })
}

// reliable returns the snapshot, or nil if a connection failed. Missing data
// could make titles look unwatched.
func (s *server) reliable() *media.Snapshot {
	state := s.State()
	if len(state.Failed()) > 0 {
		return nil
	}
	return state.Snapshot
}

func (s *server) titles(w http.ResponseWriter, r *http.Request) {
	v, err := s.viewer(r)
	if err != nil {
		internalError(w, err)
		return
	}
	removal, err := s.removalState(r)
	if err != nil {
		internalError(w, err)
		return
	}
	list, warnings := []Title{}, []string{}
	snapshot := s.reliable()
	if snapshot != nil {
		now, sure := time.Now(), snapshot.SurelyProtected()
		for _, title := range snapshot.Titles {
			if !present(title) || !v.canSee(title) {
				continue
			}
			matches := v.visible(check(s.Rules, title, snapshot, now))
			total := rules.Describe(title, now).Size
			if total == matches[0].Size {
				total = 0
			}
			list = append(list, Title{
				Key: title.Key, Identity: identityOf(title), Name: title.Name, Year: title.Year, Kind: title.Kind,
				Size: matches[0].Size, Total: total, LastWatched: matches[0].LastWatched,
				Libraries: v.libraries(title), Poster: services.PosterID(title, v.canOpen), Results: matches,
				Protections: protections(v, title, sure, now), Votes: votesOf(v, title),
			})
		}
		for i := range s.Rules {
			if !v.Admin {
				break
			}
			for _, problem := range s.Rules[i].Problems(snapshot) {
				warnings = append(warnings, s.Rules[i].Name+" does nothing: "+problem)
			}
			for _, warning := range s.Rules[i].Warnings(snapshot) {
				warnings = append(warnings, s.Rules[i].Name+": "+warning)
			}
		}
	}
	writeJSON(w, map[string]any{"ready": snapshot != nil, "titles": list, "warnings": warnings, "durations": s.choices(v), "removal": removal})
}

type titleRule struct {
	rules.Match
	// Plan has what happens when the title leaves.
	Plan []rules.Action `json:"plan,omitempty"`
	// Collections has the ones that show the title until then.
	Collections []string `json:"collections,omitempty"`
	// Trace is only there for admins.
	Trace *rules.Trace `json:"trace,omitempty"`
}

func (s *server) title(w http.ResponseWriter, r *http.Request) {
	v, err := s.viewer(r)
	if err != nil {
		internalError(w, err)
		return
	}
	snapshot := s.reliable()
	title := s.find(v, r.URL.Query().Get("key"))
	if snapshot == nil || title == nil {
		http.NotFound(w, r)
		return
	}
	now := time.Now()
	matches := v.visible(check(s.Rules, title, snapshot, now))
	list := []titleRule{}
	for _, match := range matches {
		if match.Rule == "" {
			continue
		}
		entry := titleRule{Match: match}
		for i := range s.Rules {
			if s.Rules[i].Name == match.Rule {
				if plan := s.Rules[i].Plan(title, snapshot, now); plan != nil {
					entry.Plan, entry.Collections = plan.Actions, s.Rules[i].Collections()
				}
			}
		}
		if v.Admin && match.Unit == "" {
			entry.Trace = &match.Trace
		}
		list = append(list, entry)
	}
	writeJSON(w, map[string]any{"identity": identityOf(title), "facts": append([]rules.Setting{}, matches[0].Facts...), "rules": list, "seasons": seasons(title), "states": append([]seasonState{}, seasonStates(v, title, matches)...)})
}

type ruleInfo struct {
	Name string `json:"name"`
	For  string `json:"for"`
	rules.Overview
	// Problems says why the rule does nothing.
	Problems []string `json:"problems,omitempty"`
	// Source is the rule in the config file. It is only there for admins.
	Source *rules.Rule `json:"source,omitempty"`
}

func (s *server) rules(w http.ResponseWriter, r *http.Request) {
	list := []ruleInfo{}
	snapshot := s.State().Snapshot
	for i := range s.Rules {
		rule := &s.Rules[i]
		info := ruleInfo{Name: rule.Name, For: rule.For, Overview: rule.Overview()}
		if currentUser(r).Admin {
			info.Source = rule
		} else {
			// Others may not know about every library.
			info.Notes = slices.DeleteFunc(info.Notes, func(note rules.Setting) bool { return note.Label == rules.CoversNote })
		}
		if snapshot != nil {
			info.Problems = rule.Problems(snapshot)
		}
		list = append(list, info)
	}
	writeJSON(w, list)
}

type change struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Effect is what an edited or new rule would do compared to the saved one.
type Effect struct {
	// Valid is false if the config file can't have the rule.
	Valid    bool     `json:"valid"`
	Problems []string `json:"problems"`
	// Titles counts what leaves: titles, seasons or episodes.
	Titles int   `json:"titles"`
	Size   int64 `json:"size"`
	// Ways has how many of them leave in each way.
	Ways    []int    `json:"ways"`
	Added   []change `json:"added"`
	Removed []change `json:"removed"`
}

// try applies a rule without saving it. Without the name of a saved rule it is a
// new one.
func (s *server) try(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("rule")
	var saved *rules.Rule
	others := s.Rules
	if name != "" {
		index := slices.IndexFunc(s.Rules, func(rule rules.Rule) bool { return rule.Name == name })
		if index < 0 {
			http.NotFound(w, r)
			return
		}
		saved, others = &s.Rules[index], slices.Concat(s.Rules[:index], s.Rules[index+1:])
	}
	effect := Effect{Problems: []string{}, Ways: []int{}, Added: []change{}, Removed: []change{}}
	defer func() { writeJSON(w, effect) }()

	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRuleSize))
	if err != nil {
		effect.Problems = []string{"the rule is too long"}
		return
	}
	edited, err := config.ParseRule(data, others, s.Connections)
	if invalid, ok := errors.AsType[*config.Error](err); ok {
		effect.Problems = invalid.Problems
		return
	} else if err != nil {
		effect.Problems = []string{err.Error()}
		return
	}
	effect.Valid = true
	snapshot := s.reliable()
	if snapshot == nil {
		effect.Problems = []string{"there is no preview until every connection works"}
		return
	}

	now := time.Now()
	effect.Problems = slices.Concat(effect.Problems, edited.Problems(snapshot), edited.Warnings(snapshot))
	var matches []rules.Match
	for _, title := range snapshot.Titles {
		var before rules.Match
		if saved != nil {
			before, _ = saved.Check(title, snapshot, now)
		}
		after, _ := edited.Check(title, snapshot, now)
		matches = append(matches, after)
		was, is := leavingEntries(title, before), leavingEntries(title, after)
		effect.Titles += len(is)
		if len(is) > 0 {
			effect.Size += after.Size
		}
		for key, entry := range is {
			if _, ok := was[key]; !ok {
				effect.Added = append(effect.Added, change{key, entry.name, entry.size})
			}
		}
		for key, entry := range was {
			if _, ok := is[key]; !ok {
				effect.Removed = append(effect.Removed, change{key, entry.name, entry.size})
			}
		}
	}
	effect.Ways = edited.WayCounts(matches)
	for _, list := range [][]change{effect.Added, effect.Removed} {
		slices.SortFunc(list, func(a, b change) int { return cmp.Or(cmp.Compare(b.Size, a.Size), cmp.Compare(a.Key, b.Key)) })
	}
}

func (s *server) poster(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(r.PathValue("id"), ".jpg")
	if user := (&viewer{User: currentUser(r)}); !user.Admin {
		snapshot := s.reliable()
		if snapshot == nil || !slices.ContainsFunc(snapshot.Titles, func(t *media.Title) bool {
			return slices.ContainsFunc(t.Library, func(item media.LibraryItem) bool {
				return item.Poster != "" && user.canOpen(item) && services.ItemPosterID(item) == id
			})
		}) {
			http.NotFound(w, r)
			return
		}
	}
	image, final, err := s.Poster(r.Context(), id)
	switch {
	case errors.Is(err, services.ErrNoPoster):
		http.NotFound(w, r)
		return
	case err != nil:
		if r.Context().Err() == nil {
			slog.Warn("can't get a poster", "error", err)
		}
		http.Error(w, "the poster can't be loaded", http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if final {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	w.Header().Set("Content-Type", image.Type)
	_, _ = w.Write(image.Data)
}
