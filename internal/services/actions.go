package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/store"
)

const (
	// seerrTimeout is how long Leavarr tries to remove a title from Seerr.
	seerrTimeout = 2 * time.Minute

	// maxSeerrWait is how long a media server may keep listing a deleted title.
	maxSeerrWait = 7 * 24 * time.Hour

	seerrStep   = "Remove it from Seerr"
	seerrDone   = "Removed it from Seerr"
	seerrKept   = "Left it in Seerr, since someone requested it again"
	seerrFiles  = "Left it in Seerr, since it has files again"
	seerrListed = "Left it in Seerr, since a media server still lists it"
	seerrStays  = "Left it in Seerr, since the rule doesn't remove it there any more"
)

var (
	errNewFiles    = errors.New("it has files again")
	errNotLoaded   = errors.New("the connections have to load first")
	errListed      = errors.New("a media server lists it")
	errStillListed = errors.New("a media server still lists it")
	errStays       = errors.New("the rule doesn't remove it any more")
	errPaused      = errors.New("removals are paused")
	errPending     = errors.New("a protection of it waits for approval")
	errNotNow      = errors.New("it can't leave now")
)

// waits reports whether Seerr only has to be tried again later, without
// anything having gone wrong.
func waits(err error) bool {
	return slices.ContainsFunc([]error{errNotLoaded, errListed, errPaused, errPending, errNotNow}, func(reason error) bool { return errors.Is(err, reason) })
}

// guard can stop a change right before it is sent.
type guard func(ctx context.Context) error

// holding is a guard for as long as the lock is held.
func holding(lock store.RemovalLock) guard {
	return func(ctx context.Context) error {
		if err := lock.Held(ctx); err != nil {
			return fmt.Errorf("lost the lock: %w", err)
		}
		return nil
	}
}

// within also stops a change that comes too long after the last check, since the
// first guard can take a while.
func within(allowed guard, checked time.Time, limit time.Duration) guard {
	return func(ctx context.Context) error {
		if err := allowed(ctx); err != nil {
			return err
		}
		if time.Since(checked) > limit {
			return errTooLate
		}
		return nil
	}
}

var errTooLate = errors.New("too much time has passed since the last check")

// change carries out one action, except in Seerr. What is already gone is fine.
func (r *Remover) change(ctx context.Context, allowed guard, action rules.Action, plan *rules.Plan, title *media.Title) error {
	c, kind, err := r.client(action.Service)
	if err != nil {
		return err
	}
	c.once, c.guard = true, allowed
	if slices.Contains(slices.Concat(action.Files, action.Episodes), 0) {
		return errors.New("an ID isn't known")
	}
	switch action.Kind {
	case rules.Unmonitor:
		return c.send(ctx, http.MethodPut, "/api/v3/episode/monitor", map[string]any{"episodeIds": action.Episodes, "monitored": false})
	case rules.Delete:
		return c.delete(ctx, kind, plan.Managed.ID)
	case rules.AddExclusion:
		return c.exclude(ctx, kind, plan.Managed)
	case rules.SetProfile:
		return c.setProfile(ctx, kind, plan.Managed.ID, action.Value)
	case rules.AddTag:
		return c.addTag(ctx, kind, plan.Managed.ID, action.Value)
	case rules.RemoveTorrent:
		return c.send(ctx, http.MethodPost, "/api/v2/torrents/delete", url.Values{"hashes": {strings.Join(action.Hashes, "|")}, "deleteFiles": {"true"}})
	case rules.DeleteFiles:
		if len(action.Files) == 0 {
			return errors.New("there are no files")
		}
		return c.send(ctx, http.MethodDelete, "/api/v3/episodefile/bulk", map[string]any{"episodeFileIds": action.Files})
	case rules.DeleteFromServer:
		if action.Item == "" {
			return errors.New("its ID isn't known")
		}
		path := "/library/metadata/"
		if kind == "jellyfin" {
			path = "/Items/"
		}
		return unlessGone(c.send(ctx, http.MethodDelete, path+url.PathEscape(action.Item), nil))
	}
	return fmt.Errorf("unknown step %q for %s", action.Kind, title.Name)
}

func unlessGone(err error) error {
	if status, ok := errors.AsType[statusError](err); ok && status.code == http.StatusNotFound {
		return nil
	}
	return err
}

// delete removes a title and its folder. The manager answers before the files
// are gone.
func (c *client) delete(ctx context.Context, kind string, id int) error {
	if id == 0 {
		return errors.New("its ID isn't known")
	}
	path := "/api/v3/movie/"
	if kind == "sonarr" {
		path = "/api/v3/series/"
	}
	return c.send(ctx, http.MethodDelete, fmt.Sprint(path, id, "?deleteFiles=true"), nil)
}

type seerrTitle struct {
	MediaInfo struct {
		ID       int              `json:"id"`
		Status   int              `json:"status"`
		Requests []seerrRequested `json:"requests"`
	} `json:"mediaInfo"`
}

type seerrRequested struct {
	CreatedAt time.Time `json:"createdAt"`
	Status    int       `json:"status"`
}

func seerrPath(kind media.Kind, tmdb int) string {
	if kind == media.Series {
		return fmt.Sprint("/api/v1/tv/", tmdb)
	}
	return fmt.Sprint("/api/v1/movie/", tmdb)
}

// removeFromSeerr removes what every Seerr knows about a title, with its
// requests, so that people can request it again. If someone did that after the
// given time, it stays. The check, if there is one, is made for every Seerr, and
// allowed right before a removal. It returns what it did.
func (r *Remover) removeFromSeerr(ctx context.Context, check, allowed guard, kind media.Kind, tmdb int, after time.Time) (string, error) {
	names := r.seerrs()
	var stays []string
	for _, name := range names {
		err := errTooLate
		kept := false
		// Everything is asked again if it took too long.
		for try := 0; try < maxChecks && errors.Is(err, errTooLate); try++ {
			kept, err = r.removeFromOneSeerr(ctx, name, check, allowed, kind, tmdb, after)
		}
		if errors.Is(err, errTooLate) {
			return "", errTooSlow
		}
		if err != nil {
			return "", err
		}
		if kept {
			stays = append(stays, media.ServiceName(name))
		}
	}
	switch len(stays) {
	case 0:
		return seerrDone, nil
	case len(names):
		return seerrKept, nil
	}
	return "Left it in " + strings.Join(stays, " and ") + ", since someone requested it again there, and removed it from every other Seerr", nil
}

// removeFromOneSeerr reports whether the title stays for a newer request.
func (r *Remover) removeFromOneSeerr(ctx context.Context, name string, check, allowed guard, kind media.Kind, tmdb int, after time.Time) (kept bool, err error) {
	c, _, err := r.client(name)
	if err != nil {
		return false, err
	}
	c.once, c.guard = true, within(allowed, time.Now(), r.maxCheckTime)
	var known seerrTitle
	if err := unlessGone(c.get(ctx, seerrPath(kind, tmdb), nil, &known)); err != nil || known.MediaInfo.ID == 0 {
		return false, err
	}
	if slices.ContainsFunc(known.MediaInfo.Requests, func(request seerrRequested) bool { return request.CreatedAt.After(after) }) {
		return true, nil
	}
	if check != nil {
		if err := check(ctx); err != nil {
			return false, err
		}
	}
	return false, unlessGone(c.send(ctx, http.MethodDelete, fmt.Sprint("/api/v1/media/", known.MediaInfo.ID), nil))
}

// goneFrom returns an error if a deleted title can't be removed from Seerr yet,
// or not at all. Seerr has one entry for all copies, and only a full load from
// after the removal shows whether there is another one.
func goneFrom(state State, removal media.Removal) error {
	if !state.since.After(removal.At) {
		return errNotLoaded
	}
	listed := false
	for _, title := range state.Snapshot.Titles {
		// It could be another copy even if that isn't sure.
		if media.Relate(title.PossibleKeys(), removal.Keys) == media.Unrelated && !state.Snapshot.CouldBe(title, removal.Keys) {
			continue
		}
		if slices.ContainsFunc(title.Managed, func(item media.ManagedItem) bool { return item.HasFiles }) {
			return errNewFiles
		}
		listed = listed || len(title.Library) > 0
	}
	switch {
	case listed && state.since.Sub(removal.At) > maxSeerrWait:
		return errStillListed
	case listed:
		return errListed
	}
	return nil
}

// stillLeaves returns what is due of a title of which nothing was deleted, or an
// error unless the rule still only removes it from Seerr. Someone could have
// protected it, for example.
func (r *Remover) stillLeaves(state State, removal media.Removal, now time.Time) (Due, error) {
	result := errStays
	for _, title := range state.Snapshot.Titles {
		if title.Kind != removal.Kind || media.Relate(title.Keys(), removal.Keys) != media.SameTitle {
			continue
		}
		if slices.ContainsFunc(title.Protections, func(p media.Protection) bool { return p.State == media.Pending && p.Active(now) }) {
			result = errPending
			continue
		}
		for _, match := range rules.Decide(r.loader.rules, title, state.Snapshot, now) {
			if match.Rule != removal.Rule || match.State != rules.Leaving {
				continue
			}
			if due, plan := rules.RuleOf(r.loader.rules, match).Due(title, state.Snapshot, now); sameInSeerr(plan, removal) {
				return Due{Title: title, Match: due, plan: plan, at: now}, nil
			}
		}
	}
	return Due{}, result
}

// sameInSeerr reports whether a plan deletes nothing and removes from Seerr what
// the earlier one did.
func sameInSeerr(plan *rules.Plan, removal media.Removal) bool {
	if plan == nil || plan.Deletes() {
		return false
	}
	return managerOf(plan) == removal.Manager && slices.ContainsFunc(plan.Actions, func(action rules.Action) bool {
		return action.Kind == rules.RemoveFromSeerr && action.TMDB == media.TMDBOf(removal.Kind, removal.Keys)
	})
}

// finishSeerr removes titles from Seerr that are deleted, and those for which
// that failed before.
func (r *Remover) finishSeerr(ctx context.Context, lock store.RemovalLock) error {
	list, err := r.store.StillInSeerr(ctx)
	if err != nil {
		return err
	}
	failures := 0
	for _, removal := range list {
		if err := lock.Held(ctx); err != nil {
			return fmt.Errorf("lost the lock: %w", err)
		}
		err := r.finishInSeerr(ctx, lock, removal)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err == nil:
			failures = 0
		case errors.Is(err, errPaused):
			return nil
		case waits(err):
		default:
			slog.Error("can't remove a title from Seerr", "title", removal.Name, "error", err)
			removal.Error = err.Error()
			r.loader.notifier.failedRemoval(ctx, removal, err)
			// The others come first after the next load.
			if failures++; failures == maxFailures {
				return nil
			}
		}
	}
	return nil
}

// finishInSeerr removes a title from Seerr and stores how that went. If its
// files were deleted, it only does so once nothing of it is left.
func (r *Remover) finishInSeerr(ctx context.Context, lock store.RemovalLock, removal media.Removal) error {
	held := holding(lock)
	allowed := func(ctx context.Context) error {
		if err := held(ctx); err != nil {
			return err
		}
		if paused, err := r.store.Paused(ctx); err != nil {
			return err
		} else if paused {
			return errPaused
		}
		state := r.loader.State()
		if !state.usable() {
			return errNotLoaded
		}
		if !removal.Deleted {
			_, err := r.stillLeaves(state, removal, time.Now())
			return err
		}
		return goneFrom(state, removal)
	}
	var check guard
	if !removal.Deleted {
		check = func(ctx context.Context) error { return r.checkInSeerr(ctx, removal) }
	}
	since := removal.SeenAt
	if since.IsZero() {
		since = removal.At
	}
	asking, done := context.WithTimeout(ctx, seerrTimeout)
	defer done()
	step := ""
	// What someone saved just before this counts, and nobody can save anything
	// until it is done.
	err := r.loader.hold(asking, lock, func(State) error {
		err := allowed(asking)
		if err == nil {
			step, err = r.removeFromSeerr(asking, check, allowed, removal.Kind, media.TMDBOf(removal.Kind, removal.Keys), since)
		}
		return err
	})

	recording, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	switch {
	case errors.Is(err, errNewFiles):
		step = seerrFiles
	case errors.Is(err, errStillListed):
		step = seerrListed
	case errors.Is(err, errStays):
		step = seerrStays
	case waits(err):
		return err
	case err != nil:
		err = fmt.Errorf("%s: %w", seerrStep, err)
		if ctx.Err() == nil {
			err = errors.Join(err, r.store.FailedInSeerr(recording, removal.ID, err.Error()))
		}
		return err
	}
	if err := r.store.ForgottenBySeerr(recording, removal.ID, step); err != nil {
		return err
	}
	slog.Info("finished a title in Seerr", "title", removal.Name, "step", step)
	r.loader.notifier.forget(recording, removalNotices(removal)...)
	return nil
}

// checkInSeerr asks the services whether a title of which nothing was deleted
// can still be removed from Seerr.
func (r *Remover) checkInSeerr(ctx context.Context, removal media.Removal) error {
	due, err := r.stillLeaves(r.loader.State(), removal, time.Now())
	if err != nil {
		return err
	}
	reason, err := r.check(ctx, due, due.plan.Actions, 0, false)
	if err == nil && reason != "" {
		err = fmt.Errorf("%w: %s", errNotNow, reason)
	}
	return err
}

// edit changes settings of movies or series in their manager.
func (c *client) edit(ctx context.Context, kind string, titles []int, changes map[string]any) error {
	path, ids := "/api/v3/movie/editor", "movieIds"
	if kind == "sonarr" {
		path, ids = "/api/v3/series/editor", "seriesIds"
	}
	body := map[string]any{ids: titles}
	maps.Copy(body, changes)
	return c.send(ctx, http.MethodPut, path, body)
}

func (c *client) setProfile(ctx context.Context, kind string, id int, name string) error {
	var profiles []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := c.get(ctx, "/api/v3/qualityprofile", nil, &profiles); err != nil {
		return err
	}
	for _, profile := range profiles {
		if strings.EqualFold(profile.Name, name) {
			return c.edit(ctx, kind, []int{id}, map[string]any{"qualityProfileId": profile.ID})
		}
	}
	return errors.New("there is no such quality profile")
}

type arrTag struct {
	ID    int    `json:"id,omitempty"`
	Label string `json:"label"`
}

// findTag returns the ID of a tag, or 0 if there is none.
func (c *client) findTag(ctx context.Context, label string) (int, error) {
	var tags []arrTag
	if err := c.get(ctx, "/api/v3/tag", nil, &tags); err != nil {
		return 0, err
	}
	for _, tag := range tags {
		if strings.EqualFold(tag.Label, label) {
			return tag.ID, nil
		}
	}
	return 0, nil
}

// needTag returns the ID of a tag, which it creates if there is none.
func (c *client) needTag(ctx context.Context, label string) (int, error) {
	if id, err := c.findTag(ctx, label); err != nil || id != 0 {
		return id, err
	}
	var added arrTag
	if err := c.post(ctx, "/api/v3/tag", arrTag{Label: label}, &added); err != nil {
		return 0, err
	}
	if added.ID == 0 {
		return 0, errors.New("the new tag has no ID")
	}
	return added.ID, nil
}

func (c *client) addTag(ctx context.Context, kind string, id int, label string) error {
	tag, err := c.needTag(ctx, label)
	if err != nil {
		return err
	}
	return c.edit(ctx, kind, []int{id}, map[string]any{"tags": []int{tag}, "applyTags": "add"})
}

// exclude keeps import lists from adding the title again. Adding it twice is an
// error, so it looks first.
func (c *client) exclude(ctx context.Context, kind string, item *media.ManagedItem) error {
	path, body := "/api/v3/exclusions", map[string]any{"tmdbId": item.IDs.TMDB, "movieTitle": item.Title, "movieYear": item.Year}
	if kind == "sonarr" {
		path, body = "/api/v3/importlistexclusion", map[string]any{"tvdbId": item.IDs.TVDB, "title": item.Title}
	}
	var list []struct {
		TMDB int `json:"tmdbId"`
		TVDB int `json:"tvdbId"`
	}
	if err := c.get(ctx, path, nil, &list); err != nil {
		return err
	}
	for _, exclusion := range list {
		if (kind == "radarr" && exclusion.TMDB == item.IDs.TMDB) || (kind == "sonarr" && exclusion.TVDB == item.IDs.TVDB) {
			return nil
		}
	}
	return c.send(ctx, http.MethodPost, path, body)
}
