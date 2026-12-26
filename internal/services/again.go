package services

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/krezh/leavarr/internal/media"
)

// The states of a title in Seerr in which it does nothing with a request.
const (
	seerrPartlyAvailable = 4
	seerrAvailable       = 5
)

// Refusal is why something can't be done now, in words for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// CanRequest reports whether a removed title can be requested again.
func (r *Remover) CanRequest(removal media.Removal) bool {
	return removal.Deleted && removal.RequestedAgain.IsZero() && r.seerrOf(removal) != "" && media.TMDBOf(removal.Kind, removal.Keys) != 0 && !r.isBack(removal)
}

func (r *Remover) seerrs() []string {
	var names []string
	for _, connection := range r.loader.connections {
		if connection.Kind == "seerr" {
			names = append(names, connection.FullName())
		}
	}
	return names
}

// seerrOf returns where to request it, or nothing if that isn't clear.
func (r *Remover) seerrOf(removal media.Removal) string {
	names := r.seerrs()
	if slices.Contains(names, removal.RequestedFrom) {
		return removal.RequestedFrom
	}
	if len(names) == 1 {
		return names[0]
	}
	return ""
}

// isBack reports whether there are files of the title now.
func (r *Remover) isBack(removal media.Removal) bool {
	snapshot := r.loader.State().Snapshot
	return snapshot != nil && slices.ContainsFunc(snapshot.Titles, func(title *media.Title) bool {
		return title.HasCopy() && media.Relate(title.Keys(), removal.Keys) == media.SameTitle
	})
}

const errRemovingNow = Refusal("Leavarr is removing titles right now. Try again in a moment.")

// RequestAgain requests a removed title in Seerr. It returns a Refusal if Seerr
// wouldn't do anything with the request. Nothing is removed from Seerr in the
// meantime, since that could be this request.
func (r *Remover) RequestAgain(ctx context.Context, id int64) error {
	if !r.running.TryLock() {
		return errRemovingNow
	}
	defer r.running.Unlock()
	lock, err := r.store.LockRemovals(ctx)
	if err != nil {
		return err
	}
	if lock == nil {
		return errRemovingNow
	}
	defer lock.Release()
	history, err := r.store.Removals(ctx, historyLimit)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(history, func(removal media.Removal) bool { return removal.ID == id })
	if index < 0 || !r.CanRequest(history[index]) {
		return Refusal("This can't be requested again.")
	}
	removal := history[index]
	c, _, err := r.client(r.seerrOf(removal))
	if err != nil {
		return err
	}
	// Without the lock, another copy of Leavarr could remove the new request.
	c.once, c.guard = true, holding(lock)
	tmdb, kind := media.TMDBOf(removal.Kind, removal.Keys), "movie"
	if removal.Kind == media.Series {
		kind = "tv"
	}
	var known seerrTitle
	if err := c.get(ctx, seerrPath(removal.Kind, tmdb), nil, &known); err != nil {
		return seerrRefusal(err)
	}
	if status := known.MediaInfo.Status; status == seerrAvailable || status == seerrPartlyAvailable {
		return Refusal("Seerr hasn't noticed yet that the files are gone, so it would ignore the request. Try again after its next availability sync.")
	}
	body := map[string]any{"mediaType": kind, "mediaId": tmdb, "is4k": false}
	if kind == "tv" {
		body["seasons"] = "all"
	}
	var request struct {
		ID int `json:"id"`
	}
	if err := c.post(ctx, "/api/v1/request", body, &request); err != nil {
		return seerrRefusal(err)
	}
	if request.ID == 0 {
		return Refusal("Seerr didn't accept the request, because it has nothing to request.")
	}
	return r.store.SetRequestedAgain(context.WithoutCancel(ctx), id)
}

func seerrRefusal(err error) error {
	if status, ok := errors.AsType[statusError](err); ok && status.code == http.StatusConflict {
		return Refusal("Seerr already has a request for it.")
	}
	return Refusal("Seerr didn't accept the request. " + err.Error() + ".")
}
