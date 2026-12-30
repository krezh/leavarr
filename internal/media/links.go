package media

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Link is an ID that something could have been, or was of one title with.
type Link struct {
	// Until is when that was first not so any more, or zero if it still is.
	Until time.Time `json:",omitzero"`
	// Alike is true if both had the same file or name, so that any other ID
	// counts. Else only one that differs does.
	Alike bool `json:",omitempty"`
}

// links has the links of items on media servers by their key, and of IDs, in
// each case by the other ID.
type links map[string]map[string]Link

func (l links) add(key, other string, link Link) {
	if l[key] == nil {
		l[key] = map[string]Link{}
	}
	link.Alike = link.Alike || l[key][other].Alike
	l[key][other] = link
}

// public returns only the IDs of services.
func public(keys []string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return strings.HasPrefix(key, "item/") })
}

// addMates remembers what every item is of one title with.
func (l links) addMates(titles []*Title, at time.Time) {
	for _, t := range titles {
		keys := public(t.Keys())
		for _, item := range t.Library {
			for _, other := range keys {
				l.add(itemKey(item.Server, item.ID), other, Link{Until: at})
			}
		}
	}
}

// thing is something on a media server or in a manager.
type thing struct {
	// key is empty for what a manager has.
	key   string
	kind  Kind
	ids   IDs
	year  int
	sizes []int64
}

// alike returns the IDs that each item could have too by its files or name now.
func alike(src Sources) links {
	named, stored, sized := map[string][]thing{}, map[string][]thing{}, map[string][]thing{}
	add := func(it thing, name string, onDisk []string) {
		if strings.ContainsFunc(name, inName) {
			key := nameKey(it.kind, name, 0)
			named[key] = append(named[key], it)
		}
		for _, name := range onDisk {
			if name != "" {
				stored[string(it.kind)+"/"+name] = append(stored[string(it.kind)+"/"+name], it)
			}
		}
		for _, size := range it.sizes {
			if size > 0 {
				key := fmt.Sprint(it.kind, "/", size)
				sized[key] = append(sized[key], it)
			}
		}
	}
	for i := range src.Library {
		item := &src.Library[i]
		add(thing{itemKey(item.Server, item.ID), item.Kind, item.IDs, item.Year, item.fileSizes()}, item.Title, item.OnDisk)
	}
	for _, item := range src.Managed {
		var sizes []int64
		if item.Kind == Movie {
			sizes = []int64{item.FileSize}
		}
		add(thing{"", item.Kind, item.IDs, item.Year, sizes}, item.Title, []string{item.OnDisk})
	}

	found := links{}
	link := func(groups map[string][]thing, same func(a, b thing) bool) {
		for _, group := range groups {
			for i, a := range group {
				for j, b := range group {
					if i == j || a.key == "" || !same(a, b) {
						continue
					}
					for _, other := range idKeys(b.kind, b.ids) {
						for _, key := range append(idKeys(a.kind, a.ids), a.key) {
							if key != other {
								found.add(key, other, Link{Alike: true})
							}
						}
					}
				}
			}
		}
	}
	link(named, func(a, b thing) bool {
		years := a.kind == Series || a.year == 0 || b.year == 0 || max(a.year-b.year, b.year-a.year) <= 1
		return years && !a.ids.differ(b.ids)
	})
	link(stored, func(a, b thing) bool {
		// Many files have the same name, but not of the same size.
		known := len(a.sizes) > 0 && len(b.sizes) > 0 && !slices.Contains(a.sizes, 0) && !slices.Contains(b.sizes, 0)
		return !known || slices.ContainsFunc(a.sizes, func(size int64) bool { return slices.Contains(b.sizes, size) })
	})
	link(sized, func(_, _ thing) bool { return true })
	return found
}

// setLinks remembers what every item could have been, and until when. While a
// server is missing, nothing ends, since it isn't known what that has now.
func (s *Snapshot) setLinks(src Sources, titleOf func(item string) *Title, at time.Time) {
	now, all, ended := alike(src), links{}, at
	if src.Partial {
		ended = time.Time{}
	}
	if src.Before != nil {
		for key, others := range src.Before.Links {
			all[key] = maps.Clone(others)
		}
		all.addMates(src.Before.Titles, ended)
	}
	for key, others := range all {
		var own []string
		if t := titleOf(key); t != nil {
			own = public(t.Keys())
		}
		for other, link := range others {
			if link.Until.IsZero() {
				link.Until = ended
				others[other] = link
			}
			if !link.Alike && slices.Contains(own, other) {
				delete(others, other)
			}
		}
		if len(others) == 0 {
			delete(all, key)
		}
	}
	for key, others := range now {
		for other, link := range others {
			all.add(key, other, link)
		}
	}
	s.Links = all
}

// began is the earliest that a play can have begun, with some room for clocks
// that differ.
func (p *Play) began() time.Time {
	start := p.Start
	if start.IsZero() || start.After(p.At) {
		start = p.At.Add(-longPlay)
	}
	return start.Add(-samePlay)
}

// linked returns the IDs that something could have been when the play began.
func (s *Snapshot) linked(key string, play Play) map[string]Link {
	found := map[string]Link{}
	for other, link := range s.Links[key] {
		if link.Until.IsZero() || link.Until.After(play.began()) {
			found[other] = link
		}
	}
	return found
}

// ServerFile tells which files an episode on a media server has.
type ServerFile struct {
	Sizes []int64 `json:",omitempty"`
	// Since is when it was first seen without a file that it had before, or zero
	// if it has all of them.
	Since time.Time `json:",omitzero"`
}

// setFiles remembers since when each episode has its file. A server can keep its
// ID of the episode when the file is replaced.
func (s *Snapshot) setFiles(before *Snapshot, library []LibraryItem, at time.Time) {
	s.ServerFiles = map[string]ServerFile{}
	if before != nil {
		maps.Copy(s.ServerFiles, before.ServerFiles)
	}
	for _, item := range library {
		for id, sizes := range item.EpisodeSizes {
			if len(sizes) == 0 || slices.Contains(sizes, 0) {
				continue
			}
			key := itemKey(item.Server, id)
			file := s.ServerFiles[key]
			// The old and the new file can be there together for a while, so a play
			// could be of any that is gone.
			if slices.ContainsFunc(file.Sizes, func(size int64) bool { return !slices.Contains(sizes, size) }) {
				file.Since = at
			}
			file.Sizes = sizes
			s.ServerFiles[key] = file
		}
	}
}

// replaced reports whether the episode has another file since the play.
func (s *Snapshot) replaced(play Play) bool {
	return play.EpisodeID != "" && s.ServerFiles[itemKey(play.Server, play.EpisodeID)].Since.After(play.began())
}
