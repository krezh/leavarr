package rules

import (
	"slices"
	"strings"

	"github.com/krezh/leavarr/internal/media"
)

// Overview shows a rule to people.
type Overview struct {
	Ways []Way `json:"ways"`
	// Wait is the grace period.
	Wait string `json:"wait"`
	// Before has the steps that happen while a title still waits.
	Before []Step    `json:"before,omitempty"`
	Steps  []Step    `json:"steps"`
	Notes  []Setting `json:"notes"`
}

// Way is one of the ways in which a title can match. Every check must be true.
type Way []Check

// Check is one condition of a way.
type Check struct {
	// Kind is who, view, time or other.
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Strong is the part of the text that matters most, if there is one.
	Strong string `json:"strong,omitempty"`
}

// Step is something the rule does to a title that leaves.
type Step struct {
	// Kind is the name in the config.
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Setting is a labelled text to show.
type Setting struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// checkTexts has comparisons with a better wording than the general one.
var checkTexts = map[string]struct{ text, strong string }{
	"requested equals true":                           {"Requested", ""},
	"requested equals false":                          {"Not requested", "Not"},
	"last_watched empty":                              {"Never watched", "Never"},
	"last_watched not_empty":                          {"Watched at least once", "at least once"},
	"play_count equals 0":                             {"Never watched", "Never"},
	"episodes_watched equals 0":                       {"No episode watched", "No"},
	"watched_by contains_any requested_by":            {"Watched by the requester", "the requester"},
	"watched_by contains_all requested_by":            {"Watched by everyone who requested it", "everyone who requested it"},
	"voted_by empty":                                  {"Nobody voted to remove it", "Nobody"},
	"voted_by not_empty":                              {"Someone voted to remove it", "Someone"},
	"voted_by contains_any requested_by":              {"The requester voted to remove it", "The requester"},
	"voted_by contains_all requested_by":              {"Everyone who requested it voted to remove it", "Everyone who requested it"},
	"voted_by contains_any watched_by":                {"Someone who watched it voted to remove it", "Someone who watched it"},
	"voted_by contains_all watched_by":                {"Everyone who watched it voted to remove it", "Everyone who watched it"},
	"votes equals 0":                                  {"Nobody voted to remove it", "Nobody"},
	"watched_every_episode contains_any requested_by": {"Every episode watched by the requester", "the requester"},
	"watched_every_episode contains_all requested_by": {"Every episode watched by everyone who requested it", "everyone who requested it"},
}

// Overview describes the whole rule.
func (r *Rule) Overview() Overview {
	grace, _ := ParsePeriod(r.GracePeriod)
	overview := Overview{Wait: grace.words(), Notes: r.notes()}
	overview.Before, overview.Steps = r.steps()
	for _, c := range r.When.ways() {
		way := Way{}
		if c.All == nil {
			way = append(way, c.check())
		}
		for i := range c.All {
			way = append(way, c.All[i].check())
		}
		overview.Ways = append(overview.Ways, way)
	}
	return overview
}

func (c *Condition) ways() []*Condition {
	if c.Any != nil {
		return c.children()
	}
	return []*Condition{c}
}

func (c *Condition) check() Check {
	if known, ok := checkTexts[c.id()]; ok && c.Field != "" {
		return Check{c.kind(), known.text, known.strong}
	}
	check := Check{Kind: c.kind(), Text: capital(strings.Replace(c.describe(), "the newest episode was added", "newest episode added", 1))}
	inner := c
	if c.Not != nil {
		inner = c.Not
	}
	switch {
	case inner.Field == "":
	case strings.HasPrefix(check.Text, "Not the newest"):
		check.Strong = "newest"
	case strings.Contains(check.Text, " or more newer "):
		check.Strong, _, _ = strings.Cut(check.Text, " ")
	case inner.Group != "":
		check.Strong = inner.Group
	case comparisons[inner.Is].operand == "period":
		check.Strong = inner.period().words()
	case inner.Other != "":
		check.Strong = label(inner.Other)
	case inner.Value != nil:
		check.Strong, _ = operandText(inner.Value)
	}
	if !strings.Contains(check.Text, check.Strong) {
		check.Strong = ""
	}
	return check
}

func (c *Condition) kind() string {
	if c.notWatchedFor() {
		return "view"
	}
	if c.Not != nil {
		return c.Not.kind()
	}
	f := fields[c.Field]
	switch {
	case slices.Contains([]string{"requested", "requested_by", "voted_by", "votes"}, c.Field):
		return "who"
	case f.valueType == dateType && c.Is != "empty" && c.Is != "not_empty":
		return "time"
	case f.watching:
		return "view"
	}
	return "other"
}

// CoversNote is the label of the note with the names of the libraries.
const CoversNote = "Covers"

func (r *Rule) notes() []Setting {
	manager := media.ServiceName(r.Manager)
	var servers []string
	for _, server := range r.Servers {
		servers = append(servers, media.ServiceName(server))
	}
	stays := []string{"protected"}
	if r.unit() != "" {
		stays = []string{"the series itself", "specials", "protected"}
	}
	notes := []Setting{{CoversNote, r.Libraries.describe() + " on " + join(servers, "and")}, {}}
	if r.NotInManager == "skip" {
		stays = append(stays, "not in "+manager)
	} else {
		notes = append(notes, Setting{"Not in " + manager, "Deletes through the media server"})
	}
	if r.MissingWatchData == "skip" {
		stays = append(stays, "missing watch data")
	} else {
		notes = append(notes, Setting{"No watch data", "Counts as unwatched"})
	}
	if r.StillSeeding == "wait" {
		stays = append(stays, "still seeding")
	}
	if r.ReturningSeries == "wait" {
		stays = append(stays, "getting more episodes")
	}
	notes[1] = Setting{"Always stays", capital(join(stays, "or"))}
	return notes
}

func (l *Libraries) describe() string {
	include := "All libraries"
	if len(l.Include) > 0 && !slices.Contains(l.Include, "*") {
		include = strings.Join(l.Include, ", ")
		if len(l.Include) == 1 && !strings.ContainsAny(include, "*?/") {
			include = "The library " + include
		}
	}
	if len(l.Exclude) > 0 {
		return include + " except " + strings.Join(l.Exclude, ", ")
	}
	return include
}
