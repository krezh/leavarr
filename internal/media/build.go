package media

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
)

// samePlay is how far apart two sources can report the start or end of one play,
// and how long someone can stop during one.
const samePlay = 5 * time.Minute

// longPlay is how long a play can be of which the start or end isn't known.
const longPlay = 12 * time.Hour

type groups struct{ parent map[string]string }

func (g *groups) find(key string) string {
	parent, ok := g.parent[key]
	if !ok || parent == key {
		return key
	}
	root := g.find(parent)
	g.parent[key] = root
	return root
}

func (g *groups) join(keys []string) {
	for _, key := range keys {
		if _, ok := g.parent[key]; !ok {
			g.parent[key] = key
		}
		if a, b := g.find(keys[0]), g.find(key); a != b {
			g.parent[max(a, b)] = min(a, b)
		}
	}
}

func idKeys(kind Kind, ids IDs) []string {
	var keys []string
	if ids.TMDB > 0 {
		keys = append(keys, fmt.Sprintf("%s/tmdb/%d", kind, ids.TMDB))
	}
	if ids.TVDB > 0 {
		keys = append(keys, fmt.Sprintf("%s/tvdb/%d", kind, ids.TVDB))
	}
	if ids.IMDB != "" {
		keys = append(keys, fmt.Sprintf("%s/imdb/%s", kind, strings.ToLower(ids.IMDB)))
	}
	return keys
}

func itemKey(server, id string) string { return "item/" + server + "/" + id }

// inName reports whether a character counts when names are compared.
func inName(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

func nameKey(kind Kind, name string, year int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if inName(r) {
			b.WriteRune(r)
		}
	}
	if kind == Series {
		year = 0
	}
	return fmt.Sprintf("%s/%s/%d", kind, b.String(), year)
}

// Build combines the sources into one entry per title.
func Build(src Sources) *Snapshot {
	snapshot, _ := BuildWithConflicts(src)
	return snapshot
}

// BuildWithConflicts also returns the history rows whose episode numbers
// conflict after matching the trackers to their media servers.
func BuildWithConflicts(src Sources) (*Snapshot, map[string][]string) {
	accounts := accountsOf(src)
	people := newPeople(accounts)
	ids := &groups{parent: map[string]string{}}
	for _, item := range src.Library {
		ids.join(append([]string{itemKey(item.Server, item.ID)}, idKeys(item.Kind, item.IDs)...))
	}
	for _, item := range src.Managed {
		if keys := idKeys(item.Kind, item.IDs); len(keys) > 0 {
			ids.join(keys)
		}
	}

	titles := map[string]*Title{}
	title := func(key string, kind Kind, name string, year int) *Title {
		root := ids.find(key)
		t, ok := titles[root]
		if !ok {
			t = &Title{Key: root, Kind: kind, Name: name, Year: year}
			titles[root] = t
		}
		return t
	}

	// names has which titles have a name, those that aren't in a library too.
	names := map[string][]string{}
	addName := func(t *Title, title string, year int) {
		// The history may not know the year.
		for _, name := range []string{nameKey(t.Kind, title, year), nameKey(t.Kind, title, 0)} {
			if !slices.Contains(names[name], t.Key) {
				names[name] = append(names[name], t.Key)
			}
		}
	}
	for _, item := range src.Managed {
		keys := idKeys(item.Kind, item.IDs)
		if len(keys) == 0 {
			continue
		}
		t := title(keys[0], item.Kind, item.Title, item.Year)
		t.Managed = append(t.Managed, item)
		addName(t, item.Title, item.Year)
	}
	torrents := byHash(src.Torrents)
	for _, t := range titles {
		t.setTorrents(torrents)
	}

	for _, item := range src.Library {
		key := itemKey(item.Server, item.ID)
		t := title(key, item.Kind, item.Title, item.Year)
		t.Library = append(t.Library, item)
		addName(t, item.Title, item.Year)
	}
	markDoubles(titles)

	// The requests together can know more IDs of a title than its copies.
	requested := aliases{ids: &groups{parent: maps.Clone(ids.parent)}, titles: map[string][]*Title{}}
	for _, request := range src.Requests {
		if keys := idKeys(request.Kind, request.IDs); len(keys) > 0 {
			requested.ids.join(keys)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(titles)) {
		root := requested.ids.find(key)
		requested.titles[root] = append(requested.titles[root], titles[key])
	}
	for _, request := range src.Requests {
		found := requested.of(request.Kind, request.IDs)
		for _, t := range found {
			t.Requests = append(t.Requests, TitleRequest{
				By: people.resolve(request.By), At: request.At, Server: request.Server, IDs: request.IDs,
				Unclear: len(found) > 1 || t.differs(request.IDs),
			})
		}
	}

	snapshot := &Snapshot{Covered: src.Covered, HasTorrents: src.HasTorrents, Libraries: src.Libraries, Accounts: accounts, Former: map[string]IDs{}}
	for key, former := range src.Former {
		if _, listed := ids.parent[key]; !listed {
			snapshot.Former[key] = former
		}
	}
	reported := map[*Title][]reportedPlay{}
	known := map[string]map[string]bool{}
	numbers := episodeNumbers{}
	for index, play := range src.Plays {
		numbers.note(play)
		kind, _, _ := strings.Cut(play.Server, "/")
		if known[kind] == nil {
			known[kind] = people.having(kind)
		}
		found, unclear := []*Title(nil), false
		former, gone := snapshot.Former[itemKey(play.Server, play.ItemID)]
		if gone && play.IDs == (IDs{}) {
			with := play
			with.IDs = former
			found, unclear = placePlay(with, ids, titles, requested, names)
			// With the name of another title, it could be that one too.
			named := names[nameKey(play.Kind, play.Title, play.Year)]
			if !slices.ContainsFunc(found, func(t *Title) bool { return slices.Contains(named, t.Key) }) {
				for _, key := range named {
					found, unclear = append(found, titles[key]), true
				}
			}
		}
		if len(found) == 0 {
			found, unclear = placePlay(play, ids, titles, requested, names)
			unclear = unclear || gone
		}
		if len(found) == 0 {
			snapshot.UnplacedPlays++
		}
		for _, t := range found {
			placed := TitlePlay{
				Server:  play.Server,
				By:      people.resolve(play.By),
				Start:   play.Start,
				At:      play.At,
				Open:    play.Open,
				Percent: play.Percent,
				Watched: play.Watched,
				Episode: play.Episode,
				Unclear: unclear || play.Kind != t.Kind || t.differs(play.IDs) || t.requestsDiffer(play.IDs),
			}
			if play.ItemID != "" && t.has(play.Server, play.ItemID) {
				placed.Item = play.ItemID
			}
			reported[t] = append(reported[t], reportedPlay{TitlePlay: placed, index: index, source: play.Source, episodeID: play.EpisodeID, known: known[kind][placed.By.ID]})
		}
	}

	// Resolve every conflicting report before placing any of its copies.
	wrong := map[int]bool{}
	for t, plays := range reported {
		if t.Kind == Series {
			findConflicts(plays, wrong, numbers)
		}
	}
	for _, t := range titles {
		for i := range reported[t] {
			p := &reported[t][i]
			if t.Kind == Series && (wrong[p.index] || src.Plays[p.index].Renumbered || numbers.mixed(p.Server, p.episodeID)) {
				p.Episode = EpisodeKey{Season: NoNumber, Episode: NoNumber}
			}
		}
		t.Plays = withoutEchoes(t.Kind, reported[t])
		snapshot.Titles = append(snapshot.Titles, t)
	}
	slices.SortFunc(snapshot.Titles, func(a, b *Title) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.Year, b.Year),
			cmp.Compare(a.Key, b.Key),
		)
	})
	var conflicts map[string][]string
	for i, play := range src.Plays {
		if play.Kind == Series && play.HistoryID != "" && !play.Renumbered && (wrong[i] || numbers.mixed(play.Server, play.EpisodeID)) {
			if conflicts == nil {
				conflicts = map[string][]string{}
			}
			conflicts[play.Source] = append(conflicts[play.Source], play.HistoryID)
		}
	}
	return snapshot, conflicts
}

// byHash returns the torrents by their hash in lower case. Several clients can
// have the same one.
func byHash(list []Torrent) map[string][]Torrent {
	torrents := map[string][]Torrent{}
	for _, torrent := range list {
		hash := strings.ToLower(torrent.Hash)
		torrents[hash] = append(torrents[hash], torrent)
	}
	return torrents
}

func (t *Title) setTorrents(torrents map[string][]Torrent) {
	t.Torrents = nil
	for _, item := range t.Managed {
		for _, download := range item.Downloads {
			for _, torrent := range torrents[strings.ToLower(download)] {
				if !slices.Contains(t.Torrents, torrent) {
					t.Torrents = append(t.Torrents, torrent)
				}
			}
		}
	}
}

// WithDownloads returns the title with what each of its managed items was
// downloaded with, and the torrents of that.
func (t *Title) WithDownloads(downloads [][]string, torrents []Torrent) *Title {
	changed := *t
	changed.Managed = slices.Clone(t.Managed)
	for i := range changed.Managed {
		changed.Managed[i].Downloads = downloads[i]
	}
	changed.setTorrents(byHash(torrents))
	return &changed
}

// aliases has the titles by the IDs that their copies and requests have together.
type aliases struct {
	ids    *groups
	titles map[string][]*Title
}

// of returns every title that could have one of these IDs.
func (a aliases) of(kind Kind, ids IDs) (found []*Title) {
	for _, key := range idKeys(kind, ids) {
		for _, t := range a.titles[a.ids.find(key)] {
			if !slices.Contains(found, t) {
				found = append(found, t)
			}
		}
	}
	return found
}

// placePlay returns every title that a play could be of, and whether that isn't
// clear. The item's ID on the server changes when a file is added again, and
// another title can get it, so all IDs count. The name only does if no ID says
// what it is, for titles whose IDs aren't others. Those on the same server come
// first.
func placePlay(play Play, ids *groups, titles map[string]*Title, requested aliases, names map[string][]string) (found []*Title, unclear bool) {
	add := func(t *Title) {
		if !slices.Contains(found, t) {
			found = append(found, t)
		}
	}
	for _, key := range idKeys(play.Kind, play.IDs) {
		if t, ok := titles[ids.find(key)]; ok {
			add(t)
		}
	}
	known := len(found) > 0
	others := requested.of(play.Kind, play.IDs)
	for _, t := range others {
		if !slices.Contains(found, t) {
			add(t)
			unclear = unclear || len(others) > 1 || t.MixedIDs()
		}
	}
	known = known || (len(others) > 0 && !unclear)
	if t, ok := titles[ids.find(itemKey(play.Server, play.ItemID))]; ok && play.ItemID != "" {
		add(t)
	}
	if known || !strings.ContainsFunc(play.Title, inName) {
		return found, unclear || len(found) > 1
	}
	name := nameKey(play.Kind, play.Title, play.Year)
	if len(found) == 1 && !unclear && slices.Contains(names[name], found[0].Key) && len(names[name]) == 1 {
		return found, false
	}
	// The item has another name now, or another title has the same one, so it
	// could be another title.
	listed := len(found) > 0
	unclear = listed || (play.Kind == Movie && play.Year == 0)
	addNamed := func(name string, sure bool) {
		for _, key := range names[name] {
			t := titles[key]
			there := t.onServer(play.Server)
			// If the server doesn't list the item any more, it could be what only
			// another one has.
			if t.differs(play.IDs) || (listed && !there) {
				continue
			}
			add(t)
			unclear = unclear || !there || !sure
		}
	}
	addNamed(name, true)
	if play.Kind == Movie && play.Year != 0 && !listed {
		addNamed(nameKey(play.Kind, play.Title, play.Year-1), false)
		addNamed(nameKey(play.Kind, play.Title, play.Year+1), false)
	}
	return found, unclear || len(found) > 1
}

// ItemIDs returns the IDs of everything that the media servers list or once
// listed, by its key. The history of an episode has no IDs of its series.
func (s *Snapshot) ItemIDs() map[string]IDs {
	list := map[string]IDs{}
	if s == nil {
		return list
	}
	maps.Copy(list, s.Former)
	for _, title := range s.Titles {
		for _, item := range title.Library {
			if item.IDs != (IDs{}) {
				list[itemKey(item.Server, item.ID)] = item.IDs
			}
		}
	}
	return list
}

func (t *Title) onServer(server string) bool {
	return slices.ContainsFunc(t.Library, func(item LibraryItem) bool { return item.Server == server })
}

func (t *Title) has(server, id string) bool {
	return slices.ContainsFunc(t.Library, func(item LibraryItem) bool { return item.Server == server && item.ID == id })
}

// differs reports whether a copy of the title has another ID of the same
// service.
func (t *Title) differs(ids IDs) bool {
	return slices.ContainsFunc(t.Library, func(item LibraryItem) bool { return ids.differ(item.IDs) }) ||
		slices.ContainsFunc(t.Managed, func(item ManagedItem) bool { return ids.differ(item.IDs) })
}

// requestsDiffer reports the same of the requests.
func (t *Title) requestsDiffer(ids IDs) bool {
	return slices.ContainsFunc(t.Requests, func(request TitleRequest) bool { return ids.differ(request.IDs) })
}

// differ reports whether both know an ID of the same service, and not the same.
func (ids IDs) differ(other IDs) bool {
	return (ids.TMDB != 0 && other.TMDB != 0 && ids.TMDB != other.TMDB) ||
		(ids.TVDB != 0 && other.TVDB != 0 && ids.TVDB != other.TVDB) ||
		(ids.IMDB != "" && other.IMDB != "" && !strings.EqualFold(ids.IMDB, other.IMDB))
}

// A server can report a different parent series after renumbering an episode.
type serverEpisode struct{ server, id string }

// An empty number records a conflict. Once two reports disagree, a third
// report cannot make either one certain.
type episodeNumbers map[serverEpisode]EpisodeKey

func (numbers episodeNumbers) note(play Play) {
	if play.Kind != Series || play.EpisodeID == "" {
		return
	}
	key := serverEpisode{play.Server, play.EpisodeID}
	if play.Renumbered {
		numbers[key] = EpisodeKey{}
		for _, id := range play.PriorEpisodeIDs {
			numbers[serverEpisode{play.Server, id}] = EpisodeKey{}
		}
	} else if play.Episode.Numbered() {
		if old, ok := numbers[key]; ok && old != play.Episode {
			numbers[key] = EpisodeKey{}
		} else {
			numbers[key] = play.Episode
		}
	}
}

func (numbers episodeNumbers) mixed(server, id string) bool {
	number, ok := numbers[serverEpisode{server, id}]
	return ok && !number.Numbered()
}

// MarkRenumbered saves conflicts on every affected history row, so removing
// or correcting one row cannot make the remaining rows certain again.
func MarkRenumbered(plays, changed map[string]Play) {
	numbers := episodeNumbers{}
	for _, play := range plays {
		numbers.note(play)
	}
	for id, play := range plays {
		if play.Kind == Series && !play.Renumbered && numbers.mixed(play.Server, play.EpisodeID) {
			play.Renumbered = true
			plays[id], changed[id] = play, play
		}
	}
}

// reportedPlay is a play with what tells whether two sources report the same one.
type reportedPlay struct {
	TitlePlay
	source string
	// episodeID is the server's own ID of the episode.
	episodeID string
	index     int // index in Sources.Plays
	// known is true if the person's account on the server is known.
	known bool
}

// Span returns when the play could have been going on.
func (p *TitlePlay) Span() (from, to time.Time) {
	from, to = p.Start, p.At
	if !p.started() {
		from = p.At.Add(-longPlay)
	}
	if !p.ended() {
		to = p.At.Add(longPlay)
	}
	return from, to
}

// started reports whether the start is known. One after the end must be wrong.
func (p *TitlePlay) started() bool { return !p.Start.IsZero() && !p.Start.After(p.At) }

// ended reports whether the end is known.
func (p *TitlePlay) ended() bool { return !p.Open && !p.Start.Equal(p.At) }

// sameTime reports whether both can be of the same time, and how far apart they
// are. The start and the end have to agree if both are known, and one can't
// begin when the other has ended.
func (p *TitlePlay) sameTime(other *TitlePlay) (apart time.Duration, ok bool) {
	started, ended := p.started() && other.started(), p.ended() && other.ended()
	// An inferred start or end can make separate sessions look like they
	// overlap. Require a shared timestamp or overlap in the reported times.
	sameStart := started && p.Start.Equal(other.Start)
	sameEnd := ended && p.At.Equal(other.At)
	overlap := p.started() && other.ended() && p.Start.Before(other.At) &&
		other.started() && p.ended() && other.Start.Before(p.At)
	if !sameStart && !sameEnd && !overlap {
		return 0, false
	}
	var starts, ends time.Duration
	if started {
		starts = p.Start.Sub(other.Start).Abs()
	}
	if ended {
		ends = p.At.Sub(other.At).Abs()
	}
	return starts + ends, starts <= samePlay && ends <= samePlay
}

// otherReport reports whether both are from different sources, and could be of
// the same person on the same server.
func (p *reportedPlay) otherReport(other *reportedPlay) bool {
	return p.source != other.source && p.Server == other.Server && (p.By.ID == other.By.ID || !p.known || !other.known)
}

// nearby returns the indexes of every two plays that could have been going on at
// almost the same time, with the lower index first.
func nearby(reported []reportedPlay) iter.Seq2[int, int] {
	type span struct {
		index    int
		from, to time.Time
	}
	spans := make([]span, len(reported))
	for i := range reported {
		from, to := reported[i].Span()
		spans[i] = span{i, from, to}
	}
	slices.SortStableFunc(spans, func(a, b span) int { return a.from.Compare(b.from) })
	return func(yield func(int, int) bool) {
		for i, first := range spans {
			for _, second := range spans[i+1:] {
				if second.from.Add(-samePlay).After(first.to) {
					break
				}
				if !yield(min(first.index, second.index), max(first.index, second.index)) {
					return
				}
			}
		}
	}
}

// findConflicts marks both reports of a possible single session when their
// numbers disagree. A tracker may have no episode ID to remember it by.
func findConflicts(reported []reportedPlay, wrong map[int]bool, numbers episodeNumbers) {
	for a, b := range nearby(reported) {
		x, y := &reported[a], &reported[b]
		if x.Episode == y.Episode || !x.Episode.Numbered() || !y.Episode.Numbered() || !x.otherReport(y) ||
			(x.episodeID != y.episodeID && x.episodeID != "" && y.episodeID != "") {
			continue
		}
		from, to := x.Span()
		otherFrom, otherTo := y.Span()
		if from.Before(otherTo) && otherFrom.Before(to) {
			for _, p := range []*reportedPlay{x, y} {
				wrong[p.index] = true
				if p.episodeID != "" {
					numbers[serverEpisode{p.Server, p.episodeID}] = EpisodeKey{}
				}
			}
		}
	}
}

// maybeEcho reports whether both could be the same play from two sources.
func (p *reportedPlay) maybeEcho(kind Kind, other *reportedPlay) bool {
	if !p.otherReport(other) {
		return false
	}
	if kind == Series && p.Episode != other.Episode && p.Episode.Numbered() && other.Episode.Numbered() {
		return false
	}
	from, to := p.Span()
	otherFrom, otherTo := other.Span()
	return !from.Add(-samePlay).After(otherTo) && !otherFrom.Add(-samePlay).After(to)
}

// surelyEcho reports whether both surely are the same play from two sources, and
// how far apart their times are.
func (p *reportedPlay) surelyEcho(kind Kind, other *reportedPlay) (apart time.Duration, ok bool) {
	if !p.maybeEcho(kind, other) || p.By.ID == "" || p.By.ID != other.By.ID ||
		(kind == Series && (!p.Episode.Numbered() || p.Episode != other.Episode)) ||
		(p.Item != other.Item && p.Item != "" && other.Item != "") {
		return 0, false
	}
	return p.sameTime(&other.TitlePlay)
}

// echo is a pair of plays, by their indexes, that could be the same one.
type echo struct {
	a, b  int
	apart time.Duration
	sure  bool
}

// echoesIn returns the pairs of plays that could be the same, the surest first.
func echoesIn(kind Kind, reported []reportedPlay) []echo {
	var echoes []echo
	for a, b := range nearby(reported) {
		if !reported[a].Unclear && !reported[b].Unclear && reported[a].maybeEcho(kind, &reported[b]) {
			apart, sure := reported[a].surelyEcho(kind, &reported[b])
			echoes = append(echoes, echo{a, b, apart, sure})
		}
	}
	slices.SortFunc(echoes, func(a, b echo) int {
		return cmp.Or(cmp.Compare(a.apart, b.apart), cmp.Compare(a.a, b.a), cmp.Compare(a.b, b.b))
	})
	return echoes
}

// withoutEchoes merges the plays that two sources surely both reported. Of those
// for which that is only possible, one stays clear. Two plays from one source are
// never the same.
func withoutEchoes(kind Kind, reported []reportedPlay) []TitlePlay {
	slices.SortFunc(reported, func(a, b reportedPlay) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.source, b.source), cmp.Compare(a.By.ID, b.By.ID), cmp.Compare(a.Item, b.Item))
	})
	// Every play is in the set of the first one that is the same.
	first, sets := make([]int, len(reported)), make([][]int, len(reported))
	for i := range reported {
		first[i], sets[i] = i, []int{i}
	}
	// every reports whether something is true of each pair from two sets.
	every := func(a, b int, is func(x, y *reportedPlay) bool) bool {
		for _, x := range sets[a] {
			for _, y := range sets[b] {
				if !is(&reported[x], &reported[y]) {
					return false
				}
			}
		}
		return true
	}
	echoes := echoesIn(kind, reported)
	for _, pair := range echoes {
		a, b := min(first[pair.a], first[pair.b]), max(first[pair.a], first[pair.b])
		if !pair.sure || a == b || !every(a, b, func(x, y *reportedPlay) bool { _, sure := x.surelyEcho(kind, y); return sure }) {
			continue
		}
		for _, i := range sets[b] {
			first[i] = a
		}
		sets[a], sets[b] = append(sets[a], sets[b]...), nil
	}
	before := map[int][]int{}
	for _, pair := range echoes {
		a, b := min(first[pair.a], first[pair.b]), max(first[pair.a], first[pair.b])
		if a != b && every(a, b, func(x, y *reportedPlay) bool { return x.source != y.source }) {
			before[b] = append(before[b], a)
		}
	}
	var plays []TitlePlay
	for i, set := range sets {
		if len(set) == 0 {
			continue
		}
		play := &reported[i]
		for _, j := range set[1:] {
			other := &reported[j]
			play.Open = !play.ended() && !other.ended()
			if other.started() && (!play.started() || other.Start.Before(play.Start)) {
				play.Start = other.Start
			}
			if other.At.After(play.At) {
				play.At = other.At
			}
			play.Item, play.Watched, play.Percent = cmp.Or(play.Item, other.Item), play.Watched || other.Watched, max(play.Percent, other.Percent)
		}
		play.Unclear = play.Unclear || slices.ContainsFunc(before[i], func(j int) bool { return !reported[j].Unclear })
		plays = append(plays, play.TitlePlay)
	}
	return plays
}

// MarkRestarts sorts the plays, and marks those that could be the rest of
// another one, because the same person started again shortly after it.
func MarkRestarts(kind Kind, plays []TitlePlay) {
	slices.SortStableFunc(plays, func(a, b TitlePlay) int {
		from, _ := a.Span()
		otherFrom, _ := b.Span()
		return cmp.Or(cmp.Compare(a.By.ID, b.By.ID), from.Compare(otherFrom), a.At.Compare(b.At))
	})
	for first := 0; first < len(plays); {
		next := first
		var until time.Time
		for ; next < len(plays) && plays[next].By.ID == plays[first].By.ID; next++ {
			from, to := plays[next].Span()
			if next > first && from.After(until.Add(samePlay)) {
				break
			}
			if to.After(until) {
				until = to
			}
		}
		markRestartsOf(kind, plays[first:next])
		first = next
	}
}

// markRestartsOf leaves one play of every episode unmarked, of plays that one
// person did without a long break. A play without an episode number could be of
// any episode. The one that was watched the most stays, since it is sure that
// the person watched that, but not how often.
func markRestartsOf(kind Kind, plays []TitlePlay) {
	var none EpisodeKey
	episodeOf := func(play *TitlePlay) EpisodeKey {
		if kind == Movie || !play.Episode.Numbered() {
			return none
		}
		return play.Episode
	}
	most := map[EpisodeKey]*TitlePlay{}
	for i := range plays {
		play := &plays[i]
		if play.Unclear {
			continue
		}
		other := most[episodeOf(play)]
		if other == nil || (play.Watched && !other.Watched) || (play.Watched == other.Watched && play.Percent > other.Percent) {
			most[episodeOf(play)] = play
		}
	}
	if missing := most[none]; missing != nil && len(most) > 1 {
		delete(most, none)
		watched := false
		for _, play := range most {
			watched = watched || play.Watched
		}
		if missing.Watched && !watched {
			most = map[EpisodeKey]*TitlePlay{none: missing}
		}
	}
	for i := range plays {
		play := &plays[i]
		play.Restart = !play.Unclear && most[episodeOf(play)] != play
	}
}
