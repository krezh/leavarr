package services

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

// collectionBatch keeps URLs short.
const collectionBatch = 50

// collection is where titles go. Plex has separate ones for each library, and
// Jellyfin has one for all.
type collection struct {
	server, name, section string
	kind                  media.Kind
}

// collect puts the titles that wait to leave in the collections of their rules,
// and takes out those that don't leave any more. It never takes out what
// someone else put there. Tags in Sonarr and Radarr work the same way. It
// returns what went wrong.
func (r *Remover) collect(ctx context.Context, state State, now time.Time) ([]string, error) {
	recorded, err := r.store.Collected(ctx)
	if err != nil {
		return nil, err
	}
	finished, err := r.store.Finished(ctx)
	if err != nil {
		return nil, err
	}
	was := map[media.Collected]media.Owned{}
	for _, c := range recorded {
		was[c.Collected] = c
	}
	type listed struct {
		media.LibraryItem
		keys []string
	}
	want, items := map[media.Collected]bool{}, map[media.Collected]listed{}
	for _, title := range state.Snapshot.Titles {
		for _, item := range title.Library {
			items[media.Collected{Server: item.Server, Item: item.ID}] = listed{item, title.Keys()}
		}
		for _, item := range title.Managed {
			items[media.Collected{Server: item.Manager, Item: strconv.Itoa(item.ID)}] = listed{media.LibraryItem{Collections: slices.Concat(item.Tags, item.WaitingTags)}, title.Keys()}
		}
		for i := range r.loader.rules {
			rule := &r.loader.rules[i]
			names, tags := rule.Collections(), rule.WaitingTags()
			if len(names)+len(tags) == 0 {
				continue
			}
			match, ok := rule.Check(title, state.Snapshot, now)
			if !ok || match.State != rules.Leaving || r.isDone(rule, title, state.Snapshot, finished, now) {
				continue
			}
			for _, item := range match.Items {
				for _, name := range names {
					want[media.Collected{Server: item.Server, Collection: name, Item: item.ID}] = true
				}
			}
			if len(tags) == 0 {
				continue
			}
			// If a part of it stays, the tag would be wrong for that.
			if plan := rule.Plan(title, state.Snapshot, now); plan != nil && plan.Managed != nil && plan.Whole {
				for _, tag := range tags {
					want[media.Collected{Server: plan.Managed.Manager, Collection: tag, Item: strconv.Itoa(plan.Managed.ID)}] = true
				}
			}
		}
	}

	add, remove := map[collection][]media.Owned{}, map[collection][]media.Owned{}
	place := func(c media.Collected, item listed) collection {
		at := collection{server: c.Server, name: c.Collection}
		if kind, _, _ := strings.Cut(c.Server, "/"); kind == "plex" && len(item.Sections) > 0 {
			at.section, at.kind = item.Sections[0], item.Kind
		}
		return at
	}
	for c := range want {
		item := items[media.Collected{Server: c.Server, Item: c.Item}]
		if !slices.Contains(item.Collections, c.Collection) {
			// Someone took it out, so it is no longer there because of Leavarr.
			if _, ok := was[c]; ok {
				if err := r.store.RemoveCollected(ctx, c); err != nil {
					return nil, err
				}
			}
			at := place(c, item)
			add[at] = append(add[at], media.Owned{Collected: c, Keys: item.keys})
		}
	}
	for c, owned := range was {
		if want[c] {
			continue
		}
		item, there := items[media.Collected{Server: c.Server, Item: c.Item}]
		if there && slices.Contains(item.Collections, c.Collection) && media.Relate(item.keys, owned.Keys) == media.SameTitle {
			at := place(c, item)
			remove[at] = append(remove[at], owned)
		} else if err := r.store.RemoveCollected(ctx, c); err != nil {
			return nil, err
		}
	}

	var problems []string
	apply := func(changes map[collection][]media.Owned, change func(context.Context, collection, []media.Owned) error) error {
		for _, at := range sortedKeys(changes) {
			list := changes[at]
			slices.SortFunc(list, func(a, b media.Owned) int { return cmp.Compare(a.Item, b.Item) })
			for batch := range slices.Chunk(list, collectionBatch) {
				if err := change(ctx, at, batch); err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					what := fmt.Sprintf("collection %s on %s", at.name, media.ServiceName(at.server))
					if isManager(at.server) {
						what = fmt.Sprintf("tag %s in %s", at.name, media.ServiceName(at.server))
					}
					slog.Error("can't change the "+what, "error", err)
					problems = append(problems, fmt.Sprintf("The %s: %s", what, err))
					break
				}
			}
		}
		return nil
	}
	either := func(tags, collections func(context.Context, collection, []media.Owned) error) func(context.Context, collection, []media.Owned) error {
		return func(ctx context.Context, at collection, list []media.Owned) error {
			if isManager(at.server) {
				return tags(ctx, at, list)
			}
			return collections(ctx, at, list)
		}
	}
	if err := apply(add, either(r.tagTitles, r.addTo)); err != nil {
		return nil, err
	}
	err = apply(remove, either(r.untagTitles, r.takeFrom))
	return problems, err
}

func sortedKeys(changes map[collection][]media.Owned) []collection {
	var keys []collection
	for at := range changes {
		keys = append(keys, at)
	}
	slices.SortFunc(keys, func(a, b collection) int {
		return cmp.Or(cmp.Compare(a.server, b.server), cmp.Compare(a.name, b.name), cmp.Compare(a.section, b.section), cmp.Compare(a.kind, b.kind))
	})
	return keys
}

// findCollections returns the IDs of the collections with this name. Titles are
// added to the first one.
func (c *client) findCollections(ctx context.Context, server string, at collection) (ids []string, err error) {
	smart := false
	if server == "plex" {
		err = c.plexItems(ctx, "/library/sections/"+url.PathEscape(at.section)+"/all", url.Values{"type": {plexCollections}}, func(m plexItem) {
			if m.Title != at.name {
				return
			}
			if m.Smart == "1" || m.Smart == "true" {
				smart = true
			} else {
				ids = append(ids, string(m.RatingKey))
			}
		})
	} else {
		err = c.jellyfinItems(ctx, url.Values{"includeItemTypes": {"BoxSet"}}, func(i jellyfinItem) {
			if i.Name == at.name {
				ids = append(ids, plainID(i.ID))
			}
		})
	}
	if err == nil && len(ids) == 0 && smart {
		err = errors.New("it is a smart collection, so titles can't be added")
	}
	return ids, err
}

func (c *client) plexURI(ctx context.Context, ids []string) (string, error) {
	var identity struct {
		MediaContainer struct {
			MachineIdentifier string `json:"machineIdentifier"`
		}
	}
	if err := c.get(ctx, "/identity", nil, &identity); err != nil {
		return "", err
	}
	if identity.MediaContainer.MachineIdentifier == "" {
		return "", errors.New("the server has no identifier")
	}
	return "server://" + identity.MediaContainer.MachineIdentifier + "/com.plexapp.plugins.library/library/metadata/" + strings.Join(ids, ","), nil
}

func itemsOf(list []media.Owned) (ids []string) {
	for _, owned := range list {
		ids = append(ids, owned.Item)
	}
	return ids
}

func (r *Remover) addTo(ctx context.Context, at collection, list []media.Owned) error {
	c, server, err := r.client(at.server)
	if err != nil {
		return err
	}
	found, err := c.findCollections(ctx, server, at)
	if err != nil {
		return err
	}
	if len(found) > 0 {
		there, err := c.collected(ctx, server, found[0])
		if err != nil {
			return err
		}
		list = slices.DeleteFunc(slices.Clone(list), func(owned media.Owned) bool { return there[owned.Item] })
	}
	if len(list) == 0 {
		return nil
	}
	method, path, err := c.adding(ctx, server, at, found, itemsOf(list))
	if err != nil {
		return err
	}
	// Leavarr only takes out what it surely added itself. If this fails, someone
	// else could have added what is there afterwards.
	if err := c.send(ctx, method, path, nil); err != nil {
		return err
	}
	// It is stored even if Leavarr is stopping.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	if len(found) == 0 {
		if found, err = c.findCollections(ctx, server, at); err != nil {
			return fmt.Errorf("look for the new collection: %w", err)
		}
		if len(found) != 1 {
			return errors.New("the new collection can't be found")
		}
	}
	for _, owned := range list {
		owned.In = found[0]
		if err := r.store.AddCollected(ctx, owned); err != nil {
			return err
		}
	}
	return nil
}

// collected returns what is in a collection.
func (c *client) collected(ctx context.Context, server, id string) (map[string]bool, error) {
	there := map[string]bool{}
	var err error
	if server == "jellyfin" {
		err = c.jellyfinItems(ctx, url.Values{"parentId": {id}}, func(i jellyfinItem) { there[plainID(i.ID)] = true })
	} else {
		err = c.plexItems(ctx, "/library/collections/"+url.PathEscape(id)+"/children", url.Values{}, func(m plexItem) { there[string(m.RatingKey)] = true })
	}
	return there, err
}

// adding returns the request that adds the items to the first collection that
// was found, or to a new one.
func (c *client) adding(ctx context.Context, server string, at collection, found, ids []string) (method, path string, err error) {
	if server == "jellyfin" {
		query := url.Values{"ids": {strings.Join(ids, ",")}}
		if len(found) == 0 {
			query.Set("name", at.name)
			return http.MethodPost, "/Collections?" + query.Encode(), nil
		}
		return http.MethodPost, "/Collections/" + url.PathEscape(found[0]) + "/Items?" + query.Encode(), nil
	}
	uri, err := c.plexURI(ctx, ids)
	if err != nil {
		return "", "", err
	}
	if len(found) > 0 {
		return http.MethodPut, "/library/collections/" + url.PathEscape(found[0]) + "/items?" + url.Values{"uri": {uri}}.Encode(), nil
	}
	plexType := "1"
	if at.kind == media.Series {
		plexType = "2"
	}
	query := url.Values{"type": {plexType}, "title": {at.name}, "smart": {"0"}, "sectionId": {at.section}, "uri": {uri}}
	return http.MethodPost, "/library/collections?" + query.Encode(), nil
}

// takeFrom takes titles out of the collections that Leavarr put them in.
func (r *Remover) takeFrom(ctx context.Context, at collection, list []media.Owned) error {
	c, server, err := r.client(at.server)
	if err != nil {
		return err
	}
	found, err := c.findCollections(ctx, server, at)
	if err != nil {
		return err
	}
	in := map[string][]media.Owned{}
	for _, owned := range list {
		// If another collection has the name now, someone else put it there.
		if slices.Contains(found, owned.In) {
			in[owned.In] = append(in[owned.In], owned)
		} else if err := r.store.RemoveCollected(ctx, owned.Collected); err != nil {
			return err
		}
	}
	for _, id := range found {
		if server == "jellyfin" {
			if len(in[id]) > 0 {
				path := "/Collections/" + url.PathEscape(id) + "/Items?" + url.Values{"ids": {strings.Join(itemsOf(in[id]), ",")}}.Encode()
				if err := r.takeOut(ctx, c, path, in[id]); err != nil {
					return err
				}
			}
			continue
		}
		for _, owned := range in[id] {
			path := "/library/collections/" + url.PathEscape(id) + "/items/" + url.PathEscape(owned.Item)
			if err := r.takeOut(ctx, c, path, []media.Owned{owned}); err != nil {
				return err
			}
		}
	}
	return nil
}

// takeOut sends one request that takes out titles. Unless the server refuses it,
// they could be gone, and what is there later could be from someone else. So
// they don't count as Leavarr's any more, also if the answer is unclear.
func (r *Remover) takeOut(ctx context.Context, c *client, path string, list []media.Owned) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	recording, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	for _, owned := range list {
		if err := r.store.RemoveCollected(recording, owned.Collected); err != nil {
			return err
		}
	}
	err := unlessGone(c.send(ctx, http.MethodDelete, path, nil))
	if status, ok := errors.AsType[statusError](err); ok && status.code >= 400 && status.code < 500 {
		keeping, done := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
		defer done()
		for _, owned := range list {
			err = errors.Join(err, r.store.AddCollected(keeping, owned))
		}
	}
	return err
}
