package rules

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

// keptMark is in the keys of episodes that stay while the rest of a series
// leaves. The suffix of the episode follows it.
const keptMark = "/kept"

// Count returns since when the rules match the titles, based on what was
// stored before. A title that isn't leaving loses its countdown. While a
// request waits for approval, the countdown neither stops nor starts, so asking
// again and again doesn't keep a title.
func Count(list []Rule, snapshot *media.Snapshot, before map[media.RuleKey]time.Time, now time.Time) map[media.RuleKey]time.Time {
	after := map[media.RuleKey]time.Time{}
	// marked has the kept episodes of each whole series from before.
	marked := map[media.RuleKey][]string{}
	for key := range before {
		if index := strings.LastIndex(key.Key, keptMark); index > 0 {
			whole := media.RuleKey{Rule: key.Rule, Key: key.Key[:index]}
			marked[whole] = append(marked[whole], key.Key)
		}
	}
	for _, title := range snapshot.Titles {
		for i := range list {
			added := list[i].added(title, now)
			match, ok := list[i].Check(title, snapshot, now)
			if !ok {
				continue
			}
			targets := list[i].targets(title, now)
			count := func(state State, reason, suffix string) {
				if state != Leaving && reason != waitingForApproval {
					return
				}
				t := targets[suffix]
				for _, key := range t.waiting {
					key := media.RuleKey{Rule: list[i].Name, Key: key}
					if since, ok := before[key]; ok {
						after[key] = since
					}
				}
				since, found := sinceOf(before, list[i].Name, t, added)
				if !found {
					if state != Leaving {
						return
					}
					since = now
				}
				for _, key := range slices.Concat(t.leaving, t.kept) {
					after[media.RuleKey{Rule: list[i].Name, Key: key}] = since
				}
				for _, key := range t.pending {
					key := media.RuleKey{Rule: list[i].Name, Key: key}
					if _, kept := before[key]; kept || !found {
						after[key] = since
					}
				}
				// A file can be missing for a while, and be there again once the
				// protection is over.
				for _, whole := range t.leaving {
					for _, key := range marked[media.RuleKey{Rule: list[i].Name, Key: whole}] {
						if _, id, pending := strings.Cut(strings.TrimPrefix(key, whole+keptMark), media.PendingMarker); pending {
							for _, p := range title.Protections {
								if strconv.FormatInt(p.ID, 10) != id || !p.Active(now) {
									continue
								}
								if p.State == media.Approved {
									key = strings.TrimSuffix(key, p.PendingSuffix())
								}
								after[media.RuleKey{Rule: list[i].Name, Key: key}] = since
								break
							}
							continue
						}
						if key != whole+keptMark && !slices.Contains(t.others, key) {
							key := media.RuleKey{Rule: list[i].Name, Key: key}
							after[key] = cmp.Or(after[key], before[key])
						}
					}
				}
			}
			if match.Unit == "" {
				count(match.State, match.Reason, "")
			}
			for _, part := range match.Parts {
				count(part.State, part.Reason, part.Suffix())
			}
		}
	}
	for _, title := range snapshot.Titles {
		for _, p := range title.Protections {
			if p.State == media.Pending {
				for key, since := range ProtectionMarkers(list, title, p, after) {
					key.Key += p.PendingSuffix()
					after[key] = since
				}
			}
		}
	}
	return after
}

// ProtectionMarkers identifies the running countdowns that need fresh grace
// after approval. Save these with the request while its files are still known.
func ProtectionMarkers(list []Rule, title *media.Title, p media.Protection, counts map[media.RuleKey]time.Time) map[media.RuleKey]time.Time {
	markers := map[media.RuleKey]time.Time{}
	for i := range list {
		r := &list[i]
		if r.kind() != title.Kind {
			continue
		}
		mark := func(key, suffix string) {
			k := media.RuleKey{Rule: r.Name, Key: key}
			if since, ok := counts[k]; ok {
				k.Key += keptMark + suffix
				markers[k] = since
			}
		}
		item := r.managed(title)
		if item == nil {
			for _, copy := range r.copies(title) {
				mark(copy.Key(), "")
			}
			continue
		}
		if p.Season == nil && r.unit() == "" {
			mark(item.Key(), "")
			continue
		}
		files := (&view{managed: item}).filesOf([]media.Protection{p})
		for episode, file := range item.Files {
			if _, ok := files[file.ID]; !ok {
				continue
			}
			if r.unit() == "" {
				mark(item.Key(), media.PartOf(episode, false).Suffix())
			} else {
				mark(partKey(item, episode, r.unit() == "season"), "")
			}
		}
	}
	return markers
}

func partKey(item *media.ManagedItem, episode media.EpisodeKey, season bool) string {
	return item.Key() + "/" + strconv.Itoa(episode.Episode) + media.PartOf(episode, season).Suffix()
}

// managed returns the title in the rule's manager, or nil if it has no files.
func (r *Rule) managed(title *media.Title) *media.ManagedItem {
	index := slices.IndexFunc(title.Managed, func(item media.ManagedItem) bool { return item.Manager == r.Manager && item.HasFiles })
	if index < 0 {
		return nil
	}
	return &title.Managed[index]
}

// DeletesOnServers returns the copies of a title that the rule could delete on
// the media servers themselves.
func (r *Rule) DeletesOnServers(title *media.Title) []media.LibraryItem {
	if r.NotInManager != "delete_from_server" || r.kind() != title.Kind || r.managed(title) != nil {
		return nil
	}
	return r.copies(title)
}

// copies returns the copies on media servers that the rule covers.
func (r *Rule) copies(title *media.Title) []media.LibraryItem {
	items := slices.DeleteFunc(slices.Clone(title.Library), func(item media.LibraryItem) bool { return !slices.Contains(r.Servers, item.Server) })
	covered, _ := r.Libraries.filter().covered(items)
	return covered
}

// target has the keys under which the countdown of a title or a part is stored.
// A new copy or a new episode of a season has a new key, but a better file of
// the same one doesn't.
type target struct {
	// leaving is exactly what can leave now. Waiting has the episodes that stay
	// until an admin decides, whose countdown goes on.
	leaving, waiting []string
	// kept has the protected episodes of a whole series that leaves without them,
	// and others the rest. Once a kept one can leave too, the countdown starts
	// over.
	kept, others []string
	// pending has the episodes of a whole series that stay until an admin
	// decides. Those that waited since before the countdown count as kept.
	pending []string
}

// targets returns what the rule counts, by the suffix of the part.
func (r *Rule) targets(title *media.Title, now time.Time) map[string]target {
	list, whole := map[string]target{}, target{}
	item := r.managed(title)
	if item == nil {
		for _, item := range r.copies(title) {
			whole.leaving = append(whole.leaving, item.Key())
		}
		list[""] = whole
		return list
	}
	v := &view{title: title, managed: item}
	protected, waiting := v.filesOf(v.active(now, false)), v.filesOf(v.active(now, true))
	whole.leaving = []string{item.Key()}
	for episode, file := range item.Files {
		_, stays := protected[file.ID]
		_, waits := waiting[file.ID]
		if r.unit() == "" {
			key := item.Key() + keptMark + media.PartOf(episode, false).Suffix()
			switch {
			case stays:
				whole.kept = append(whole.kept, key)
			case waits:
				whole.pending = append(whole.pending, key)
			default:
				whole.others = append(whole.others, key)
			}
			continue
		}
		suffix := media.PartOf(episode, r.unit() == "season").Suffix()
		key, part := partKey(item, episode, r.unit() == "season"), list[suffix]
		switch {
		case stays:
		case waits:
			part.waiting = append(part.waiting, key)
		default:
			part.leaving = append(part.leaving, key)
		}
		list[suffix] = part
	}
	if r.unit() == "" {
		list[""] = whole
	}
	return list
}

// added returns when what the rule covers of a title was last added, or zero if
// that isn't known. A date in the future must be wrong.
func (r *Rule) added(title *media.Title, now time.Time) time.Time {
	var dates []time.Time
	if item := r.managed(title); item != nil {
		dates = append(dates, item.Added)
	} else {
		for _, item := range r.copies(title) {
			dates = append(dates, item.Added)
		}
	}
	var last time.Time
	for _, date := range dates {
		// Countdowns are stored in seconds.
		if date = date.Truncate(time.Second); date.After(last) && !date.After(now) {
			last = date
		}
	}
	return last
}

// SetSince tells every title since when the rules match it.
func SetSince(list []Rule, snapshot *media.Snapshot, countdowns map[media.RuleKey]time.Time, now time.Time) {
	for _, title := range snapshot.Titles {
		title.Since, title.PartSince = map[string]time.Time{}, map[media.RuleKey]time.Time{}
		for i := range list {
			rule := &list[i]
			if rule.kind() != title.Kind {
				continue
			}
			added := rule.added(title, now)
			for suffix, target := range rule.targets(title, now) {
				since, ok := sinceOf(countdowns, rule.Name, target, added)
				switch {
				case !ok:
				case rule.unit() == "":
					title.Since[rule.Name] = since
				default:
					title.PartSince[media.RuleKey{Rule: rule.Name, Key: suffix}] = since
				}
			}
		}
	}
}

// sinceOf returns the latest start, if everything that leaves has one. One from
// before the title was added is of an earlier copy, so it doesn't count.
func sinceOf(countdowns map[media.RuleKey]time.Time, rule string, t target, added time.Time) (time.Time, bool) {
	for _, key := range t.others {
		if _, kept := countdowns[media.RuleKey{Rule: rule, Key: key}]; kept {
			return time.Time{}, false
		}
	}
	var latest time.Time
	for _, key := range t.leaving {
		since, ok := countdowns[media.RuleKey{Rule: rule, Key: key}]
		if _, kept := countdowns[media.RuleKey{Rule: rule, Key: key + keptMark}]; !ok || kept {
			return time.Time{}, false
		}
		if since.After(latest) {
			latest = since
		}
	}
	return latest, !latest.IsZero() && !latest.Before(added)
}
