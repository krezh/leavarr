package services

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"strconv"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
)

type jellyfinItem struct {
	ID          string `json:"Id"`
	SeriesID    string `json:"SeriesId"`
	IndexNumber *int
	// IndexNumberEnd is the last episode of a file with several.
	IndexNumberEnd    *int
	ParentIndexNumber *int
	LocationType      string
	Name              string
	Path              string
	Type              string
	ProductionYear    int
	DateCreated       string
	PremiereDate      string
	Genres            []string
	Tags              []string
	CommunityRating   float64
	ImageTags         map[string]string
	ProviderIDs       map[string]string `json:"ProviderIds"`
	MediaSources      []struct {
		ID           string `json:"Id"`
		Size         int64
		Path         string
		MediaStreams []struct {
			Type   string
			Height int
			Width  int
		}
	}
}

// numbers returns the episodes in a file.
func (i *jellyfinItem) numbers() []media.EpisodeKey {
	first := numberOf(i.IndexNumber)
	last := first
	if i.IndexNumberEnd != nil {
		last = max(first, *i.IndexNumberEnd)
	}
	var episodes []media.EpisodeKey
	for episode := first; episode <= last; episode++ {
		episodes = append(episodes, media.EpisodeKey{Season: numberOf(i.ParentIndexNumber), Episode: episode})
	}
	return episodes
}

func jellyfinClient(connection config.Connection) (*client, error) {
	return newClient(connection, "Authorization", `MediaBrowser Token="%s"`)
}

func loadJellyfin(ctx context.Context, name string, connection config.Connection, _ env) (*part, error) {
	c, err := jellyfinClient(connection)
	if err != nil {
		return nil, err
	}
	var info struct{ Version string }
	if err := c.get(ctx, "/System/Info", nil, &info); err != nil {
		return nil, err
	}
	p := &part{version: info.Version}
	query := url.Values{
		"includeItemTypes": {"Movie,Series"},
		"fields":           {"ProviderIds,DateCreated,Genres,Tags,MediaSources,Path"},
	}
	items := map[string]int{}
	err = c.jellyfinItems(ctx, query, func(i jellyfinItem) {
		items[plainID(i.ID)] = len(p.library)
		p.library = append(p.library, i.item(name))
	})
	if err != nil {
		return nil, err
	}

	err = c.jellyfinItems(ctx, url.Values{"includeItemTypes": {"Season"}}, func(i jellyfinItem) {
		if index, ok := items[plainID(i.SeriesID)]; ok && i.IndexNumber != nil {
			addSeason(&p.library[index], *i.IndexNumber, media.LibrarySeason{ID: plainID(i.ID), Poster: i.ImageTags["Primary"]})
		}
	})
	if err != nil {
		return nil, err
	}
	err = c.jellyfinItems(ctx, url.Values{"includeItemTypes": {"Episode"}, "fields": {"MediaSources"}}, func(i jellyfinItem) {
		// Virtual ones have no file.
		if i.LocationType == "Virtual" {
			return
		}
		var sizes []int64
		for _, source := range i.MediaSources {
			sizes = append(sizes, source.Size)
		}
		var item *media.LibraryItem
		if index, ok := items[plainID(i.SeriesID)]; ok {
			item = &p.library[index]
		} else {
			item = p.orphan(name, plainID(i.SeriesID))
		}
		addEpisode(item, plainID(i.ID), i.numbers(), sizes)
	})
	if err != nil {
		return nil, err
	}

	var folders []struct {
		Name string
		ID   string `json:"ItemId"`
	}
	if err := c.get(ctx, "/Library/VirtualFolders", nil, &folders); err != nil {
		return nil, err
	}
	for _, folder := range folders {
		found := false
		query := url.Values{"parentId": {folder.ID}, "includeItemTypes": {"Movie,Series"}}
		err := c.jellyfinItems(ctx, query, func(i jellyfinItem) {
			if index, ok := items[plainID(i.ID)]; ok {
				found = true
				item := &p.library[index]
				item.Libraries = append(item.Libraries, folder.Name)
				item.Sections = append(item.Sections, plainID(folder.ID))
			}
		})
		if err != nil {
			return nil, err
		}
		if found {
			p.libraries = append(p.libraries, folder.Name)
		}
	}

	var collections []jellyfinItem
	err = c.jellyfinItems(ctx, url.Values{"includeItemTypes": {"BoxSet"}}, func(i jellyfinItem) {
		collections = append(collections, i)
	})
	if err != nil {
		return nil, err
	}
	for _, collection := range collections {
		query := url.Values{"parentId": {collection.ID}, "includeItemTypes": {"Movie,Series"}}
		err := c.jellyfinItems(ctx, query, func(i jellyfinItem) {
			if index, ok := items[plainID(i.ID)]; ok {
				item := &p.library[index]
				item.Collections = append(item.Collections, collection.Name)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (c *client) jellyfinItems(ctx context.Context, query url.Values, each func(jellyfinItem)) error {
	query.Set("recursive", "true")
	query.Set("sortBy", "DateCreated,SortName")
	query.Set("sortOrder", "Ascending")
	query.Set("collapseBoxSetItems", "false")
	query.Set("limit", strconv.Itoa(libraryPage))
	fetch := func(query url.Values) func(start int) ([]jellyfinItem, int, error) {
		return func(start int) ([]jellyfinItem, int, error) {
			var page struct {
				TotalRecordCount int
				Items            []jellyfinItem
			}
			query.Set("startIndex", strconv.Itoa(start))
			err := c.get(ctx, "/Items", query, &page)
			return page.Items, page.TotalRecordCount, err
		}
	}
	// The details of the files are most of what Jellyfin sends.
	onlyIDs := maps.Clone(query)
	onlyIDs.Del("fields")
	list, err := pages[jellyfinItem]{
		size:     libraryPage,
		id:       func(item *jellyfinItem) string { return plainID(item.ID) },
		fetch:    fetch(query),
		fetchIDs: fetch(onlyIDs),
	}.all(ctx, listPause)
	if err != nil {
		return err
	}
	for _, item := range list {
		each(item)
	}
	return nil
}

func (i *jellyfinItem) item(server string) media.LibraryItem {
	item := media.LibraryItem{
		Server: server, ID: plainID(i.ID), Kind: media.Movie, Title: i.Name, Year: i.ProductionYear,
		Added: date(i.DateCreated), Released: date(i.PremiereDate),
		Genres: i.Genres, Labels: i.Tags, Rating: i.CommunityRating,
		Poster: i.ImageTags["Primary"],
	}
	if i.Type == "Series" {
		item.Kind = media.Series
	}
	for service, id := range i.ProviderIDs {
		setID(&item.IDs, service, id)
	}
	var sizes []int64
	for _, source := range i.MediaSources {
		sizes = append(sizes, source.Size)
		item.Files = append(item.Files, fileKey(plainID(source.ID), source.Size))
		item.OnDisk = append(item.OnDisk, media.DiskName(source.Path))
		for _, stream := range source.MediaStreams {
			if stream.Type == "Video" && item.Resolution == "" {
				item.Resolution = resolutionOf(stream.Width, stream.Height)
			}
		}
	}
	if name := media.DiskName(i.Path); name != "" && !slices.Contains(item.OnDisk, name) {
		item.OnDisk = append(item.OnDisk, name)
	}
	slices.Sort(item.Files)
	item.Size = sizeIfKnown(sizes)
	return item
}

// resolutionOf also looks at the width, since wide films have fewer lines.
func resolutionOf(width, height int) string {
	switch {
	case width == 0 && height == 0:
		return ""
	case width > 1920 || height > 1080:
		return "2160p"
	case width > 1280 || height > 720:
		return "1080p"
	case width > 1024 || height > 576:
		return "720p"
	}
	return "sd"
}
