package media

import (
	"slices"
	"strings"
	"time"
)

// Removal is something that Leavarr removed or tried to remove.
type Removal struct {
	ID   int64
	Keys []string
	Name string
	Year int
	Kind Kind
	Rule string
	// Why says which condition matched.
	Why string
	// Size is what was freed.
	Size int64
	// Steps has what was done.
	Steps []string
	// Error says why the rest wasn't done.
	Error string
	At    time.Time
	// RequestedFrom is the Seerr connection that had the request, if there was
	// one.
	RequestedFrom string
	// RequestedAgain is when an admin requested it again, or zero.
	RequestedAgain time.Time
	// InSeerr is true while the files are gone but Seerr still has to forget
	// the title.
	InSeerr bool
	// Deleted is true if files were deleted, even if a later step failed.
	Deleted bool
	// Manager is the Sonarr or Radarr that had the title, or empty if only a
	// media server had it.
	Manager string
	// Episodes has the episodes that were deleted, or nothing if everything was.
	Episodes []EpisodeKey
	// SeenAt is when the data that led to the removal started to load. Whoever
	// requested the title later wants it back.
	SeenAt time.Time
	// Unsure is true if it could be of another title than the one it is with.
	Unsure bool
}

// Finished says that a rule did everything it does to a title.
type Finished struct {
	Keys []string
	// Manager is as in Removal.
	Manager string
	At      time.Time
}

// SetRemoved tells every title what was deleted of it before.
func (s *Snapshot) SetRemoved(list []Removal) {
	byKey := map[string][]int{}
	for i, removal := range list {
		for _, key := range removal.Keys {
			byKey[key] = append(byKey[key], i)
		}
	}
	for _, title := range s.Titles {
		title.Removed = nil
		for _, i := range indexesOf(title, byKey) {
			if relation := Relate(title.Keys(), list[i].Keys); relation != Unrelated {
				removal := list[i]
				removal.Unsure = relation != SameTitle
				title.Removed = append(title.Removed, removal)
			}
		}
	}
}

// Whole reports whether everything that a rule covered was deleted.
func (r *Removal) Whole() bool { return r.Deleted && len(r.Episodes) == 0 }

// Relation says whether two lists of keys are of the same title.
type Relation int

// The possible relations. A media server can give its item's ID to another
// title, so that one alone only makes it possible.
const (
	Unrelated Relation = iota
	MaybeSame
	SameTitle
)

// Relate compares the keys of two titles. It is only sure that they are the same
// if they share an ID of a service such as TMDB and no other one contradicts it,
// or if neither has such an ID.
func Relate(a, b []string) Relation {
	if !slices.ContainsFunc(a, func(key string) bool { return slices.Contains(b, key) }) {
		return Unrelated
	}
	idsA, idsB := serviceIDs(a), serviceIDs(b)
	same, other := false, false
	for service, ids := range idsB {
		if len(idsA[service]) == 0 {
			continue
		}
		for _, id := range slices.Concat(ids, idsA[service]) {
			has := slices.Contains(ids, id) && slices.Contains(idsA[service], id)
			same, other = same || has, other || !has
		}
	}
	other = other || (len(idsA) > 0 && len(idsB) > 0 && kindOf(idsA) != kindOf(idsB))
	switch {
	case same && !other, len(idsA) == 0 && len(idsB) == 0:
		return SameTitle
	case other && !same:
		return Unrelated
	}
	return MaybeSame
}

// serviceIDs returns the keys with IDs of services, by kind and service.
func serviceIDs(keys []string) map[string][]string {
	ids := map[string][]string{}
	for _, key := range keys {
		if isService(key) {
			service := key[:strings.LastIndex(key, "/")]
			ids[service] = append(ids[service], key)
		}
	}
	return ids
}

func kindOf(ids map[string][]string) string {
	for service := range ids {
		kind, _, _ := strings.Cut(service, "/")
		return kind
	}
	return ""
}

func isService(key string) bool {
	kind, _, _ := strings.Cut(key, "/")
	return kind == string(Movie) || kind == string(Series)
}

// SureKeys returns the keys that can't become those of another title, or all if
// there are none.
func (t *Title) SureKeys() []string {
	keys := t.Keys()
	if sure := slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return !isService(key) }); len(sure) > 0 {
		return sure
	}
	return keys
}

// Identity changes when the title becomes another one, even if it keeps its key.
func (t *Title) Identity() string { return strings.Join(t.SureKeys(), " ") + " " + t.Name }

// HasCopy reports whether a media server lists the title or a manager has files
// of it.
func (t *Title) HasCopy() bool {
	return len(t.Library) > 0 || slices.ContainsFunc(t.Managed, func(item ManagedItem) bool { return item.HasFiles })
}

// hasCopyFrom reports whether a copy is surely from before this time. A manager
// can know a title for longer than it has the files, and a media server can
// still list the files that the manager replaced, so only the files count.
func (t *Title) hasCopyFrom(before time.Time) bool {
	early := func(at time.Time) bool { return !at.IsZero() && at.Before(before) }
	managed := false
	for _, item := range t.Managed {
		if !item.HasFiles {
			continue
		}
		managed = true
		if early(item.Downloaded) {
			return true
		}
		for _, file := range item.Files {
			if early(file.Added) {
				return true
			}
		}
	}
	return !managed && slices.ContainsFunc(t.Library, func(item LibraryItem) bool { return early(item.Added) })
}

// indexesOf returns everything that has one of the title's keys, in order.
func indexesOf(title *Title, byKey map[string][]int) []int {
	var found []int
	for _, key := range title.Keys() {
		found = append(found, byKey[key]...)
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// FirstAdded returns when the first of the copies was added, or zero if that
// isn't known of one of them.
func FirstAdded(items []LibraryItem) time.Time {
	if len(items) == 0 {
		return time.Time{}
	}
	return slices.MinFunc(items, func(a, b LibraryItem) int { return a.Added.Compare(b.Added) }).Added
}

// WithoutManaged returns the title without what one manager has.
func (t *Title) WithoutManaged(manager string, id int) *Title {
	changed := *t
	changed.Managed = slices.DeleteFunc(slices.Clone(t.Managed), func(item ManagedItem) bool { return item.Manager == manager && item.ID == id })
	return &changed
}

// WithoutItem returns the title without a copy on a media server.
func (t *Title) WithoutItem(server, id string) *Title {
	changed := *t
	changed.Library = slices.DeleteFunc(slices.Clone(t.Library), func(item LibraryItem) bool { return item.Server == server && item.ID == id })
	return &changed
}

// Collected is a title that Leavarr put in a collection.
type Collected struct{ Server, Collection, Item string }

// Owned also says exactly what that was, since another collection can get the
// same name, and another title the same ID.
type Owned struct {
	Collected
	// In is the ID of the collection.
	In string
	// Keys identify the title, as in Protection.
	Keys []string
}

// Without returns a copy of the title without the files of a manager's item.
func (t *Title) Without(manager string, files []int) *Title {
	changed := *t
	changed.Managed = nil
	for _, item := range t.Managed {
		if item.Manager == manager {
			item = item.without(files)
		}
		changed.Managed = append(changed.Managed, item)
	}
	return &changed
}

func (m ManagedItem) without(files []int) ManagedItem {
	removed := map[int]bool{}
	for _, id := range files {
		removed[id] = true
	}
	left, episodes := map[EpisodeKey]EpisodeFile{}, map[EpisodeKey]bool{}
	counted := map[int]bool{}
	for key, file := range m.Files {
		if !removed[file.ID] {
			left[key] = file
			if m.Episodes[key] {
				episodes[key] = true
			}
		} else if !counted[file.ID] {
			counted[file.ID] = true
			m.Size -= file.Size
		}
	}
	m.Files, m.Episodes, m.HasFiles = left, episodes, len(left) > 0
	return m
}
