package services

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/store"
)

// drawnPosters is a PosterStore without a database.
type drawnPosters struct {
	drawn     []store.DrawnPoster
	originals map[posterItem]store.Image
}

func (d *drawnPosters) DrawnPosters(context.Context) ([]store.DrawnPoster, error) {
	return slices.Clone(d.drawn), nil
}

func (d *drawnPosters) AddDrawnPoster(ctx context.Context, p store.DrawnPoster, original store.Image) error {
	_ = d.RemoveDrawnPoster(ctx, p.Server, p.Item)
	if d.originals == nil {
		d.originals = map[posterItem]store.Image{}
	}
	d.drawn, d.originals[posterItem{p.Server, p.Item}] = append(d.drawn, p), original
	return nil
}

func (d *drawnPosters) UpdateDrawnPoster(_ context.Context, p store.DrawnPoster) error {
	for i := range d.drawn {
		if d.drawn[i].Server == p.Server && d.drawn[i].Item == p.Item {
			d.drawn[i] = p
		}
	}
	return nil
}

func (d *drawnPosters) OriginalPoster(_ context.Context, server, item string) (store.Original, bool, error) {
	image, ok := d.originals[posterItem{server, item}]
	original := store.Original{Image: image}
	for _, p := range d.drawn {
		if p.Server == server && p.Item == item {
			original.Tag = p.Tag
		}
	}
	return original, ok, nil
}

func (d *drawnPosters) RemoveDrawnPoster(_ context.Context, server, item string) error {
	d.drawn = slices.DeleteFunc(d.drawn, func(p store.DrawnPoster) bool { return p.Server == server && p.Item == item })
	delete(d.originals, posterItem{server, item})
	return nil
}

func plainPoster(t *testing.T, fill color.Color) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, 100, 150))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

const (
	agent  = "metadata://posters/agent"
	seen   = "plex 11"
	oldJF  = "jellyfin aaaa1"
	anyOld = "1y"
)

type iconBench struct {
	*bench
	blue, green []byte
}

// newIconBench has a movie on Plex and one on both servers that leave within 30
// days. Both servers show blue posters.
func newIconBench(t *testing.T) *iconBench {
	b := &iconBench{newBench(t, plenty, "steps=show_time_left", "still_seeding=ignore"), plainPoster(t, color.RGBA{0, 0, 255, 255}), plainPoster(t, color.RGBA{0, 255, 0, 255})}
	b.loader.rules = b.loader.rules[:1]
	b.loader.rules[0].When = &rules.Condition{Field: "added", Is: "older_than", Value: anyOld}
	b.services.SetPoster(seen, agent, false, b.blue)
	b.services.SetPoster("plex 10", agent, false, b.blue)
	b.services.SetPoster(oldJF, "", false, b.blue)
	b.load()
	b.leaveIn(20)
	b.remover.icon = &config.TimeLeftIcon{
		Servers: []string{"plex/main", "jellyfin/main"}, ShowBefore: "30d", Position: "top_left",
		Text: "Leaves {date}", Background: "#b3261e", Color: "#ffffff",
	}
	return b
}

// leaveIn changes when every title leaves. The rule has a grace period of 60
// days.
func (b *iconBench) leaveIn(days int) {
	for key := range b.cache.since {
		b.cache.since[key] = time.Now().AddDate(0, 0, days-60)
	}
}

// check looks for the icon and at what is below it.
func (b *iconBench) check(name string, icon bool, below color.RGBA) {
	b.Helper()
	data := b.services.ShownPoster(name).Data
	got, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	near := func(at image.Point, want color.RGBA) bool {
		r, g, bl, _ := got.At(at.X, at.Y).RGBA()
		off := func(a uint32, b uint8) bool { return max(int(a>>8), int(b))-min(int(a>>8), int(b)) > 12 }
		return !off(r, want.R) && !off(g, want.G) && !off(bl, want.B)
	}
	size := got.Bounds().Size()
	if has := near(image.Pt(size.X*70/1000, size.X*125/1000), color.RGBA{0xb3, 0x26, 0x1e, 255}); has != icon {
		b.Errorf("%s: icon = %v, want %v", name, has, icon)
	}
	if !near(image.Pt(size.X/2, size.Y/2), below) {
		b.Errorf("%s: the poster below isn't %v", name, below)
	}
}

var (
	blue  = color.RGBA{0, 0, 255, 255}
	green = color.RGBA{0, 255, 0, 255}
)

func (b *iconBench) uploads() int {
	n := 0
	for _, change := range b.services.Changes() {
		if strings.Contains(change, " POST ") {
			n++
		}
	}
	return n
}

func TestIcons(t *testing.T) {
	b := newIconBench(t)
	b.leaveIn(40)
	b.load()
	b.check(seen, false, blue)
	b.leaveIn(20)
	b.load()
	b.check(seen, true, blue)
	b.check(oldJF, true, blue)
	// Nothing changes until something else is drawn, even if Plex says that the
	// title changed.
	b.load()
	b.services.Touch(seen)
	b.load()
	b.load()
	if got := b.uploads(); got != 3 {
		t.Errorf("uploads = %d, want 3: %q", got, b.services.Changes())
	}

	// Leavarr itself shows the poster without the icon.
	for _, title := range b.loader.State().Snapshot.Titles {
		if title.Name != "Seen Movie" {
			continue
		}
		poster, _, err := b.loader.Poster(t.Context(), ItemPosterID(title.Library[0]))
		if err != nil {
			t.Fatal(err)
		}
		if small, err := jpeg.Decode(bytes.NewReader(poster.Data)); err != nil || small.Bounds().Dx() != posterWidth {
			t.Errorf("poster = %v", err)
		} else if red, _, _, _ := small.At(28, 50).RGBA(); red>>8 > 20 {
			t.Error("the poster in Leavarr has the icon")
		}
	}

	// Another date is drawn on the original.
	b.leaveIn(10)
	b.load()
	b.check(seen, true, blue)
	if got := b.uploads(); got != 6 {
		t.Errorf("uploads = %d, want 6", got)
	}
	if got := b.store.originals[posterItem{"plex/main", "11"}]; !bytes.Equal(got.Data, b.blue) {
		t.Error("the original changed")
	}

	// A protected title gets its own poster back, as if nothing happened.
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"movie/tmdb/101", "movie/tmdb/100"}, State: media.Approved}}
	b.load()
	if got := b.services.ShownPoster(seen); got.Source != agent || got.Locked || !bytes.Equal(got.Data, b.blue) {
		t.Errorf("Plex shows %q, locked %v", got.Source, got.Locked)
	}
	if got := b.services.ShownPoster(oldJF); !bytes.Equal(got.Data, b.blue) {
		t.Error("Jellyfin has another poster")
	}
	if len(b.store.drawn) != 0 {
		t.Errorf("drawn = %+v", b.store.drawn)
	}
}

// The small poster is only stored while the server surely shows the one with the
// icon.
func TestSmallPosterIsStored(t *testing.T) {
	b := newIconBench(t)
	b.load()
	b.load()
	item := func() media.LibraryItem {
		for _, title := range b.loader.State().Snapshot.Titles {
			if title.Name == "Seen Movie" {
				return title.Library[0]
			}
		}
		t.Fatal("the title is gone")
		return media.LibraryItem{}
	}()
	id := ItemPosterID(item)
	// It is there before anyone asks for it.
	if small, err := jpeg.Decode(bytes.NewReader(b.cache.posters[id].Data)); err != nil || small.Bounds().Dx() != posterWidth {
		t.Errorf("the prepared poster = %v", err)
	} else if red, _, _, _ := small.At(28, 50).RGBA(); red>>8 > 20 {
		t.Error("the prepared poster has the icon")
	}
	fetch := func(stored bool) {
		t.Helper()
		clear(b.cache.posters)
		first, final, err := b.loader.Poster(t.Context(), id)
		if err != nil || final != stored {
			t.Fatalf("final = %v, %v", final, err)
		}
		if got, ok := b.cache.posters[id]; ok != stored || (stored && !bytes.Equal(got.Data, first.Data)) {
			t.Errorf("stored = %v, want %v", ok, stored)
		}
	}
	fetch(true)
	for i := range b.store.drawn {
		b.store.drawn[i].Tag = "another"
	}
	fetch(false)
}

// slowOriginals counts how many requests have an original at once.
type slowOriginals struct {
	Cache
	now, most atomic.Int32
}

func (s *slowOriginals) Poster(context.Context, string) (store.Image, bool, error) {
	return store.Image{}, false, nil
}

func (s *slowOriginals) OriginalPoster(ctx context.Context, server, item string) (store.Original, bool, error) {
	now := s.now.Add(1)
	defer s.now.Add(-1)
	for most := s.most.Load(); now > most && !s.most.CompareAndSwap(most, now); most = s.most.Load() {
	}
	time.Sleep(5 * time.Millisecond)
	return s.Cache.OriginalPoster(ctx, server, item)
}

func TestManyPostersAtOnce(t *testing.T) {
	b := newIconBench(t)
	b.load()
	b.loader.mu.Lock()
	var ids []string
	for id, item := range b.loader.posters {
		if item.ID == "11" {
			ids = append(ids, id)
		}
	}
	b.loader.mu.Unlock()
	if len(ids) != 1 {
		t.Fatalf("posters = %q", ids)
	}
	slow := &slowOriginals{Cache: b.loader.cache}
	b.loader.cache = slow
	var group sync.WaitGroup
	for range 40 {
		group.Go(func() {
			if _, _, err := b.loader.Poster(t.Context(), ids[0]); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if most := slow.most.Load(); most > posterFetches {
		t.Errorf("%d originals at once, want at most %d", most, posterFetches)
	}
}

// A copy that the rule doesn't cover stays, so its poster does too.
func TestIconOnlyOnCoveredCopies(t *testing.T) {
	b := newIconBench(t)
	b.loader.rules[0].Servers = []string{"plex/main"}
	b.load()
	b.check("plex 10", true, blue)
	if got := b.services.ShownPoster(oldJF); !bytes.Equal(got.Data, b.blue) {
		t.Error("the copy on Jellyfin has an icon")
	}
}

func TestIconRestoresLock(t *testing.T) {
	b := newIconBench(t)
	b.services.SetPoster(seen, "upload://posters/chosen", true, b.green)
	b.load()
	b.check(seen, true, green)
	// Plex doesn't have the original any more, so it is uploaded again.
	b.services.ForgetPoster(seen, "upload://posters/chosen")
	b.remover.icon = nil
	b.load()
	if got := b.services.ShownPoster(seen); !got.Locked || !bytes.Equal(got.Data, b.green) {
		t.Errorf("Plex shows %q, locked %v", got.Source, got.Locked)
	}
}

func TestPosterChangedElsewhere(t *testing.T) {
	b := newIconBench(t)
	b.load()
	b.load()
	// The new poster gets the icon.
	b.services.SetPoster(seen, "upload://posters/new", true, b.green)
	b.services.SetPoster(oldJF, "", false, b.green)
	b.load()
	b.check(seen, true, green)
	b.check(oldJF, true, green)

	// A poster that was changed right before the restore stays.
	b.services.SetPoster(seen, agent+"2", true, b.blue)
	b.services.SetPoster(oldJF, "", false, b.blue)
	b.remover.icon.ShowBefore = "1d"
	b.load()
	if got := b.services.ShownPoster(seen); got.Source != agent+"2" || !got.Locked {
		t.Errorf("Plex shows %q, locked %v", got.Source, got.Locked)
	}
	b.check(oldJF, false, blue)
	if len(b.store.drawn) != 0 {
		t.Errorf("drawn = %+v", b.store.drawn)
	}
}

// Whatever fails, an icon is never taken for an original.
func TestIconFailures(t *testing.T) {
	b := newIconBench(t)
	b.services.Break("plex POST /library/metadata/11/posters")
	b.load()
	b.check(seen, false, blue)
	b.check(oldJF, true, blue)
	status, err := b.remover.Status(t.Context())
	if err != nil || len(status.Problems) != 1 || !strings.HasPrefix(status.Problems[0], "The poster of Seen Movie on Plex: ") {
		t.Errorf("status = %q, %v", status.Problems, err)
	}
	b.services.Break("")
	b.load()
	b.check(seen, true, blue)

	// The next drawing fails or Leavarr stops in between.
	b.services.Break("plex POST /library/metadata/11/posters")
	b.leaveIn(10)
	b.load()
	b.services.Break("")
	b.load()
	b.check(seen, true, blue)
	if got := b.store.originals[posterItem{"plex/main", "11"}]; !bytes.Equal(got.Data, b.blue) {
		t.Error("the original has an icon")
	}
	// Leavarr stopped after the upload, before it stored that it worked.
	for i := range b.store.drawn {
		b.store.drawn[i].Look, b.store.drawn[i].Tag = "", ""
	}
	b.load()
	if got := b.store.originals[posterItem{"plex/main", "11"}]; !bytes.Equal(got.Data, b.blue) {
		t.Error("the original has an icon")
	}

	// The restore fails before or after the original is back, and is tried again.
	b.remover.icon = nil
	b.services.Break("plex PUT")
	b.load()
	b.check(seen, true, blue)
	b.services.SetPoster(seen, agent, true, b.blue)
	b.load()
	if len(b.store.drawn) != 2 {
		t.Errorf("drawn = %+v", b.store.drawn)
	}
	b.services.Break("")
	b.load()
	if got := b.services.ShownPoster(seen); got.Source != agent || got.Locked || len(b.store.drawn) != 0 {
		t.Errorf("Plex shows %q, locked %v, drawn = %+v", got.Source, got.Locked, b.store.drawn)
	}
}

// Plex only has the address of some posters, and converts them if it is asked to.
func TestIconOnPosterElsewhere(t *testing.T) {
	b := newIconBench(t)
	b.services.MovePoster(seen)
	b.load()
	if status, err := b.remover.Status(t.Context()); err != nil || len(status.Problems) != 0 {
		t.Errorf("problems = %q, %v", status.Problems, err)
	}
	b.check(seen, true, blue)
	b.remover.icon = nil
	b.load()
	if got := b.services.ShownPoster(seen); got.Source != agent || got.Locked || len(b.store.drawn) != 0 {
		t.Errorf("Plex shows %q, locked %v, drawn = %+v", got.Source, got.Locked, b.store.drawn)
	}
}

func TestRestorePosters(t *testing.T) {
	b := newIconBench(t)
	b.load()
	b.store.locked = true
	if problems, err := RestorePosters(t.Context(), b.loader.connections, b.store); err != nil || len(problems) != 1 {
		t.Errorf("problems = %q, %v", problems, err)
	}
	b.check(seen, true, blue)
	b.store.locked = false
	// This one is gone.
	b.store.drawn = append(b.store.drawn, store.DrawnPoster{Server: "plex/main", Item: "999", Drawn: []string{"x"}})
	if problems, err := RestorePosters(t.Context(), b.loader.connections, b.store); err != nil || len(problems) != 0 {
		t.Errorf("problems = %q, %v", problems, err)
	}
	b.check(seen, false, blue)
	b.check(oldJF, false, blue)
	if len(b.store.drawn) != 0 {
		t.Errorf("drawn = %+v", b.store.drawn)
	}
}

func TestIconText(t *testing.T) {
	now := time.Date(2026, 12, 27, 23, 0, 0, 0, time.Local)
	for days, want := range map[int]string{-3: "Last day", 0: "Last day", 1: "1 day left", 12: "12 days left"} {
		if got := iconText("{left}", now.AddDate(0, 0, days), now); got != want {
			t.Errorf("%d days: %q, want %q", days, got, want)
		}
	}
	if got := iconText("Leaves {date}", now.AddDate(0, 0, 12), now); got != "Leaves 8 Jan" {
		t.Errorf("text = %q", got)
	}
	if got := iconText("{left}", now.Add(2*time.Hour), now); got != "1 day left" {
		t.Errorf("after midnight: %q", got)
	}
}
