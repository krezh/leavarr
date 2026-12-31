package services

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The second read of a list may leave out the details, but never the result.
func TestPagesWithIDs(t *testing.T) {
	type entry struct {
		id      string
		details bool
	}
	for name, tt := range map[string]struct {
		// reads has what the service has at each read. The last one stays.
		reads []string
		// want has the reads that are made: a for everything, i for only IDs.
		want string
		list string
		err  error
	}{
		"one page":               {[]string{"abc"}, "a", "abc", nil},
		"same":                   {[]string{"abcdefg"}, "ai", "abcdefg", nil},
		"changed once":           {[]string{"abcdefg", "abcdefh"}, "aia", "abcdefh", nil},
		"changed back":           {[]string{"abcdefg", "abcdefh", "abcdefg"}, "aiai", "abcdefg", nil},
		"one page later":         {[]string{"abcdefg", "abc"}, "aia", "abc", nil},
		"twice on a page":        {[]string{"abcdefg", "aab", "abcdefg"}, "aiai", "abcdefg", nil},
		"changes after checking": {[]string{"abcdefg", "abcdefh", "abcdefi", "abcdefi"}, "aiai", "abcdefi", nil},
		"always changes":         {[]string{"abcd", "abce", "abcf", "abcg", "abch"}, "aiaia", "", errListChanged},
	} {
		made := ""
		fetch := func(kind string) func(start int) ([]entry, int, error) {
			return func(start int) ([]entry, int, error) {
				if start == 0 {
					made += kind
				}
				all := tt.reads[min(len(made), len(tt.reads))-1]
				var page []entry
				for _, id := range all[start:min(start+3, len(all))] {
					page = append(page, entry{string(id), kind == "a"})
				}
				return page, len(all), nil
			}
		}
		list, err := pages[entry]{
			fetch: fetch("a"), fetchIDs: fetch("i"), size: 3,
			id: func(e *entry) string { return e.id },
		}.all(t.Context(), 0)
		got := ""
		for _, e := range list {
			got += e.id
			if !e.details {
				t.Errorf("%s: %s has no details", name, e.id)
			}
		}
		if got != tt.list || made != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("%s: %q with the reads %q, %v", name, got, made, err)
		}
	}
}

func TestJellyfinReadsDetailsOnce(t *testing.T) {
	const total = 1200
	var full, short int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		start, _ := strconv.Atoi(query.Get("startIndex"))
		limit, _ := strconv.Atoi(query.Get("limit"))
		items := []map[string]any{}
		for i := start; i < min(start+limit, total); i++ {
			item := map[string]any{"Id": strconv.Itoa(i)}
			if query.Get("fields") == "MediaSources" {
				item["MediaSources"] = []map[string]any{{"Size": i + 1}}
			}
			items = append(items, item)
		}
		if query.Has("fields") {
			full++
		} else {
			short++
		}
		if query.Get("includeItemTypes") != "Episode" || query.Get("sortBy") == "" || query.Get("recursive") != "true" {
			t.Errorf("query = %v", query)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"TotalRecordCount": total, "Items": items})
	}))
	defer server.Close()
	c := &client{base: strings.TrimRight(server.URL, "/"), http: newHTTP()}
	count := 0
	err := c.jellyfinItems(t.Context(), url.Values{"includeItemTypes": {"Episode"}, "fields": {"MediaSources"}}, func(item jellyfinItem) {
		if len(item.MediaSources) != 1 || item.MediaSources[0].Size != int64(count+1) {
			t.Errorf("item %d = %+v", count, item)
		}
		count++
	})
	if err != nil || count != total || full != 3 || short != 3 {
		t.Errorf("%d items with %d full and %d short requests, %v", count, full, short, err)
	}
}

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
