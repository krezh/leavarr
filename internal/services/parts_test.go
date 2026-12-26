package services

import (
	"bytes"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

// newPartBench has only a rule for seasons or episodes, which every one of them
// matches. Its grace period is 60 days, and nothing is due yet.
func newPartBench(t *testing.T, limit Limit, kind, steps string) *bench {
	t.Helper()
	b := newBench(t, limit, "steps="+steps, "still_seeding=ignore")
	b.loader.rules = b.loader.rules[1:]
	rule := &b.loader.rules[0]
	rule.For, rule.ReturningSeries = kind, ""
	rule.When = &rules.Condition{Field: "monitored", Is: "equals", Value: true}
	b.load()
	return b
}

func (b *bench) ago(suffix string, days int) {
	b.Helper()
	found := false
	for key := range b.cache.since {
		if strings.HasSuffix(key.Key, suffix) {
			b.cache.since[key], found = time.Now().AddDate(0, 0, -days), true
		}
	}
	if !found {
		b.Fatalf("nothing counts for %s: %v", suffix, b.cache.since)
	}
}

func TestRemoveSeason(t *testing.T) {
	b := newPartBench(t, plenty, "seasons", "delete")
	b.expect()
	b.ago("/s1", 61)
	b.load()
	b.expect(
		`sonarr PUT /api/v3/episode/monitor {"episodeIds":[52,53],"monitored":false}`,
		`sonarr DELETE /api/v3/episodefile/bulk {"episodeFileIds":[2,3]}`,
	)
	if len(b.store.list) != 1 || !strings.HasPrefix(b.store.list[0].Why, "Season 1. ") || b.store.list[0].Size != 5e9 {
		t.Errorf("removals = %+v", b.store.list)
	}
	if !slices.Contains(b.names(), "Some Show") {
		t.Error("the series is gone")
	}
	b.load()
	if got := len(b.services.Changes()); got != 2 {
		t.Errorf("%d changes", got)
	}
}

func TestRemoveEpisode(t *testing.T) {
	b := newPartBench(t, plenty, "episodes", "delete")
	b.ago("/s1e2", 61)
	b.load()
	b.expect(
		`sonarr PUT /api/v3/episode/monitor {"episodeIds":[53],"monitored":false}`,
		`sonarr DELETE /api/v3/episodefile/bulk {"episodeFileIds":[3]}`,
	)
}

func TestApproveParts(t *testing.T) {
	b := newPartBench(t, Limit{Titles: 10, Size: 4e9}, "episodes", "delete")
	b.ago("/s1e1", 61)
	b.ago("/s1e2", 61)
	b.load()
	b.expect()
	status, err := b.remover.Status(t.Context())
	if err != nil || len(status.Due) != 1 || status.Due[0].Match.What != "Season 1 episodes 1 and 2" || status.Due[0].Match.Size != 5e9 {
		t.Fatalf("status = %+v, %v", status, err)
	}
	// An approval is only for the parts that were due then.
	b.remover.Approve([]string{status.Due[0].Title.Key})
	b.load()
	b.expect()
	b.remover.Approve([]string{status.Due[0].Key()})
	b.load()
	if got := len(b.services.Changes()); got != 2 {
		t.Errorf("%d changes", got)
	}
}

func TestWholeSeriesFirst(t *testing.T) {
	b := newPartBench(t, plenty, "seasons", "delete")
	whole := b.loader.rules[0]
	whole.Name, whole.For, whole.ReturningSeries = "Whole", "series", "ignore"
	b.loader.rules = append(b.loader.rules, whole)
	b.load()
	b.expire()
	b.load()
	b.expect("sonarr DELETE /api/v3/series/5?deleteFiles=true")
}

func TestSeasonIcons(t *testing.T) {
	b := newPartBench(t, plenty, "seasons", "show_time_left")
	original := plainPoster(t, color.RGBA{0, 0, 255, 255})
	b.services.SetPoster("plex 25", agent, false, original)
	b.services.SetPoster("plex 20", agent, false, original)
	b.remover.icon = &config.TimeLeftIcon{
		Servers: []string{"plex/main"}, ShowBefore: "30d", Position: "top_left",
		Text: "Leaves {date}", Background: "#b3261e", Color: "#ffffff",
	}
	b.load()
	b.ago("/s1", 40)
	for _, title := range b.loader.State().Snapshot.Titles {
		if title.Name == "Some Show" && (title.Library[0].Seasons[0].Poster != "" || title.Library[0].Seasons[1].Poster == "") {
			t.Errorf("seasons = %+v, want only a poster for the first", title.Library[0].Seasons)
		}
	}
	b.load()
	if bytes.Equal(b.services.ShownPoster("plex 25").Data, original) {
		t.Error("the season has no icon")
	}
	if !bytes.Equal(b.services.ShownPoster("plex 20").Data, original) {
		t.Error("the series has an icon")
	}
	season := 1
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, Season: &season, State: media.Approved}}
	b.load()
	if got := b.services.ShownPoster("plex 25"); !bytes.Equal(got.Data, original) || got.Source != agent {
		t.Error("the protected season still has the icon")
	}
}

func TestNotifySeasons(t *testing.T) {
	b, _ := newNotified(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	rule := &b.loader.rules[0]
	rule.For, rule.ReturningSeries, rule.StillSeeding = "seasons", "", "ignore"
	rule.When = &rules.Condition{Field: "monitored", Is: "equals", Value: true}
	b.load()
	b.message("discord", 0)
	b.ago("/s1", 55)
	b.load()
	b.load()
	b.message("discord", 1, "your request Some Show (2010), season 1, leaves on ", "You can protect it.")
	if len(b.store.inbox) == 0 || b.store.inbox[0].Heading != "Some Show, season 1" {
		t.Errorf("inbox = %+v", b.store.inbox)
	}
	rule.GracePeriod = "50d"
	b.load()
	for _, item := range b.store.inbox {
		if item.Kind == media.InboxLeaving && item.SettledAt.IsZero() {
			t.Errorf("%q isn't settled", item.Heading)
		}
	}

	b, _ = newNotified(t, plenty)
	b.loader.rules = b.loader.rules[1:]
	b.loader.rules[0].For, b.loader.rules[0].When = "episodes", rule.When
	b.load()
	b.ago("/s1e1", 55)
	b.load()
	b.message("discord", 0)
}
