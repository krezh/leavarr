package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	// listTries is how often a list is read if it changes meanwhile.
	listTries = 5
	// listPause is how long to wait before that, since a scan or an import often
	// changes several entries.
	listPause = 3 * time.Second
)

// errListChanged means that a list changed between two of its pages, so that
// something in it could be missing.
var errListChanged = errors.New("the list keeps changing while it loads")

// pages reads a list that a service returns in pages.
type pages[T any] struct {
	// fetch returns the page that starts at an index, and how many entries there
	// are in all pages, or -1 if the service doesn't say that.
	fetch func(start int) (page []T, total int, err error)
	// fetchIDs is a faster fetch of entries that only need their ID, to see if
	// the list is still the same. Without it, fetch does that.
	fetchIDs func(start int) (page []T, total int, err error)
	// id identifies an entry. Empty means that it has none.
	id func(entry *T) string
	// size is how many entries a full page has.
	size int
}

// all returns the whole list. Several changes at once can hide that an entry
// moved between two pages, so a list with more than one page has to be the same
// two times in a row. If it changes, it is read again after a pause.
func (p pages[T]) all(ctx context.Context, pause time.Duration) ([]T, error) {
	same := func(a, b T) bool { return p.id(&a) == p.id(&b) }
	var before []T
	beforeHasAll := false
	for range listTries {
		fetch, hasAll := p.fetch, true
		if beforeHasAll && p.fetchIDs != nil {
			fetch, hasAll = p.fetchIDs, false
		}
		list, count, err := p.once(fetch)
		switch {
		case err == nil && hasAll && count == 1:
			return list, nil
		case err == nil && before != nil && slices.EqualFunc(before, list, same):
			if hasAll {
				return list, nil
			}
			return before, nil
		case err == nil && before == nil:
			before, beforeHasAll = list, hasAll
			continue
		case err == nil:
			before, beforeHasAll = list, hasAll
		case errors.Is(err, errListChanged):
			before, beforeHasAll = nil, false
		default:
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
	}
	return nil, errListChanged
}

// once reads the list one time, and returns how many pages it had. Every page
// starts with the last entry of the page before it. If that is another one,
// entries moved between the pages.
func (p pages[T]) once(fetch func(start int) ([]T, int, error)) (list []T, count int, err error) {
	seen, known := map[string]bool{}, 0
	for {
		count++
		page, total, err := fetch(max(len(list)-1, 0))
		if err != nil {
			return nil, count, err
		}
		full := len(page) >= p.size
		if len(list) > 0 {
			last := p.id(&list[len(list)-1])
			if total != known || len(page) == 0 || last == "" || p.id(&page[0]) != last {
				return nil, count, errListChanged
			}
			page = page[1:]
		}
		known = total
		for i := range page {
			id := p.id(&page[i])
			if seen[id] {
				return nil, count, errListChanged
			}
			if id != "" {
				seen[id] = true
			}
		}
		list = append(list, page...)
		switch {
		case total >= 0 && len(list) >= total, total < 0 && !full:
			return list, count, nil
		case total < 0:
			return nil, count, errors.New("the service didn't say how many entries there are")
		case len(page) == 0:
			return nil, count, fmt.Errorf("got %d of %d entries", len(list), total)
		}
	}
}
