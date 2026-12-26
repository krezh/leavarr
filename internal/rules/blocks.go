package rules

import (
	"slices"

	"github.com/krezh/leavarr/internal/media"
)

var kindsOfRules = []string{"movies", "series", "seasons", "episodes"}

// Field is what the rule editor has to know about a field.
type Field struct {
	Type string `json:"type"`
	// For has the kinds of rules that can use it.
	For []string `json:"for"`
}

// Fields returns every field by name.
func Fields() map[string]Field {
	list := map[string]Field{}
	for name, f := range fields {
		entry := Field{Type: string(f.valueType)}
		for _, kind := range kindsOfRules {
			if works(name, (&Rule{For: kind}).conditionKind()) {
				entry.For = append(entry.For, kind)
			}
		}
		list[name] = entry
	}
	return list
}

// Steps returns the kinds of rules that can have each step.
func Steps() map[string][]string {
	list := map[string][]string{}
	for _, kind := range kindsOfRules {
		for _, step := range (&Rule{For: kind}).possibleSteps() {
			list[step] = append(list[step], kind)
		}
	}
	return list
}

// WayCounts returns how many titles or parts leave in each way.
func (r *Rule) WayCounts(matches []Match) []int {
	counts := make([]int, len(r.When.ways()))
	for _, match := range matches {
		switch {
		case match.State != Leaving:
		case match.Unit == "":
			counts[match.Way-1]++
		default:
			for i, count := range match.Ways {
				counts[i] += count
			}
		}
	}
	return counts
}

// LibrariesOf returns the libraries that have titles of a kind, by server.
func LibrariesOf(snapshot *media.Snapshot, kind media.Kind) map[string][]string {
	list := map[string][]string{}
	for _, title := range snapshot.Titles {
		if title.Kind != kind {
			continue
		}
		for _, item := range title.Library {
			for _, name := range item.Libraries {
				if !slices.Contains(list[item.Server], name) {
					list[item.Server] = append(list[item.Server], name)
				}
			}
		}
	}
	for _, names := range list {
		slices.Sort(names)
	}
	return list
}
