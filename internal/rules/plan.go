package rules

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

// The kinds of actions, besides the names of the steps in the config.
const (
	// Unmonitor and DeleteFiles are for the part of a series that leaves while
	// the rest is protected.
	Unmonitor        = "unmonitor"
	DeleteFiles      = "delete_files"
	Delete           = "delete"
	AddExclusion     = "add_import_exclusion"
	RemoveTorrent    = "remove_torrent"
	DeleteFromServer = "delete_from_server"
	RemoveFromSeerr  = "remove_from_seerr"
	SetProfile       = "set_quality_profile"
	AddTag           = "add_tag"
)

// Action is one thing that happens to a title when its time is up.
type Action struct {
	Kind string `json:"kind"`
	Text string `json:"text"`

	// Service is the full name of the connection that does it, or empty if every
	// Seerr does.
	Service string `json:"-"`
	// Files has the IDs of the files to delete.
	Files []int `json:"-"`
	// Episodes has the IDs of the episodes to stop monitoring.
	Episodes []int `json:"-"`
	// Value is the quality profile or the tag.
	Value string `json:"-"`
	// Hashes has the torrents to remove.
	Hashes []string `json:"-"`
	// TMDB is the title's ID in Seerr.
	TMDB int `json:"-"`
	// Item is the ID on a media server.
	Item string `json:"-"`
}

// Done says what the action did, once it is over.
func (a Action) Done() string {
	verb, rest, _ := strings.Cut(a.Text, " ")
	return map[string]string{"Stop": "Stopped", "Add": "Added", "Remove": "Removed", "Delete": "Deleted", "Change": "Changed"}[verb] + " " + rest
}

// Deletes reports whether the action deletes files of the title. A torrent has
// its own, and is only removed together with them.
func (a Action) Deletes() bool {
	return a.Kind == Delete || a.Kind == DeleteFiles || a.Kind == DeleteFromServer
}

// Plan is everything that happens to a title.
type Plan struct {
	Actions []Action
	// Managed is the title in Sonarr or Radarr, or nil if it isn't there.
	Managed *media.ManagedItem
	// Whole is false if a part of a series is protected and stays.
	Whole bool
	// OtherCopies is true if the title has copies that the rule doesn't cover.
	OtherCopies bool
}

// Deletes reports whether files are deleted.
func (p *Plan) Deletes() bool {
	return slices.ContainsFunc(p.Actions, func(a Action) bool { return a.Deletes() })
}

// Has reports whether the plan has an action of this kind.
func (p *Plan) Has(kind string) bool {
	return slices.ContainsFunc(p.Actions, func(a Action) bool { return a.Kind == kind })
}

// SizedPart is a season or an episode with the size of its files.
type SizedPart struct {
	media.Part
	Size int64
}

// Episodes returns the episodes whose files are deleted while the rest of the
// series stays.
func (p *Plan) Episodes() []media.EpisodeKey {
	if p.Whole || p.Managed == nil {
		return nil
	}
	var list []media.EpisodeKey
	for _, action := range p.Actions {
		for episode, file := range p.Managed.Files {
			if action.Kind == DeleteFiles && slices.Contains(action.Files, file.ID) {
				list = append(list, episode)
			}
		}
	}
	slices.SortFunc(list, byEpisode)
	return list
}

// Parts returns what is deleted if the rest of a series stays: seasons, and
// single episodes of those that only leave in part.
func (p *Plan) Parts() []SizedPart {
	if p.Whole || p.Managed == nil {
		return nil
	}
	deleted := map[int]bool{}
	for _, action := range p.Actions {
		for _, file := range action.Files {
			deleted[file] = true
		}
	}
	split := map[int]bool{}
	for episode, file := range p.Managed.Files {
		split[episode.Season] = split[episode.Season] || !deleted[file.ID]
	}
	var parts []SizedPart
	counted := map[int]bool{}
	for _, episode := range slices.SortedFunc(maps.Keys(p.Managed.Files), byEpisode) {
		file := p.Managed.Files[episode]
		if !deleted[file.ID] {
			continue
		}
		part := media.PartOf(episode, !split[episode.Season])
		if len(parts) == 0 || parts[len(parts)-1].Part != part {
			parts = append(parts, SizedPart{Part: part})
		}
		// Several episodes can be in one file.
		if !counted[file.ID] {
			counted[file.ID] = true
			parts[len(parts)-1].Size += file.Size
		}
	}
	return parts
}

// Decide applies the rules to a title. The first match decides, and among the
// rules that let it leave the earliest date. It is empty if no rule covers the
// title.
func Decide(list []Rule, title *media.Title, snapshot *media.Snapshot, now time.Time) []Match {
	order := []State{Leaving, LeftOut, Stays}
	var matches []Match
	for i := range list {
		if match, ok := list[i].Check(title, snapshot, now); ok {
			matches = append(matches, match)
		}
	}
	slices.SortStableFunc(matches, func(a, b Match) int {
		return cmp.Or(cmp.Compare(slices.Index(order, a.State), slices.Index(order, b.State)), a.Leaves.Compare(b.Leaves))
	})
	return matches
}

// RuleOf returns the rule that a match is of.
func RuleOf(list []Rule, match Match) *Rule {
	return &list[slices.IndexFunc(list, func(rule Rule) bool { return rule.Name == match.Rule })]
}

// Plan returns what the rule does to a title, or nil if it doesn't leave. The
// order is safe whatever the order in the config: if something fails, the title
// still matches and nothing downloads it again.
func (r *Rule) Plan(title *media.Title, snapshot *media.Snapshot, now time.Time) *Plan {
	match, v, kept := r.check(title, snapshot, now)
	if v == nil || match.State != Leaving {
		return nil
	}
	if match.Unit != "" {
		return r.planParts(v, match.going(false), false)
	}
	return r.plan(v, kept, snapshot)
}

func (r *Rule) plan(v *view, kept []media.Protection, snapshot *media.Snapshot) *Plan {
	title := v.title
	plan := &Plan{Managed: v.managed, Whole: len(kept) == 0, OtherCopies: len(v.library) < len(title.Library) ||
		slices.ContainsFunc(title.Managed, func(item media.ManagedItem) bool { return item.Manager != r.Manager && item.HasFiles })}
	add := func(a Action) { plan.Actions = append(plan.Actions, a) }
	manager := media.ServiceName(r.Manager)
	if !r.has(Delete) && v.managed == nil {
		return plan
	}
	if v.managed == nil {
		for _, item := range v.library {
			add(Action{Kind: DeleteFromServer, Service: item.Server, Item: item.ID, Text: "Delete it from " + media.ServiceName(item.Server)})
		}
	} else {
		if plan.Whole {
			for _, profile := range r.valuesOf(SetProfile) {
				add(Action{Kind: SetProfile, Service: r.Manager, Value: profile, Text: profileText(profile, manager)})
			}
			for _, tag := range r.valuesOf(AddTag) {
				add(Action{Kind: AddTag, Service: r.Manager, Value: tag, Text: tagText(tag, manager)})
			}
		}
		if r.has(AddExclusion) && plan.Whole {
			add(Action{Kind: AddExclusion, Service: r.Manager, Text: "Add an import exclusion in " + manager})
		}
		if r.StillSeeding == RemoveTorrent && r.has(Delete) && plan.Whole {
			byServer := map[string][]string{}
			for _, torrent := range v.ownTorrents(snapshot) {
				byServer[torrent.Server] = append(byServer[torrent.Server], torrent.Hash)
			}
			for _, server := range slices.Sorted(maps.Keys(byServer)) {
				hashes := byServer[server]
				slices.Sort(hashes)
				add(Action{Kind: RemoveTorrent, Service: server, Hashes: hashes, Text: "Remove " + plural(len(hashes), "torrent") + " with its files"})
				if len(hashes) > 1 {
					plan.Actions[len(plan.Actions)-1].Text = "Remove " + plural(len(hashes), "torrent") + " with their files"
				}
			}
		}
		files, episodes := v.leavingFiles(kept)
		switch {
		case !r.has(Delete):
		case plan.Whole:
			text := "Delete it from " + manager + " with its file"
			if len(files) != 1 {
				text = "Delete it from " + manager + " with its " + plural(len(files), "file")
			}
			add(Action{Kind: Delete, Service: r.Manager, Text: text})
		default:
			add(Action{Kind: Unmonitor, Service: r.Manager, Episodes: episodes, Text: "Stop monitoring " + plural(len(episodes), "episode") + " in " + manager})
			add(Action{Kind: DeleteFiles, Service: r.Manager, Files: files, Text: "Delete " + plural(len(files), "file") + " in " + manager})
		}
	}
	// Seerr has one entry for all copies of a title.
	if tmdb := title.TMDB(); r.has(RemoveFromSeerr) && plan.Whole && !plan.OtherCopies && tmdb != 0 {
		add(Action{Kind: RemoveFromSeerr, TMDB: tmdb, Text: "Remove it from Seerr"})
	}
	return plan
}

// leavingFiles returns the files that aren't kept, and their episodes.
func (v *view) leavingFiles(kept []media.Protection) (files, episodes []int) {
	if v.managed.Kind != media.Series {
		return []int{v.managed.FileID}, nil
	}
	stay := v.filesOf(kept)
	for _, file := range v.managed.Files {
		if _, ok := stay[file.ID]; !ok {
			files, episodes = append(files, file.ID), append(episodes, file.EpisodeID)
		}
	}
	slices.Sort(files)
	slices.Sort(episodes)
	return slices.Compact(files), slices.Compact(episodes)
}

// ownTorrents returns the torrents of the item that nothing else came from.
func (v *view) ownTorrents(snapshot *media.Snapshot) []media.Torrent {
	if len(v.title.Torrents) == 0 {
		return nil
	}
	own := map[string]bool{}
	for _, hash := range v.managed.Downloads {
		own[strings.ToLower(hash)] = true
	}
	for _, title := range snapshot.Titles {
		for i := range title.Managed {
			item := &title.Managed[i]
			if item.Manager == v.managed.Manager && item.ID == v.managed.ID {
				continue
			}
			for _, hash := range item.Downloads {
				delete(own, strings.ToLower(hash))
			}
		}
	}
	var list []media.Torrent
	for _, torrent := range v.title.Torrents {
		if own[strings.ToLower(torrent.Hash)] {
			list = append(list, torrent)
		}
	}
	return list
}
