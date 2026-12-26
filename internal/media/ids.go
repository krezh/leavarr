package media

import (
	"cmp"
	"strconv"
	"strings"
)

// PublicIDs identify a title for other programs. Unknown ones are left out.
type PublicIDs struct {
	TMDB int    `json:"tmdb,omitempty"`
	TVDB int    `json:"tvdb,omitempty"`
	IMDB string `json:"imdb,omitempty"`
}

// PublicIDsOf returns the kind and the IDs in the keys of a title. The kind is
// empty if there are no IDs.
func PublicIDsOf(keys []string) (Kind, PublicIDs) {
	var kind Kind
	var ids PublicIDs
	for _, key := range keys {
		parts := strings.SplitN(key, "/", 3)
		if len(parts) != 3 || (parts[0] != string(Movie) && parts[0] != string(Series)) {
			continue
		}
		kind = Kind(parts[0])
		number, _ := strconv.Atoi(parts[2])
		switch parts[1] {
		case "tmdb":
			ids.TMDB = cmp.Or(ids.TMDB, number)
		case "tvdb":
			ids.TVDB = cmp.Or(ids.TVDB, number)
		case "imdb":
			ids.IMDB = cmp.Or(ids.IMDB, parts[2])
		}
	}
	return kind, ids
}
