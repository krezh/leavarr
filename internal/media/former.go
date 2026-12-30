package media

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// differ reports whether both know an ID of the same service, and not the same.
func (ids IDs) differ(other IDs) bool {
	return (ids.TMDB != 0 && other.TMDB != 0 && ids.TMDB != other.TMDB) ||
		(ids.TVDB != 0 && other.TVDB != 0 && ids.TVDB != other.TVDB) ||
		(ids.IMDB != "" && other.IMDB != "" && !strings.EqualFold(ids.IMDB, other.IMDB))
}

// agree reports whether both have an ID in common, and none that differs.
func (ids IDs) agree(other IDs) bool {
	return !ids.differ(other) && ((ids.TMDB != 0 && other.TMDB != 0) || (ids.TVDB != 0 && other.TVDB != 0) || (ids.IMDB != "" && other.IMDB != ""))
}

// or adds the IDs that aren't known.
func (ids IDs) or(other IDs) IDs {
	return IDs{TMDB: cmp.Or(ids.TMDB, other.TMDB), TVDB: cmp.Or(ids.TVDB, other.TVDB), IMDB: cmp.Or(ids.IMDB, other.IMDB)}
}

// Earlier is what a history row said before.
type Earlier struct {
	ItemID string `json:",omitempty"`
	IDs    IDs    `json:",omitzero"`
}

// After keeps what an earlier report of the same play said about its title.
func (p Play) After(old Play) Play {
	if p.Kind != old.Kind || p.Server != old.Server {
		return p
	}
	was := Earlier{old.ItemID, old.IDs}
	p.Earlier = slices.Concat(old.Earlier, p.Earlier)
	p.ItemID = cmp.Or(p.ItemID, old.ItemID)
	if !p.IDs.differ(old.IDs) {
		p.IDs = p.IDs.or(old.IDs)
	}
	if (was.ItemID != "" && was.ItemID != p.ItemID) || p.IDs.differ(was.IDs) {
		p.Earlier = append(p.Earlier, was)
	}
	slices.SortFunc(p.Earlier, func(a, b Earlier) int {
		return cmp.Or(cmp.Compare(a.ItemID, b.ItemID), cmp.Compare(a.IDs.TMDB, b.IDs.TMDB), cmp.Compare(a.IDs.TVDB, b.IDs.TVDB), cmp.Compare(a.IDs.IMDB, b.IDs.IMDB))
	})
	p.Earlier = slices.Compact(p.Earlier)
	return p
}

// identities returns the IDs that everything on the media servers has or once
// had, by its key. Those that belong together are one entry. An empty one means
// that it once had none.
func (s *Snapshot) identities() map[string][]IDs {
	list := map[string][]IDs{}
	if s == nil {
		return list
	}
	for key, former := range s.Former {
		list[key] = slices.Clone(former)
	}
	for _, title := range s.Titles {
		for _, item := range title.Library {
			key := itemKey(item.Server, item.ID)
			same := func(ids IDs) bool { return ids == item.IDs || ids.agree(item.IDs) }
			if i := slices.IndexFunc(list[key], same); i >= 0 {
				list[key][i] = list[key][i].or(item.IDs)
			} else {
				list[key] = append(list[key], item.IDs)
			}
		}
	}
	return list
}

// setFormer remembers which IDs the items had before that they don't have now.
func (s *Snapshot) setFormer(before *Snapshot, listed map[string]IDs) {
	s.Former = before.identities()
	for key, former := range s.Former {
		if now, ok := listed[key]; ok {
			former = slices.DeleteFunc(former, func(ids IDs) bool { return ids == now || (ids.agree(now) && now.or(ids) == now) })
		}
		if s.Former[key] = former; len(former) == 0 {
			delete(s.Former, key)
		}
	}
}

// Place is where an episode is on a media server. The series is the server's own
// ID of it.
type Place struct {
	Series  string
	Episode EpisodeKey
}

// placesIn adds where the episodes of a series are, by their key.
func placesIn(places map[string][]Place, item LibraryItem) {
	for id, episodes := range item.Episodes {
		key := itemKey(item.Server, id)
		for _, episode := range episodes {
			if place := (Place{item.ID, episode}); !slices.Contains(places[key], place) {
				places[key] = append(places[key], place)
			}
		}
	}
}

// places returns where every episode on the media servers is or once was.
func (s *Snapshot) places() map[string][]Place {
	places := map[string][]Place{}
	if s == nil {
		return places
	}
	for key, former := range s.FormerPlaces {
		places[key] = slices.Clone(former)
	}
	for _, title := range s.Titles {
		for _, item := range title.Library {
			placesIn(places, item)
		}
	}
	return places
}

// setFormerPlaces remembers where the episodes were before that aren't there now.
func (s *Snapshot) setFormerPlaces(before *Snapshot, now map[string][]Place, at time.Time) {
	s.FormerPlaces, s.MovedAt = before.places(), map[string]time.Time{}
	last := map[string][]Place{}
	if before != nil {
		last = (&Snapshot{Titles: before.Titles}).places()
	}
	for key, former := range s.FormerPlaces {
		former = slices.DeleteFunc(former, func(place Place) bool { return slices.Contains(now[key], place) })
		if s.FormerPlaces[key] = former; len(former) == 0 {
			delete(s.FormerPlaces, key)
			continue
		}
		s.MovedAt[key] = at
		// It can have moved at any time while it wasn't listed.
		if moved, ok := before.MovedAt[key]; ok && len(last[key]) > 0 && slices.Equal(last[key], now[key]) {
			s.MovedAt[key] = moved
		}
	}
}

// Remember keeps what the media servers list now, for when a title is taken out.
func (s *Snapshot) Remember() {
	s.Former, s.FormerPlaces = s.identities(), s.places()
	all := links{}
	for key, others := range s.Links {
		all[key] = maps.Clone(others)
	}
	all.addMates(s.Titles, time.Now())
	s.Links = all
}

// serverPlace is a place on one media server.
type serverPlace struct {
	server string
	Place
}

// episodesNow is where the episodes on the media servers are.
type episodesNow struct {
	snapshot *Snapshot
	places   map[string][]Place
	// taken has the places of episodes that were surely another one before.
	taken map[serverPlace]bool
}

// episodesNow also remembers where the episodes were before.
func (s *Snapshot) episodesNow(src Sources, at time.Time) episodesNow {
	// Two different series can have been linked too.
	linked, library := s.publicKeys(), slices.Concat(src.Library, src.Orphans)
	mixed := func(root string) bool {
		keys := linked[root]
		return slices.ContainsFunc(keys, func(a string) bool {
			return slices.ContainsFunc(keys, func(b string) bool { return a != b && sameService(a, b) })
		})
	}
	now := episodesNow{s, map[string][]Place{}, map[serverPlace]bool{}}
	for _, item := range library {
		placesIn(now.places, item)
	}
	s.setFormerPlaces(src.Before, now.places, at)
	for _, item := range library {
		for id, episodes := range item.Episodes {
			for _, former := range s.FormerPlaces[itemKey(item.Server, id)] {
				if !former.Episode.Numbered() {
					continue
				}
				root := s.root(itemKey(item.Server, item.ID))
				same := former.Series == item.ID || (s.root(itemKey(item.Server, former.Series)) == root && !mixed(root))
				for _, episode := range episodes {
					if episode.Numbered() && (episode != former.Episode || !same) {
						now.taken[serverPlace{item.Server, Place{item.ID, episode}}] = true
					}
				}
			}
		}
	}
	return now
}

// of returns where the episode of a play is, or was if it isn't listed.
func (e episodesNow) of(play Play) []Place {
	if play.Kind != Series || play.EpisodeID == "" {
		return nil
	}
	key := itemKey(play.Server, play.EpisodeID)
	if places := e.places[key]; len(places) > 0 {
		return places
	}
	return e.snapshot.FormerPlaces[key]
}

// otherSeries returns the series that the episode is of by the server, or was
// when the play began, if the play says something else.
func (e episodesNow) otherSeries(play Play) (others []Earlier) {
	places := e.of(play)
	if key := itemKey(play.Server, play.EpisodeID); len(places) > 0 && e.snapshot.MovedAt[key].After(play.began()) {
		places = slices.Concat(places, e.snapshot.FormerPlaces[key])
	}
	for _, place := range places {
		other := Earlier{ItemID: place.Series}
		if place.Series != play.ItemID && !slices.Contains(play.Earlier, other) && !slices.Contains(others, other) {
			others = append(others, other)
		}
	}
	return others
}

// moved reports whether the number of a play could be of another episode now in
// one of the titles that it was found to be of.
func (e episodesNow) moved(play Play, found []*Title) bool {
	if play.Kind != Series || !play.Episode.Numbered() {
		return false
	}
	places := e.of(play)
	if len(places) > 0 && !slices.ContainsFunc(places, func(place Place) bool { return place.Episode == play.Episode }) {
		return true
	}
	itself := slices.ContainsFunc(e.places[itemKey(play.Server, play.EpisodeID)], func(place Place) bool { return place.Episode == play.Episode })
	for _, t := range found {
		for _, item := range t.Library {
			if !itself && item.Server == play.Server && e.taken[serverPlace{item.Server, Place{item.ID, play.Episode}}] {
				return true
			}
		}
	}
	return false
}

// setPast remembers everything that was ever one title, or could have been, and
// marks the titles that nothing keeps apart as doubles. It returns the titles by
// their root.
func (s *Snapshot) setPast(before *Snapshot, titles map[string]*Title, doubles map[*Title][]*Title) map[string][]*Title {
	past := &groups{parent: map[string]string{}}
	if before != nil {
		for key, root := range before.Past {
			past.join([]string{root, key})
		}
	}
	for t, others := range doubles {
		for _, other := range others {
			past.join([]string{t.Key, other.Key})
		}
	}
	for _, t := range titles {
		past.join(append([]string{t.Key}, t.Keys()...))
	}
	s.Past = map[string]string{}
	for _, key := range slices.Collect(maps.Keys(past.parent)) {
		if root := past.find(key); root != key {
			s.Past[key] = root
		}
	}
	byRoot := map[string][]*Title{}
	for _, key := range slices.Sorted(maps.Keys(titles)) {
		byRoot[s.root(key)] = append(byRoot[s.root(key)], titles[key])
	}
	for _, group := range byRoot {
		for _, t := range group {
			for _, other := range group {
				if t == other || t.Kind != other.Kind || t.apart(other) {
					continue
				}
				for _, item := range other.Library {
					t.Doubles = append(t.Doubles, item.Server)
				}
			}
			slices.Sort(t.Doubles)
			t.Doubles = slices.Compact(t.Doubles)
		}
	}
	return byRoot
}

// root identifies everything that was ever one title with this key.
func (s *Snapshot) root(key string) string { return cmp.Or(s.Past[key], key) }

// publicKeys returns the IDs of services that were ever linked, by their root.
func (s *Snapshot) publicKeys() map[string][]string {
	keys := map[string][]string{}
	add := func(root, key string) {
		if !strings.HasPrefix(key, "item/") && !slices.Contains(keys[root], key) {
			keys[root] = append(keys[root], key)
		}
	}
	for key, root := range s.Past {
		add(root, root)
		add(root, key)
	}
	return keys
}

// WasLinked reports whether something on a media server was ever this title, or
// could have been.
func (s *Snapshot) WasLinked(title *Title, server, id string) bool {
	return s.root(itemKey(server, id)) == s.root(title.Key)
}

// CouldBe reports whether the title could be the one with these keys, by what is
// remembered.
func (s *Snapshot) CouldBe(title *Title, keys []string) bool {
	_, public := PublicIDsOf(keys)
	return !title.differs(IDs(public)) && slices.ContainsFunc(keys, func(key string) bool { return s.root(key) == s.root(title.Key) })
}

// apart reports whether the IDs say that both are different titles.
func (t *Title) apart(other *Title) bool {
	return slices.ContainsFunc(t.Library, func(item LibraryItem) bool { return other.differs(item.IDs) }) ||
		slices.ContainsFunc(t.Managed, func(item ManagedItem) bool { return other.differs(item.IDs) })
}

// placer finds the titles that plays are of.
type placer struct {
	snapshot  *Snapshot
	ids       *groups
	titles    map[string]*Title
	requested aliases
	names     map[string][]string
	// listed has the IDs of everything on the media servers now, by its key.
	listed map[string]IDs
	// byRoot has the titles that were ever linked, by their root.
	byRoot map[string][]*Title
	// own has the keys of each title, once they were needed.
	own map[*Title][]string
}

// elsewhere reports whether what a play said before could be of another title,
// also if that isn't listed any more.
func (p *placer) elsewhere(t *Title, play Play, said Earlier) bool {
	if t.differs(said.IDs) {
		return true
	}
	keys := idKeys(play.Kind, said.IDs)
	if said.ItemID != "" {
		key := itemKey(play.Server, said.ItemID)
		if _, ok := p.listed[key]; (ok && !t.has(play.Server, said.ItemID)) || p.linkedElsewhere(t, play, said.ItemID) ||
			slices.ContainsFunc(p.snapshot.Former[key], t.differs) {
			return true
		}
		keys = append(keys, key)
	}
	return !slices.ContainsFunc(keys, func(key string) bool { return p.snapshot.root(key) == p.snapshot.root(t.Key) })
}

// unseen reports whether nothing is known about an item.
func (p *placer) unseen(server, id string) bool {
	key := itemKey(server, id)
	_, listed := p.listed[key]
	return id == "" || (!listed && p.snapshot.Former[key] == nil)
}

// linkedElsewhere reports whether an item could have been something else than the
// title when the play began. If nothing is known about the item, that goes by
// what anything with the IDs of the title could have been.
func (p *placer) linkedElsewhere(t *Title, play Play, id string) bool {
	own, ok := p.own[t]
	if !ok {
		own = public(t.PossibleKeys())
		p.own[t] = own
	}
	keys := []string{itemKey(play.Server, id)}
	if p.unseen(play.Server, id) {
		keys = append(keys, own...)
	}
	for _, key := range keys {
		for other, link := range p.snapshot.linked(key, play) {
			if !slices.Contains(own, other) && (link.Alike || slices.ContainsFunc(own, func(id string) bool { return sameService(id, other) })) {
				return true
			}
		}
	}
	return false
}

// fits reports whether the play could be of a title that its item was linked to,
// by the IDs that are known of it.
func (p *placer) fits(t *Title, play Play, known []IDs) bool {
	some := false
	for _, ids := range known {
		if ids != (IDs{}) {
			if some = true; !t.differs(ids) {
				return true
			}
		}
	}
	own, key := t.PossibleKeys(), itemKey(play.Server, play.ItemID)
	keys := []string{key}
	if p.unseen(play.Server, play.ItemID) {
		for _, ids := range known {
			keys = append(keys, idKeys(play.Kind, ids)...)
		}
	}
	for _, key := range keys {
		for other := range p.snapshot.linked(key, play) {
			if slices.Contains(own, other) {
				return true
			}
		}
	}
	return !some
}

// sameService reports whether two keys have IDs of the same service.
func sameService(a, b string) bool {
	return a[:strings.LastIndex(a, "/")+1] == b[:strings.LastIndex(b, "/")+1]
}

// place returns the titles that a play is of, and whether that isn't clear. The
// others are those that it could be of only by what is remembered. An item can
// have been another title when it was watched, and what isn't listed any more
// can have been one that another server has.
func (p *placer) place(play Play) (found []*Title, unclear bool, others []*Title) {
	add := func(titles []*Title, maybe bool) {
		for _, t := range titles {
			if !slices.Contains(found, t) {
				found = append(found, t)
			}
		}
		unclear = unclear || maybe
	}
	key := itemKey(play.Server, play.ItemID)
	now, listed := p.listed[key]
	remembered := p.snapshot.Former[key]
	former := slices.DeleteFunc(slices.Clone(remembered), func(ids IDs) bool { return ids == IDs{} })
	// changed is true if it isn't sure that the item was always what it is now.
	changed := len(former) < len(remembered)
	if listed {
		// What it was before doesn't matter for later plays.
		linked := p.snapshot.linked(key, play)
		former = slices.DeleteFunc(former, func(ids IDs) bool {
			keys := idKeys(play.Kind, ids)
			return !ids.agree(now) && !slices.ContainsFunc(keys, func(key string) bool { _, ok := linked[key]; return ok })
		})
	}
	for _, ids := range former {
		other := ids.differ(play.IDs) || len(former) > 1 || (listed && !ids.agree(now))
		with := play
		if with.IDs = ids; !ids.differ(play.IDs) {
			with.IDs = play.IDs.or(ids)
		}
		titles, maybe := placePlay(with, p.ids, p.titles, p.requested, p.names)
		add(titles, maybe || other)
		changed = changed || other
	}
	if !listed && len(former) > 0 {
		// With the name of another title, it could be that one too.
		named := p.names[nameKey(play.Kind, play.Title, play.Year)]
		if !slices.ContainsFunc(found, func(t *Title) bool { return slices.Contains(named, t.Key) }) {
			for _, key := range named {
				add([]*Title{p.titles[key]}, true)
			}
		}
	}
	if listed || len(found) == 0 || unclear {
		titles, maybe := placePlay(play, p.ids, p.titles, p.requested, p.names)
		add(titles, maybe || (!listed && len(former) > 0))
	}

	keys, known := idKeys(play.Kind, play.IDs), append(slices.Clone(former), play.IDs, now)
	if play.ItemID != "" {
		keys = append(keys, key)
	}
	for _, earlier := range play.Earlier {
		known = append(known, earlier.IDs)
		if earlier.ItemID != "" {
			item := itemKey(play.Server, earlier.ItemID)
			known = append(append(known, p.listed[item]), p.snapshot.Former[item]...)
		}
		changed = changed || earlier.IDs.differ(play.IDs)
		if keys = append(keys, idKeys(play.Kind, earlier.IDs)...); earlier.ItemID != "" {
			keys = append(keys, itemKey(play.Server, earlier.ItemID))
		}
	}
	if p.unseen(play.Server, play.ItemID) {
		// The play can have only a name.
		for _, t := range found {
			keys = append(keys, t.Key)
			for _, item := range t.Library {
				known = append(known, item.IDs)
			}
			for _, item := range t.Managed {
				known = append(known, item.IDs)
			}
		}
	}
	for _, key := range keys {
		for _, t := range p.byRoot[p.snapshot.root(key)] {
			if !slices.Contains(found, t) && !slices.Contains(others, t) && p.fits(t, play, known) {
				others = append(others, t)
			}
		}
	}
	if len(others) > 0 && (!listed || changed || len(play.Earlier) > 0) {
		unclear = true
	}
	for _, t := range found {
		unclear = unclear || p.linkedElsewhere(t, play, play.ItemID) ||
			slices.ContainsFunc(play.Earlier, func(said Earlier) bool { return p.elsewhere(t, play, said) })
	}
	return found, unclear || len(found) > 1, others
}

// HasEpisodes returns every episode that a media server has of the series.
func (i *LibraryItem) HasEpisodes() map[EpisodeKey]bool {
	all := map[EpisodeKey]bool{}
	for _, episodes := range i.Episodes {
		for _, episode := range episodes {
			all[episode] = true
		}
	}
	return all
}
