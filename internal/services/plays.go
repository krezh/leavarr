package services

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/store"
)

const (
	// playOverlap is how far back plays are fetched again, since a play can
	// still change after it started.
	playOverlap = 48 * time.Hour
	// fullInterval is how often all plays are fetched again, to notice old
	// plays that were added or removed later.
	fullInterval = 7 * 24 * time.Hour
)

// Cache keeps loaded data between loads and restarts.
type Cache interface {
	LastLoad(ctx context.Context) (key string, data []byte, err error)
	SaveLoad(ctx context.Context, key string, data []byte, posters []string) error
	Plays(ctx context.Context, source string) (map[string]media.Play, store.Sync, error)
	SavePlays(ctx context.Context, source string, plays map[string]media.Play, sync store.Sync, replace bool) error
	Poster(ctx context.Context, id string) (store.Image, bool, error)
	SavePoster(ctx context.Context, id string, image store.Image) error
	OriginalPoster(ctx context.Context, server, item string) (store.Original, bool, error)
	Accounts(ctx context.Context) (signedIn, links []media.Account, err error)
	Link(ctx context.Context, keys []string) error
	Unlink(ctx context.Context, keys []string) error
	Groups(ctx context.Context) ([]store.Group, error)
	Protections(ctx context.Context) ([]media.Protection, error)
	AddProtection(ctx context.Context, protection media.Protection, markers map[media.RuleKey]time.Time, accounts ...string) (replaced []media.Protection, err error)
	DecideProtection(ctx context.Context, protection media.Protection) (bool, error)
	EndProtection(ctx context.Context, id int64) error
	Votes(ctx context.Context) ([]media.Vote, error)
	AddVote(ctx context.Context, vote media.Vote) error
	RemoveVotes(ctx context.Context, keys, accounts []string) error
	ClearVotes(ctx context.Context, ids []int64) error
	Deleted(ctx context.Context) ([]media.Removal, error)
	Countdowns(ctx context.Context) (map[media.RuleKey]time.Time, error)
	SaveCountdowns(ctx context.Context, countdowns map[media.RuleKey]time.Time) error
}

// env is what a connection uses while it loads.
type env struct {
	Cache
	// progress reports how many views there are so far.
	progress func(views int)
	// torrents is true if a torrent client is connected.
	torrents bool
}

// position is where a fetch starts. The zero value means everything.
type position struct {
	since  time.Time
	cursor string
}

// fetchPlays calls page with the plays of each page, and the cursor of the page
// after it.
type fetchPlays func(from position, page func(plays map[string]media.Play, next string) error) error

// updatePlays returns all plays of a source, of which it only fetches the new
// ones. The first time, it stores every page and can continue after a restart.
func updatePlays(ctx context.Context, env env, source string, fetch fetchPlays) (map[string]media.Play, error) {
	now := time.Now()
	plays, sync, err := env.Plays(ctx, source)
	if err != nil {
		return nil, err
	}
	first := sync.FullAt.IsZero()
	full := !first && now.Sub(sync.FullAt) > fullInterval
	stored := plays
	if full {
		plays = map[string]media.Play{}
	}
	env.progress(len(plays))
	changed := map[string]media.Play{}
	add := func(page map[string]media.Play, _ string) error {
		for id, play := range page {
			play = withHistory(stored[id], mergePlay(plays[id], play))
			plays[id], changed[id] = play, play
		}
		env.progress(len(plays))
		return nil
	}

	if first {
		if sync.Since.IsZero() {
			sync.Since = now.Add(-playOverlap)
		}
		addAndSave := func(page map[string]media.Play, next string) error {
			clear(changed)
			_ = add(page, next)
			sync.Cursor = next
			return env.SavePlays(ctx, source, changed, sync, false)
		}
		resumed := sync.Cursor != ""
		err = fetch(position{cursor: sync.Cursor}, addAndSave)
		if status, ok := errors.AsType[statusError](err); ok && resumed && status.code == http.StatusBadRequest {
			// The service doesn't know the stored position any more.
			sync.Cursor = ""
			err = fetch(position{}, addAndSave)
		}
		if err != nil {
			return nil, err
		}
		clear(changed)
	}
	if !first || now.Sub(sync.Since) > playOverlap {
		from := position{since: sync.Since}
		if full {
			from = position{}
		}
		if err := fetch(from, add); err != nil {
			return nil, err
		}
	}
	if first || full {
		sync.FullAt = now
	}
	media.MarkRenumbered(plays, changed)
	sync.Since, sync.Cursor = now.Add(-playOverlap), ""
	return plays, env.SavePlays(ctx, source, changed, sync, full)
}

// mergePlay updates a stored play. If a play was paused for long, the service
// may only report the last part of it.
func mergePlay(old, play media.Play) media.Play {
	if old.At.After(play.At) {
		play.At = old.At
	}
	play.Percent = max(play.Percent, old.Percent)
	play.Watched = play.Watched || old.Watched
	return withHistory(old, play)
}

// withHistory preserves evidence that can disappear even on a full refresh.
func withHistory(old, play media.Play) media.Play {
	itemID := play.ItemID
	play = play.After(old)
	if play.Kind == media.Series && old.Kind == media.Series && play.Server == old.Server {
		if play.EpisodeID == "" {
			play.EpisodeID = old.EpisodeID
		}
		// A correction can leave other history rows pointing to the old ID.
		// Keep both sides of each change, including repeated corrections.
		if len(old.PriorEpisodeIDs) > 0 || (old.EpisodeID != "" && old.EpisodeID != play.EpisodeID) {
			ids := slices.Concat(old.PriorEpisodeIDs, play.PriorEpisodeIDs)
			if old.EpisodeID != "" {
				ids = append(ids, old.EpisodeID)
			}
			slices.Sort(ids)
			play.PriorEpisodeIDs = slices.Compact(ids)
		}
		// Losing a number must not make another report with the same
		// episode ID look certain. A changed parent is also ambiguous.
		play.Renumbered = play.Renumbered || old.Renumbered ||
			(old.ItemID != "" && itemID != "" && old.ItemID != itemID) ||
			(old.EpisodeID != "" && play.EpisodeID != old.EpisodeID) ||
			(old.Episode.Numbered() && old.Episode != play.Episode)
	}
	if !old.Start.IsZero() && (play.Start.IsZero() || old.Start.Before(play.Start)) {
		play.Start = old.Start
	}
	return play
}

// remember updates only the rows with something new. The combined plays use
// connection names, but the cache needs each tracker's own server IDs.
func (l *Loader) remember(ctx context.Context, source string, corrections map[string]media.Correction) error {
	plays, sync, err := l.cache.Plays(ctx, source)
	if err != nil {
		return err
	}
	changed := make(map[string]media.Play, len(corrections))
	for id, correction := range corrections {
		play, ok := plays[id]
		if !ok {
			return errors.New("play missing from cache")
		}
		play.Renumbered = play.Renumbered || correction.Renumbered
		play.Earlier = slices.Concat(play.Earlier, correction.Series)
		changed[id] = play
	}
	return l.cache.SavePlays(ctx, source, changed, sync, false)
}
