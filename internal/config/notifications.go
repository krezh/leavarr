package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/krezh/leavarr/internal/rules"
)

// What notifications can be about.
const (
	NoticeLeaving             = "leaving"
	NoticeProtectionEnding    = "protection_ending"
	NoticeProtectionDecided   = "protection_decided"
	NoticeProtectionRequested = "protection_requested"
	NoticeLimitReached        = "limit_reached"
	NoticeFailed              = "failed"
)

// DiscordAgent is how Leavarr introduces itself to Discord, which blocks other
// forms.
const DiscordAgent = "DiscordBot (https://github.com/krezh/leavarr, 1)"

// DiscordURL is where Discord is.
var DiscordURL = "https://discord.com"

var (
	notices = []string{NoticeLeaving, NoticeProtectionEnding, NoticeProtectionDecided, NoticeProtectionRequested, NoticeLimitReached, NoticeFailed}
	// personalNotices are about something that one person did.
	personalNotices = []string{NoticeLeaving, NoticeProtectionEnding, NoticeProtectionDecided}
)

// Notifications says what is sent where.
type Notifications struct {
	// LeavingBefore is how long before a requested title leaves people hear
	// about it, such as "7d".
	LeavingBefore string `yaml:"leaving_before"`
	// EndingBefore is the same for the end of a protection.
	EndingBefore string `yaml:"ending_before"`
	// Leavarr is nil if nothing is shown in Leavarr itself.
	Leavarr *Inbox    `yaml:"leavarr"`
	Discord []Discord `yaml:"discord"`
	// DiscordUsers is nil if people can't connect Discord.
	DiscordUsers *DiscordUsers `yaml:"discord_users"`
	Gotify       []Gotify      `yaml:"gotify"`
}

// Inbox is the list of notifications that people see in Leavarr.
type Inbox struct {
	Send []string `yaml:"send"`
}

// Discord is a channel with a webhook. Its URL lets anyone post there, so it is
// a secret.
type Discord struct {
	Name    string    `yaml:"name"`
	Webhook SecretRef `yaml:"webhook"`
	Send    []string  `yaml:"send"`
}

// DiscordUsers is the Discord application whose bot messages people.
type DiscordUsers struct {
	ClientID     string    `yaml:"client_id"`
	ClientSecret SecretRef `yaml:"client_secret"`
	BotToken     SecretRef `yaml:"bot_token"`
	Send         []string  `yaml:"send"`
}

// Gotify is an application on a Gotify server.
type Gotify struct {
	Name  string    `yaml:"name"`
	URL   string    `yaml:"url"`
	Token SecretRef `yaml:"token"`
	Send  []string  `yaml:"send"`
}

// checkSend returns what is wrong with what is sent, or nothing.
func checkSend(send, allowed []string) string {
	if len(send) == 0 {
		return "send is missing"
	}
	if slices.ContainsFunc(send, func(s string) bool { return !slices.Contains(allowed, s) }) {
		return "send may only have: " + strings.Join(allowed, ", ")
	}
	return ""
}

func (n *Notifications) validate(removal, signIn bool) []string {
	var problems, sent []string
	add := func(format string, args ...any) {
		problems = append(problems, "notifications: "+fmt.Sprintf(format, args...))
	}
	if len(n.Discord)+len(n.Gotify) == 0 && n.Leavarr == nil && n.DiscordUsers == nil {
		add("leavarr, discord, discord_users and gotify are all missing")
	}
	seen := map[string]bool{}
	addSend := func(label string, send, allowed []string) {
		if problem := checkSend(send, allowed); problem != "" {
			add("%s: %s", label, problem)
		}
		sent = append(sent, send...)
	}
	if n.Leavarr != nil {
		addSend("leavarr", n.Leavarr.Send, notices)
	}
	check := func(kind string, number int, name string, send []string) string {
		label := fmt.Sprintf("%s %q", kind, name)
		if name == "" {
			label = fmt.Sprintf("%s number %d", kind, number+1)
			add("%s: name is missing", label)
		} else if seen[label] {
			add("%s: name is used more than once", label)
		}
		seen[label] = true
		addSend(label, send, notices)
		return label
	}
	for i, d := range n.Discord {
		if label := check("discord", i, d.Name, d.Send); d.Webhook == (SecretRef{}) {
			add("%s: webhook is missing", label)
		}
	}
	if d := n.DiscordUsers; d != nil {
		if d.ClientID == "" {
			add("discord_users: client_id is missing")
		} else if strings.Trim(d.ClientID, "0123456789") != "" {
			add("discord_users: client_id must be the number of the application")
		}
		if d.ClientSecret == (SecretRef{}) {
			add("discord_users: client_secret is missing")
		}
		if d.BotToken == (SecretRef{}) {
			add("discord_users: bot_token is missing")
		}
		addSend("discord_users", d.Send, personalNotices)
		if n.Leavarr == nil || !signIn {
			add("discord_users needs leavarr and sign_in, since people connect Discord in the notifications there")
		}
	}
	for i, g := range n.Gotify {
		label := check("gotify", i, g.Name, g.Send)
		if problem := checkURL(g.URL); problem != "" {
			add("%s: %s", label, problem)
		}
		if g.Token == (SecretRef{}) {
			add("%s: token is missing", label)
		}
	}
	for _, period := range []struct{ setting, value, notice string }{
		{"leaving_before", n.LeavingBefore, NoticeLeaving}, {"ending_before", n.EndingBefore, NoticeProtectionEnding},
	} {
		if period.value == "" && !slices.Contains(sent, period.notice) {
			continue
		}
		if parsed, ok := rules.ParsePeriod(period.value); !ok || parsed == (rules.Period{}) {
			add("%s must be how long before %s is sent, such as 7d", period.setting, period.notice)
		}
	}
	if !removal && (slices.Contains(sent, NoticeLeaving) || slices.Contains(sent, NoticeLimitReached)) {
		add("leaving and limit_reached need removal, since nothing leaves without it")
	}
	return problems
}
