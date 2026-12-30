// Package rules decides which titles match a rule. It never changes anything.
package rules

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

// Rule selects titles and says what to do with them. Every setting that works
// for its kind of media is required.
type Rule struct {
	Name             string    `yaml:"name" json:"name"`
	For              string    `yaml:"for" json:"for"`
	Servers          []string  `yaml:"servers" json:"servers"`
	Libraries        Libraries `yaml:"libraries" json:"libraries"`
	Manager          string    `yaml:"manager" json:"manager"`
	GracePeriod      string    `yaml:"grace_period" json:"gracePeriod"`
	MissingWatchData string    `yaml:"missing_watch_data" json:"missingWatchData"`
	NotInManager     string    `yaml:"not_in_manager" json:"notInManager"`
	StillSeeding     string    `yaml:"still_seeding" json:"stillSeeding"`
	// ReturningSeries is only for series.
	ReturningSeries string     `yaml:"returning_series" json:"returningSeries"`
	Steps           []RuleStep `yaml:"steps" json:"steps"`
	When            *Condition `yaml:"when" json:"when"`
}

func (r *Rule) kind() media.Kind {
	if r.For == "movies" {
		return media.Movie
	}
	return media.Series
}

// conditionKind is what the conditions are about.
func (r *Rule) conditionKind() media.Kind {
	if unit := r.unit(); unit != "" {
		return media.Kind(unit)
	}
	return r.kind()
}

// Validate returns the problems of all rules. Connections has the names of the
// configured connections, such as "plex/main".
func Validate(list []Rule, connections []string) []string {
	var problems []string
	seen := map[string]bool{}
	for i := range list {
		r := &list[i]
		name := fmt.Sprintf("rule %q", r.Name)
		if r.Name == "" {
			name = fmt.Sprintf("rule number %d", i+1)
			problems = append(problems, name+": name is missing")
		} else if seen[r.Name] {
			problems = append(problems, name+": name is used more than once")
		}
		seen[r.Name] = true
		for _, problem := range r.validate(connections) {
			problems = append(problems, name+": "+problem)
		}
	}
	return problems
}

func (r *Rule) validate(connections []string) []string {
	var problems []string
	choice := func(setting, value string, choices ...string) bool {
		switch {
		case value == "":
			problems = append(problems, setting+" is missing")
		case !slices.Contains(choices, value):
			problems = append(problems, fmt.Sprintf("%s must be one of: %s", setting, strings.Join(choices, ", ")))
		default:
			return true
		}
		return false
	}
	ofKind := func(kinds ...string) []string {
		var names []string
		for _, name := range connections {
			kind, _, _ := strings.Cut(name, "/")
			if slices.Contains(kinds, kind) {
				names = append(names, name)
			}
		}
		return names
	}

	validKind := choice("for", r.For, "movies", "series", "seasons", "episodes")
	parts := r.unit() != ""
	servers := ofKind("plex", "jellyfin")
	if len(r.Servers) == 0 {
		problems = append(problems, "servers is missing")
	}
	for _, server := range r.Servers {
		if !slices.Contains(servers, server) {
			problems = append(problems, "servers may only have these connections: "+strings.Join(servers, ", "))
			break
		}
	}
	problems = append(problems, r.Libraries.validate()...)
	if validKind {
		kind := "sonarr"
		if r.For == "movies" {
			kind = "radarr"
		}
		if managers := ofKind(kind); len(managers) == 0 {
			problems = append(problems, fmt.Sprintf("a rule for %s needs a %s connection", r.For, kind))
		} else {
			choice("manager", r.Manager, managers...)
		}
	}
	if r.GracePeriod == "" {
		problems = append(problems, "grace_period is missing")
	} else if _, ok := ParsePeriod(r.GracePeriod); !ok {
		problems = append(problems, "grace_period must be a length of time such as 12h, 30d, 8w, 6mo or 1y")
	}
	choice("missing_watch_data", r.MissingWatchData, "skip", "count_as_unwatched")
	// Only Sonarr knows the files of a season, and a torrent can have others too.
	notInManager, stillSeeding := []string{"skip", "delete_from_server"}, []string{"wait", "remove_torrent", "ignore"}
	if parts {
		notInManager, stillSeeding = notInManager[:1], []string{"wait", "ignore"}
	}
	choice("not_in_manager", r.NotInManager, notInManager...)
	if choice("still_seeding", r.StillSeeding, stillSeeding...) &&
		r.StillSeeding != "ignore" && len(ofKind("qbittorrent")) == 0 {
		problems = append(problems, "still_seeding must be ignore without a qbittorrent connection")
	}
	if r.has(RemoveFromSeerr) && len(ofKind("seerr")) == 0 {
		problems = append(problems, "the step remove_from_seerr needs a seerr connection")
	}
	const needsDelete = " needs the step delete, since it deletes files"
	if r.NotInManager == DeleteFromServer && !r.has(Delete) {
		problems = append(problems, "not_in_manager: delete_from_server"+needsDelete)
	}
	if r.StillSeeding == RemoveTorrent && !r.has(Delete) {
		problems = append(problems, "still_seeding: remove_torrent"+needsDelete)
	}
	if r.For == "series" {
		choice("returning_series", r.ReturningSeries, "wait", "ignore")
	} else if validKind && r.ReturningSeries != "" {
		problems = append(problems, "returning_series only works in a rule for series")
	}
	problems = append(problems, r.validateSteps()...)
	if r.When == nil {
		problems = append(problems, "when is missing")
	} else if validKind {
		problems = append(problems, r.When.validate(r.conditionKind())...)
	}
	return problems
}

const waitingForApproval = "Waiting for approval"

// State is what a rule means for a title.
type State string

// The possible states.
const (
	Leaving State = "leaving"
	Stays   State = "stays"
	// LeftOut titles would leave if it weren't for Match.Reason.
	LeftOut State = "leftOut"
)

// Match is the result of a rule for one title.
type Match struct {
	Rule  string `json:"rule"`
	State State  `json:"state"`
	// Reason says why the title is left out.
	Reason string `json:"reason,omitempty"`
	// Why and Detail say which condition matched.
	Why    string `json:"why,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Way is the number of the first way that matched a leaving title, from 1.
	Way int `json:"way,omitempty"`
	// Kept says which part of a leaving series is protected.
	Kept string `json:"kept,omitempty"`
	// Leaves is when the grace period of a leaving title is over.
	Leaves time.Time `json:"leaves,omitzero"`
	// Size is what gets free if it leaves, and otherwise its whole size.
	Size int64 `json:"size"`
	// SizeKnown is true if every file that leaves has a known size.
	SizeKnown bool `json:"-"`

	// Unit is season or episode if the rule is about parts of series. Count is
	// how many of them leave, and Ways how many in each way.
	Unit  string `json:"unit,omitempty"`
	Count int    `json:"count,omitempty"`
	Ways  []int  `json:"ways,omitempty"`
	// What names the parts that leave or are left out, and Rest the others.
	What  string      `json:"what,omitempty"`
	Rest  string      `json:"rest,omitempty"`
	Parts []PartMatch `json:"-"`

	// Since is when the grace period started, or zero if that isn't stored, and
	// Ready is true once it is over.
	Since       time.Time `json:"-"`
	Ready       bool      `json:"-"`
	LastWatched time.Time `json:"-"`
	Facts       []Setting `json:"-"`
	Trace       Trace     `json:"-"`
	// Items has the copies on media servers that the rule covers.
	Items []media.LibraryItem `json:"-"`
}

// leaves is when the grace period started, when it is over, and whether it is. If
// nothing is stored about when the rule started to match, it starts now. It
// starts again whenever someone watches the title, or what could be the same.
func (r *Rule) leaves(v *view, now time.Time) (since, leaves time.Time, ready bool) {
	grace, _ := ParsePeriod(r.GracePeriod)
	since, ok := v.title.Since[r.Name]
	if v.part != nil {
		since, ok = v.title.PartSince[media.RuleKey{Rule: r.Name, Key: v.part.Suffix()}]
	}
	if !ok {
		return time.Time{}, grace.After(now), false
	}
	for _, play := range slices.Concat(v.plays, v.guesses) {
		since = later(since, play.At)
	}
	leaves = grace.After(since)
	return since, leaves, !leaves.After(now)
}

// Warnings returns settings that are valid but probably mistakes.
func (r *Rule) Warnings(snapshot *media.Snapshot) []string {
	var libraries []string
	for _, server := range r.Servers {
		libraries = append(libraries, snapshot.Libraries[server]...)
	}
	return r.Libraries.unused(libraries)
}

// Describe returns what is known about a title that no rule covers.
func Describe(title *media.Title, now time.Time) Match {
	v := &view{title: title, library: title.Library}
	for i := range title.Managed {
		if title.Managed[i].HasFiles {
			v.managed = &title.Managed[i]
		}
	}
	v.addPlays(title.Plays)
	return v.match(now)
}

// addPlays leaves out views of an earlier copy of the title, which was removed.
// They are from before Sonarr or Radarr got it, or from before Leavarr deleted
// everything that was on the media server.
func (v *view) addPlays(plays []media.TitlePlay) {
	//
	// Until maybeStart, a view could be of an earlier copy.
	var start, maybeStart time.Time
	added := media.FirstAdded(v.library)
	if v.managed != nil {
		start, added = v.managed.Added, v.managed.Added
	}
	for _, removal := range v.title.Removed {
		before := removal.At.Before(added)
		switch {
		case len(removal.Episodes) > 0:
		case added.IsZero(), v.managed != nil && !before, removal.Unsure && before:
			// The manager can have the title since before the copy was deleted.
			maybeStart = later(maybeStart, removal.At)
		case before:
			start = later(start, removal.At)
		}
	}
	// Until lastRemoved, an episode that Sonarr doesn't know can be one that was
	// deleted. MaybeRemoved has the same as v.removed, but of what could be
	// another title.
	var lastRemoved time.Time
	maybeRemoved := map[media.EpisodeKey]time.Time{}
	if v.managed != nil && len(v.managed.Files) > 0 {
		v.removed = map[media.EpisodeKey]time.Time{}
		for _, removal := range v.title.Removed {
			if removal.Manager != v.managed.Manager {
				continue
			}
			removed := v.removed
			if removal.Unsure {
				removed = maybeRemoved
			}
			for _, episode := range removal.Episodes {
				lastRemoved = later(lastRemoved, removal.At)
				switch file, ok := v.managed.Files[episode]; {
				case !ok || file.Added.After(removal.At):
					removed[episode] = later(removed[episode], removal.At)
				case file.Added.IsZero():
					maybeRemoved[episode] = later(maybeRemoved[episode], removal.At)
				}
			}
		}
	}
	var current []media.TitlePlay
	for _, play := range plays {
		from, to := play.Span()
		cutoff := later(start, v.removed[play.Episode])
		if to.Before(cutoff) {
			v.oldPlays = append(v.oldPlays, play)
			continue
		}
		// A session that straddles the change may belong to either copy.
		uncertain := later(maybeStart, maybeRemoved[play.Episode])
		if v.unclear(play.Episode) {
			uncertain = later(uncertain, lastRemoved)
		}
		play.Unclear = play.Unclear || v.ofOtherCopy(play) || from.Before(later(cutoff, uncertain))
		current = append(current, play)
	}
	media.MarkRestarts(v.title.Kind, current)
	for _, play := range current {
		switch {
		case play.Unclear || play.Restart:
			v.guesses = append(v.guesses, play)
		default:
			v.plays = append(v.plays, play)
		}
	}
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// ofOtherCopy reports whether a view is of a copy that the rule doesn't cover,
// or can be. If its copy is gone, it only counts for sure while the rule covers
// everything that its server has of the title.
func (v *view) ofOtherCopy(play media.TitlePlay) bool {
	if len(v.library) == 0 {
		return false
	}
	covered := func(item media.LibraryItem) bool {
		return slices.ContainsFunc(v.library, func(own media.LibraryItem) bool { return own.Server == item.Server && own.ID == item.ID })
	}
	if play.Item != "" {
		return !covered(media.LibraryItem{Server: play.Server, ID: play.Item})
	}
	left := false
	for _, item := range v.title.Library {
		if item.Server == play.Server {
			if !covered(item) {
				return true
			}
			left = true
		}
	}
	return !left
}

func (v *view) match(now time.Time) Match {
	return Match{State: Stays, Size: v.size(), LastWatched: fields["last_watched"].get(v).date, Facts: v.facts(now), Items: v.library}
}

// returning reports whether a series gets more episodes. If that isn't known,
// it counts as returning, so that nothing leaves by mistake.
func (v *view) returning(now time.Time) bool {
	return v.managed == nil || v.managed.NextEpisode.After(now) || !slices.Contains([]string{"ended", "deleted"}, v.managed.Status)
}

// Check applies the rule to one title. It returns false if the rule is not
// about this title. The rule must be valid.
func (r *Rule) Check(title *media.Title, snapshot *media.Snapshot, now time.Time) (Match, bool) {
	match, v, _ := r.check(title, snapshot, now)
	return match, v != nil
}

// check also returns what the rule sees of the title, or nil if the rule isn't
// about it, and the protections that keep a part of it.
func (r *Rule) check(title *media.Title, snapshot *media.Snapshot, now time.Time) (Match, *view, []media.Protection) {
	v := r.look(title, snapshot)
	if v == nil {
		return Match{}, nil, nil
	}
	if r.unit() != "" {
		return r.checkParts(v, snapshot, now), v, nil
	}
	match, kept := r.judge(v, snapshot, now)
	about := v.match(now)
	match.LastWatched, match.Facts, match.Items = about.LastWatched, about.Facts, about.Items
	return match, v, kept
}

// look returns what the rule sees of a title, or nil if it isn't about it.
func (r *Rule) look(title *media.Title, snapshot *media.Snapshot) *view {
	if title.Kind != r.kind() {
		return nil
	}
	v := &view{title: title, groups: snapshot.Groups, hasTorrents: snapshot.HasTorrents, knownLibrary: true}
	for _, item := range title.Library {
		if !slices.Contains(r.Servers, item.Server) {
			continue
		}
		v.library = append(v.library, item)
		v.knownLibrary = v.knownLibrary && len(item.Libraries) > 0
	}
	for i := range title.Managed {
		if item := &title.Managed[i]; item.Manager != r.Manager {
			v.elsewhere = item.Manager
		} else {
			v.twice = slices.ContainsFunc(title.Managed[:i], func(m media.ManagedItem) bool { return m.Manager == r.Manager })
			if item.HasFiles {
				v.managed = item
			}
		}
	}
	if len(v.library) == 0 && v.managed == nil {
		return nil
	}
	noWatchData := len(v.library) == 0 || slices.ContainsFunc(v.library, func(item media.LibraryItem) bool { return !snapshot.Covered[item.Server] })
	if len(v.library) > 0 && v.knownLibrary {
		var others []media.LibraryItem
		if v.library, others = r.Libraries.filter().covered(v.library); len(v.library) == 0 {
			return nil
		}
		v.shared = v.sharing(others)
	}
	v.addPlays(slices.DeleteFunc(slices.Clone(title.Plays), func(play media.TitlePlay) bool { return !slices.Contains(r.Servers, play.Server) }))
	v.watchUnsure = noWatchData && r.MissingWatchData == "skip"
	return v
}

// judge applies the rule to a title or a part of a series.
func (r *Rule) judge(v *view, snapshot *media.Snapshot, now time.Time) (Match, []media.Protection) {
	match := Match{Rule: r.Name, State: Stays, Size: v.size()}
	match.Trace = r.When.evaluate(v, now)
	if match.Trace.Result == Yes {
		match.Why, match.Detail = r.reasons(v, match.Trace, now)
	}

	manager := media.ServiceName(r.Manager)
	approved, pending := v.active(now, false), v.active(now, true)
	protected, _ := v.covers(approved)
	waiting, kept := v.covers(slices.Concat(approved, pending))
	problems := r.Problems(snapshot)
	switch {
	case match.Trace.Result == No:
		return match, kept
	case protected:
		match.Reason = "Protected"
	case waiting:
		match.Reason = waitingForApproval
	case len(problems) > 0:
		match.Reason = capital(problems[0])
	case len(v.library) == 0:
		match.Reason = "Not in any library"
	case !v.knownLibrary:
		match.Reason = "Unknown library"
	case v.title.MixedIDs():
		match.Reason = "Its ID isn't the same everywhere"
	case len(v.title.Doubles) > 0:
		match.Reason = "Another entry on " + media.ServiceName(v.title.Doubles[0]) + " could be the same title"
	case v.shared != nil:
		// Not everyone may know the name of the library.
		match.Reason = "It is also in a library on " + media.ServiceName(v.shared.Server) + " that the rule doesn't cover"
	case v.twice:
		match.Reason = "It is in " + manager + " more than once"
	case match.Trace.Result == Unknown && v.managed == nil:
		match.Reason = "Not in " + manager
	case v.watchUnsure && r.When.usesWatching():
		match.Reason = "Missing watch data"
	case match.Trace.Result == Unknown && v.title.Kind == media.Series && slices.ContainsFunc(slices.Concat(v.plays, v.guesses), func(play media.TitlePlay) bool { return v.unclear(play.Episode) }) && r.When.usesWatching():
		match.Reason = "Someone watched an episode that " + manager + " doesn't know"
	case match.Trace.Result == Unknown && len(v.guesses) > 0 && r.When.usesWatching():
		match.Reason = "Not known which of its views count"
	case match.Trace.Result == Unknown && v.watchedOnSeveral() && r.When.uses(func(field string) bool { return slices.Contains(episodeFields, field) }):
		match.Reason = "Watched on several servers, which could number its episodes differently"
	case match.Trace.Result == Unknown && r.numberedOtherwise(v) != "":
		match.Reason = media.ServiceName(r.numberedOtherwise(v)) + " and " + manager + " don't have the same episodes"
	case match.Trace.Result == Unknown && v.managed != nil && len(r.allWatchedOn(v.title)) > 0:
		match.Reason = media.ServiceName(r.allWatchedOn(v.title)[0]) + " has other files now than when it was watched"
	case match.Trace.Result == Unknown:
		match.Reason = "Missing data"
	case v.managed == nil && v.elsewhere != "":
		match.Reason = "Not in " + manager + ", but in " + media.ServiceName(v.elsewhere)
	case v.managed == nil && r.NotInManager == "skip":
		match.Reason = "Not in " + manager
	case v.managed == nil && v.title.ManagerID() == 0:
		match.Reason = "Not known whether it is in " + manager
	case r.StillSeeding != "ignore" && v.torrentsUnknown():
		match.Reason = "Not known whether it is still seeding"
	case r.StillSeeding == "wait" && slices.ContainsFunc(v.title.Torrents, func(t media.Torrent) bool { return t.Seeding }):
		match.Reason = "Still seeding"
	case r.StillSeeding == "remove_torrent" && inTwoClients(v.title.Torrents):
		match.Reason = "Its torrent is in more than one torrent client"
	case r.ReturningSeries == "wait" && v.managed == nil:
		match.Reason = "Not known whether more episodes are coming"
	case r.ReturningSeries == "wait" && v.returning(now):
		match.Reason = "More episodes are coming"
	}
	if match.Reason != "" {
		match.State = LeftOut
		return match, kept
	}
	match.State, match.Way = Leaving, 1
	match.Since, match.Leaves, match.Ready = r.leaves(v, now)
	if r.When.Any != nil {
		match.Way += slices.IndexFunc(match.Trace.Children, func(t Trace) bool { return t.Result == Yes })
	}
	if len(kept) > 0 {
		match.Kept = keptText(kept)
	}
	match.Size, match.SizeKnown = v.leavingSize(kept)
	return match, kept
}

// UsesTorrents reports whether it matters to the rule what the torrents do.
func (r *Rule) UsesTorrents() bool {
	return r.StillSeeding != "ignore" || r.When.uses(func(field string) bool { return slices.Contains(torrentFields, field) })
}

// UsesRequests reports whether it matters to the rule who requested a title.
func (r *Rule) UsesRequests() bool {
	return r.When.uses(func(field string) bool { return slices.Contains(requestFields, field) })
}

// torrentsUnknown reports whether the title could be from more torrents.
func (v *view) torrentsUnknown() bool {
	return slices.ContainsFunc(v.title.Managed, func(item media.ManagedItem) bool { return item.DownloadsUnknown })
}

// inTwoClients reports whether two clients have the same torrent. It isn't
// known then which of them the files are from.
func inTwoClients(list []media.Torrent) bool {
	seen := map[string]bool{}
	for _, torrent := range list {
		hash := strings.ToLower(torrent.Hash)
		if seen[hash] {
			return true
		}
		seen[hash] = true
	}
	return false
}
