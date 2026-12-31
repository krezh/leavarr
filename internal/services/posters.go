package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/icon"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/store"
)

const (
	posterWidth   = 400
	posterHeight  = 600
	maxPosterSize = 5 << 20
	// posterFetches is how many posters are fetched at once.
	posterFetches = 4

	plexConvert = "/photo/:/transcode"
)

// ErrNoPoster means that there is no poster with this ID.
var ErrNoPoster = errors.New("no such poster")

var posterTypes = []string{"image/jpeg", "image/png", "image/webp", "image/gif"}

// PosterID returns the ID of the first poster of a title that someone can open,
// or nothing if there is none. The ID changes with the poster.
func PosterID(title *media.Title, canOpen func(media.LibraryItem) bool) string {
	for _, item := range title.Library {
		if item.Poster != "" && canOpen(item) {
			return ItemPosterID(item)
		}
	}
	return ""
}

// ItemPosterID returns the ID of the poster of one copy.
func ItemPosterID(item media.LibraryItem) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q %q %q", item.Server, item.ID, item.Poster))
	return hex.EncodeToString(sum[:16])
}

func postersOf(snapshot *media.Snapshot) map[string]media.LibraryItem {
	posters := map[string]media.LibraryItem{}
	for _, title := range snapshot.Titles {
		for _, item := range title.Library {
			if item.Poster != "" {
				posters[ItemPosterID(item)] = item
			}
		}
	}
	return posters
}

// Poster returns a poster of the last load. It fetches the poster from the
// media server the first time. Final is false if the ID could get another image.
func (l *Loader) Poster(ctx context.Context, id string) (image store.Image, final bool, err error) {
	l.mu.Lock()
	item, ok := l.posters[id]
	l.mu.Unlock()
	if !ok {
		return store.Image{}, false, ErrNoPoster
	}
	if image, ok, err := l.cache.Poster(ctx, id); ok || err != nil {
		return image, ok, err
	}
	select {
	case l.fetches <- struct{}{}:
		defer func() { <-l.fetches }()
	case <-ctx.Done():
		return store.Image{}, false, ctx.Err()
	}
	// Another request can have stored it meanwhile.
	if image, ok, err := l.cache.Poster(ctx, id); ok || err != nil {
		return image, ok, err
	}
	original, drawn, err := l.cache.OriginalPoster(ctx, item.Server, item.ID)
	if err != nil {
		return store.Image{}, false, err
	}
	final = true
	if drawn {
		// Leavarr shows the time left itself, so it needs the poster without the
		// icon. With another tag, someone could have changed the poster since.
		image.Type, final = "image/jpeg", original.Tag == item.Poster
		if image.Data, err = icon.Resize(original.Data, posterWidth); err != nil {
			return store.Image{}, false, fmt.Errorf("shrink a poster from %s: %w", item.Server, err)
		}
	} else {
		index := slices.IndexFunc(l.connections, func(c config.NamedConnection) bool { return c.FullName() == item.Server })
		if index < 0 {
			return store.Image{}, false, ErrNoPoster
		}
		if image, err = fetchPoster(ctx, l.connections[index], item); err != nil {
			return store.Image{}, false, fmt.Errorf("%s: %w", item.Server, err)
		}
	}
	if final {
		if err := l.cache.SavePoster(ctx, id, image); err != nil {
			slog.Warn("can't store a poster", "error", err)
		}
	}
	return image, final, nil
}

// preparePosters stores the small posters without an icon, so that no page has to
// wait for them.
func (l *Loader) preparePosters(ctx context.Context, posters PosterStore) error {
	drawn, err := posters.DrawnPosters(ctx)
	if err != nil {
		return err
	}
	tags := map[posterItem]string{}
	for _, p := range drawn {
		tags[posterItem{p.Server, p.Item}] = p.Tag
	}
	var ids []string
	l.mu.Lock()
	for id, item := range l.posters {
		if tags[posterItem{item.Server, item.ID}] == item.Poster {
			ids = append(ids, id)
		}
	}
	l.mu.Unlock()
	for _, id := range ids {
		if _, _, err := l.Poster(ctx, id); ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil && !errors.Is(err, ErrNoPoster) {
			slog.Warn("can't prepare a poster", "error", err)
		}
	}
	return nil
}

// convertQuery makes Plex convert an image to about this size, but not enlarge it.
func convertQuery(path string, width, height int) url.Values {
	return url.Values{"url": {path}, "width": {strconv.Itoa(width)}, "height": {strconv.Itoa(height)}, "minSize": {"1"}, "upscale": {"0"}}
}

func fetchPoster(ctx context.Context, connection config.NamedConnection, item media.LibraryItem) (store.Image, error) {
	var c *client
	var err error
	var path string
	var query url.Values
	if connection.Kind == "plex" {
		c, err = plexClient(connection.Connection)
		path, query = plexConvert, convertQuery(item.Poster, posterWidth, posterHeight)
	} else {
		c, err = jellyfinClient(connection.Connection)
		path = "/Items/" + url.PathEscape(item.ID) + "/Images/Primary"
		query = url.Values{"tag": {item.Poster}, "maxWidth": {strconv.Itoa(posterWidth)}, "quality": {"85"}, "format": {"Webp"}}
	}
	if err != nil {
		return store.Image{}, err
	}
	return c.image(ctx, path, query, maxPosterSize)
}
