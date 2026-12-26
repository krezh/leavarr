package services

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

const (
	firstWebhookRetry = time.Minute
	// maxDeliveryAge is how long a webhook that doesn't answer is tried again.
	maxDeliveryAge = 7 * 24 * time.Hour
)

// DeliveryStore keeps messages until webhooks got them.
type DeliveryStore interface {
	AddDelivery(ctx context.Context, webhooks []string, body []byte) error
	Deliver(ctx context.Context, webhook string, after int64, send func(body []byte) error) (int64, error)
	DropDeliveries(ctx context.Context, webhooks []string, before time.Time) (int64, error)
}

// Item is a title, a season or an episode, as other programs see it.
type Item struct {
	Title   string          `json:"title"`
	Year    int             `json:"year,omitempty"`
	Season  *int            `json:"season,omitempty"`
	Episode *int            `json:"episode,omitempty"`
	Kind    string          `json:"kind,omitempty"`
	IDs     media.PublicIDs `json:"ids"`
	Rule    string          `json:"rule,omitempty"`
}

// setPart makes it a season, or an episode if there is one.
func (i *Item) setPart(season, episode *int) {
	if season == nil {
		return
	}
	i.Season, i.Episode, i.Kind = season, episode, "season"
	if episode != nil {
		i.Kind = "episode"
	}
}

// itemOf returns what a rule matches. Without a part it is the whole title.
func itemOf(title *media.Title, part *media.Part, rule string) Item {
	_, ids := media.PublicIDsOf(title.Keys())
	item := Item{Title: title.Name, Year: title.Year, Kind: string(title.Kind), IDs: ids, Rule: rule}
	if part != nil {
		season, episode := part.Season, &part.Episode
		if part.Whole {
			episode = nil
		}
		item.setPart(&season, episode)
	}
	return item
}

// LeavingItem is an item that leaves, or that has left.
type LeavingItem struct {
	Item
	// LeavesAt is missing until the next load counts the time.
	LeavesAt time.Time `json:"leavesAt,omitzero"`
	Size     int64     `json:"size"`
	// Part is nil for a whole title.
	Part *media.Part `json:"-"`
}

// LeavingItems returns what a plan deletes: the title, or only some parts of it.
func LeavingItems(title *media.Title, match rules.Match, plan *rules.Plan) []LeavingItem {
	if plan == nil || !plan.Deletes() {
		return nil
	}
	var list []LeavingItem
	add := func(part *media.Part, leaves time.Time, size int64) {
		list = append(list, LeavingItem{Item: itemOf(title, part, match.Rule), LeavesAt: stamp(leaves), Size: size, Part: part})
	}
	switch {
	case match.Unit != "":
		for _, part := range match.Parts {
			switch {
			case part.State != rules.Leaving:
			case part.Kept == "":
				add(&part.Part, part.Leaves, part.Size)
			default:
				// Some of its episodes stay.
				for _, sized := range plan.Parts() {
					if sized.Season == part.Season {
						add(&sized.Part, part.Leaves, sized.Size)
					}
				}
			}
		}
	case plan.Whole:
		add(nil, match.Leaves, match.Size)
	default:
		for _, part := range plan.Parts() {
			add(&part.Part, match.Leaves, part.Size)
		}
	}
	return list
}

// stamp is how other programs see a time.
func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

type event struct {
	Event string    `json:"event"`
	At    time.Time `json:"at"`
	Item
	Size  int64     `json:"size,omitempty"`
	Until time.Time `json:"until,omitzero"`
}

// Webhooks tells other programs what happens. All methods do nothing if it is
// nil.
type Webhooks struct {
	// ctx ends when Leavarr stops. What isn't sent by then is sent later.
	ctx     context.Context
	store   DeliveryStore
	names   []string
	sending sync.WaitGroup
	// waiting is true while a delivery waits for the one before it.
	waiting    atomic.Bool
	retryDelay func(failures int) time.Duration

	// mu is held during a delivery, which can change the receivers.
	mu   sync.Mutex
	list []*receiver
}

// receiver is a webhook with how the last deliveries went.
type receiver struct {
	config.Webhook
	// failures is how often it failed in a row, and retryAt when it is tried
	// again, or zero.
	failures int
	retryAt  time.Time
	// down is true if nothing is sent until then. Otherwise it only refused
	// some messages, and those after this one are still sent.
	down  bool
	after int64
}

// NewWebhooks calls the webhooks for what happens in the loader.
func NewWebhooks(ctx context.Context, loader *Loader, store DeliveryStore, list []config.Webhook) *Webhooks {
	w := &Webhooks{ctx: ctx, store: store, retryDelay: func(failures int) time.Duration { return backOff(firstWebhookRetry, failures) }}
	for _, webhook := range list {
		w.names, w.list = append(w.names, webhook.Name), append(w.list, &receiver{Webhook: webhook})
	}
	loader.webhooks = w
	loader.afterLoad = append(loader.afterLoad, func(context.Context, bool) { w.deliver() })
	return w
}

func (w *Webhooks) removed(ctx context.Context, title *media.Title, match rules.Match, plan *rules.Plan) {
	// A title of which another copy stays isn't gone.
	if w == nil || (plan.Whole && plan.OtherCopies) {
		return
	}
	var list []event
	for _, item := range LeavingItems(title, match, plan) {
		list = append(list, event{Event: config.EventRemoved, Item: item.Item, Size: item.Size})
	}
	w.add(ctx, list...)
}

func (w *Webhooks) protected(ctx context.Context, p media.Protection) {
	if w == nil || p.State != media.Approved {
		return
	}
	kind, ids := media.PublicIDsOf(p.Keys)
	item := Item{Title: p.Name, Kind: string(kind), IDs: ids}
	item.setPart(p.Season, p.Episode)
	w.add(ctx, event{Event: config.EventProtected, Item: item, Until: stamp(p.Until)})
}

// add stores what happened before it is sent, so nothing gets lost.
func (w *Webhooks) add(ctx context.Context, list ...event) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	for _, e := range list {
		var names []string
		for _, webhook := range w.list {
			if slices.Contains(webhook.Send, e.Event) {
				names = append(names, webhook.Name)
			}
		}
		if len(names) == 0 {
			continue
		}
		e.At = stamp(time.Now())
		body, err := json.Marshal(e)
		if err == nil {
			err = w.store.AddDelivery(ctx, names, body)
		}
		if err != nil {
			slog.Error("can't store what webhooks have to get", "error", err)
		}
	}
	w.deliver()
}

// deliver sends what is stored without making anyone wait.
func (w *Webhooks) deliver() {
	// One that waits also sends what was stored after it started to wait.
	if w.ctx.Err() != nil || w.waiting.Swap(true) {
		return
	}
	w.sending.Go(func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.waiting.Store(false)
		dropped, err := w.store.DropDeliveries(w.ctx, w.names, time.Now().Add(-maxDeliveryAge))
		if err != nil && w.ctx.Err() == nil {
			slog.Error("can't forget old messages for webhooks", "error", err)
		}
		if dropped > 0 {
			slog.Warn("gave up on messages for webhooks", "messages", dropped)
		}
		var all sync.WaitGroup
		for _, webhook := range w.list {
			all.Go(func() { w.deliverTo(webhook) })
		}
		all.Wait()
	})
}

func (w *Webhooks) deliverTo(r *receiver) {
	if !time.Now().Before(r.retryAt) {
		r.retryAt, r.down, r.after = time.Time{}, false, 0
	}
	for !r.down {
		id, err := w.store.Deliver(w.ctx, r.Name, r.after, func(body []byte) error { return callWebhook(w.ctx, r.Webhook, body) })
		if w.ctx.Err() != nil {
			return
		}
		if err != nil {
			w.retry(r, err)
			// It may only dislike this message. Otherwise the rest would fail too.
			status, ok := errors.AsType[statusError](err)
			r.down = !ok || status.code >= 500 || slices.Contains([]int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests}, status.code)
		} else if id == 0 {
			break
		}
		r.after = id
	}
	if r.retryAt.IsZero() {
		r.failures = 0
	}
}

// retry tries a webhook again after a while, which gets longer each time.
func (w *Webhooks) retry(r *receiver, err error) {
	if r.retryAt.IsZero() {
		r.failures++
		delay := w.retryDelay(r.failures)
		r.retryAt = time.Now().Add(delay)
		time.AfterFunc(delay, w.deliver)
	}
	slog.Error("can't call a webhook", "webhook", r.Name, "retry_in", time.Until(r.retryAt).Round(time.Second), "error", err)
}

// callWebhook doesn't take long, since the database waits for it.
func callWebhook(ctx context.Context, webhook config.Webhook, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	address, err := readAddress(webhook.URL)
	if err != nil {
		return err
	}
	c := &client{base: address, header: http.Header{"User-Agent": {"Leavarr"}}, http: newHTTP()}
	return c.send(ctx, http.MethodPost, "", json.RawMessage(body))
}

// readAddress reads a secret URL. It has to be the base of a client, which is
// never in an error.
func readAddress(ref config.SecretRef) (string, error) {
	address, err := ref.Read()
	if err != nil {
		return "", err
	}
	if parsed, err := url.Parse(address); err != nil || parsed.Host == "" {
		return "", errors.New("the webhook isn't a URL")
	}
	return address, nil
}
