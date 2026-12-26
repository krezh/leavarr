package services

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
)

// The codes with which Discord says that someone can't be messaged: they don't
// allow it, or share no server with the bot.
const (
	cannotMessage  = 50007
	noMutualServer = 50278
)

var errRefused = errors.New("discord doesn't let the bot message this user")

var discordMarkup = strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "~", "\\~", "`", "\\`", "|", "\\|", ">", "\\>", "#", "\\#", "[", "\\[")

// discordMessage is a message in which nobody is mentioned.
func discordMessage(content string) map[string]any {
	return map[string]any{"content": content, "allowed_mentions": map[string]any{"parse": []string{}}}
}

// sendDiscord posts in a channel.
func sendDiscord(ctx context.Context, d config.Discord, title, text string) error {
	webhook, err := readAddress(d.Webhook)
	if err != nil {
		return err
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		// A link has to stay as it is, and shouldn't show a preview.
		before, link, found := strings.Cut(line, " http")
		if lines[i] = discordMarkup.Replace(before); found {
			lines[i] += " <http" + link + ">"
		}
	}
	c := &client{base: webhook, header: http.Header{"User-Agent": {config.DiscordAgent}}, http: newHTTP()}
	return c.send(ctx, http.MethodPost, "", discordMessage("**"+discordMarkup.Replace(title)+"**\n"+strings.Join(lines, "\n")))
}

// messageDiscord sends a private message. It returns errRefused if Discord
// doesn't allow that.
func (n *Notifier) messageDiscord(ctx context.Context, id, content string) error {
	token, err := n.people.BotToken.Read()
	if err != nil {
		return err
	}
	c := &client{
		base:   n.discord + "/api/v10",
		header: http.Header{"Authorization": {"Bot " + token}, "User-Agent": {config.DiscordAgent}, "Accept": {"application/json"}},
		http:   newHTTP(),
		explain: func(body io.Reader) error {
			var problem struct{ Code int }
			if json.NewDecoder(body).Decode(&problem) == nil && (problem.Code == cannotMessage || problem.Code == noMutualServer) {
				return errRefused
			}
			return nil
		},
	}
	var direct struct{ ID string }
	if err := c.post(ctx, "/users/@me/channels", map[string]string{"recipient_id": id}, &direct); err != nil {
		return err
	}
	return c.send(ctx, http.MethodPost, "/channels/"+url.PathEscape(direct.ID)+"/messages", discordMessage(strings.TrimSpace(content)))
}

// tellPeople messages everyone who connected Discord about what is theirs.
func (n *Notifier) tellPeople(ctx context.Context, about string, list []notice) error {
	if n.people == nil || len(list) == 0 || !slices.Contains(n.people.Send, about) {
		return nil
	}
	users, err := n.store.DiscordUsers(ctx)
	if err != nil || len(users) == 0 {
		return err
	}
	people, err := n.loader.People(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, user := range users {
		if user.Refused {
			continue
		}
		accounts := []string{user.Account}
		if person, _ := find(people, user.Account); person != nil {
			accounts = keysOf(slices.Concat(person.Parts...))
		}
		var own []notice
		for _, notice := range list {
			for _, item := range notice.inbox {
				if item.Account != "" && slices.Contains(accounts, item.Account) {
					notice.text = n.privateText(item)
					own = append(own, notice)
					break
				}
			}
		}
		to := channel{name: "discord:" + user.ID, send: func(ctx context.Context, _, text string) error {
			err := n.messageDiscord(ctx, user.ID, text)
			if errors.Is(err, errRefused) {
				// The rest waits until they try again.
				return errors.Join(err, n.store.RefuseDiscordUser(ctx, user.ID, true))
			}
			return err
		}}
		problems = append(problems, n.sendTo(ctx, to, func(int) string { return "" }, own))
	}
	return errors.Join(problems...)
}

// privateText ends with a line break, so the next one starts a paragraph.
func (n *Notifier) privateText(item media.InboxItem) string {
	text := "**" + discordMarkup.Replace(item.Heading) + "**\n" + discordMarkup.Replace(item.Text)
	if link := strings.TrimSpace(n.link("preview/" + url.PathEscape(item.Title))); item.Title != "" && link != "" {
		what := "Protect it"
		if item.Kind == media.InboxEnding {
			what = "Protect it for longer"
		}
		text += " " + what + ": <" + link + ">"
	}
	return text + "\n"
}

// welcome sends the first message, which shows whether Discord allows any.
func (n *Notifier) welcome(ctx context.Context, id string) (refused bool, err error) {
	leaving := slices.Contains(n.people.Send, config.NoticeLeaving)
	text := "You get a message here "
	if leaving {
		text += "when something you requested is about to leave"
	}
	if slices.ContainsFunc(n.people.Send, func(about string) bool { return about != config.NoticeLeaving }) {
		if leaving {
			text += ", and "
		}
		text += "about the titles you protect"
	}
	err = n.messageDiscord(ctx, id, "**Leavarr is connected**\n"+text+".")
	if errors.Is(err, errRefused) {
		return true, nil
	}
	return false, err
}

// DiscordUsers returns every Discord account that someone connected.
func (n *Notifier) DiscordUsers(ctx context.Context) ([]media.DiscordUser, error) {
	return n.store.DiscordUsers(ctx)
}

// ConnectDiscord sends a first message and stores the Discord account of the
// person with these accounts.
func (n *Notifier) ConnectDiscord(ctx context.Context, accounts []string, user media.DiscordUser) error {
	refused, err := n.welcome(ctx, user.ID)
	if err != nil {
		return err
	}
	user.Refused = refused
	slog.Info("connected Discord", "account", user.Account, "refused", refused)
	return n.store.SaveDiscordUser(ctx, accounts, user)
}

// TestDiscord finds out whether Discord allows messages now.
func (n *Notifier) TestDiscord(ctx context.Context, id string) error {
	refused, err := n.welcome(ctx, id)
	if err != nil {
		return err
	}
	return n.store.RefuseDiscordUser(ctx, id, refused)
}

// DisconnectDiscord forgets a Discord account.
func (n *Notifier) DisconnectDiscord(ctx context.Context, id string) error {
	return n.store.DeleteDiscordUser(ctx, id)
}
