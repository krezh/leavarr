package rules

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

// The kinds that conditions about a part of a series are for.
const (
	seasonKind  media.Kind = "season"
	episodeKind media.Kind = "episode"
)

// maxWhys is how many reasons the history tells of one removal.
const maxWhys = 5

// PartMatch is the result of a rule for a season or an episode.
type PartMatch struct {
	media.Part
	State State
	// Reason says why it is left out, and Why which condition did or didn't
	// match.
	Reason, Why, Kept string
	Leaves            time.Time
	// Ready is true once the grace period is over.
	Ready bool
	Since time.Time
	Way   int
	Size  int64

	// episodes has those that leave, and kept what is protected.
	episodes []media.EpisodeKey
	kept     []media.Protection
}

// unit is season or episode if the rule is about parts of series.
func (r *Rule) unit() string {
	return map[string]string{"seasons": "season", "episodes": "episode"}[r.For]
}

func byEpisode(a, b media.EpisodeKey) int {
	return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Episode, b.Episode))
}

// split returns a view of every season or episode with files, oldest first.
// Specials always stay, so they aren't there.
func (v *view) split(seasons bool) []*view {
	type partFile struct {
		part media.Part
		file int
	}
	found, counted := map[media.Part]*view{}, map[partFile]bool{}
	var parts []*view
	for _, episode := range slices.SortedFunc(maps.Keys(v.managed.Files), byEpisode) {
		if episode.Season == 0 {
			continue
		}
		part, file := media.PartOf(episode, seasons), v.managed.Files[episode]
		p := found[part]
		if p == nil {
			only, managed := *v, *v.managed
			managed.Files, managed.Episodes = map[media.EpisodeKey]media.EpisodeFile{}, map[media.EpisodeKey]bool{}
			managed.Size = 0
			p = &only
			p.part, p.managed, p.plays, p.guesses = &part, &managed, nil, nil
			found[part], parts = p, append(parts, p)
		}
		p.managed.Files[episode], p.managed.Episodes[episode] = file, true
		if key := (partFile{part, file.ID}); !counted[key] {
			counted[key] = true
			p.managed.Size += file.Size
		}
	}
	for i, p := range parts {
		p.managed.LastEpisodeAdded = p.managed.LastFileAdded()
		p.managed.Downloaded = p.managed.LastEpisodeAdded
		p.newer = len(parts) - 1 - i
	}
	for i, play := range slices.Concat(v.plays, v.guesses) {
		p := found[media.PartOf(play.Episode, seasons)]
		switch {
		case v.unclear(play.Episode):
			for _, p := range parts {
				p.guesses = append(p.guesses, play)
			}
		case p == nil:
		case i < len(v.plays):
			p.plays = append(p.plays, play)
		default:
			p.guesses = append(p.guesses, play)
		}
	}
	return parts
}

// unclear reports whether Sonarr doesn't know the episode of a view, such as
// when a media server numbers the episodes in another way.
func (v *view) unclear(episode media.EpisodeKey) bool {
	if v.managed == nil || v.managed.Known == nil {
		return !episode.Numbered()
	}
	return !v.managed.Known[episode]
}

// checkParts applies the rule to every part of a series.
func (r *Rule) checkParts(v *view, snapshot *media.Snapshot, now time.Time) Match {
	match := v.match(now)
	match.Rule, match.Unit = r.Name, r.unit()
	if v.managed == nil {
		match.State, match.Reason = LeftOut, "Not in "+media.ServiceName(r.Manager)
		if v.elsewhere != "" {
			match.Reason += ", but in " + media.ServiceName(v.elsewhere)
		}
		return match
	}
	for _, p := range v.split(match.Unit == "season") {
		result, kept := r.judge(p, snapshot, now)
		part := PartMatch{
			Part: *p.part, State: result.State, Reason: result.Reason, Why: result.Why, Kept: result.Kept, Leaves: result.Leaves,
			Ready: result.Ready, Since: v.title.PartSince[media.RuleKey{Rule: r.Name, Key: p.part.Suffix()}], Way: result.Way, Size: p.managed.Size, kept: kept,
		}
		if part.State == Stays {
			part.Why = r.stays(p, result.Trace, now)
		}
		if part.State == Leaving {
			protected := p.filesOf(kept)
			for episode, file := range p.managed.Files {
				if _, ok := protected[file.ID]; !ok {
					part.episodes = append(part.episodes, episode)
				}
			}
		}
		match.Parts = append(match.Parts, part)
	}
	files, _ := v.leaving(match.going(false))
	counted := map[int]bool{}
	for i := range match.Parts {
		part := &match.Parts[i]
		if part.State != Leaving {
			continue
		}
		if leaving := v.among(files, part.episodes); len(leaving) > 0 {
			part.Size = sizeOnce(leaving, counted)
		} else {
			part.State, part.Reason, part.Leaves, part.Ready, part.Way = LeftOut, "In one file with an episode that stays", time.Time{}, false, 0
		}
	}
	match.summarize(v, match.going(false))
	return match
}

// sizeOnce adds up the sizes of files that weren't counted before, since a file
// can have episodes of several parts.
func sizeOnce(files map[int]int64, counted map[int]bool) int64 {
	var sum int64
	for id, size := range files {
		if !counted[id] {
			counted[id] = true
			sum += size
		}
	}
	return sum
}

// among returns those of the files that have one of the episodes.
func (v *view) among(files map[int]int64, episodes []media.EpisodeKey) map[int]int64 {
	list := map[int]int64{}
	for _, episode := range episodes {
		id := v.managed.Files[episode].ID
		if size, ok := files[id]; ok {
			list[id] = size
		}
	}
	return list
}

// leaving returns the files in which every episode leaves with these parts, and
// the manager's IDs of their episodes.
func (v *view) leaving(parts []PartMatch) (files map[int]int64, episodes []int) {
	going, stays := map[media.EpisodeKey]bool{}, map[int]bool{}
	for _, part := range parts {
		for _, episode := range part.episodes {
			going[episode] = true
		}
	}
	for episode, file := range v.managed.Files {
		if !going[episode] {
			stays[file.ID] = true
		}
	}
	files = map[int]int64{}
	for _, file := range v.managed.Files {
		if !stays[file.ID] {
			files[file.ID], episodes = file.Size, append(episodes, file.EpisodeID)
		}
	}
	slices.Sort(episodes)
	return files, slices.Compact(episodes)
}

// going returns the parts that leave, or only those whose time is up.
func (m *Match) going(ready bool) []PartMatch {
	return slices.DeleteFunc(slices.Clone(m.Parts), func(p PartMatch) bool { return p.State != Leaving || (ready && !p.Ready) })
}

func partsOf(list []PartMatch) []media.Part {
	var parts []media.Part
	for _, p := range list {
		parts = append(parts, p.Part)
	}
	return parts
}

func verb(count int, word string) string {
	if count == 1 {
		return " " + word + "s"
	}
	return " " + word
}

// summarize says what the parts mean for the series.
func (m *Match) summarize(v *view, going []PartMatch) {
	m.Count = len(going)
	if m.Count == 0 {
		var out []PartMatch
		for _, p := range m.Parts {
			if p.State == LeftOut && (len(out) == 0 || out[0].Reason == p.Reason) {
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			m.State, m.Reason, m.What = LeftOut, out[0].Reason, capital(media.PartsText(partsOf(out)))
		}
		return
	}
	files, _ := v.leaving(going)
	m.State, m.Leaves, m.Ways = Leaving, time.Time{}, nil
	m.Size, m.SizeKnown = sumOf(files)
	leaves := map[media.Part]bool{}
	var kept []media.Protection
	for _, p := range going {
		leaves[p.Part], kept = true, append(kept, p.kept...)
		if m.Leaves.IsZero() || p.Leaves.Before(m.Leaves) {
			m.Leaves = p.Leaves
		}
		for len(m.Ways) < p.Way {
			m.Ways = append(m.Ways, 0)
		}
		m.Ways[p.Way-1]++
	}
	m.Kept = keptText(kept)
	var rest []media.Part
	newest := true
	for _, p := range m.Parts {
		if !leaves[p.Part] {
			rest = append(rest, p.Part)
		} else if len(rest) > 0 {
			newest = false
		}
	}
	m.What, m.Rest = capital(media.PartsText(partsOf(going))), media.PartsText(rest)
	m.Why = m.What + verb(m.Count, "leave")
	switch {
	case len(rest) == 0:
		m.Detail = "The series itself stays"
	case m.Unit == "episode" && newest && len(rest) == 1:
		m.Detail = "The newest episode stays"
	case m.Unit == "episode" && newest:
		m.Detail = "The newest " + m.Rest + " stay"
	default:
		m.Detail = capital(m.Rest) + verb(len(rest), "stay")
	}
}

// Suffix identifies the parts that leave. It is empty for a whole title.
func (m *Match) Suffix() string {
	var suffix strings.Builder
	for _, p := range m.going(false) {
		suffix.WriteString(p.Suffix())
	}
	return suffix.String()
}

// Due returns the match and the plan if the time of the title is up. Of a rule
// about parts, both only have the parts whose time is up.
func (r *Rule) Due(title *media.Title, snapshot *media.Snapshot, now time.Time) (Match, *Plan) {
	match, v, kept := r.check(title, snapshot, now)
	if v == nil || match.State != Leaving {
		return match, nil
	}
	if match.Unit == "" {
		if !match.Ready {
			return match, nil
		}
		return match, r.plan(v, kept, snapshot)
	}
	ready := match.going(true)
	// A file waits until every episode in it is due.
	files, _ := v.leaving(ready)
	ready = slices.DeleteFunc(ready, func(p PartMatch) bool { return len(v.among(files, p.episodes)) == 0 })
	counted := map[int]bool{}
	for i := range ready {
		ready[i].Size = sizeOnce(v.among(files, ready[i].episodes), counted)
	}
	if len(ready) == 0 {
		return match, nil
	}
	match.summarize(v, ready)
	match.Parts, match.Ready = ready, true
	match.What = capital(media.ExactText(partsOf(ready)))
	match.Why, match.Detail = match.What, ""
	if text := whys(ready); text != "" {
		match.Why += ". " + text
	}
	return match, r.planParts(v, ready, true)
}

// whys says why the parts leave, or nothing if there are too many reasons.
func whys(parts []PartMatch) string {
	var texts []string
	byWhy := map[string][]media.Part{}
	for _, p := range parts {
		if byWhy[p.Why] == nil {
			texts = append(texts, p.Why)
		}
		byWhy[p.Why] = append(byWhy[p.Why], p.Part)
	}
	if len(texts) == 1 {
		return texts[0]
	}
	if len(texts) > maxWhys {
		return ""
	}
	for i, text := range texts {
		texts[i] = capital(media.PartsText(byWhy[text])) + ": " + text
	}
	return strings.Join(texts, ". ")
}

func (r *Rule) planParts(v *view, parts []PartMatch, due bool) *Plan {
	plan := &Plan{Managed: v.managed}
	files, episodes := v.leaving(parts)
	if !r.has(Delete) || len(files) == 0 {
		return plan
	}
	manager := media.ServiceName(r.Manager)
	unmonitor, remove := "Stop monitoring "+plural(len(episodes), "episode"), "Delete "+plural(len(files), "file")
	if !due && r.unit() == "episode" && len(parts) > 1 {
		unmonitor, remove = "Stop monitoring each episode", "Delete its file"
	}
	// Otherwise Sonarr could download them again.
	plan.Actions = []Action{
		{Kind: Unmonitor, Service: r.Manager, Episodes: episodes, Text: unmonitor + " in " + manager},
		{Kind: DeleteFiles, Service: r.Manager, Files: slices.Sorted(maps.Keys(files)), Text: remove + " in " + manager},
	}
	return plan
}

// failing returns the first comparison that kept the condition from matching.
func (c *Condition) failing(trace Trace) *Condition {
	list := c.All
	if c.Any != nil {
		list = c.Any
	}
	for i := range list {
		if trace.Children[i].Result == No {
			return list[i].failing(trace.Children[i])
		}
	}
	return c
}

// stays says why a part doesn't match.
func (r *Rule) stays(v *view, trace Trace, now time.Time) string {
	c := r.When.failing(trace)
	for c.Not != nil {
		c = c.Not
	}
	if c.Field == "" {
		return ""
	}
	actual := c.compare(v, now).Actual
	switch c.Field {
	case "newer_seasons", "newer_episodes":
		word := r.unit()
		if v.newer == 0 {
			return "The newest " + word
		}
		return "Only " + plural(v.newer, "newer "+word)
	case "last_watched":
		if last := fields["last_watched"].get(v); !last.empty {
			return "Last watched " + age(last.date, now)
		}
		return "Never watched"
	case "watched_every_episode":
		if c.Other != "requested_by" || len(v.requesters()) == 0 {
			break
		}
		watched, total := v.episodesWatched(v.requesters())
		count, has := "none", " has"
		if watched > 0 {
			count = strconv.Itoa(watched)
		}
		if len(v.requesters()) > 1 {
			has = " have"
		}
		return names(v.requesters()) + has + " watched " + count + " of " + plural(total, "episode")
	case "requested", "requested_by", "watched_by", "votes", "voted_by", "episodes_watched", "play_count":
	default:
		return capital(label(c.Field)) + ": " + actual
	}
	return capital(actual)
}
