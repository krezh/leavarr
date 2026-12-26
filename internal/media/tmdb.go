package media

import (
	"slices"
	"strconv"
	"strings"
)

// TMDBOf returns the TMDB ID in the keys of a title, or 0.
func TMDBOf(kind Kind, keys []string) int {
	for _, key := range keys {
		if id, ok := strings.CutPrefix(key, string(kind)+"/tmdb/"); ok {
			number, _ := strconv.Atoi(id)
			return number
		}
	}
	return 0
}

// TMDB returns the title's TMDB ID, or 0.
func (t *Title) TMDB() int { return TMDBOf(t.Kind, t.Keys()) }

// ManagerID returns the ID that Radarr or Sonarr knows the title by, or 0.
func (t *Title) ManagerID() int {
	if t.Kind != Series {
		return t.TMDB()
	}
	for _, item := range t.Library {
		if item.IDs.TVDB != 0 {
			return item.IDs.TVDB
		}
	}
	return 0
}

// MixedIDs reports whether the copies or requests have different IDs of the same
// service. They may then be of different titles, which share another ID that is
// wrong.
func (t *Title) MixedIDs() bool {
	return slices.ContainsFunc(t.Library, func(item LibraryItem) bool { return t.differs(item.IDs) }) ||
		slices.ContainsFunc(t.Managed, func(item ManagedItem) bool { return t.differs(item.IDs) }) ||
		slices.ContainsFunc(t.Requests, func(request TitleRequest) bool {
			return request.Unclear || t.differs(request.IDs) ||
				slices.ContainsFunc(t.Requests, func(other TitleRequest) bool { return request.IDs.differ(other.IDs) })
		})
}

// PossibleKeys returns the keys with those of requests that could be for another
// title.
func (t *Title) PossibleKeys() []string {
	keys := t.Keys()
	for _, request := range t.Requests {
		keys = append(keys, idKeys(t.Kind, request.IDs)...)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}
