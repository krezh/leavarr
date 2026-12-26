package rules

import (
	"maps"
	"slices"
	"testing"
)

func TestHelp(t *testing.T) {
	for name, test := range map[string]struct {
		names []string
		help  map[string]string
	}{
		"fields":      {slices.Sorted(maps.Keys(fields)), fieldHelp},
		"comparisons": {slices.Sorted(maps.Keys(comparisons)), comparisonHelp},
		"steps":       {slices.Sorted(slices.Values(steps)), stepHelp},
	} {
		if explained := slices.Sorted(maps.Keys(test.help)); !slices.Equal(explained, test.names) {
			t.Errorf("%s: explained %v, want %v", name, explained, test.names)
		}
	}
}
