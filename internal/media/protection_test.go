package media

import "testing"

func TestProtect(t *testing.T) {
	build := func(id string, ids IDs) *Snapshot {
		return Build(Sources{Library: []LibraryItem{
			{Server: "plex/main", ID: id, Kind: Movie, Title: "Movie", IDs: ids},
			{Server: "plex/main", ID: "other", Kind: Movie, Title: "Other", IDs: IDs{TMDB: 9}},
			{Server: "plex/main", ID: "series", Kind: Series, Title: "Series", IDs: IDs{TMDB: 1}},
		}}).Linked(nil)
	}
	first := build("1", IDs{TMDB: 1, IMDB: "tt1"})
	list := []Protection{{ID: 5, Keys: first.Titles[0].Keys()}}
	for name, s := range map[string]*Snapshot{
		"same":                 first,
		"added again":          build("2", IDs{TMDB: 1}),
		"other ID on a server": build("1", IDs{TMDB: 7}),
	} {
		s.Protect(list)
		for _, title := range s.Titles {
			if got := len(title.Protections); (got == 1) != (title.Name == "Movie") {
				t.Errorf("%s: %s has %d protections", name, title.Name, got)
			}
		}
	}
	first.Protect(nil)
	if len(first.Titles[0].Protections) != 0 {
		t.Error("the protection didn't end")
	}
}
