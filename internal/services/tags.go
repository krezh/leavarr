package services

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/krezh/leavarr/internal/media"
)

// isManager reports whether a connection has tags instead of collections.
func isManager(name string) bool {
	kind, _, _ := strings.Cut(name, "/")
	return kind == "sonarr" || kind == "radarr"
}

func managedIDs(list []media.Owned) ([]int, error) {
	var ids []int
	for _, owned := range list {
		id, err := strconv.Atoi(owned.Item)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("the ID %q isn't usable", owned.Item)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// tagTitles gives titles a tag that they don't have. It is stored first, so that
// Leavarr can take the tag off even if the answer is unclear.
func (r *Remover) tagTitles(ctx context.Context, at collection, list []media.Owned) error {
	c, kind, err := r.client(at.server)
	if err != nil {
		return err
	}
	ids, err := managedIDs(list)
	if err != nil {
		return err
	}
	tag, err := c.needTag(ctx, at.name)
	if err != nil {
		return err
	}
	for _, owned := range list {
		owned.In = strconv.Itoa(tag)
		if err := r.store.AddCollected(ctx, owned); err != nil {
			return err
		}
	}
	return c.edit(ctx, kind, ids, map[string]any{"tags": []int{tag}, "applyTags": "add"})
}

// untagTitles takes a tag off the titles that Leavarr gave it to. If that fails,
// it tries again after the next load.
func (r *Remover) untagTitles(ctx context.Context, at collection, list []media.Owned) error {
	c, kind, err := r.client(at.server)
	if err != nil {
		return err
	}
	tag, err := c.findTag(ctx, at.name)
	if err != nil {
		return err
	}
	// If another tag has the name now, someone else gave it to them.
	ours := slices.DeleteFunc(slices.Clone(list), func(owned media.Owned) bool { return owned.In != strconv.Itoa(tag) })
	if len(ours) > 0 {
		ids, err := managedIDs(ours)
		if err != nil {
			return err
		}
		if err := c.edit(ctx, kind, ids, map[string]any{"tags": []int{tag}, "applyTags": "remove"}); err != nil {
			return err
		}
	}
	recording, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	for _, owned := range list {
		if err := r.store.RemoveCollected(recording, owned.Collected); err != nil {
			return err
		}
	}
	return nil
}
