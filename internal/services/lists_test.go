package services

import (
	"errors"
	"slices"
	"testing"
)

func TestPages(t *testing.T) {
	for name, tt := range map[string]struct {
		// lists has what the service has at each request. The last one stays.
		lists   []string
		unknown bool
		want    string
		err     error
	}{
		"same":            {[]string{"abcdefg"}, false, "abcdefg", nil},
		"no total":        {[]string{"ab"}, true, "ab", nil},
		"empty":           {[]string{""}, false, "", nil},
		"one page":        {[]string{"abc"}, false, "abc", nil},
		"one swapped":     {[]string{"abcdefg", "bcdefgh"}, false, "bcdefgh", nil},
		"became shorter":  {[]string{"abcdefg", "abcdef"}, false, "abcdef", nil},
		"became longer":   {[]string{"abcdefg", "abcdefgh"}, false, "abcdefgh", nil},
		"moved to before": {[]string{"abcdefg", "dabcefg"}, false, "dabcefg", nil},
		// The first two pages are abc and ce, so that d is missing.
		"hidden change":   {[]string{"abcd", "dbce"}, false, "dbce", nil},
		"twice on a page": {[]string{"aab"}, false, "", errListChanged},
		"always changes":  {slices.Repeat([]string{"abcdefg", "bcdefga"}, 10), false, "", errListChanged},
	} {
		asked := 0
		list, err := pages[rune]{
			fetch: func(start int) ([]rune, int, error) {
				all := []rune(tt.lists[min(asked, len(tt.lists)-1)])
				asked++
				total := len(all)
				if tt.unknown {
					total = -1
				}
				return slices.Clone(all[min(start, len(all)):min(start+3, len(all))]), total, nil
			},
			id:   func(entry *rune) string { return string(*entry) },
			size: 3,
		}.all(t.Context(), 0)
		if string(list) != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("%s: %q, %v", name, string(list), err)
		}
	}
}
