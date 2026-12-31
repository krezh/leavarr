package services

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
)

const (
	historyPage     = 1000
	importedEvent   = "3"
	episodeRequests = 4
)

type arrFile struct {
	ID        int    `json:"id"`
	Size      int64  `json:"size"`
	Name      string `json:"relativePath"`
	DateAdded string `json:"dateAdded"`
	Quality   struct {
		Quality struct {
			Resolution int `json:"resolution"`
		} `json:"quality"`
	} `json:"quality"`
}

type arrCommon struct {
	ID               int      `json:"id"`
	Title            string   `json:"title"`
	Year             int      `json:"year"`
	TMDB             int      `json:"tmdbId"`
	TVDB             int      `json:"tvdbId"`
	IMDB             string   `json:"imdbId"`
	QualityProfileID int      `json:"qualityProfileId"`
	Monitored        bool     `json:"monitored"`
	Status           string   `json:"status"`
	Added            string   `json:"added"`
	Genres           []string `json:"genres"`
	Tags             []int    `json:"tags"`
}

type arrInfo struct {
	version   string
	tags      map[int]string
	profiles  map[int]string
	downloads map[int][]string
	// unknown says why some downloads could be missing, or is nil.
	unknown error
}

// warnings has what an admin should know about.
func (i *arrInfo) warnings() []string {
	if i.unknown == nil {
		return nil
	}
	return []string{i.unknown.Error() + ", so titles stay if it matters whether they are still seeding"}
}

// arrInfo loads what the titles refer to. What they were downloaded with only
// matters with a torrent client, and the managers need long to list it.
func (c *client) arrInfo(ctx context.Context, torrents bool) (*arrInfo, error) {
	info := &arrInfo{tags: map[int]string{}, profiles: map[int]string{}, downloads: map[int][]string{}}
	var status struct {
		Version string `json:"version"`
	}
	if err := c.get(ctx, "/api/v3/system/status", nil, &status); err != nil {
		return nil, err
	}
	info.version = status.Version
	var tags []struct {
		ID    int    `json:"id"`
		Label string `json:"label"`
	}
	if err := c.get(ctx, "/api/v3/tag", nil, &tags); err != nil {
		return nil, err
	}
	for _, tag := range tags {
		info.tags[tag.ID] = tag.Label
	}
	var profiles []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := c.get(ctx, "/api/v3/qualityprofile", nil, &profiles); err != nil {
		return nil, err
	}
	for _, profile := range profiles {
		info.profiles[profile.ID] = profile.Name
	}
	if !torrents {
		return info, nil
	}
	list, err := c.allImports(ctx, "")
	if errors.Is(err, errHistory) {
		info.unknown = err
		return info, nil
	}
	for _, record := range list {
		if record.DownloadID != "" {
			info.downloads[record.title()] = append(info.downloads[record.title()], record.DownloadID)
		}
	}
	return info, err
}

// errHistory means that the history can't be put together from its pages.
var errHistory = errors.New("the history")

// allImports returns everything that was imported. With a download, it is only
// what came from that one.
func (c *client) allImports(ctx context.Context, download string) (list []arrRecord, err error) {
	// The managers don't sort records of the same time, so those can move between
	// two pages. Pages of another size end elsewhere.
	for _, size := range []int{historyPage, historyPage - 3, historyPage - 9} {
		if list, err = c.importsBy(ctx, size, download); !errors.Is(err, errHistory) {
			break
		}
	}
	return list, err
}

func (c *client) importsBy(ctx context.Context, size int, download string) ([]arrRecord, error) {
	var list []arrRecord
	received, total := map[int]bool{}, 0
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, errUnexpectedPage
		}
		history, err := c.imports(ctx, page, size, download)
		if err != nil {
			return nil, err
		}
		if len(list) > 0 && len(history.Records) > 0 && history.TotalRecords >= total {
			// If records before this page were deleted, others moved to the pages
			// that are loaded already. Then the last one before it wasn't on those.
			last, err := c.imports(ctx, len(list), 1, download)
			if err != nil {
				return nil, err
			}
			if len(last.Records) != 1 || !received[last.Records[0].ID] || last.TotalRecords != history.TotalRecords {
				return nil, fmt.Errorf("%w changed while it loaded", errHistory)
			}
		}
		for _, record := range history.Records {
			received[record.ID] = true
		}
		list = append(list, history.Records...)
		switch {
		case history.TotalRecords < total:
			// The rest has moved to pages that are loaded already.
			return nil, fmt.Errorf("%w became shorter while it loaded", errHistory)
		case len(received) >= history.TotalRecords:
			return list, nil
		case len(history.Records) == 0:
			return nil, fmt.Errorf("%w ends too early", errHistory)
		}
		total = history.TotalRecords
	}
}

type arrRecord struct {
	ID         int    `json:"id"`
	MovieID    int    `json:"movieId"`
	SeriesID   int    `json:"seriesId"`
	DownloadID string `json:"downloadId"`
}

// title returns the ID of the movie or series.
func (r arrRecord) title() int { return max(r.MovieID, r.SeriesID) }

type arrHistory struct {
	TotalRecords int         `json:"totalRecords"`
	Records      []arrRecord `json:"records"`
}

// imports returns a page of what was imported, the oldest first. With a download,
// it is only what came from that one.
func (c *client) imports(ctx context.Context, page, size int, download string) (*arrHistory, error) {
	query := url.Values{
		"page": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)},
		"sortKey": {"date"}, "sortDirection": {"ascending"}, "eventType": {importedEvent},
	}
	if download != "" {
		query.Set("downloadId", download)
	}
	var history arrHistory
	err := c.get(ctx, "/api/v3/history", query, &history)
	return &history, err
}

// downloadsOf returns what one title was downloaded with.
func (c *client) downloadsOf(ctx context.Context, item *media.ManagedItem) ([]string, error) {
	path, id := "/api/v3/history/movie", "movieId"
	if item.Kind == media.Series {
		path, id = "/api/v3/history/series", "seriesId"
	}
	var records []arrRecord
	if err := c.get(ctx, path, url.Values{id: {strconv.Itoa(item.ID)}, "eventType": {importedEvent}}, &records); err != nil {
		return nil, err
	}
	var downloads []string
	for _, record := range records {
		if record.DownloadID != "" {
			downloads = append(downloads, record.DownloadID)
		}
	}
	return downloads, nil
}

func (a *arrCommon) item(name string, kind media.Kind, info *arrInfo) media.ManagedItem {
	item := media.ManagedItem{
		Manager: name, ID: a.ID, Kind: kind, Title: a.Title, Year: a.Year,
		IDs:    media.IDs{TMDB: a.TMDB, TVDB: a.TVDB, IMDB: a.IMDB},
		Genres: a.Genres, QualityProfile: info.profiles[a.QualityProfileID],
		Monitored: a.Monitored, Status: a.Status, Added: date(a.Added),
		Downloads: info.downloads[a.ID], DownloadsUnknown: info.unknown != nil,
	}
	for _, tag := range a.Tags {
		item.Tags = append(item.Tags, info.tags[tag])
	}
	return item
}

func loadRadarr(ctx context.Context, name string, connection config.Connection, env env) (*part, error) {
	c, err := newClient(connection, "X-Api-Key", "%s")
	if err != nil {
		return nil, err
	}
	info, err := c.arrInfo(ctx, env.torrents)
	if err != nil {
		return nil, err
	}
	type rating struct {
		Value float64 `json:"value"`
	}
	var movies []struct {
		arrCommon
		HasFile         bool     `json:"hasFile"`
		SizeOnDisk      int64    `json:"sizeOnDisk"`
		InCinemas       string   `json:"inCinemas"`
		DigitalRelease  string   `json:"digitalRelease"`
		PhysicalRelease string   `json:"physicalRelease"`
		MovieFile       *arrFile `json:"movieFile"`
		Ratings         struct {
			TMDB rating `json:"tmdb"`
			IMDB rating `json:"imdb"`
		} `json:"ratings"`
	}
	if err := c.get(ctx, "/api/v3/movie", nil, &movies); err != nil {
		return nil, err
	}
	p := &part{version: info.version, warnings: info.warnings()}
	for _, m := range movies {
		item := m.item(name, media.Movie, info)
		item.HasFiles, item.Size = m.HasFile, m.SizeOnDisk
		item.Released = earliest(date(m.InCinemas), date(m.DigitalRelease), date(m.PhysicalRelease))
		if item.Rating = m.Ratings.IMDB.Value; item.Rating == 0 {
			item.Rating = m.Ratings.TMDB.Value
		}
		if m.MovieFile != nil {
			item.FileID, item.FileSize, item.Downloaded = m.MovieFile.ID, m.MovieFile.Size, date(m.MovieFile.DateAdded)
			// Radarr's own sum can be outdated.
			item.Size, item.OnDisk = m.MovieFile.Size, media.DiskName(m.MovieFile.Name)
			if lines := m.MovieFile.Quality.Quality.Resolution; lines > 0 {
				item.Resolution = strconv.Itoa(lines) + "p"
			}
		}
		p.managed = append(p.managed, item)
	}
	return p, nil
}

func loadSonarr(ctx context.Context, name string, connection config.Connection, env env) (*part, error) {
	c, err := newClient(connection, "X-Api-Key", "%s")
	if err != nil {
		return nil, err
	}
	info, err := c.arrInfo(ctx, env.torrents)
	if err != nil {
		return nil, err
	}
	var series []struct {
		arrCommon
		Path       string `json:"path"`
		FirstAired string `json:"firstAired"`
		NextAiring string `json:"nextAiring"`
		Ratings    struct {
			Value float64 `json:"value"`
		} `json:"ratings"`
		Statistics struct {
			EpisodeFileCount int   `json:"episodeFileCount"`
			SizeOnDisk       int64 `json:"sizeOnDisk"`
		} `json:"statistics"`
	}
	if err := c.get(ctx, "/api/v3/series", nil, &series); err != nil {
		return nil, err
	}

	p := &part{version: info.version, warnings: info.warnings(), managed: make([]media.ManagedItem, len(series))}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	slots := make(chan struct{}, episodeRequests)
	var group sync.WaitGroup
	for i, s := range series {
		item := &p.managed[i]
		*item = s.item(name, media.Series, info)
		item.HasFiles, item.Size = s.Statistics.EpisodeFileCount > 0, s.Statistics.SizeOnDisk
		item.Released, item.Rating = date(s.FirstAired), s.Ratings.Value
		item.NextEpisode, item.OnDisk = date(s.NextAiring), media.DiskName(s.Path)
		if !item.HasFiles {
			continue
		}
		slots <- struct{}{}
		if ctx.Err() != nil {
			<-slots
			break
		}
		group.Go(func() {
			defer func() { <-slots }()
			if err := c.episodes(ctx, s.ID, item); err != nil {
				cancel(err)
			}
		})
	}
	group.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return p, nil
}

// episodes adds the episodes that have a file. Specials don't count, since few
// people watch them.
func (c *client) episodes(ctx context.Context, id int, item *media.ManagedItem) error {
	var episodes []struct {
		ID            int      `json:"id"`
		SeasonNumber  int      `json:"seasonNumber"`
		EpisodeNumber int      `json:"episodeNumber"`
		HasFile       bool     `json:"hasFile"`
		FileID        int      `json:"episodeFileId"`
		EpisodeFile   *arrFile `json:"episodeFile"`
	}
	query := url.Values{"seriesId": {strconv.Itoa(id)}, "includeEpisodeFile": {"true"}}
	if err := c.get(ctx, "/api/v3/episode", query, &episodes); err != nil {
		return err
	}
	item.Episodes, item.Files, item.Known = map[media.EpisodeKey]bool{}, map[media.EpisodeKey]media.EpisodeFile{}, map[media.EpisodeKey]bool{}
	for _, e := range episodes {
		key := media.EpisodeKey{Season: e.SeasonNumber, Episode: e.EpisodeNumber}
		item.Known[key] = true
		if !e.HasFile {
			continue
		}
		if e.SeasonNumber > 0 {
			item.Episodes[key] = true
		}
		file := media.EpisodeFile{ID: e.FileID, EpisodeID: e.ID}
		if e.EpisodeFile != nil {
			file.Size, file.Added = e.EpisodeFile.Size, date(e.EpisodeFile.DateAdded)
		}
		item.Files[key] = file
	}
	item.LastEpisodeAdded = item.LastFileAdded()
	return nil
}

func earliest(times ...time.Time) time.Time {
	var first time.Time
	for _, t := range times {
		if !t.IsZero() && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	return first
}

func loadQBittorrent(ctx context.Context, name string, connection config.Connection, _ env) (*part, error) {
	c, err := newClient(connection, "X-Api-Key", "%s")
	if err != nil {
		return nil, err
	}
	list, err := c.torrents(ctx, name)
	if err != nil {
		return nil, err
	}
	return &part{torrents: list}, nil
}

func (c *client) torrents(ctx context.Context, name string) ([]media.Torrent, error) {
	var torrents []struct {
		Hash        string  `json:"hash"`
		State       string  `json:"state"`
		SeedingTime int64   `json:"seeding_time"`
		Ratio       float64 `json:"ratio"`
	}
	if err := c.get(ctx, "/api/v2/torrents/info", nil, &torrents); err != nil {
		return nil, err
	}
	var list []media.Torrent
	for _, t := range torrents {
		list = append(list, media.Torrent{
			Server:   name,
			Hash:     t.Hash,
			Seeding:  t.State == "uploading" || (strings.HasSuffix(t.State, "UP") && t.State != "stoppedUP"),
			SeedTime: time.Duration(t.SeedingTime) * time.Second,
			Ratio:    t.Ratio,
		})
	}
	return list, nil
}
