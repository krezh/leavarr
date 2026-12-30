package services

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

func (r *removals) ClaimNotices(_ context.Context, channel string, keys []string) ([]string, error) {
	var fresh []string
	for _, key := range keys {
		if !slices.Contains(r.sent, channel+" "+key) {
			r.sent, fresh = append(r.sent, channel+" "+key), append(fresh, key)
		}
	}
	return fresh, nil
}

func (r *removals) ForgetNotices(_ context.Context, channel string, keys []string) error {
	r.sent = slices.DeleteFunc(r.sent, func(sent string) bool {
		from, key, _ := strings.Cut(sent, " ")
		return (channel == "" || channel == from) && slices.Contains(keys, key)
	})
	return nil
}

func (r *removals) AddInbox(_ context.Context, items []media.InboxItem) error {
	if r.lost {
		return errors.New("the database is gone")
	}
	r.inbox = append(r.inbox, items...)
	return nil
}

func (r *removals) SettleInbox(_ context.Context, keys []string) error {
	for i := range r.inbox {
		if slices.Contains(keys, r.inbox[i].Key) && r.inbox[i].SettledAt.IsZero() {
			r.inbox[i].SettledAt = time.Now()
		}
	}
	return nil
}

// newNotified sends everything to Discord, and what users get to Gotify too.
func newNotified(t *testing.T, limit Limit) (*bench, *Notifier) {
	t.Helper()
	b := newBench(t, limit)
	b.loader.afterLoad = nil
	n := NewNotifier(b.loader, b.store, config.Notifications{
		LeavingBefore: "7d", EndingBefore: "3d",
		Leavarr: &config.Inbox{Send: []string{"leaving", "protection_ending", "protection_decided", "protection_requested", "limit_reached", "failed"}},
		Discord: []config.Discord{{Name: "admins", Webhook: b.secretFile(b.base() + "/discord/hook"), Send: []string{"leaving", "protection_ending", "protection_decided", "protection_requested", "limit_reached", "failed"}}},
		Gotify:  []config.Gotify{{Name: "users", URL: b.base() + "/gotify", Token: b.secretFile(fake.Key), Send: []string{"leaving"}}},
	}, "http://leavarr/")
	b.remover = NewRemover(b.loader, b.store, limit, nil)
	return b, n
}

func (b *bench) messages(kind string) []string {
	var list []string
	for _, change := range b.services.Changes() {
		if strings.HasPrefix(change, kind) {
			list = append(list, change)
		}
	}
	return list
}

func (b *bench) message(kind string, count int, parts ...string) {
	b.Helper()
	list := b.messages(kind)
	if len(list) != count {
		b.Fatalf("%d messages, want %d:\n%s", len(list), count, strings.Join(list, "\n"))
	}
	for _, part := range parts {
		if !strings.Contains(list[count-1], part) {
			b.Errorf("%q isn't in %s", part, list[count-1])
		}
	}
}

func TestNotifyLeaving(t *testing.T) {
	b, _ := newNotified(t, plenty)
	b.store.paused = true
	b.load()
	b.message("discord", 0)
	b.store.paused = false
	for key := range b.cache.since {
		b.cache.since[key] = time.Now().AddDate(0, 0, -40)
	}
	b.load()
	b.message("discord", 0)
	for key := range b.cache.since {
		b.cache.since[key] = time.Now().AddDate(0, 0, -55)
	}
	b.services.Break("gotify")
	b.load()
	b.message("discord", 1, "**2 titles leave soon**", "alexplex, your request Seen Movie (2002) leaves on ", "You can protect it. \\u003chttp://leavarr/#preview/item%2Fplex%2Fmain%2F11\\u003e", `"allowed_mentions":{"parse":[]}`)
	b.message("gotify", 0)
	b.services.Break("")
	b.load()
	b.load()
	b.message("discord", 1)
	b.message("gotify", 1, `"title":"2 titles leave soon"`, "Some Show (2010)")
}

func TestNotifyProtections(t *testing.T) {
	b, n := newNotified(t, plenty)
	b.store.paused = true
	season := 1
	p := media.Protection{Keys: []string{"series/tvdb/200"}, Name: "Some_Show", Season: &season, By: "Alex", State: media.Pending}
	if err := b.loader.Protect(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	n.sending.Wait()
	b.message("discord", 1, `Alex wants to protect Some\\_Show season 1.`, "\\u003chttp://leavarr/#requests\\u003e")
	p.ID, p.State, p.Reason = 1, media.Denied, "No space"
	if found, err := b.loader.DecideProtection(t.Context(), p); err != nil || !found {
		t.Fatal(found, err)
	}
	n.sending.Wait()
	b.message("discord", 2, "Protection denied", "Reason: No space")
	if found, _ := b.loader.DecideProtection(t.Context(), p); found {
		t.Error("decided twice")
	}
	n.sending.Wait()
	b.message("discord", 2)

	b.cache.kept = []media.Protection{
		{ID: 7, Keys: []string{"series/tvdb/200"}, Name: "Some Show", By: "Alex", State: media.Approved, Until: time.Now().Add(48 * time.Hour)},
		{ID: 8, Keys: []string{"movie/tmdb/101"}, Name: "Seen Movie", By: "Alex", State: media.Approved, Until: time.Now().AddDate(0, 0, 20)},
		{ID: 9, Keys: []string{"movie/tmdb/101"}, Name: "Seen Movie", By: "Alex", State: media.Approved},
	}
	b.load()
	b.load()
	b.message("discord", 3, "A protection ends soon", "your protection of Some Show ends on")
}

// A protection that could be for several titles is told of once, and only links
// to the title that it is surely for.
func TestNotifyUnsureProtection(t *testing.T) {
	for sure, link := range map[bool]string{true: "preview/two", false: ""} {
		b, n := newNotified(t, plenty)
		p := media.Protection{ID: 7, Name: "Film", By: "Alex", State: media.Approved, Until: time.Now().Add(48 * time.Hour), Unsure: true}
		same := p
		same.Unsure = !sure
		n.ends(t.Context(), &media.Snapshot{Titles: []*media.Title{
			{Key: "one", Protections: []media.Protection{p}}, {Key: "two", Protections: []media.Protection{same}},
		}}, time.Now())
		n.sending.Wait()
		b.message("discord", 1, "A protection ends soon", "your protection of Film ends on", link)
		if got := strings.Join(b.services.Changes(), "\n"); strings.Contains(got, "preview/one") || strings.Contains(got, "preview/") != sure || strings.Count(got, "of Film ends") != 1 {
			t.Errorf("messages:\n%s", got)
		}
	}
}

func TestNotifyAdmins(t *testing.T) {
	b, _ := newNotified(t, Limit{Titles: 1, Size: 1e12})
	b.load()
	b.load()
	b.message("discord", 2, "Removal is waiting for an admin", "2 titles are due")
	b.remover.limit = plenty
	b.services.Break("sonarr DELETE")
	b.load()
	b.load()
	b.message("discord", 3, "A removal failed", "Some Show (2010): Delete it from Sonarr with its 3 files")

	url := b.loader.connections[0].URL
	b.loader.connections[0].URL += "/nope"
	b.load()
	b.message("discord", 3)
	b.load()
	b.load()
	b.message("discord", 4, "A connection failed", "Plex: ")
	b.loader.connections[0].URL = url
	b.load()
	b.loader.connections[0].URL += "/nope"
	b.load()
	b.load()
	b.message("discord", 5, "A connection failed")
}

func TestNotifyManyAndSecrets(t *testing.T) {
	b, n := newNotified(t, plenty)
	var list []notice
	for i := range 60 {
		list = append(list, notice{key: string(rune('a' + i)), text: strings.Repeat("x", 100)})
	}
	n.notify(t.Context(), "failed", func(int) string { return "Many" }, list)
	if got := b.messages("discord"); len(got) != 4 {
		t.Errorf("%d messages", len(got))
	}
	for _, webhook := range []string{"http://127.0.0.1:1/hunter2", "hunter2", "http://hunter2 %zz", b.base() + "/discord/hunter2"} {
		if err := sendDiscord(t.Context(), config.Discord{Webhook: b.secretFile(webhook)}, "a", "b"); err == nil || strings.Contains(err.Error(), "hunter2") || strings.HasPrefix(err.Error(), ":") {
			t.Errorf("err = %v", err)
		}
	}
	var none *Notifier
	none.requested(t.Context(), media.Protection{})
	none.forget(t.Context(), "a")
}

// items returns what is in the inbox as sorted text, since titles that are due
// at the same time come in any order.
func (b *bench) items() []string {
	var list []string
	for _, i := range b.store.inbox {
		text := strings.Join([]string{i.Account, i.Kind, i.Heading, i.Text, i.Title}, " | ")
		if !i.SettledAt.IsZero() {
			text += " (settled)"
		}
		list = append(list, text)
	}
	slices.Sort(list)
	return list
}

func (b *bench) inbox(want ...string) {
	b.Helper()
	got := b.items()
	if !slices.Equal(got, want) {
		b.Errorf("inbox:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestInboxLeaving(t *testing.T) {
	b, _ := newNotified(t, plenty)
	for key := range b.cache.since {
		b.cache.since[key] = time.Now().AddDate(0, 0, -55)
	}
	b.store.lost = true
	b.load()
	b.inbox()
	b.store.lost = false
	b.load()
	b.load()
	when := until(time.Now().AddDate(0, 0, 5), time.Now())
	got := b.items()
	if len(got) != 2 || !strings.HasSuffix(got[0], " | leaving | Seen Movie | Your request leaves "+when+". | item/plex/main/11") || strings.HasPrefix(got[0], " |") {
		t.Errorf("inbox = %q, want one that leaves %s", got, when)
	}
	b.expire()
	b.load()
	for _, text := range b.items() {
		if !strings.HasSuffix(text, "(settled)") {
			t.Errorf("not settled after the removal: %s", text)
		}
	}
}

// After someone watched it, a title leaves later, so people are told again.
func TestLeavingAfterView(t *testing.T) {
	b, n := newNotified(t, plenty)
	now, snapshot := time.Now(), *b.loader.State().Snapshot
	snapshot.Titles = slices.DeleteFunc(slices.Clone(snapshot.Titles), func(title *media.Title) bool { return title.Name != "Seen Movie" })
	title := snapshot.Titles[0]
	rule := &b.loader.rules[0]
	rule.When = &rules.Condition{Field: "year", Is: "equals", Value: title.Year}
	title.Since = map[string]time.Time{rule.Name: now.AddDate(0, 0, -100)}
	for i, tt := range []struct{ days, messages int }{{55, 1}, {54, 2}, {54, 2}, {5, 2}} {
		title.Plays = []media.TitlePlay{{Server: "plex/main", At: now.AddDate(0, 0, -tt.days), Unclear: true}}
		n.leaves(t.Context(), &snapshot, now)
		if got := len(b.messages("discord")); got != tt.messages {
			t.Errorf("%d: %d messages, want %d", i, got, tt.messages)
		}
	}
}

func TestInboxProtections(t *testing.T) {
	b, n := newNotified(t, plenty)
	b.store.paused = true
	season := 1
	p := media.Protection{Keys: []string{"series/tvdb/200"}, Name: "Some Show", Season: &season, Account: "plex:1", By: "Alex", Duration: "90d", State: media.Pending}
	ask := func() {
		t.Helper()
		if err := b.loader.Protect(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		n.sending.Wait()
	}
	ask()
	const asked = " | requested | Some Show, season 1 | Alex wants to protect it for 90 days. | "
	b.inbox(asked)
	decided := p
	decided.ID, decided.State, decided.Reason = 1, media.Denied, "No space"
	if found, err := b.loader.DecideProtection(t.Context(), decided); err != nil || !found {
		t.Fatal(found, err)
	}
	n.sending.Wait()
	const denied = "plex:1 | denied | Some Show, season 1 | Your protection was denied. Reason: No space | "
	b.inbox(asked+" (settled)", denied)

	// Taking a request back settles it too.
	b.store.inbox, b.cache.kept, p.Season, p.Duration = nil, nil, nil, "forever"
	ask()
	if err := b.loader.EndProtection(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	b.inbox(" | requested | Some Show | Alex wants to protect it forever. |  (settled)")

	b.store.inbox = nil
	end := time.Now().Add(48 * time.Hour)
	b.cache.kept = []media.Protection{{ID: 7, Keys: []string{"series/tvdb/200"}, Name: "Some Show", Account: "plex:1", By: "Alex", State: media.Approved, Until: end}}
	b.load()
	b.load()
	b.inbox("plex:1 | ending | Some Show | Your protection ends " + until(end, time.Now()) + ". | item/plex/main/20")
}

func TestInboxAdmins(t *testing.T) {
	b, _ := newNotified(t, Limit{Titles: 1, Size: 1e12})
	b.load()
	// The leaving titles are in there too, for their requesters.
	admins := func() []string {
		return slices.DeleteFunc(b.items(), func(text string) bool { return !strings.HasPrefix(text, " | ") })
	}
	expect := func(want ...string) {
		t.Helper()
		if got := admins(); !slices.Equal(got, want) {
			t.Errorf("inbox:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	const limit = " | limit | Removal is waiting for you | 2 titles are due. One run may remove 1. | "
	expect(limit)
	b.remover.limit = Limit{Titles: 5, Size: 1e9}
	b.store.inbox, b.store.sent = nil, nil
	b.load()
	expect(" | limit | Removal is waiting for you | 2 titles are due, 8.0 GB in total. One run may remove 1.0 GB. | ")

	b.store.inbox = nil
	b.remover.limit = plenty
	for i := range b.loader.rules {
		b.loader.rules[i].Steps = append(b.loader.rules[i].Steps, rules.RuleStep{Name: rules.RemoveFromSeerr})
	}
	b.services.Break("seerr DELETE")
	b.load()
	b.load()
	const movie, show = " | removal | Seen Movie is still in Seerr | The files are gone, but Seerr answered HTTP 500. | ", " | removal | Some Show is still in Seerr | The files are gone, but Seerr answered HTTP 500. | "
	expect(movie, show)
	b.services.Break("")
	b.load()
	expect(movie+" (settled)", show+" (settled)")

	b.store.inbox = nil
	url := b.loader.connections[0].URL
	b.loader.connections[0].URL += "/nope"
	b.load()
	expect()
	b.load()
	b.load()
	if got := admins(); len(got) != 1 || !strings.HasPrefix(got[0], " | connection | Plex isn't working | ") || strings.HasSuffix(got[0], "(settled)") {
		t.Errorf("inbox = %q", got)
	}
	b.loader.connections[0].URL = url
	b.load()
	if got := admins(); len(got) != 1 || !strings.HasSuffix(got[0], "(settled)") {
		t.Errorf("inbox = %q", got)
	}
}

func TestUntil(t *testing.T) {
	now := time.Date(2026, 12, 27, 23, 0, 0, 0, time.Local)
	for hours, want := range map[int]string{0: "today", 2: "tomorrow", 24 * 7: "in 7 days, on 3 January"} {
		if got := until(now.Add(time.Duration(hours)*time.Hour), now); got != want {
			t.Errorf("%d hours = %q, want %q", hours, got, want)
		}
	}
}
