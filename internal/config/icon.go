package config

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/krezh/leavarr/internal/icon"
	"github.com/krezh/leavarr/internal/rules"
)

const maxIconText = 40

// What the text of the icon can contain besides itself.
const (
	IconDate = "{date}"
	IconLeft = "{left}"
)

// iconTextPattern matches a text without unknown placeholders.
var iconTextPattern = regexp.MustCompile(`^([^{}]|\{date\}|\{left\})*$`)

// TimeLeftIcon is the badge on posters of titles that leave soon.
type TimeLeftIcon struct {
	// Servers has the media servers whose posters get it.
	Servers []string `yaml:"servers"`
	// ShowBefore is how long before a title leaves it appears, such as "30d".
	ShowBefore string `yaml:"show_before"`
	Position   string `yaml:"position"`
	// Text can contain {date} and {left}.
	Text       string `yaml:"text"`
	Background string `yaml:"background"`
	Color      string `yaml:"color"`
}

func (t *TimeLeftIcon) validate(connections []string, removal bool) []string {
	var problems []string
	add := func(problem string) { problems = append(problems, "time_left_icon: "+problem) }
	if len(t.Servers) == 0 {
		add("servers is missing")
	}
	for i, server := range t.Servers {
		kind, _, _ := strings.Cut(server, "/")
		if (kind != "plex" && kind != "jellyfin") || !slices.Contains(connections, server) {
			add("servers may only have plex and jellyfin connections, such as plex/main")
			break
		}
		if slices.Contains(t.Servers[:i], server) {
			add("servers has the same server twice")
			break
		}
	}
	if period, ok := rules.ParsePeriod(t.ShowBefore); !ok || period == (rules.Period{}) {
		add("show_before must be how long before a title leaves the icon appears, such as 30d")
	}
	if !slices.Contains(icon.Positions, t.Position) {
		add("position must be one of: " + strings.Join(icon.Positions, ", "))
	}
	switch {
	case strings.TrimSpace(t.Text) == "":
		add("text is missing")
	case !iconTextPattern.MatchString(t.Text):
		add("text may only have the placeholders {date} and {left}")
	case utf8.RuneCountInString(t.Text) > maxIconText:
		add("text is too long for a poster")
	case !icon.CanWrite(t.Text):
		add("text has characters that can't be drawn")
	}
	if !icon.ColorPattern.MatchString(t.Background) {
		add(`background must be a color such as "#b3261e"`)
	}
	if !icon.ColorPattern.MatchString(t.Color) {
		add(`color must be a color such as "#ffffff"`)
	}
	if !removal {
		problems = append(problems, "time_left_icon needs removal, since nothing leaves without it")
	}
	return problems
}

func iconSchema() rules.Schema {
	servers := rules.ListSchema("The media servers whose posters get the icon.", rules.ServerSchema())
	servers["uniqueItems"] = true
	text := rules.PatternSchema(iconTextPattern.String(), "This may only have the placeholders {date} and {left}.",
		"What the icon says. {date} is the day the title leaves, such as 8 Jan. {left} is the time left, such as 12 days left, which needs a new poster every day.")
	text["minLength"], text["maxLength"] = 1, maxIconText
	var positions [][2]string
	for _, position := range icon.Positions {
		positions = append(positions, [2]string{position, "In the corner at the " + strings.Replace(position, "_", " ", 1) + "."})
	}
	color := func(help string) rules.Schema {
		return rules.PatternSchema(icon.ColorPattern.String(), "This must be a color such as #b3261e, in quotes.", help)
	}
	return rules.ObjectSchema("The icon that the step show_time_left draws on posters.", rules.Schema{
		"servers":     servers,
		"show_before": rules.PausePeriodSchema("How long before a title leaves the icon appears, such as 30d."),
		"position":    rules.ChoiceSchema("Where the icon is.", positions...),
		"text":        text,
		"background":  color("The color of the icon."),
		"color":       color("The color of the text."),
	}, "servers", "show_before", "position", "text", "background", "color")
}
