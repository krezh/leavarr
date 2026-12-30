package rules

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/krezh/leavarr/internal/media"
)

// Libraries chooses libraries by name. A pattern is a glob with * and ?, or a
// regular expression between slashes. Case doesn't matter.
type Libraries struct {
	Include []string `yaml:"include" json:"include,omitempty"`
	Exclude []string `yaml:"exclude" json:"exclude,omitempty"`
}

func compilePattern(pattern string) (*regexp.Regexp, error) {
	if len(pattern) > 2 && strings.HasPrefix(pattern, "/") && strings.HasSuffix(pattern, "/") {
		return regexp.Compile("(?i)" + pattern[1:len(pattern)-1])
	}
	glob := strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(pattern))
	return regexp.Compile("(?is)^" + glob + "$")
}

// compilePatterns skips invalid patterns, which validate reports.
func compilePatterns(patterns []string) []*regexp.Regexp {
	var list []*regexp.Regexp
	for _, pattern := range patterns {
		if compiled, err := compilePattern(pattern); err == nil {
			list = append(list, compiled)
		}
	}
	return list
}

// validate doesn't quote patterns, since any value can be a misplaced secret.
func (l *Libraries) validate() []string {
	if len(l.Include) == 0 && len(l.Exclude) == 0 {
		return []string{"libraries is missing, it needs include, exclude or both"}
	}
	var problems []string
	for _, list := range []struct {
		name     string
		patterns []string
	}{{"include", l.Include}, {"exclude", l.Exclude}} {
		for i, pattern := range list.patterns {
			if pattern == "" || pattern == "//" {
				problems = append(problems, fmt.Sprintf("libraries: %s number %d is empty", list.name, i+1))
			} else if _, err := compilePattern(pattern); err != nil {
				problems = append(problems, fmt.Sprintf("libraries: %s number %d isn't a valid regular expression", list.name, i+1))
			}
		}
	}
	return problems
}

// unused returns a warning for each pattern that matches none of the names.
func (l *Libraries) unused(names []string) []string {
	var warnings []string
	for _, pattern := range slices.Concat(l.Include, l.Exclude) {
		if compiled, err := compilePattern(pattern); err == nil && !slices.ContainsFunc(names, compiled.MatchString) {
			warnings = append(warnings, fmt.Sprintf("no library matches %q", pattern))
		}
	}
	return warnings
}

type libraryFilter struct{ include, exclude []*regexp.Regexp }

func (l *Libraries) filter() libraryFilter {
	return libraryFilter{compilePatterns(l.Include), compilePatterns(l.Exclude)}
}

// covered returns the copies of a title that are in an included library, and the
// others. One copy in an excluded library is enough to leave the title alone.
func (f libraryFilter) covered(items []media.LibraryItem) (list, others []media.LibraryItem) {
	in := func(item media.LibraryItem, patterns []*regexp.Regexp) bool {
		return slices.ContainsFunc(item.Libraries, func(name string) bool {
			return slices.ContainsFunc(patterns, func(pattern *regexp.Regexp) bool { return pattern.MatchString(name) })
		})
	}
	for _, item := range items {
		if in(item, f.exclude) {
			return nil, nil
		}
		if len(f.include) == 0 || in(item, f.include) {
			list = append(list, item)
		}
		// An item of Jellyfin can be in several libraries.
		outside := item
		outside.Libraries = nil
		for _, name := range item.Libraries {
			if len(f.include) > 0 && !in(media.LibraryItem{Libraries: []string{name}}, f.include) {
				outside.Libraries = append(outside.Libraries, name)
			}
		}
		if len(outside.Libraries) > 0 {
			others = append(others, outside)
		}
	}
	return list, others
}

// sharing returns a copy that the rule doesn't cover but that could lose its
// files with the others, or nil.
func (v *view) sharing(others []media.LibraryItem) *media.LibraryItem {
	for i := range others {
		other := &others[i]
		if v.managed != nil {
			if !v.managed.Apart(other) {
				return other
			}
		} else if slices.ContainsFunc(v.library, func(item media.LibraryItem) bool { return item.SameFiles(other) }) {
			return other
		}
	}
	return nil
}
