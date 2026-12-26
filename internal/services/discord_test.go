package services

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
)

func (r *removals) DiscordUsers(context.Context) ([]media.DiscordUser, error) {
	return slices.Clone(r.discord), nil
}

func (r *removals) SaveDiscordUser(_ context.Context, accounts []string, user media.DiscordUser) error {
	r.discord = append(slices.DeleteFunc(r.discord, func(u media.DiscordUser) bool {
		return u.ID == user.ID || slices.Contains(accounts, u.Account)
	}), user)
	return nil
}

func (r *removals) RefuseDiscordUser(_ context.Context, id string, refused bool) error {
	for i := range r.discord {
		if r.discord[i].ID == id {
			r.discord[i].Refused = refused
		}
	}
	return nil
}

func (r *removals) DeleteDiscordUser(_ context.Context, id string) error {
	r.discord = slices.DeleteFunc(r.discord, func(u media.DiscordUser) bool { return u.ID == id })
	return nil
}

// newMessaged has a Discord bot that tells people everything about them.
func newMessaged(t *testing.T) (*bench, *Notifier) {
	t.Helper()
	b, n := newNotified(t, plenty)
	n.people = &config.DiscordUsers{BotToken: b.loader.connections[0].APIKey, Send: []string{"leaving", "protection_ending", "protection_decided"}}
	n.discord = b.base() + "/discord"
	return b, n
}

func TestDiscordConnect(t *testing.T) {
	b, n := newMessaged(t)
	alex := media.DiscordUser{ID: "900", Account: "plex:42", Name: "alex_w"}
	if err := n.ConnectDiscord(t.Context(), []string{"plex:42"}, alex); err != nil {
		t.Fatal(err)
	}
	b.message("message", 1, "message to 900: **Leavarr is connected**\nYou get a message here when something you requested is about to leave, and about the titles you protect.")

	b.services.Refuse(true)
	if err := n.TestDiscord(t.Context(), "900"); err != nil || !b.store.discord[0].Refused {
		t.Errorf("%v, %+v", err, b.store.discord)
	}
	b.services.Refuse(false)
	if err := n.TestDiscord(t.Context(), "900"); err != nil || b.store.discord[0].Refused {
		t.Errorf("%v, %+v", err, b.store.discord)
	}
	if err := n.DisconnectDiscord(t.Context(), "900"); err != nil || len(b.store.discord) != 0 {
		t.Errorf("%v, %+v", err, b.store.discord)
	}

	// A wrong token is no reason to store the account.
	n.people.BotToken = config.SecretRef{Env: "WRONG_TOKEN"}
	t.Setenv("WRONG_TOKEN", "hunter2")
	if err := n.ConnectDiscord(t.Context(), nil, alex); err == nil || strings.Contains(err.Error(), "hunter2") || len(b.store.discord) != 0 {
		t.Errorf("%v, %+v", err, b.store.discord)
	}
}

func TestDiscordLeaving(t *testing.T) {
	b, _ := newMessaged(t)
	b.store.paused = true
	b.load()
	b.store.paused = false
	for key := range b.cache.since {
		b.cache.since[key] = time.Now().AddDate(0, 0, -55)
	}
	// Alex requested both with Seerr, and signed in with Plex.
	b.store.discord = []media.DiscordUser{{ID: "900", Account: "plex:42", Name: "alex_w"}, {ID: "901", Account: "plex:7", Name: "sam"}}
	b.services.Refuse(true)
	b.load()
	b.load()
	b.message("message", 0)
	if !b.store.discord[0].Refused || b.store.discord[1].Refused {
		t.Errorf("%+v", b.store.discord)
	}
	b.services.Refuse(false)
	b.load()
	b.message("message", 0)
	b.store.discord[0].Refused = false
	b.load()
	b.load()
	when := until(time.Now().AddDate(0, 0, 5), time.Now())
	b.message("message", 1, "message to 900: ",
		"**Seen Movie**\nYour request leaves "+when+". Protect it: <http://leavarr/#preview/item%2Fplex%2Fmain%2F11>", "**Some Show**\n")
}

func TestDiscordProtections(t *testing.T) {
	b, n := newMessaged(t)
	b.store.paused = true
	b.store.discord = []media.DiscordUser{{ID: "900", Account: "plex:1"}, {ID: "901", Account: "plex:2"}}
	p := media.Protection{ID: 1, Keys: []string{"series/tvdb/200"}, Name: "Some_Show", Account: "plex:1", By: "Alex", Duration: "90d", State: media.Pending}
	if err := b.loader.Protect(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	n.sending.Wait()
	// Only admins hear about requests.
	b.message("message", 0)
	p.State, p.Reason = media.Denied, "*No* space"
	if _, err := b.loader.DecideProtection(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	n.sending.Wait()
	b.message("message", 1)
	if got, want := b.messages("message")[0], "message to 900: **Some\\_Show**\nYour protection was denied. Reason: \\*No\\* space"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	end := time.Now().Add(48 * time.Hour)
	b.cache.kept = []media.Protection{{ID: 7, Keys: []string{"series/tvdb/200"}, Name: "Some Show", Account: "plex:2", By: "Sam", State: media.Approved, Until: end}}
	b.load()
	b.load()
	b.message("message", 2, "message to 901: **Some Show**\nYour protection ends "+until(end, time.Now())+". Protect it for longer: <http://leavarr/#preview/item%2Fplex%2Fmain%2F20>")

	n.people.Send = []string{"leaving"}
	b.store.sent = nil
	b.load()
	b.message("message", 2)
}
