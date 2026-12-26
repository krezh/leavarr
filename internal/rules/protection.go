package rules

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

// active returns the protections that keep the title now, without or only with
// those that wait for approval.
func (v *view) active(now time.Time, pending bool) []media.Protection {
	var list []media.Protection
	for _, p := range v.title.Protections {
		if p.Active(now) && (p.State == media.Pending) == pending {
			list = append(list, p)
		}
	}
	return list
}

// covers reports whether the protections keep the whole title, and otherwise
// which of them keep some of its files. Without the list of files it can't
// tell, so then they keep everything.
func (v *view) covers(list []media.Protection) (bool, []media.Protection) {
	var kept []media.Protection
	for _, p := range list {
		if p.Season == nil || v.managed == nil || len(v.managed.Files) == 0 {
			return true, nil
		}
		if len(v.filesOf([]media.Protection{p})) > 0 {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return false, nil
	}
	files := v.filesOf(kept)
	for _, file := range v.managed.Files {
		if _, ok := files[file.ID]; !ok {
			return false, kept
		}
	}
	return true, nil
}

// filesOf returns the sizes of the files with a protected episode, by ID.
func (v *view) filesOf(list []media.Protection) map[int]int64 {
	files := map[int]int64{}
	for episode, file := range v.managed.Files {
		if slices.ContainsFunc(list, func(p media.Protection) bool { return p.Covers(episode) }) {
			files[file.ID] = file.Size
		}
	}
	return files
}

// leavingSize returns what gets free if everything leaves that isn't kept. It
// returns false if the size of something isn't known.
func (v *view) leavingSize(kept []media.Protection) (int64, bool) {
	if v.managed == nil {
		// Two servers can show the same files, but nothing tells whether they do.
		var size int64
		known := true
		for _, item := range v.library {
			size += item.Size
			known = known && item.Size > 0
		}
		return size, known
	}
	if len(v.managed.Files) == 0 {
		return v.size(), v.managed.Size > 0
	}
	stay, files := v.filesOf(kept), map[int]int64{}
	for _, file := range v.managed.Files {
		if _, ok := stay[file.ID]; !ok {
			files[file.ID] = file.Size
		}
	}
	return sumOf(files)
}

// sumOf adds up the sizes of files. It returns false if one isn't known.
func sumOf(files map[int]int64) (int64, bool) {
	var sum int64
	known := true
	for _, size := range files {
		sum += size
		known = known && size > 0
	}
	return sum, known
}

// keptText says which parts of a series stay.
func keptText(list []media.Protection) string {
	parts := map[bool][]string{}
	for _, p := range list {
		part := "season " + strconv.Itoa(*p.Season)
		if *p.Season == 0 {
			part = "specials"
		}
		if p.Episode != nil {
			part += " episode " + strconv.Itoa(*p.Episode)
		}
		if pending := p.State == media.Pending; !slices.Contains(parts[pending], part) {
			parts[pending] = append(parts[pending], part)
		}
	}
	var sentences []string
	for _, pending := range []bool{false, true} {
		names := parts[pending]
		if len(names) == 0 {
			continue
		}
		verb := " is protected and stays"
		if len(names) > 1 || names[0] == "specials" {
			verb = " are protected and stay"
		}
		if pending {
			verb = verb[strings.LastIndex(verb, " "):] + " until an admin decides"
		}
		sentences = append(sentences, capital(join(names, "and"))+verb)
	}
	return strings.Join(sentences, ". ")
}
