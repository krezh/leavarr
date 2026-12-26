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
	"sync"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

const (
	// maxNotice fits in a Discord message, which can have 2,000 characters.
	maxNotice   = 1800
	sendTimeout = time.Minute
	limitNotice = "limit"
	// failuresToTell is how often loading has to fail in a row, so a restart of
	// a service sends nothing.
	failuresToTell = 2
)

// NoticeStore remembers what was sent, so that nothing is sent again.
type NoticeStore interface {
	Paused(ctx context.Context) (bool, error)
	// ClaimNotices returns the keys that the channel didn't send before, and
	// remembers them.
	ClaimNotices(ctx context.Context, channel string, keys []string) ([]string, error)
	// ForgetNotices lets a channel send them again, or all channels if it is
	// empty.
	ForgetNotices(ctx context.Context, channel string, keys []string) error
	AddInbox(ctx context.Context, items []media.InboxItem) error
	SettleInbox(ctx context.Context, keys []string) error
	DiscordUsers(ctx context.Context) ([]media.DiscordUser, error)
	SaveDiscordUser(ctx context.Context, accounts []string, user media.DiscordUser) error
	RefuseDiscordUser(ctx context.Context, id string, refused bool) error
	DeleteDiscordUser(ctx context.Context, id string) error
}

const inboxChannel = "leavarr"

type channel struct {
	name  string
	about []string
	// send is nil for the inbox in Leavarr.
	send func(ctx context.Context, title, text string) error
}

// notice is a line of a message. It is sent once for each key, or always if
// the key is empty.
type notice struct {
	key, text string
	// inbox has what people see in Leavarr.
	inbox []media.InboxItem
}

// Notifier sends notifications. All methods do nothing if it is nil.
type Notifier struct {
	loader   *Loader
	store    NoticeStore
	channels []channel
	// people is nil if nobody can connect Discord.
	people          *config.DiscordUsers
	discord         string
	url             string
	leaving, ending rules.Period
	sending         sync.WaitGroup
}

// NewNotifier sends what happens in the loader. URL is where people open
// Leavarr, or empty if that isn't known.
func NewNotifier(loader *Loader, store NoticeStore, settings config.Notifications, url string) *Notifier {
	n := &Notifier{loader: loader, store: store, people: settings.DiscordUsers, discord: config.DiscordURL, url: strings.TrimRight(url, "/")}
	n.leaving, _ = rules.ParsePeriod(settings.LeavingBefore)
	n.ending, _ = rules.ParsePeriod(settings.EndingBefore)
	if settings.Leavarr != nil {
		n.channels = append(n.channels, channel{inboxChannel, settings.Leavarr.Send, nil})
	}
	for _, d := range settings.Discord {
		n.channels = append(n.channels, channel{"discord/" + d.Name, d.Send, func(ctx context.Context, title, text string) error {
			return sendDiscord(ctx, d, title, text)
		}})
	}
	for _, g := range settings.Gotify {
		n.channels = append(n.channels, channel{"gotify/" + g.Name, g.Send, func(ctx context.Context, title, text string) error {
			return sendGotify(ctx, g, title, text)
		}})
	}
	loader.notifier = n
	loader.afterLoad = append(loader.afterLoad, n.loaded)
	return n
}

func sendGotify(ctx context.Context, g config.Gotify, title, text string) error {
	c, err := newClient(config.Connection{URL: g.URL, APIKey: g.Token}, "X-Gotify-Key", "%s")
	if err != nil {
		return err
	}
	return c.send(ctx, http.MethodPost, "/message", map[string]any{"title": title, "message": text})
}

func (n *Notifier) forget(ctx context.Context, keys ...string) {
	if n == nil || len(keys) == 0 {
		return
	}
	if err := n.store.ForgetNotices(ctx, "", keys); err != nil {
		slog.Error("can't forget what was sent", "error", err)
	}
	n.settle(ctx, keys...)
}

// settle marks what people see in Leavarr as over.
func (n *Notifier) settle(ctx context.Context, keys ...string) {
	if n == nil {
		return
	}
	if err := n.store.SettleInbox(ctx, keys); err != nil {
		slog.Error("can't settle notifications", "error", err)
	}
}

// notify sends the notices to every channel that wants them, and to the people
// they are about. Title gets how many there are.
func (n *Notifier) notify(ctx context.Context, about string, title func(count int) string, list []notice) {
	for _, channel := range n.channels {
		if !slices.Contains(channel.about, about) {
			continue
		}
		if err := n.sendTo(ctx, channel, title, list); err != nil {
			slog.Error("can't send a notification", "channel", channel.name, "error", err)
		}
	}
	if err := n.tellPeople(ctx, about, list); err != nil {
		slog.Error("can't message someone on Discord", "error", err)
	}
}

func (n *Notifier) sendTo(ctx context.Context, channel channel, title func(int) string, list []notice) error {
	var keys []string
	for _, notice := range list {
		if notice.key != "" {
			keys = append(keys, notice.key)
		}
	}
	fresh := []string{""}
	if len(keys) > 0 {
		claimed, err := n.store.ClaimNotices(ctx, channel.name, keys)
		if err != nil {
			return err
		}
		fresh = append(fresh, claimed...)
	}
	list = slices.DeleteFunc(slices.Clone(list), func(notice notice) bool { return !slices.Contains(fresh, notice.key) })
	if channel.send == nil {
		return n.addInbox(ctx, channel.name, list)
	}
	heading := title(len(list))
	for len(list) > 0 {
		text, count := list[0].text, 1
		for count < len(list) && len(text)+len(list[count].text) < maxNotice {
			text += "\n" + list[count].text
			count++
		}
		if len(text) > maxNotice {
			text = strings.ToValidUTF8(text[:maxNotice], "")
		}
		if err := channel.send(ctx, heading, text); err != nil {
			return n.release(ctx, channel.name, list, err)
		}
		list = list[count:]
	}
	return nil
}

func (n *Notifier) addInbox(ctx context.Context, channel string, list []notice) error {
	var items []media.InboxItem
	for _, notice := range list {
		items = append(items, notice.inbox...)
	}
	if len(items) == 0 {
		return nil
	}
	if err := n.store.AddInbox(ctx, items); err != nil {
		return n.release(ctx, channel, list, err)
	}
	return nil
}

// release lets a channel try notices again that it couldn't send.
func (n *Notifier) release(ctx context.Context, channel string, list []notice, err error) error {
	var unsent []string
	for _, notice := range list {
		if notice.key != "" {
			unsent = append(unsent, notice.key)
		}
	}
	return errors.Join(err, n.store.ForgetNotices(context.WithoutCancel(ctx), channel, unsent))
}

// later sends without making anyone wait.
func (n *Notifier) later(ctx context.Context, about, title, text string, item media.InboxItem) {
	n.sending.Go(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
		defer cancel()
		n.notify(ctx, about, func(int) string { return title }, []notice{{text: text, inbox: []media.InboxItem{item}}})
	})
}

// link returns the address of a page, with a space before it.
func (n *Notifier) link(page string) string {
	if n.url == "" {
		return ""
	}
	return " " + n.url + "/#" + page
}

func (n *Notifier) requested(ctx context.Context, p media.Protection) {
	if n != nil {
		n.later(ctx, config.NoticeProtectionRequested, "Someone wants to protect a title", fmt.Sprintf("%s wants to protect %s.%s", p.By, p.What(), n.link("requests")), media.InboxItem{
			Key: requestNotice(p), Kind: media.InboxRequested, Heading: partOf(p), Text: fmt.Sprintf("%s wants to protect it %s.", p.By, howLong(p)),
		})
	}
}

func requestNotice(p media.Protection) string {
	key := "request/" + p.Account + "/" + strings.Join(p.Keys, ",")
	for _, number := range []*int{p.Season, p.Episode} {
		if number != nil {
			key += fmt.Sprint("/", *number)
		}
	}
	return key
}

// partOf returns what is protected, as a heading.
func partOf(p media.Protection) string {
	if part := strings.TrimPrefix(p.What(), p.Name); part != "" {
		return p.Name + "," + part
	}
	return p.Name
}

func howLong(p media.Protection) string {
	if period, ok := rules.ParsePeriod(p.Duration); ok {
		return "for " + period.String()
	}
	return "forever"
}

func (n *Notifier) decided(ctx context.Context, p media.Protection) {
	if n == nil {
		return
	}
	n.settle(ctx, requestNotice(p))
	item := media.InboxItem{Account: p.Account, Kind: media.InboxApproved, Heading: partOf(p), Text: "Your protection was approved. It stays " + howLong(p) + "."}
	title, text := "Protection approved", fmt.Sprintf("%s, your request to protect %s was approved.", p.By, p.What())
	if p.State == media.Denied {
		title, text = "Protection denied", fmt.Sprintf("%s, your request to protect %s was denied.", p.By, p.What())
		if p.Reason != "" {
			text += " Reason: " + p.Reason
		}
		item.Kind, item.Text = media.InboxDenied, "Your protection was denied."
		if p.Reason != "" {
			item.Text += " Reason: " + p.Reason
		}
	}
	n.later(ctx, config.NoticeProtectionDecided, title, text, item)
}

func (n *Notifier) limit(ctx context.Context, list []Due, limit Limit) {
	if n != nil {
		text, message := fmt.Sprintf("%s due. One run may remove %s.", titlesAre(len(list)), thousands(limit.Titles)), " due, which is more than one run may remove."
		if len(list) <= limit.Titles {
			size, unknown := sizeOf(list)
			text = fmt.Sprintf("%s due, %s in total. One run may remove %s.", titlesAre(len(list)), sizeText(size), sizeText(limit.Size))
			if unknown > 0 && size <= limit.Size {
				text, message = fmt.Sprintf("%s due, and the size of %d isn't known.", titlesAre(len(list)), unknown), " due, and not every size is known."
			}
		}
		n.notify(ctx, config.NoticeLimitReached, func(int) string { return "Removal is waiting for an admin" },
			[]notice{{limitNotice, titlesAre(len(list)) + message + n.link("removals"),
				[]media.InboxItem{{Key: limitNotice, Kind: media.InboxLimit, Heading: "Removal is waiting for you", Text: text}}}})
	}
}

func sizeText(bytes int64) string {
	if bytes >= 1e12 {
		return fmt.Sprintf("%.2f TB", float64(bytes)/1e12)
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
}

// removalNotices returns the keys that a notice about a removal can have. A new
// one has the first.
func removalNotices(removal media.Removal) []string {
	var keys []string
	for _, key := range removal.Keys {
		keys = append(keys, "removal/"+removal.Rule+"/"+key)
	}
	return keys
}

func (n *Notifier) failedRemoval(ctx context.Context, removal media.Removal, cause error) {
	if n != nil {
		key := removalNotices(removal)[0]
		item := media.InboxItem{Key: key, Kind: media.InboxRemoval, Heading: removal.Name + " couldn't be removed", Text: removal.Error + "."}
		if removal.InSeerr {
			answer := "Seerr didn't answer"
			if status, ok := errors.AsType[statusError](cause); ok {
				answer = fmt.Sprintf("Seerr answered HTTP %d", status.code)
			}
			if removal.Deleted {
				answer = "The files are gone, but " + answer
			}
			item.Heading, item.Text = removal.Name+" is still in Seerr", answer+"."
		}
		n.notify(ctx, config.NoticeFailed, func(int) string { return "A removal failed" },
			[]notice{{key, fmt.Sprintf("%s: %s", named(removal.Name, removal.Year), removal.Error), []media.InboxItem{item}}})
	}
}

func titlesAre(count int) string {
	if count == 1 {
		return "1 title is"
	}
	return thousands(count) + " titles are"
}

func named(name string, year int) string {
	if year == 0 {
		return name
	}
	return fmt.Sprintf("%s (%d)", name, year)
}

func (n *Notifier) loaded(ctx context.Context, ok bool) {
	state := n.loader.State()
	if state.Loading || ctx.Err() != nil {
		return
	}
	var works []string
	var failed []notice
	for _, status := range state.Statuses {
		key := "connection/" + status.Name
		if status.OK {
			works = append(works, key)
		} else if state.Failures >= failuresToTell {
			failed = append(failed, notice{key, status.Label + ": " + status.Error, []media.InboxItem{{
				Key: key, Kind: media.InboxConnection, Heading: status.Label + " isn't working", Text: strings.TrimSuffix(status.Error, ".") + ".",
			}}})
		}
	}
	n.forget(ctx, works...)
	n.notify(ctx, config.NoticeFailed, func(count int) string {
		if count == 1 {
			return "A connection failed"
		}
		return thousands(count) + " connections failed"
	}, failed)
	if ok && state.Snapshot != nil {
		n.ends(ctx, state.Snapshot, time.Now())
		n.leaves(ctx, state.Snapshot, time.Now())
	}
}

func day(t time.Time) string { return t.Local().Format("2 January 2006") }

// until says how far away a day is, such as "in 7 days, on 3 January".
func until(t, now time.Time) string {
	midnight := func(t time.Time) time.Time {
		year, month, day := t.Local().Date()
		return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	}
	switch days := int(midnight(t).Sub(midnight(now)).Hours() / 24); days {
	case 0:
		return "today"
	case 1:
		return "tomorrow"
	default:
		return fmt.Sprintf("in %d days, on %s", days, t.Local().Format("2 January"))
	}
}

// ends tells about protections that end soon and don't last forever.
func (n *Notifier) ends(ctx context.Context, snapshot *media.Snapshot, now time.Time) {
	var list []notice
	sure, told := snapshot.SurelyProtected(), map[int64]bool{}
	for _, title := range snapshot.Titles {
		for _, p := range title.Protections {
			if told[p.ID] || p.State != media.Approved || p.Until.IsZero() || p.Ended(now) || p.Until.After(n.ending.After(now)) {
				continue
			}
			told[p.ID] = true
			// There is only a link if it is sure which title it is for.
			key, link := "", ""
			if title := sure[p.ID]; title != nil {
				key, link = title.Key, n.link("preview/"+url.PathEscape(title.Key))
			}
			list = append(list, notice{fmt.Sprint("ending/", p.ID), fmt.Sprintf("%s, your protection of %s ends on %s.%s", p.By, p.What(), day(p.Until), link),
				[]media.InboxItem{{Account: p.Account, Kind: media.InboxEnding, Heading: partOf(p), Text: "Your protection ends " + until(p.Until, now) + ".", Title: key}}})
		}
	}
	n.notify(ctx, config.NoticeProtectionEnding, func(count int) string {
		if count == 1 {
			return "A protection ends soon"
		}
		return thousands(count) + " protections end soon"
	}, list)
}

// leavingNotice is settled when the title is gone, or the seasons that started
// to leave at the same time.
func leavingNotice(title *media.Title, since int64) string {
	if since == 0 {
		return "gone/" + title.Key
	}
	return fmt.Sprintf("gone/%s/%d", title.Key, since)
}

// leavingSeasons groups the seasons that leave by when they started to.
func leavingSeasons(match rules.Match) map[int64][]rules.PartMatch {
	found := map[int64][]rules.PartMatch{}
	for _, part := range match.Parts {
		if part.State == rules.Leaving && part.Whole && !part.Since.IsZero() {
			found[part.Since.Unix()] = append(found[part.Since.Unix()], part)
		}
	}
	return found
}

// leaves tells people about the titles that they requested.
func (n *Notifier) leaves(ctx context.Context, snapshot *media.Snapshot, now time.Time) {
	if paused, err := n.store.Paused(ctx); err != nil || paused {
		return
	}
	var list []notice
	for _, title := range snapshot.Titles {
		var names, accounts []string
		for _, request := range title.Requests {
			if request.By.Name != "" && !slices.Contains(names, request.By.Name) {
				names = append(names, request.By.Name)
			}
			if request.By.ID != "" && !slices.Contains(accounts, request.By.ID) {
				accounts = append(accounts, request.By.ID)
			}
		}
		if len(names) == 0 {
			continue
		}
		// tell is about the whole title if there are no parts.
		tell := func(rule string, leaves time.Time, since int64, parts []media.Part) {
			if leaves.After(n.leaving.After(now)) {
				return
			}
			heading, what, verb, it, inbox := title.Name, named(title.Name, title.Year), "leaves", "it", leavingNotice(title, 0)
			if len(parts) > 0 {
				what += ", " + media.PartsText(parts) + ","
				heading += ", " + media.PartsText(parts)
				inbox = leavingNotice(title, since)
			}
			is := "is"
			if len(parts) > 1 {
				verb, it, is = "leave", "them", "are"
			}
			text := "Your request leaves " + until(leaves, now) + "."
			when := verb + " on " + day(leaves) + ". You can protect " + it + "." + n.link("preview/"+url.PathEscape(title.Key))
			if !leaves.After(now) {
				when, text = is+" leaving now.", "Your request is leaving now."
			}
			var items []media.InboxItem
			for _, account := range accounts {
				items = append(items, media.InboxItem{Key: inbox, Account: account, Kind: media.InboxLeaving, Heading: heading, Text: text, Title: title.Key})
			}
			key := fmt.Sprintf("leaving/%s/%s/%d", rule, title.Key, since)
			list = append(list, notice{key, fmt.Sprintf("%s, your request %s %s", strings.Join(names, " and "), what, when), items})
		}
		for _, match := range rules.Decide(n.loader.rules, title, snapshot, now) {
			if match.State != rules.Leaving || !rules.RuleOf(n.loader.rules, match).Plan(title, snapshot, now).Deletes() {
				continue
			}
			if match.Unit != "" {
				// Episodes leave all the time, so only seasons are worth telling.
				seasons := leavingSeasons(match)
				for _, since := range slices.Sorted(maps.Keys(seasons)) {
					var parts []media.Part
					for _, season := range seasons[since] {
						parts = append(parts, season.Part)
					}
					tell(match.Rule, seasons[since][0].Leaves, since, parts)
				}
				continue
			}
			if since, counted := title.Since[match.Rule]; counted {
				tell(match.Rule, match.Leaves, since.Unix(), nil)
				break
			}
		}
	}
	n.notify(ctx, config.NoticeLeaving, func(count int) string {
		if count == 1 {
			return "A title leaves soon"
		}
		return thousands(count) + " titles leave soon"
	}, list)
}
