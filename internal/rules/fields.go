package rules

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

type valueType string

const (
	dateType   valueType = "date"
	numberType valueType = "number"
	sizeType   valueType = "size"
	textType   valueType = "text"
	boolType   valueType = "yes/no"
	listType   valueType = "list"
	peopleType valueType = "people"
)

// entry is one element of a list. Entries without an ID equal nothing.
type entry struct{ id, name string }

// value is a field of a title. Unknown means that it can't be determined,
// which differs from an empty value such as "never watched".
type value struct {
	unknown bool
	empty   bool
	date    time.Time
	number  float64
	text    string
	yes     bool
	list    []entry
}

var unknownValue = value{unknown: true}

type field struct {
	valueType valueType
	kind      media.Kind // empty for both
	watching  bool
	get       func(*view) value
}

// view is a title as one rule sees it.
type view struct {
	title   *media.Title
	library []media.LibraryItem
	managed *media.ManagedItem
	plays   []media.TitlePlay
	// oldPlays don't count.
	oldPlays []media.TitlePlay
	// removed has when Leavarr deleted earlier files of the episodes that have a
	// file again.
	removed map[media.EpisodeKey]time.Time
	// guesses are views that may not be of this, such as those of an episode that
	// Sonarr doesn't know, or of a copy that the rule doesn't cover.
	guesses []media.TitlePlay
	// guessing is true if plays has the guesses too, and unclear episodes count
	// as the most that they can be.
	guessing bool

	groups       map[string][]media.Person
	hasTorrents  bool
	watchUnsure  bool
	knownLibrary bool
	// elsewhere is another manager that has the title.
	elsewhere string
	// twice is true if the manager has the title more than once.
	twice bool
	// shared is a copy that the rule doesn't cover but that could have the same
	// files, or nil.
	shared *media.LibraryItem

	// part is nil for a whole title. Newer is how many newer seasons or episodes
	// there are.
	part  *media.Part
	newer int
}

// partFields has the kinds for which a field works, if parts of a series need
// something else than its own kind.
var partFields = map[string][]media.Kind{
	"added":                 {media.Movie, media.Series},
	"release_date":          {media.Movie, media.Series},
	"downloaded":            {media.Movie, episodeKind},
	"episodes_watched":      {media.Series, seasonKind},
	"watched_every_episode": {media.Series, seasonKind},
	"last_episode_added":    {media.Series, seasonKind},
	"series_status":         {media.Series, seasonKind, episodeKind},
}

// torrentFields are those that depend on the torrents of a title.
var torrentFields = []string{"seeding", "seed_time", "ratio"}

// requestFields are those that depend on the requests of a title.
var requestFields = []string{"requested", "requested_by", "request_date"}

// episodeFields are those that count different episodes.
var episodeFields = []string{"episodes_watched", "watched_every_episode"}

// countedOn returns where a watched episode counts. Servers can give the same
// episode another number, so only those of one server are surely different.
func (v *view) countedOn(play media.TitlePlay) string {
	if v.guessing {
		return ""
	}
	return play.Server
}

// numberedAlike reports whether a server surely has the same episodes as the
// manager, with the same numbers. Specials don't count.
func (v *view) numberedAlike(server string) bool {
	found := false
	for _, item := range v.title.Library {
		if item.Server != server {
			continue
		}
		own := map[media.EpisodeKey]bool{}
		for episode := range item.HasEpisodes() {
			if episode.Season != 0 && (v.part == nil || episode.Season == v.part.Season || episode.Season < 0) {
				own[episode] = true
			}
		}
		if !maps.Equal(own, v.managed.Episodes) {
			return false
		}
		found = true
	}
	return found
}

// episodeOn is an episode by the server's own ID and number of it.
type episodeOn struct {
	id     string
	number media.EpisodeKey
}

// everyFile reports whether these are all episodes that a server lists now in one
// of its copies. A number can be of another episode than before, and a file can
// have been replaced. Specials don't count.
func (v *view) everyFile(server string, watched map[episodeOn]bool) bool {
	return slices.ContainsFunc(v.title.Library, func(item media.LibraryItem) bool {
		if item.Server != server || len(item.Episodes) == 0 {
			return false
		}
		for id, episodes := range item.Episodes {
			for _, episode := range episodes {
				if episode.Season != 0 && (v.part == nil || episode.Season == v.part.Season) && !watched[episodeOn{id, episode}] {
					return false
				}
			}
		}
		return true
	})
}

// allWatchedOn returns the servers where every episode of the series, or of a
// season, could have been watched, if that matters to the rule.
func (r *Rule) allWatchedOn(title *media.Title) []string {
	managed := r.managed(title)
	if title.Kind != r.kind() || managed == nil || !r.When.uses(func(field string) bool { return field == "watched_every_episode" }) {
		return nil
	}
	type viewer struct{ on, id string }
	watched := map[viewer]map[media.EpisodeKey]bool{}
	for _, play := range title.Plays {
		by := viewer{play.Server, play.By.ID}
		if watched[by] == nil {
			watched[by] = map[media.EpisodeKey]bool{}
		}
		watched[by][play.Episode] = watched[by][play.Episode] || play.Watched
	}
	var servers []string
	for _, server := range r.Servers {
		for by, episodes := range watched {
			if by.on != server || slices.Contains(servers, server) {
				continue
			}
			all, seasons := len(managed.Episodes) > 0, map[int]bool{}
			for episode := range managed.Episodes {
				before, known := seasons[episode.Season]
				seasons[episode.Season] = episodes[episode] && (before || !known)
				all = all && episodes[episode]
			}
			if all || (r.unit() != "" && slices.Contains(slices.Collect(maps.Values(seasons)), true)) {
				servers = append(servers, server)
			}
		}
	}
	return servers
}

// numberedOtherwise returns a server where every episode was watched, but that may
// have other episodes than the manager, or nothing.
func (r *Rule) numberedOtherwise(v *view) string {
	if v.managed == nil {
		return ""
	}
	for _, server := range r.allWatchedOn(v.title) {
		if !v.numberedAlike(server) {
			return server
		}
	}
	return ""
}

// watchedOnSeveral reports whether episodes were watched on more than one server.
func (v *view) watchedOnSeveral() bool {
	server := ""
	for _, play := range v.plays {
		if play.Watched && server != "" && play.Server != server {
			return true
		}
		if play.Watched {
			server = play.Server
		}
	}
	return false
}

// works reports whether conditions about this kind can use a field.
func works(name string, kind media.Kind) bool {
	if kinds, ok := partFields[name]; ok {
		return slices.Contains(kinds, kind)
	}
	f, ok := fields[name]
	return ok && (f.kind == "" || f.kind == kind)
}

var fields = map[string]field{
	"last_watched": {dateType, "", true, func(v *view) value {
		last := lastPlay(v.plays)
		return value{date: last, empty: last.IsZero()}
	}},
	"play_count": {numberType, "", true, func(v *view) value {
		return value{number: float64(len(v.plays))}
	}},
	"percent_watched": {numberType, media.Movie, true, func(v *view) value {
		var most float64
		for _, play := range v.plays {
			most = max(most, play.Percent)
		}
		return value{number: most}
	}},
	"watched_by": {peopleType, "", true, func(v *view) value {
		var list []entry
		for _, play := range v.plays {
			if play.Watched {
				list = addPerson(list, play.By)
			}
		}
		return listValue(list)
	}},
	"episodes_watched": {numberType, media.Series, true, func(v *view) value {
		seen, most, unknown := map[string]map[media.EpisodeKey]bool{}, 0, 0
		for _, play := range v.plays {
			switch at := v.countedOn(play); {
			case !play.Watched:
			case v.unclear(play.Episode):
				unknown++
			default:
				if seen[at] == nil {
					seen[at] = map[media.EpisodeKey]bool{}
				}
				seen[at][play.Episode] = true
				most = max(most, len(seen[at]))
			}
		}
		if v.guessing {
			return value{number: float64(most + unknown)}
		}
		// All of them could be of one episode that is seen already.
		return value{number: float64(max(most, min(unknown, 1)))}
	}},
	"watched_every_episode": {peopleType, media.Series, true, func(v *view) value {
		if v.managed == nil || len(v.managed.Episodes) == 0 {
			return unknownValue
		}
		type viewer struct{ id, on string }
		watched, files := map[viewer]map[media.EpisodeKey]bool{}, map[viewer]map[episodeOn]bool{}
		names, unknown := map[viewer]media.Person{}, map[viewer]int{}
		for _, play := range v.plays {
			known := v.managed.Episodes[play.Episode]
			possible := v.guessing && v.unclear(play.Episode)
			if !play.Watched || (!known && !possible) {
				continue
			}
			by := viewer{play.By.ID, v.countedOn(play)}
			if watched[by] == nil {
				watched[by], files[by] = map[media.EpisodeKey]bool{}, map[episodeOn]bool{}
				names[by] = play.By
			}
			if known {
				watched[by][play.Episode] = true
				if !play.Replaced {
					files[by][episodeOn{play.EpisodeID, play.Episode}] = true
				}
			} else {
				unknown[by]++
			}
		}
		var list []entry
		for by, episodes := range watched {
			if len(episodes)+unknown[by] >= len(v.managed.Episodes) && (v.guessing || (v.numberedAlike(by.on) && v.everyFile(by.on, files[by]))) {
				list = addPerson(list, names[by])
			}
		}
		return listValue(list)
	}},

	"added": {dateType, "", false, func(v *view) value {
		var first time.Time
		for _, item := range v.library {
			if !item.Added.IsZero() && (first.IsZero() || item.Added.Before(first)) {
				first = item.Added
			}
		}
		return knownDate(first)
	}},
	"release_date": {dateType, "", false, func(v *view) value {
		if v.managed != nil && !v.managed.Released.IsZero() {
			return value{date: v.managed.Released}
		}
		for _, item := range v.library {
			if !item.Released.IsZero() {
				return value{date: item.Released}
			}
		}
		return unknownValue
	}},
	"year": {numberType, "", false, func(v *view) value {
		return value{number: float64(v.title.Year), unknown: v.title.Year == 0}
	}},
	"genre": {listType, "", false, func(v *view) value {
		var list []entry
		if v.managed != nil {
			list = addTexts(list, v.managed.Genres)
		}
		for _, item := range v.library {
			list = addTexts(list, item.Genres)
		}
		return listValue(list)
	}},
	"rating": {numberType, "", false, func(v *view) value {
		if v.managed != nil && v.managed.Rating > 0 {
			return value{number: v.managed.Rating}
		}
		for _, item := range v.library {
			if item.Rating > 0 {
				return value{number: item.Rating}
			}
		}
		return unknownValue
	}},
	"resolution": {textType, media.Movie, false, func(v *view) value {
		if v.managed != nil && v.managed.Resolution != "" {
			return value{text: v.managed.Resolution}
		}
		for _, item := range v.library {
			if item.Resolution != "" {
				return value{text: item.Resolution}
			}
		}
		return unknownValue
	}},
	"size": {sizeType, "", false, func(v *view) value {
		size := v.size()
		return value{number: float64(size), unknown: size == 0}
	}},
	"collections": {listType, "", false, func(v *view) value {
		var list []entry
		for _, item := range v.library {
			list = addTexts(list, item.Collections)
		}
		return listValue(list)
	}},
	"labels": {listType, "", false, func(v *view) value {
		var list []entry
		for _, item := range v.library {
			list = addTexts(list, item.Labels)
		}
		return listValue(list)
	}},

	"downloaded": {dateType, media.Movie, false, managed(func(m *media.ManagedItem) value {
		return knownDate(m.Downloaded)
	})},
	"last_episode_added": {dateType, media.Series, false, managed(func(m *media.ManagedItem) value {
		return knownDate(m.LastEpisodeAdded)
	})},
	"newer_seasons": {numberType, seasonKind, false, func(v *view) value {
		return value{number: float64(v.newer)}
	}},
	"newer_episodes": {numberType, episodeKind, false, func(v *view) value {
		return value{number: float64(v.newer)}
	}},
	"tags": {listType, "", false, managed(func(m *media.ManagedItem) value {
		return listValue(addTexts(nil, m.Tags))
	})},
	"quality_profile": {textType, "", false, managed(func(m *media.ManagedItem) value {
		return value{text: m.QualityProfile, unknown: m.QualityProfile == ""}
	})},
	"monitored": {boolType, "", false, managed(func(m *media.ManagedItem) value {
		return value{yes: m.Monitored}
	})},
	"series_status": {textType, media.Series, false, managed(func(m *media.ManagedItem) value {
		return value{text: m.Status, unknown: m.Status == ""}
	})},

	"requested": {boolType, "", false, func(v *view) value {
		return value{yes: len(v.title.Requests) > 0}
	}},
	"requested_by": {peopleType, "", false, func(v *view) value {
		var list []entry
		for _, request := range v.title.Requests {
			list = addPerson(list, request.By)
		}
		return listValue(list)
	}},
	"request_date": {dateType, "", false, func(v *view) value {
		var last time.Time
		for _, request := range v.title.Requests {
			if request.At.After(last) {
				last = request.At
			}
		}
		return value{date: last, empty: last.IsZero()}
	}},

	"voted_by": {peopleType, "", false, func(v *view) value {
		var list []entry
		for _, person := range v.title.Voters() {
			list = addPerson(list, person)
		}
		return listValue(list)
	}},
	"votes": {numberType, "", false, func(v *view) value {
		return value{number: float64(len(v.title.Voters()))}
	}},

	"seeding": {boolType, "", false, torrents(func(list []media.Torrent) value {
		return value{yes: slices.ContainsFunc(list, func(t media.Torrent) bool { return t.Seeding })}
	})},
	"seed_time": {numberType, "", false, torrents(func(list []media.Torrent) value {
		return leastOf(list, func(t media.Torrent) float64 { return t.SeedTime.Hours() / 24 })
	})},
	"ratio": {numberType, "", false, torrents(func(list []media.Torrent) value {
		return leastOf(list, func(t media.Torrent) float64 { return t.Ratio })
	})},
}

func lastPlay(plays []media.TitlePlay) time.Time {
	var last time.Time
	for _, play := range plays {
		if play.At.After(last) {
			last = play.At
		}
	}
	return last
}

func managed(get func(*media.ManagedItem) value) func(*view) value {
	return func(v *view) value {
		if v.managed == nil {
			return unknownValue
		}
		return get(v.managed)
	}
}

func torrents(get func([]media.Torrent) value) func(*view) value {
	return func(v *view) value {
		if !v.hasTorrents || v.torrentsUnknown() {
			return unknownValue
		}
		return get(v.title.Torrents)
	}
}

func leastOf(list []media.Torrent, get func(media.Torrent) float64) value {
	if len(list) == 0 {
		return value{empty: true}
	}
	least := get(list[0])
	for _, torrent := range list[1:] {
		least = min(least, get(torrent))
	}
	return value{number: least}
}

func (v *view) size() int64 {
	if v.managed != nil && v.managed.Size > 0 {
		return v.managed.Size
	}
	var size int64
	for _, item := range v.library {
		size = max(size, item.Size)
	}
	return size
}

func knownDate(t time.Time) value { return value{date: t, unknown: t.IsZero()} }

func listValue(list []entry) value {
	slices.SortFunc(list, func(a, b entry) int { return cmp.Compare(a.name, b.name) })
	return value{list: list, empty: len(list) == 0}
}

func addTexts(list []entry, texts []string) []entry {
	for _, text := range texts {
		list = addEntry(list, entry{strings.ToLower(text), text})
	}
	return list
}

func addPerson(list []entry, person media.Person) []entry {
	return addEntry(list, entry{person.ID, person.Name})
}

func addEntry(list []entry, e entry) []entry {
	if slices.Contains(list, e) {
		return list
	}
	return append(list, e)
}
