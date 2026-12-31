package services

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

// newTag is the ID that the stand-ins give a new tag.
const newTag = 50

func (b *bench) expectTagged(name string, want ...int) {
	b.Helper()
	if got := b.services.Tagged(name, newTag); !slices.Equal(got, want) {
		b.Errorf("tagged in %s = %v, want %v", name, got, want)
	}
}

func TestTagWhileWaiting(t *testing.T) {
	b := newBench(t, plenty, "steps=tag_while_waiting:leaving,delete", "still_seeding=ignore")
	b.loader.rules = b.loader.rules[:1]
	b.store.paused = true
	b.load()
	b.expectTagged("radarr", 2, 3)
	b.load()
	b.expect(`radarr POST /api/v3/tag {"label":"leaving"}`, `radarr PUT /api/v3/movie/editor {"applyTags":"add","movieIds":[2,3],"tags":[50]}`)

	// Someone gave this one the tag, so it keeps it.
	b.services.Tag("radarr", newTag, 1)
	protect := []media.Protection{{ID: 1, Keys: []string{"movie/tmdb/101"}, State: media.Approved}}
	b.cache.kept = protect
	b.services.Break("radarr PUT")
	b.load()
	b.expectTagged("radarr", 1, 2, 3)
	if status, err := b.remover.Status(t.Context()); err != nil || len(status.Problems) != 1 || !strings.Contains(status.Problems[0], "The tag leaving in Radarr") {
		t.Errorf("status = %+v, %v", status, err)
	}
	b.services.Break("")
	b.load()
	b.expectTagged("radarr", 1, 3)

	// Without the step, only that one keeps it.
	b.loader.rules[0].Steps = b.loader.rules[0].Steps[1:]
	b.load()
	b.expectTagged("radarr", 1)
	if len(b.store.collected) != 0 {
		t.Errorf("recorded = %v", b.store.collected)
	}
}

func TestTagSeriesWhileWaiting(t *testing.T) {
	b := newBench(t, plenty, "steps=tag_while_waiting:leaving,delete")
	b.loader.rules = b.loader.rules[1:]
	b.store.paused = true
	b.load()
	b.expectTagged("sonarr", 5)
	// A part of it stays now, so it doesn't leave as a whole.
	season := 1
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, Season: &season, State: media.Approved}}
	b.load()
	b.expectTagged("sonarr")
	// It leaves with the tag, and nothing is left to remember.
	b.cache.kept, b.store.paused = nil, false
	b.load()
	b.expire()
	b.load()
	b.load()
	if slices.Contains(b.names(), "Some Show") || len(b.store.collected) != 0 {
		t.Errorf("titles = %v, recorded = %v", b.names(), b.store.collected)
	}
}

// If the answer is unclear, Leavarr still takes the tag off later.
func TestTagUnclear(t *testing.T) {
	b := newBench(t, plenty, "steps=tag_while_waiting:leaving,delete", "still_seeding=ignore")
	b.loader.rules = b.loader.rules[:1]
	b.store.paused = true
	b.services.Confuse("radarr PUT")
	b.load()
	b.expectTagged("radarr", 2, 3)
	b.services.Confuse("")
	b.loader.rules[0].Steps = b.loader.rules[0].Steps[1:]
	b.load()
	b.expectTagged("radarr")
}

// The tag doesn't change what a rule matches, which would start the grace period
// again.
func TestTagIsNoCondition(t *testing.T) {
	b := newBench(t, plenty, "steps=tag_while_waiting:leaving,delete", "still_seeding=ignore")
	b.loader.rules = b.loader.rules[:1]
	b.store.paused = true
	rule := &b.loader.rules[0]
	rule.When = &rules.Condition{All: []rules.Condition{*rule.When, {Field: "tags", Is: "empty"}}}
	b.load()
	b.expire()
	b.load()
	b.expectTagged("radarr", 2, 3)
	b.load()
	b.expectTagged("radarr", 2, 3)
	for key, since := range b.cache.since {
		if key.Rule == rule.Name && time.Since(since) < time.Hour {
			t.Errorf("%v waits since %v", key, since)
		}
	}
	for _, title := range b.loader.State().Snapshot.Titles {
		for _, item := range title.Managed {
			if slices.Contains(item.Tags, "leaving") || (item.Manager == "radarr/main" && item.ID == 1 && !slices.Equal(item.Tags, []string{"keep"})) {
				t.Errorf("tags of %s = %v", item.Title, item.Tags)
			}
		}
	}
}
