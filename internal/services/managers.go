package services

import (
	"context"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
)

const episodeRequests = 4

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
	version  string
	tags     map[int]string
	profiles map[int]string
}

// arrInfo loads what the titles refer to.
func (c *client) arrInfo(ctx context.Context) (*arrInfo, error) {
	info := &arrInfo{tags: map[int]string{}, profiles: map[int]string{}}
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
	return info, nil
}

func (a *arrCommon) item(name string, kind media.Kind, info *arrInfo) media.ManagedItem {
	item := media.ManagedItem{
		Manager: name, ID: a.ID, Kind: kind, Title: a.Title, Year: a.Year,
		IDs:    media.IDs{TMDB: a.TMDB, TVDB: a.TVDB, IMDB: a.IMDB},
		Genres: a.Genres, QualityProfile: info.profiles[a.QualityProfileID],
		Monitored: a.Monitored, Status: a.Status, Added: date(a.Added),
	}
	for _, tag := range a.Tags {
		item.Tags = append(item.Tags, info.tags[tag])
	}
	return item
}

func loadRadarr(ctx context.Context, name string, connection config.Connection, _ env) (*part, error) {
	c, err := newClient(connection, "X-Api-Key", "%s")
	if err != nil {
		return nil, err
	}
	info, err := c.arrInfo(ctx)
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
	p := &part{version: info.version}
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

func loadSonarr(ctx context.Context, name string, connection config.Connection, _ env) (*part, error) {
	c, err := newClient(connection, "X-Api-Key", "%s")
	if err != nil {
		return nil, err
	}
	info, err := c.arrInfo(ctx)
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

	p := &part{version: info.version, managed: make([]media.ManagedItem, len(series))}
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
