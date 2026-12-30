package services

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
)

const (
	plexCollections = "18"
	plexSeasons     = "3"
	plexEpisodes    = "4"
	// plexDetails is of how many items the details are loaded at once.
	plexDetails = 100
)

type plexItem struct {
	RatingKey             text   `json:"ratingKey"`
	ParentRatingKey       text   `json:"parentRatingKey"`
	GrandparentRatingKey  text   `json:"grandparentRatingKey"`
	Section               text   `json:"librarySectionID"`
	Index                 *int   `json:"index"`
	ParentIndex           *int   `json:"parentIndex"`
	Title                 string `json:"title"`
	Smart                 text   `json:"smart"`
	Thumb                 string `json:"thumb"`
	Year                  int    `json:"year"`
	AddedAt               int64  `json:"addedAt"`
	OriginallyAvailableAt string `json:"originallyAvailableAt"`
	Rating                text   `json:"rating"`
	AudienceRating        text   `json:"audienceRating"`
	// Plex also sends Rating, which would otherwise overwrite rating.
	Ratings []any `json:"Rating"`
	// The same goes for guid and Guid.
	GUID  string `json:"guid"`
	GUIDs []struct {
		ID string `json:"id"`
	} `json:"Guid"`
	Media []struct {
		VideoResolution text `json:"videoResolution"`
		Part            []struct {
			ID   text   `json:"id"`
			Size int64  `json:"size"`
			File string `json:"file"`
		}
	}
	// Location has the folders of a series, but only in its details.
	Location []struct {
		Path string `json:"path"`
	}
}

type plexDirectory struct {
	MediaContainer struct {
		Directory []struct {
			Key   text   `json:"key"`
			Type  string `json:"type"`
			Title string `json:"title"`
		}
	}
}

func plexClient(connection config.Connection) (*client, error) {
	c, err := newClient(connection, "X-Plex-Token", "%s")
	if err != nil {
		return nil, err
	}
	c.header.Set("X-Plex-Client-Identifier", "leavarr")
	return c, nil
}

func loadPlex(ctx context.Context, name string, connection config.Connection, _ env) (*part, error) {
	c, err := plexClient(connection)
	if err != nil {
		return nil, err
	}
	var identity struct {
		MediaContainer struct {
			Version string `json:"version"`
		}
	}
	if err := c.get(ctx, "/identity", nil, &identity); err != nil {
		return nil, err
	}
	var sections plexDirectory
	if err := c.get(ctx, "/library/sections", nil, &sections); err != nil {
		return nil, err
	}
	p := &part{version: identity.MediaContainer.Version}
	for _, section := range sections.MediaContainer.Directory {
		switch section.Type {
		case "movie":
			err = c.plexSection(ctx, name, string(section.Key), section.Title, media.Movie, "1", p)
		case "show":
			err = c.plexSection(ctx, name, string(section.Key), section.Title, media.Series, "2", p)
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (c *client) plexSection(ctx context.Context, name, key, library string, kind media.Kind, plexType string, p *part) error {
	path := "/library/sections/" + url.PathEscape(key)
	p.libraries = append(p.libraries, library)
	first := len(p.library)
	err := c.plexItems(ctx, path+"/all", url.Values{"type": {plexType}, "includeGuids": {"1"}}, func(m plexItem) {
		item := m.item(name, kind)
		item.Libraries, item.Sections = []string{library}, []string{key}
		p.library = append(p.library, item)
	})
	if err != nil {
		return err
	}
	items := map[string]*media.LibraryItem{}
	for i := range p.library[first:] {
		item := &p.library[first+i]
		items[item.ID] = item
	}
	if kind == media.Series {
		err := c.plexItems(ctx, path+"/all", url.Values{"type": {plexSeasons}}, func(m plexItem) {
			item := items[string(m.ParentRatingKey)]
			if item == nil || m.Index == nil {
				return
			}
			season := media.LibrarySeason{ID: string(m.RatingKey)}
			// A season without a poster has the path of the series' poster.
			if strings.HasPrefix(m.Thumb, plexPath(season.ID)+"/") {
				season.Poster = m.Thumb
			}
			addSeason(item, *m.Index, season)
		})
		if err != nil {
			return err
		}
		err = c.plexItems(ctx, path+"/all", url.Values{"type": {plexEpisodes}}, func(m plexItem) {
			var sizes []int64
			for _, version := range m.Media {
				for _, file := range version.Part {
					sizes = append(sizes, file.Size)
				}
			}
			item := items[string(m.GrandparentRatingKey)]
			if item == nil {
				item = p.orphan(name, string(m.GrandparentRatingKey))
			}
			addEpisode(item, string(m.RatingKey), []media.EpisodeKey{{Season: numberOf(m.ParentIndex), Episode: numberOf(m.Index)}}, sizes)
		})
		if err != nil {
			return err
		}
		if err := c.plexFolders(ctx, items); err != nil {
			return err
		}
	}

	// The list above may leave out some tags of a title, so ask which titles
	// have each tag.
	for _, tag := range []struct {
		filter string
		list   func(*media.LibraryItem) *[]string
	}{
		{"genre", func(i *media.LibraryItem) *[]string { return &i.Genres }},
		{"label", func(i *media.LibraryItem) *[]string { return &i.Labels }},
	} {
		var choices plexDirectory
		if err := c.get(ctx, path+"/"+tag.filter, url.Values{"type": {plexType}}, &choices); err != nil {
			return err
		}
		for _, choice := range choices.MediaContainer.Directory {
			found := false
			query := url.Values{"type": {plexType}, tag.filter: {string(choice.Key)}}
			err := c.plexItems(ctx, path+"/all", query, func(m plexItem) {
				if item := items[string(m.RatingKey)]; item != nil {
					found = true
					list := tag.list(item)
					*list = append(*list, choice.Title)
				}
			})
			if err != nil {
				return err
			}
			if !found {
				p.warnings = append(p.warnings, fmt.Sprintf("no titles found with %s %q", tag.filter, choice.Title))
			}
		}
	}

	var collections []plexItem
	err = c.plexItems(ctx, path+"/all", url.Values{"type": {plexCollections}}, func(m plexItem) {
		collections = append(collections, m)
	})
	if err != nil {
		return err
	}
	for _, collection := range collections {
		children := "/library/collections/" + url.PathEscape(string(collection.RatingKey)) + "/children"
		err := c.plexItems(ctx, children, url.Values{}, func(m plexItem) {
			if item := items[string(m.RatingKey)]; item != nil {
				item.Collections = append(item.Collections, collection.Title)
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// plexFolders adds the folders of series.
func (c *client) plexFolders(ctx context.Context, items map[string]*media.LibraryItem) error {
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(items)), plexDetails) {
		var details struct{ MediaContainer struct{ Metadata []plexItem } }
		for i := range ids {
			ids[i] = url.PathEscape(ids[i])
		}
		if err := unlessGone(c.get(ctx, "/library/metadata/"+strings.Join(ids, ","), nil, &details)); err != nil {
			return fmt.Errorf("folders of series: %w", err)
		}
		for _, m := range details.MediaContainer.Metadata {
			item := items[string(m.RatingKey)]
			if item == nil {
				continue
			}
			for _, folder := range m.Location {
				item.OnDisk = append(item.OnDisk, media.DiskName(folder.Path))
			}
		}
	}
	return nil
}

func addSeason(item *media.LibraryItem, number int, season media.LibrarySeason) {
	if item.Seasons == nil {
		item.Seasons = map[int]media.LibrarySeason{}
	}
	item.Seasons[number] = season
}

func addEpisode(item *media.LibraryItem, id string, numbers []media.EpisodeKey, sizes []int64) {
	if item.Episodes == nil {
		item.Episodes, item.EpisodeSizes = map[string][]media.EpisodeKey{}, map[string][]int64{}
	}
	item.Episodes[id], item.EpisodeSizes[id] = numbers, sizes
}

// orphan returns what stands for a series that wasn't listed. It can have been
// added in the meantime.
func (p *part) orphan(server, id string) *media.LibraryItem {
	if id == "" {
		return &media.LibraryItem{}
	}
	p.orphans = append(p.orphans, media.LibraryItem{Server: server, ID: id, Kind: media.Series})
	return &p.orphans[len(p.orphans)-1]
}

// plexItems calls each for every item in a list.
func (c *client) plexItems(ctx context.Context, path string, query url.Values, each func(plexItem)) error {
	query.Set("X-Plex-Container-Size", strconv.Itoa(libraryPage))
	list, err := pages[plexItem]{
		size: libraryPage,
		id:   func(item *plexItem) string { return string(item.RatingKey) },
		fetch: func(start int) ([]plexItem, int, error) {
			var page struct {
				MediaContainer struct {
					TotalSize *int `json:"totalSize"`
					Metadata  []plexItem
				}
			}
			query.Set("X-Plex-Container-Start", strconv.Itoa(start))
			err := c.get(ctx, path, query, &page)
			total := -1
			if page.MediaContainer.TotalSize != nil {
				total = *page.MediaContainer.TotalSize
			}
			return page.MediaContainer.Metadata, total, err
		},
	}.all(ctx, listPause)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, item := range list {
		each(item)
	}
	return nil
}

// sizeIfKnown adds up the sizes of files. It returns 0, which means unknown, if
// one of them isn't known.
func sizeIfKnown(sizes []int64) int64 {
	var sum int64
	for _, size := range sizes {
		if size <= 0 {
			return 0
		}
		sum += size
	}
	return sum
}

func fileKey(id string, size int64) string { return fmt.Sprint(id, ":", size) }

func (m *plexItem) item(server string, kind media.Kind) media.LibraryItem {
	item := media.LibraryItem{
		Server: server, ID: string(m.RatingKey), Kind: kind, Title: m.Title, Year: m.Year,
		Added: unix(m.AddedAt), Released: date(m.OriginallyAvailableAt), Rating: m.AudienceRating.float(),
		Poster: m.Thumb,
	}
	if item.Rating == 0 {
		item.Rating = m.Rating.float()
	}
	for _, guid := range m.GUIDs {
		service, id, _ := strings.Cut(guid.ID, "://")
		setID(&item.IDs, service, id)
	}
	var sizes []int64
	for _, version := range m.Media {
		if item.Resolution == "" {
			item.Resolution = resolutionName(string(version.VideoResolution))
		}
		for _, file := range version.Part {
			sizes = append(sizes, file.Size)
			item.Files = append(item.Files, fileKey(string(file.ID), file.Size))
			item.OnDisk = append(item.OnDisk, media.DiskName(file.File))
		}
	}
	slices.Sort(item.Files)
	item.Size = sizeIfKnown(sizes)
	return item
}

func setID(ids *media.IDs, service, id string) {
	switch strings.ToLower(service) {
	case "tmdb":
		ids.TMDB, _ = strconv.Atoi(id)
	case "tvdb":
		ids.TVDB, _ = strconv.Atoi(id)
	case "imdb":
		ids.IMDB = id
	}
}

func resolutionName(name string) string {
	switch strings.ToLower(name) {
	case "4k":
		return "2160p"
	case "", "sd":
		return name
	}
	if _, err := strconv.Atoi(name); err == nil {
		return name + "p"
	}
	return name
}
