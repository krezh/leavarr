package media

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ProtectionState says whether an admin has to approve a protection.
type ProtectionState string

// The possible states. Pending protections also keep a title.
const (
	Approved ProtectionState = "approved"
	Pending  ProtectionState = "pending"
	Denied   ProtectionState = "denied"
	// Dismissed is a denied one that isn't shown any more. It still counts, so
	// that nobody can keep a title by asking again and again.
	Dismissed ProtectionState = "dismissed"
)

// Protection keeps a title, or a part of a series, from being removed.
type Protection struct {
	ID int64
	// Keys identify the title. One in common is enough, so the protection stays
	// when a file is added again or a service changes an ID.
	Keys []string
	// Name is the title's name when it was protected.
	Name string
	// Season and Episode are nil if everything is protected.
	Season, Episode *int
	// Duration is how long it lasts from when it is approved, such as "30d".
	Duration string
	// Until is zero if the protection doesn't end or isn't approved.
	Until time.Time
	// Account and By are who protected it.
	Account, By string
	State       ProtectionState
	// DecidedBy is the admin who approved or denied it, if that was needed.
	DecidedBy string
	// Reason is why it was denied, if the admin wrote that.
	Reason string
	// Unsure is true if it could be for another title than the one it is with.
	Unsure bool
}

// Ended reports whether the protection is over.
func (p *Protection) Ended(now time.Time) bool { return !p.Until.IsZero() && !p.Until.After(now) }

// Active reports whether the protection keeps the title now.
func (p *Protection) Active(now time.Time) bool { return !p.Refused() && !p.Ended(now) }

// Refused reports whether an admin denied the protection.
func (p *Protection) Refused() bool { return p.State == Denied || p.State == Dismissed }

// Includes reports whether the other one is about the same part or less.
func (p *Protection) Includes(other *Protection) bool {
	return p.Season == nil || p.SamePart(other) ||
		(p.Episode == nil && other.Season != nil && *p.Season == *other.Season)
}

// SamePart reports whether both are about the same part of a title.
func (p *Protection) SamePart(other *Protection) bool {
	same := func(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	return same(p.Season, other.Season) && same(p.Episode, other.Episode)
}

// ErrDenied means that an admin has already denied the same request. A request
// keeps the title until it is decided, so asking again would too.
var ErrDenied = errors.New("an admin has already denied this")

// Replaces returns which earlier requests a new protection replaces, which are
// those for the same title. The accounts are those of the person.
func (p *Protection) Replaces(earlier []Protection, accounts []string) ([]Protection, error) {
	var list []Protection
	for _, old := range earlier {
		if old.State == Approved || !slices.Contains(accounts, old.Account) || Relate(p.Keys, old.Keys) != SameTitle {
			continue
		}
		if p.State == Pending && old.Refused() && old.Includes(p) {
			return nil, ErrDenied
		}
		if old.SamePart(p) {
			list = append(list, old)
		}
	}
	return list, nil
}

// ErrPartGone means that the selected title or part could not be rechecked before saving.
var ErrPartGone = errors.New("the library changed or could not be loaded")

// Exists reports whether the selected part has a file.
func (p *Protection) Exists(title *Title) bool {
	if p.Season == nil {
		return p.Episode == nil
	}
	for _, item := range title.Managed {
		for episode := range item.Files {
			if p.Covers(episode) {
				return true
			}
		}
	}
	return false
}

// Covers reports whether an episode is protected.
func (p *Protection) Covers(episode EpisodeKey) bool {
	return (p.Season == nil || *p.Season == episode.Season) && (p.Episode == nil || *p.Episode == episode.Episode)
}

// Key identifies this copy, and changes if it becomes another title.
func (i *LibraryItem) Key() string {
	return strings.Join(append([]string{itemKey(i.Server, i.ID)}, idKeys(i.Kind, i.IDs)...), " ")
}

// Key identifies this entry of the manager, and changes if it becomes another
// title.
func (m *ManagedItem) Key() string {
	id := m.IDs.TMDB
	if m.Kind == Series {
		id = m.IDs.TVDB
	}
	return fmt.Sprintf("managed/%s/%d/%d", m.Manager, m.ID, id)
}

// Keys returns everything that identifies the title, also if only a request
// knows it.
func (t *Title) Keys() []string {
	var keys []string
	for _, item := range t.Library {
		keys = append(append(keys, itemKey(item.Server, item.ID)), idKeys(item.Kind, item.IDs)...)
	}
	for _, item := range t.Managed {
		keys = append(keys, idKeys(item.Kind, item.IDs)...)
	}
	for _, request := range t.Requests {
		if !request.Unclear {
			keys = append(keys, idKeys(t.Kind, request.IDs)...)
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// SurelyProtected returns the title that each protection is surely for, by the ID
// of the protection.
func (s *Snapshot) SurelyProtected() map[int64]*Title {
	titles := map[int64]*Title{}
	for _, title := range s.Titles {
		for _, protection := range title.Protections {
			if !protection.Unsure && titles[protection.ID] == nil {
				titles[protection.ID] = title
			}
		}
	}
	return titles
}

// Protect sets the protections of every title. One can also be for a title that
// isn't listed any more, but was or could be the same as another one.
func (s *Snapshot) Protect(list []Protection) {
	byRoot := map[string][]int{}
	for i, protection := range list {
		for _, key := range protection.Keys {
			byRoot[s.root(key)] = append(byRoot[s.root(key)], i)
		}
	}
	for _, title := range s.Titles {
		title.Protections = nil
		var found []int
		for _, key := range append(title.Keys(), title.Key) {
			found = append(found, byRoot[s.root(key)]...)
		}
		slices.Sort(found)
		for _, i := range slices.Compact(found) {
			// If it isn't sure that it is the same title, only a refusal is left out.
			protection := list[i]
			protection.Unsure = Relate(title.Keys(), protection.Keys) != SameTitle
			if protection.Unsure && protection.Refused() {
				continue
			}
			title.Protections = append(title.Protections, protection)
		}
	}
}

// PendingMarker separates a kept episode key from the request awaiting approval.
const PendingMarker = "/pending/"

// PendingSuffix identifies the episode markers to preserve on approval.
func (p Protection) PendingSuffix() string { return fmt.Sprintf("%s%d", PendingMarker, p.ID) }
