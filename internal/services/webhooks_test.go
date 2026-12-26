package services

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

type delivery struct {
	id      int64
	webhook string
	body    []byte
}

// outbox is a DeliveryStore in memory.
type outbox struct {
	mu   sync.Mutex
	last int64
	list []delivery
	// drops counts how often a delivery started.
	drops int
}

func (o *outbox) AddDelivery(_ context.Context, webhooks []string, body []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, webhook := range webhooks {
		o.last++
		o.list = append(o.list, delivery{o.last, webhook, body})
	}
	return nil
}

func (o *outbox) Deliver(_ context.Context, webhook string, after int64, send func([]byte) error) (int64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	index := slices.IndexFunc(o.list, func(d delivery) bool { return d.webhook == webhook && d.id > after })
	if index < 0 {
		return 0, nil
	}
	found := o.list[index]
	err := send(found.body)
	if err == nil {
		o.list = slices.Delete(o.list, index, index+1)
	}
	return found.id, err
}

func (o *outbox) DropDeliveries(context.Context, []string, time.Time) (int64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.drops++
	return 0, nil
}

// newHooked calls one webhook for everything and one for protections.
func newHooked(t *testing.T) (*bench, *Webhooks, *outbox) {
	t.Helper()
	b := newBench(t, plenty)
	b.loader.afterLoad = nil
	stored := &outbox{}
	w := NewWebhooks(t.Context(), b.loader, stored, []config.Webhook{
		{Name: "all", URL: b.secretFile(b.base() + "/webhook/all-hunter2"), Send: []string{"removed", "protected"}},
		{Name: "kept", URL: b.secretFile(b.base() + "/webhook/kept"), Send: []string{"protected"}},
	})
	b.remover = NewRemover(b.loader, b.store, plenty, nil)
	return b, w, stored
}

// events returns what a webhook got, without the time.
func (b *bench) events(webhook string) []string {
	b.Helper()
	var list []string
	for _, message := range b.messages("webhook POST /" + webhook + " ") {
		var body map[string]any
		if err := json.Unmarshal([]byte(message[strings.Index(message, "{"):]), &body); err != nil {
			b.Fatal(err)
		}
		at, err := time.Parse(time.RFC3339, body["at"].(string))
		if err != nil || time.Since(at) > time.Minute {
			b.Errorf("at = %v", body["at"])
		}
		delete(body, "at")
		text, _ := json.Marshal(body)
		list = append(list, string(text))
	}
	return list
}

// A title of which another copy stays isn't gone.
func TestWebhookOtherCopy(t *testing.T) {
	_, w, stored := newHooked(t)
	plan := &rules.Plan{Whole: true, Actions: []rules.Action{{Kind: rules.Delete}}}
	for want, other := range []bool{true, false} {
		plan.OtherCopies = other
		w.mu.Lock()
		w.removed(t.Context(), &media.Title{Name: "Film", Kind: media.Movie}, rules.Match{}, plan)
		if stored.last != int64(want) {
			t.Errorf("other copies %t: %d messages, want %d", other, stored.last, want)
		}
		w.mu.Unlock()
		w.sending.Wait()
	}
}

func TestWebhookRemoved(t *testing.T) {
	b, w, stored := newHooked(t)
	var log strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)

	b.services.Break("webhook")
	b.load()
	w.sending.Wait()
	if len(b.store.list) != 2 || len(stored.list) != 2 || len(b.events("all-hunter2")) != 0 {
		t.Fatalf("removed %d, stored %d", len(b.store.list), len(stored.list))
	}
	if strings.Contains(log.String(), "hunter2") || !strings.Contains(log.String(), "HTTP 500") {
		t.Errorf("log = %s", log.String())
	}
	// A load doesn't call a webhook that is down before its time.
	b.services.Break("")
	b.load()
	w.sending.Wait()
	if got := b.events("all-hunter2"); len(got) != 0 {
		t.Errorf("called too early: %s", got)
	}
	w.expire()
	b.load()
	w.sending.Wait()
	got := b.events("all-hunter2")
	slices.Sort(got)
	want := []string{
		`{"event":"removed","ids":{"tmdb":101},"kind":"movie","rule":"Movies","size":`,
		`{"event":"removed","ids":{"tmdb":555,"tvdb":200},"kind":"series","rule":"Series","size":6000000000,"title":"Some Show","year":2010}`,
	}
	if len(got) != len(want) || len(stored.list) != 0 {
		t.Fatalf("got %s, %d left", got, len(stored.list))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("got %s, want %s", got[i], want[i])
		}
	}
	if len(b.events("kept")) != 0 {
		t.Error("a webhook got what it isn't for")
	}
}

// A series of which a season stays isn't gone, so only the rest is named.
func TestWebhookRemovedInPart(t *testing.T) {
	b, w, _ := newHooked(t)
	season := 1
	b.cache.kept = []media.Protection{{ID: 1, Keys: []string{"series/tvdb/200"}, Season: &season, State: media.Approved}}
	b.load()
	w.sending.Wait()
	want := `{"event":"removed","ids":{"tmdb":555,"tvdb":200},"kind":"season","rule":"Series","season":0,"size":1000000000,`
	if got := b.events("all-hunter2"); len(got) != 2 || !slices.ContainsFunc(got, func(e string) bool { return strings.HasPrefix(e, want) }) {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestItemParts(t *testing.T) {
	title := &media.Title{Key: "x", Kind: media.Series, Name: "Show"}
	for part, want := range map[media.Part]string{
		{Season: 0, Whole: true}:  `{"title":"Show","season":0,"kind":"season","ids":{}}`,
		{Season: 2, Episode: 3}:   `{"title":"Show","season":2,"episode":3,"kind":"episode","ids":{}}`,
		{Season: 12, Whole: true}: `{"title":"Show","season":12,"kind":"season","ids":{}}`,
	} {
		if got, _ := json.Marshal(itemOf(title, &part, "")); string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

// expire makes it time to try every webhook again.
func (w *Webhooks) expire() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range w.list {
		if !r.retryAt.IsZero() {
			r.retryAt = time.Now()
		}
	}
}

func TestWebhookRetries(t *testing.T) {
	b, w, stored := newHooked(t)
	delays := []time.Duration{}
	for failures := range 9 {
		delays = append(delays, w.retryDelay(failures+1)/time.Minute)
	}
	if want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60, 60}; !slices.Equal(delays, want) {
		t.Errorf("minutes = %d, want %d", delays, want)
	}
	var asked []int
	w.retryDelay = func(failures int) time.Duration {
		asked = append(asked, failures)
		return time.Hour
	}
	add := func(body string) {
		if err := stored.AddDelivery(t.Context(), []string{"kept"}, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	try := func(wantAsked []int, wantLeft int) {
		t.Helper()
		w.deliver()
		w.sending.Wait()
		if !slices.Equal(asked, wantAsked) || len(stored.list) != wantLeft {
			t.Errorf("asked for %v, want %v, %d left, want %d", asked, wantAsked, len(stored.list), wantLeft)
		}
	}
	const good, refused = `{"event":"protected"}`, `{"nothing":true}`
	b.services.Break("webhook")
	add(good)
	add(good)
	try([]int{1}, 2)
	try([]int{1}, 2)
	w.expire()
	try([]int{1, 2}, 2)
	w.expire()
	b.services.Break("")
	try([]int{1, 2}, 0)

	// A message that is refused doesn't hold up the others.
	add(refused)
	add(good)
	try([]int{1, 2, 1}, 1)
	add(good)
	try([]int{1, 2, 1}, 1)
	w.expire()
	try([]int{1, 2, 1, 2}, 1)
}

// Nothing else has to happen for a retry.
func TestWebhookRetriesAlone(t *testing.T) {
	b, w, stored := newHooked(t)
	tried := make(chan bool, 1)
	w.retryDelay = func(failures int) time.Duration {
		if failures == 3 {
			b.services.Break("")
			tried <- true
		}
		return time.Millisecond
	}
	b.services.Break("webhook")
	if err := stored.AddDelivery(t.Context(), []string{"kept"}, []byte(`{"event":"protected"}`)); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	<-tried
	for range 500 {
		if len(b.messages("webhook POST /kept ")) == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the message never came")
}

// What is stored while a delivery runs is sent too, with one more at most.
func TestWebhookDeliveriesDontPileUp(t *testing.T) {
	_, w, stored := newHooked(t)
	w.mu.Lock()
	for range 20 {
		if err := stored.AddDelivery(t.Context(), []string{"kept"}, []byte(`{"event":"protected"}`)); err != nil {
			t.Fatal(err)
		}
		w.deliver()
	}
	stored.drops = 0
	w.mu.Unlock()
	w.sending.Wait()
	if len(stored.list) != 0 || stored.drops != 1 {
		t.Errorf("%d left after %d deliveries", len(stored.list), stored.drops)
	}
}

func TestWebhookProtected(t *testing.T) {
	b, w, _ := newHooked(t)
	b.store.paused = true
	season, episode := 1, 2
	p := media.Protection{Keys: []string{"item/plex/main/20", "series/imdb/tt200", "series/tvdb/200"}, Name: "Some Show", Season: &season, Account: "plex:42", By: "Alex", State: media.Pending}
	if err := b.loader.Protect(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.State = media.Denied
	if _, err := b.loader.DecideProtection(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	w.sending.Wait()
	if got := b.events("kept"); len(got) != 0 {
		t.Errorf("not protected: %s", got)
	}
	p.Episode, p.State, p.Until = &episode, media.Approved, time.Date(2100, 4, 2, 9, 30, 0, 0, time.UTC)
	if err := b.loader.Protect(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	w.sending.Wait()
	want := []string{`{"episode":2,"event":"protected","ids":{"imdb":"tt200","tvdb":200},"kind":"episode","season":1,"title":"Some Show","until":"2100-04-02T09:30:00Z"}`}
	for _, webhook := range []string{"all-hunter2", "kept"} {
		if got := b.events(webhook); !slices.Equal(got, want) {
			t.Errorf("%s got %s", webhook, got)
		}
	}
}
