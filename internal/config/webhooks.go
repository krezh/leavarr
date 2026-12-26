package config

import (
	"fmt"
	"slices"

	"github.com/krezh/leavarr/internal/rules"
)

// What webhooks can be called for.
const (
	EventRemoved   = "removed"
	EventProtected = "protected"
)

var events = []string{EventRemoved, EventProtected}

// Webhook is an address that Leavarr calls when something happens. Whoever
// knows it can usually call it, so it is a secret.
type Webhook struct {
	Name string    `yaml:"name"`
	URL  SecretRef `yaml:"url"`
	Send []string  `yaml:"send"`
}

func validateWebhooks(list []Webhook, removal bool) []string {
	var problems []string
	seen := map[string]bool{}
	for i, w := range list {
		label := fmt.Sprintf("webhooks: %q", w.Name)
		if w.Name == "" {
			label = fmt.Sprintf("webhooks: number %d", i+1)
			problems = append(problems, label+": name is missing")
		} else if seen[w.Name] {
			problems = append(problems, label+": name is used more than once")
		}
		seen[w.Name] = true
		if w.URL == (SecretRef{}) {
			problems = append(problems, label+": url is missing")
		}
		if problem := checkSend(w.Send, events); problem != "" {
			problems = append(problems, label+": "+problem)
		}
		if !removal && slices.Contains(w.Send, EventRemoved) {
			problems = append(problems, label+": removed needs removal, since nothing is removed without it")
		}
	}
	return problems
}

func webhooksSchema() rules.Schema {
	return rules.Schema{"type": "array", "description": "Addresses that Leavarr calls when something happens.", "items": rules.ObjectSchema("A webhook.", rules.Schema{
		"name": rules.TextSchema("A name that is unique among the webhooks."),
		"url":  secretSchema("The address to call."),
		"send": rules.ListSchema("What it is called for.", rules.ChoiceSchema("What it is called for.",
			[2]string{EventRemoved, "Something was removed. Needs removal."}, [2]string{EventProtected, "Something was protected from removal, and approved if that was needed."})),
	}, "name", "url", "send")}
}
