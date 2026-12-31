package services

import (
	"context"
	"crypto/sha1" //nolint:gosec // Plex names uploaded posters by their SHA-1.
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/icon"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/store"
)

const (
	maxOriginalSize = 30 << 20
	// These are the largest original that Plex converts.
	originalWidth  = 2000
	originalHeight = 3000
	// plexUpload starts the name of an uploaded poster, which ends with its
	// SHA-1. Of a season, seasons/1/ is in between.
	plexUpload = "upload://posters/"
)

// PosterStore keeps the originals of the posters that have an icon.
type PosterStore interface {
	DrawnPosters(ctx context.Context) ([]store.DrawnPoster, error)
	AddDrawnPoster(ctx context.Context, p store.DrawnPoster, original store.Image) error
	UpdateDrawnPoster(ctx context.Context, p store.DrawnPoster) error
	OriginalPoster(ctx context.Context, server, item string) (store.Original, bool, error)
	RemoveDrawnPoster(ctx context.Context, server, item string) error
}

// RestoreStore is what RestorePosters needs.
type RestoreStore interface {
	PosterStore
	LockRemovals(ctx context.Context) (store.RemovalLock, error)
}

// icons draws the time left on posters and puts the originals back.
type icons struct {
	connections []config.NamedConnection
	store       PosterStore
	problems    []string
	// failures has how many posters in a row failed on each server.
	failures map[string]int
}

// posterItem is a title on a media server.
type posterItem struct{ server, item string }

// wantedIcon is what a poster has to show.
type wantedIcon struct {
	posterItem
	name, tag, text string
}

// shownPoster is the poster that a media server has now.
type shownPoster struct {
	// source is what Plex calls it, and sources has every poster it can use.
	source  string
	sources []string
	locked  bool
	// path is where Plex has the image.
	path string
	hash string
	// image is only there on Jellyfin.
	image store.Image
}

func sha1Of(data []byte) string {
	sum := sha1.Sum(data) //nolint:gosec // This finds changes, not forgeries.
	return hex.EncodeToString(sum[:])
}

// iconText fills in the placeholders.
func iconText(text string, leaves, now time.Time) string {
	leaves, now = leaves.In(time.Local), now.In(time.Local)
	midnight := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	left := "Last day"
	switch days := int(midnight(leaves).Sub(midnight(now)).Hours() / 24); {
	case days == 1:
		left = "1 day left"
	case days > 1:
		left = fmt.Sprintf("%d days left", days)
	}
	return strings.NewReplacer(config.IconDate, leaves.Format("2 Jan"), config.IconLeft, left).Replace(text)
}

// wantedIcons returns the posters that have to show an icon.
func (r *Remover) wantedIcons(state State, finished map[string][]media.Finished, now time.Time) []wantedIcon {
	if r.icon == nil {
		return nil
	}
	before, _ := rules.ParsePeriod(r.icon.ShowBefore)
	var list []wantedIcon
	for _, title := range state.Snapshot.Titles {
		// Each rule may cover other copies of the title.
		type copyLeaves struct {
			title   time.Time
			seasons map[int]time.Time
		}
		copies := map[posterItem]*copyLeaves{}
		for i := range r.loader.rules {
			rule := &r.loader.rules[i]
			if !rule.ShowsTimeLeft() {
				continue
			}
			match, ok := rule.Check(title, state.Snapshot, now)
			if !ok || match.State != rules.Leaving || r.isDone(rule, title, state.Snapshot, finished, now) {
				continue
			}
			for _, item := range match.Items {
				at := posterItem{item.Server, item.ID}
				if copies[at] == nil {
					copies[at] = &copyLeaves{seasons: map[int]time.Time{}}
				}
				leaves := copies[at]
				for _, part := range match.Parts {
					if part.State == rules.Leaving && part.Whole {
						leaves.seasons[part.Season] = earlier(leaves.seasons[part.Season], part.Leaves)
					}
				}
				if match.Unit == "" {
					leaves.title = earlier(leaves.title, match.Leaves)
				}
			}
		}
		soon := func(t time.Time) bool { return !t.IsZero() && !t.After(before.After(now)) }
		for _, item := range title.Library {
			at := posterItem{item.Server, item.ID}
			leaves := copies[at]
			if leaves == nil || !slices.Contains(r.icon.Servers, item.Server) {
				continue
			}
			if item.Poster != "" && soon(leaves.title) {
				list = append(list, wantedIcon{at, title.Name, item.Poster, iconText(r.icon.Text, leaves.title, now)})
			}
			for _, number := range slices.Sorted(maps.Keys(leaves.seasons)) {
				if season := item.Seasons[number]; season.Poster != "" && soon(leaves.seasons[number]) {
					list = append(list, wantedIcon{posterItem{item.Server, season.ID}, seasonName(title, number), season.Poster, iconText(r.icon.Text, leaves.seasons[number], now)})
				}
			}
		}
	}
	return list
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || b.Before(a) {
		return b
	}
	return a
}

func seasonName(title *media.Title, number int) string {
	return fmt.Sprintf("%s season %d", title.Name, number)
}

// drawIcons gives the titles that leave soon an icon, and the others their
// original poster. It returns what went wrong.
func (r *Remover) drawIcons(ctx context.Context, state State, now time.Time) ([]string, error) {
	finished, err := r.store.Finished(ctx)
	if err != nil {
		return nil, err
	}
	list, err := r.store.DrawnPosters(ctx)
	if err != nil {
		return nil, err
	}
	drawn := map[posterItem]store.DrawnPoster{}
	for _, p := range list {
		drawn[posterItem{p.Server, p.Item}] = p
	}
	i := &icons{connections: r.loader.connections, store: r.store, failures: map[string]int{}}
	wanted := map[posterItem]bool{}
	for _, want := range r.wantedIcons(state, finished, now) {
		wanted[want.posterItem] = true
		known, ok := drawn[want.posterItem]
		look := fmt.Sprintf("%q %s %s %s", want.text, r.icon.Position, r.icon.Background, r.icon.Color)
		if ok && known.Look == look && known.Tag == want.tag {
			continue
		}
		style := icon.Style{Position: r.icon.Position, Background: r.icon.Background, Color: r.icon.Color}
		if err := i.try(ctx, want.server, want.name, func() error { return i.draw(ctx, want, known, look, style) }); err != nil {
			return nil, err
		}
	}
	names := map[posterItem]string{}
	for _, title := range state.Snapshot.Titles {
		for _, item := range title.Library {
			names[posterItem{item.Server, item.ID}] = title.Name
			for number, season := range item.Seasons {
				names[posterItem{item.Server, season.ID}] = seasonName(title, number)
			}
		}
	}
	for _, p := range list {
		at := posterItem{p.Server, p.Item}
		if wanted[at] {
			continue
		}
		if err := i.try(ctx, p.Server, names[at], func() error { return i.restore(ctx, p) }); err != nil {
			return nil, err
		}
	}
	return i.problems, nil
}

// RestorePosters puts every original poster back. It returns what went wrong.
func RestorePosters(ctx context.Context, connections []config.NamedConnection, posters RestoreStore) ([]string, error) {
	lock, err := posters.LockRemovals(ctx)
	if err != nil {
		return nil, fmt.Errorf("get the lock: %w", err)
	}
	if lock == nil {
		return []string{"Leavarr is changing titles right now, try again later"}, nil
	}
	defer lock.Release()
	list, err := posters.DrawnPosters(ctx)
	if err != nil {
		return nil, err
	}
	i := &icons{connections: connections, store: posters, failures: map[string]int{}}
	for _, p := range list {
		if err := i.try(ctx, p.Server, "", func() error { return i.restore(ctx, p) }); err != nil {
			return nil, err
		}
	}
	return i.problems, nil
}

// RestoreAfterLoad puts the original posters back when removal is off, since
// nothing leaves then.
func RestoreAfterLoad(loader *Loader, posters RestoreStore) {
	loader.afterLoad = append(loader.afterLoad, func(ctx context.Context, _ bool) {
		problems, err := RestorePosters(ctx, loader.connections, posters)
		if err != nil && ctx.Err() == nil {
			slog.Error("can't restore the posters", "error", err)
		}
		for _, problem := range problems {
			slog.Error("can't restore a poster", "problem", problem)
		}
	})
}

// try leaves a server alone after some failures in a row. It only returns an
// error if everything has to stop.
func (i *icons) try(ctx context.Context, server, name string, do func() error) error {
	if i.failures[server] == maxFailures {
		return nil
	}
	err := do()
	if err == nil {
		i.failures[server] = 0
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	i.failures[server]++
	what := "A poster"
	if name != "" {
		what = "The poster of " + name
	}
	slog.Error("can't change a poster", "title", name, "server", server, "error", err)
	i.problems = append(i.problems, fmt.Sprintf("%s on %s: %s", what, media.ServiceName(server), err))
	return nil
}

func (i *icons) client(server string) (*client, string, error) {
	return clientOf(i.connections, server)
}

// draw puts an icon on the original poster. It is stored what the server gets
// before it gets it, so an icon is never mistaken for an original.
func (i *icons) draw(ctx context.Context, want wantedIcon, known store.DrawnPoster, look string, style icon.Style) error {
	shown, err := i.shown(ctx, want.server, want.item)
	if err != nil {
		return err
	}
	var original store.Image
	ours := slices.Contains(known.Drawn, shown.hash)
	switch {
	case ours && known.Look == look:
		known.Tag = want.tag
		return i.store.UpdateDrawnPoster(ctx, known)
	case ours:
		stored, ok, err := i.store.OriginalPoster(ctx, want.server, want.item)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("the original is missing")
		}
		original = stored.Image
	default:
		if original, err = i.original(ctx, want.server, shown); err != nil {
			return err
		}
		known = store.DrawnPoster{Server: want.server, Item: want.item, Source: shown.source, Locked: shown.locked}
	}
	data, err := icon.Draw(original.Data, want.text, style)
	if err != nil {
		return err
	}
	known.Look, known.Tag = "", ""
	if hash := sha1Of(data); !slices.Contains(known.Drawn, hash) {
		known.Drawn = append(known.Drawn, hash)
	}
	if ours {
		err = i.store.UpdateDrawnPoster(ctx, known)
	} else {
		err = i.store.AddDrawnPoster(ctx, known, original)
	}
	if err != nil {
		return err
	}
	if err := i.upload(ctx, want.server, want.item, store.Image{Type: "image/jpeg", Data: data}); err != nil {
		return err
	}
	known.Look = look
	return i.store.UpdateDrawnPoster(ctx, known)
}

// restore puts the original back, unless someone else changed the poster or the
// title is gone.
func (i *icons) restore(ctx context.Context, p store.DrawnPoster) error {
	forget := func() error { return i.store.RemoveDrawnPoster(ctx, p.Server, p.Item) }
	shown, err := i.shown(ctx, p.Server, p.Item)
	if unlessGone(err) != nil {
		return err
	}
	if err != nil {
		return forget()
	}
	ours := slices.Contains(p.Drawn, shown.hash)
	switch {
	case ours && p.Source != "" && slices.Contains(shown.sources, p.Source):
		c, _, err := i.client(p.Server)
		if err != nil {
			return err
		}
		if err := c.send(ctx, http.MethodPut, plexPath(p.Item)+"/poster?"+url.Values{"url": {p.Source}}.Encode(), nil); err != nil {
			return err
		}
	case ours:
		original, ok, err := i.store.OriginalPoster(ctx, p.Server, p.Item)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("the original is missing")
		}
		if err := i.upload(ctx, p.Server, p.Item, original.Image); err != nil {
			return err
		}
	case p.Source == "" || shown.source != p.Source:
		return forget()
	}
	if kind, _, _ := strings.Cut(p.Server, "/"); kind == "plex" && !p.Locked {
		c, _, err := i.client(p.Server)
		if err != nil {
			return err
		}
		if err := c.send(ctx, http.MethodPut, plexPath(p.Item)+"?thumb.locked=0", nil); err != nil {
			return err
		}
	}
	return forget()
}

func plexPath(item string) string { return "/library/metadata/" + url.PathEscape(item) }

func jellyfinPosterPath(item string) string {
	return "/Items/" + url.PathEscape(item) + "/Images/Primary"
}

func (i *icons) shown(ctx context.Context, server, item string) (shownPoster, error) {
	c, kind, err := i.client(server)
	if err != nil {
		return shownPoster{}, err
	}
	if kind == "jellyfin" {
		image, err := c.image(ctx, jellyfinPosterPath(item), nil, maxOriginalSize)
		return shownPoster{image: image, hash: sha1Of(image.Data)}, err
	}
	var details struct {
		MediaContainer struct {
			Metadata []struct {
				Thumb string `json:"thumb"`
				Field []struct {
					Name   string `json:"name"`
					Locked text   `json:"locked"`
				}
			}
		}
	}
	if err := c.get(ctx, plexPath(item), nil, &details); err != nil {
		return shownPoster{}, err
	}
	var posters struct {
		MediaContainer struct {
			Metadata []struct {
				RatingKey string `json:"ratingKey"`
				Selected  text   `json:"selected"`
			}
		}
	}
	if err := c.get(ctx, plexPath(item)+"/posters", nil, &posters); err != nil {
		return shownPoster{}, err
	}
	yes := func(t text) bool { return t == "true" || t == "1" }
	var shown shownPoster
	for _, m := range details.MediaContainer.Metadata {
		shown.path = m.Thumb
		for _, field := range m.Field {
			shown.locked = shown.locked || field.Name == "thumb" && yes(field.Locked)
		}
	}
	for _, poster := range posters.MediaContainer.Metadata {
		shown.sources = append(shown.sources, poster.RatingKey)
		if yes(poster.Selected) {
			shown.source = poster.RatingKey
		}
	}
	if name, ok := strings.CutPrefix(shown.source, plexUpload); ok {
		shown.hash = name[strings.LastIndex(name, "/")+1:]
	}
	return shown, nil
}

func (i *icons) original(ctx context.Context, server string, shown shownPoster) (store.Image, error) {
	if shown.image.Data != nil {
		return shown.image, nil
	}
	c, _, err := i.client(server)
	if err != nil {
		return store.Image{}, err
	}
	if !strings.HasPrefix(shown.path, "/") {
		return store.Image{}, errors.New("the server has no image of the poster")
	}
	image, err := c.image(ctx, shown.path, nil, maxOriginalSize)
	if status, ok := errors.AsType[statusError](err); ok && status.redirects() {
		// Plex has the image somewhere else, and gets it to convert it.
		return c.image(ctx, plexConvert, convertQuery(shown.path, originalWidth, originalHeight), maxOriginalSize)
	}
	return image, err
}

func (i *icons) upload(ctx context.Context, server, item string, image store.Image) error {
	c, kind, err := i.client(server)
	if err != nil {
		return err
	}
	request := call{method: http.MethodPost, path: plexPath(item) + "/posters", contentType: image.Type, body: image.Data}
	if kind == "jellyfin" {
		request.path, request.body = jellyfinPosterPath(item), []byte(base64.StdEncoding.EncodeToString(image.Data))
	}
	return c.request(ctx, request, ignoreBody)
}
