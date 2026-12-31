package services

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
)

const (
	requestPage  = 100
	tracearrPage = 100
	declined     = 3
)

func loadSeerr(ctx context.Context, name string, connection config.Connection, _ env) (*part, error) {
	c, err := newClient(connection, "X-Api-Key", "%s")
	if err != nil {
		return nil, err
	}
	var status struct {
		Version string `json:"version"`
	}
	if err := c.get(ctx, "/api/v1/status", nil, &status); err != nil {
		return nil, err
	}
	list, err := pages[seerrRequest]{
		size: requestPage,
		id:   func(r *seerrRequest) string { return strconv.Itoa(r.ID) },
		fetch: func(start int) ([]seerrRequest, int, error) {
			var page struct {
				PageInfo struct {
					Results int `json:"results"`
				} `json:"pageInfo"`
				Results []seerrRequest `json:"results"`
			}
			query := url.Values{
				"take": {strconv.Itoa(requestPage)}, "skip": {strconv.Itoa(start)},
				"sort": {"added"}, "sortDirection": {"asc"},
			}
			err := c.get(ctx, "/api/v1/request", query, &page)
			return page.Results, page.PageInfo.Results, err
		},
	}.all(ctx, listPause)
	if err != nil {
		return nil, fmt.Errorf("requests: %w", err)
	}
	p := &part{version: status.Version}
	for _, r := range list {
		if r.Status == declined {
			continue
		}
		by := media.Account{Name: r.RequestedBy.DisplayName}
		if r.RequestedBy.ID > 0 {
			by.Keys = append(by.Keys, fmt.Sprintf("%s:%d", name, r.RequestedBy.ID))
		}
		if r.RequestedBy.PlexID > 0 {
			by.Keys = append(by.Keys, fmt.Sprintf("plex:%d", r.RequestedBy.PlexID))
		}
		if r.RequestedBy.JellyfinUserID != "" {
			by.Keys = append(by.Keys, "jellyfin:"+plainID(r.RequestedBy.JellyfinUserID))
		}
		kind := media.Movie
		if r.Type == "tv" {
			kind = media.Series
		}
		p.requests = append(p.requests, media.Request{
			Server: name, Kind: kind, IDs: media.IDs{TMDB: r.Media.TMDB, TVDB: r.Media.TVDB, IMDB: r.Media.IMDB},
			At: date(r.CreatedAt), By: by,
		})
	}
	return p, nil
}

type seerrRequest struct {
	ID        int    `json:"id"`
	Type      string `json:"type"`
	Status    int    `json:"status"`
	CreatedAt string `json:"createdAt"`
	Media     struct {
		TMDB int    `json:"tmdbId"`
		TVDB int    `json:"tvdbId"`
		IMDB string `json:"imdbId"`
	} `json:"media"`
	RequestedBy struct {
		ID             int    `json:"id"`
		DisplayName    string `json:"displayName"`
		PlexID         int    `json:"plexId"`
		JellyfinUserID string `json:"jellyfinUserId"`
	} `json:"requestedBy"`
}

type tracearrPageOf[T any] struct {
	Data []T `json:"data"`
	Meta struct {
		NextCursor string `json:"nextCursor"`
	} `json:"meta"`
}

func tracearrList[T any](ctx context.Context, c *client, path string, query url.Values, handle func(list []T, next string) error) error {
	query.Set("pageSize", strconv.Itoa(tracearrPage))
	seen := map[string]bool{query.Get("cursor"): true}
	for range maxPages {
		var page tracearrPageOf[T]
		if err := c.get(ctx, "/api/v2/public/"+path, query, &page); err != nil {
			return err
		}
		if err := handle(page.Data, page.Meta.NextCursor); err != nil {
			return err
		}
		if page.Meta.NextCursor == "" {
			return nil
		}
		if seen[page.Meta.NextCursor] {
			return errUnexpectedPage
		}
		seen[page.Meta.NextCursor] = true
		query.Set("cursor", page.Meta.NextCursor)
	}
	return errUnexpectedPage
}

type tracearrPlay struct {
	ID             string  `json:"id"`
	ServerID       string  `json:"server_id"`
	MediaType      string  `json:"media_type"`
	Title          string  `json:"media_title"`
	SeriesTitle    string  `json:"show_title"`
	Season         *int    `json:"season_number"`
	Episode        *int    `json:"episode_number"`
	Year           int     `json:"year"`
	RatingKey      string  `json:"rating_key"`
	GrandparentKey string  `json:"grandparent_rating_key"`
	TMDB           int     `json:"tmdb_id"`
	TVDB           int     `json:"tvdb_id"`
	IMDB           string  `json:"imdb_id"`
	Percent        float64 `json:"percent_complete"`
	Watched        bool    `json:"watched"`
	StartedAt      string  `json:"started_at"`
	StoppedAt      string  `json:"stopped_at"`
	User           struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
}

func loadTracearr(ctx context.Context, name string, connection config.Connection, env env) (*part, error) {
	c, err := newClient(connection, "Authorization", "Bearer %s")
	if err != nil {
		return nil, err
	}
	var servers struct {
		Version text `json:"tracearr_version"`
		Data    []struct {
			ID   string `json:"server_id"`
			Name string `json:"server_name"`
			Type string `json:"server_type"`
		} `json:"data"`
	}
	if err := c.get(ctx, "/api/v2/public/servers", nil, &servers); err != nil {
		return nil, err
	}
	sources := map[string]*watchSource{}
	for _, server := range servers.Data {
		sources[server.ID] = &watchSource{kind: server.Type, name: server.Name}
	}

	p := &part{version: string(servers.Version)}
	type user struct {
		ID            string `json:"id"`
		Username      string `json:"username"`
		PlexAccountID text   `json:"plex_account_id"`
		Accounts      []struct {
			Type    string `json:"server_type"`
			ID      string `json:"external_user_id"`
			Removed string `json:"removed_at"`
		} `json:"accounts"`
	}
	err = tracearrList(ctx, c, "users", url.Values{"include_removed": {"true"}}, func(users []user, _ string) error {
		for _, u := range users {
			account := media.Account{Name: u.Username, Keys: []string{name + ":" + u.ID}}
			if u.PlexAccountID.int() > 0 {
				account.Keys = append(account.Keys, "plex:"+string(u.PlexAccountID))
			}
			// What belongs to all accounts is removed with the last one.
			whole := slices.Clone(account.Keys)
			var last time.Time
			there := len(u.Accounts) == 0
			for _, a := range u.Accounts {
				removed := date(a.Removed)
				there = there || removed.IsZero()
				if removed.After(last) {
					last = removed
				}
				key := ""
				switch {
				case a.ID == "":
				case a.Type == "jellyfin":
					key = "jellyfin:" + plainID(a.ID)
				case a.Type == "plex" && a.ID != "0" && a.ID != "1":
					key = "plex:" + a.ID
				}
				if key == "" {
					continue
				}
				account.Keys = append(account.Keys, key)
				p.status = append(p.status, media.AccountStatus{Key: key, Removed: removed})
				whole = slices.DeleteFunc(whole, func(k string) bool { return k == key })
			}
			if there {
				last = time.Time{}
			}
			for _, key := range whole {
				p.status = append(p.status, media.AccountStatus{Key: key, Removed: last})
			}
			p.links = append(p.links, account)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	plays, err := updatePlays(ctx, env, name+" "+connection.URL, func(from position, page func(map[string]media.Play, string) error) error {
		query := url.Values{}
		if !from.since.IsZero() {
			query.Set("since", from.since.UTC().Format(time.RFC3339))
		}
		if from.cursor != "" {
			query.Set("cursor", from.cursor)
		}
		return tracearrList(ctx, c, "history", query, func(list []tracearrPlay, next string) error {
			plays := map[string]media.Play{}
			for _, h := range list {
				if source := sources[h.ServerID]; source != nil && (h.MediaType == "movie" || h.MediaType == "episode") {
					play := h.play(name, source.kind)
					if play.At.IsZero() {
						return fmt.Errorf("history: no valid time for play %q", h.ID)
					}
					plays[h.ID] = mergePlay(plays[h.ID], play)
				}
			}
			return page(plays, next)
		})
	})
	if err != nil {
		return nil, err
	}
	for id, play := range plays {
		if source := sources[play.Server]; source != nil {
			// Cached history may predate the fallback for an invalid stop.
			if play.At.Before(play.Start) {
				play.At, play.Open = play.Start, true
			}
			if play.At.IsZero() {
				return nil, fmt.Errorf("history: no valid time for play %q", id)
			}
			play.HistoryID = id
			source.plays = append(source.plays, play)
		}
	}
	for _, server := range servers.Data {
		p.watch = append(p.watch, *sources[server.ID])
	}
	return p, nil
}

// play converts a play. Its server is still Tracearr's own ID of the server.
func (h *tracearrPlay) play(name, serverKind string) media.Play {
	id := func(key string) string {
		if serverKind == "plex" {
			return key
		}
		return plainID(key)
	}
	play := media.Play{
		Server: h.ServerID, ItemID: id(h.RatingKey), Kind: media.Movie, Title: h.Title, Year: h.Year,
		IDs:   media.IDs{TMDB: h.TMDB, TVDB: h.TVDB, IMDB: h.IMDB},
		By:    media.Account{Name: h.User.Username, Keys: []string{name + ":" + h.User.ID}},
		Start: date(h.StartedAt), At: date(h.StoppedAt), Percent: h.Percent, Watched: h.Watched,
	}
	if play.At.IsZero() || play.At.Before(play.Start) {
		play.At, play.Open = play.Start, true
	}
	if h.MediaType == "episode" {
		play.EpisodeID = play.ItemID
		play.Kind, play.ItemID, play.Title, play.Year = media.Series, id(h.GrandparentKey), h.SeriesTitle, 0
		play.IDs = media.IDs{}
		play.Episode = media.EpisodeKey{Season: numberOf(h.Season), Episode: numberOf(h.Episode)}
	}
	return play
}

func numberOf(number *int) int {
	if number == nil {
		return media.NoNumber
	}
	return *number
}
