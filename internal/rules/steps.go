package rules

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"
	"golang.org/x/text/unicode/norm"

	"github.com/krezh/leavarr/internal/media"
)

// The steps that happen while a title still waits.
const (
	AddToCollection = "add_to_collection"
	TagWhileWaiting = "tag_while_waiting"
	ShowTimeLeft    = "show_time_left"
)

// The steps that need a value, with an example of it.
var valuedSteps = map[string]string{SetProfile: "HD", AddTag: "leavarr", AddToCollection: "Leaving soon"}

var steps = []string{Delete, RemoveFromSeerr, AddExclusion, SetProfile, AddTag, AddToCollection, TagWhileWaiting, ShowTimeLeft}

// partSteps has the steps that work for a part of a series. The others change
// the whole series, and episodes have no poster.
var partSteps = map[string][]string{
	"seasons":  {Delete, AddToCollection, ShowTimeLeft},
	"episodes": {Delete, AddToCollection},
}

func (r *Rule) possibleSteps() []string {
	if possible, ok := partSteps[r.For]; ok {
		return possible
	}
	return steps
}

// Sonarr and Radarr accept no other tags.
var tagPattern = regexp.MustCompile("^[a-z0-9-]+$")

// RuleStep is a step of a rule. In the config it is a name, or a name with a
// value such as { add_tag: old }.
type RuleStep struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// UnmarshalYAML leaves the name empty if the step is neither, which validate
// reports.
func (s *RuleStep) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	switch {
	case node.Kind == yaml.ScalarNode:
		s.Name = node.Value
	case node.Kind == yaml.MappingNode && len(node.Content) == 2 && node.Content[1].Kind == yaml.ScalarNode:
		s.Name, s.Value = node.Content[0].Value, strings.TrimSpace(node.Content[1].Value)
	}
	return nil
}

func (r *Rule) has(step string) bool {
	return slices.ContainsFunc(r.Steps, func(s RuleStep) bool { return s.Name == step })
}

// valuesOf returns the values of every step with this name.
func (r *Rule) valuesOf(step string) []string {
	var values []string
	for _, s := range r.Steps {
		if s.Name == step && !slices.Contains(values, s.Value) {
			values = append(values, s.Value)
		}
	}
	return values
}

// Collections returns the collections that have the titles while they wait.
func (r *Rule) Collections() []string { return r.valuesOf(AddToCollection) }

// WaitingTag returns the tag that the titles have in Sonarr or Radarr while they
// wait, such as leavarr-old-movies for the rule "Old movies". It is empty if they
// don't get one.
func (r *Rule) WaitingTag() string {
	if name := tagName(r.Name); name != "" && r.has(TagWhileWaiting) {
		return "leavarr-" + name
	}
	return ""
}

// tagName returns what a tag can have of a name. Accents are left out.
func tagName(name string) string {
	var plain strings.Builder
	for _, char := range norm.NFD.String(strings.ToLower(name)) {
		if !unicode.Is(unicode.Mn, char) {
			plain.WriteRune(char)
		}
	}
	return strings.Join(strings.FieldsFunc(plain.String(), func(char rune) bool {
		return (char < 'a' || char > 'z') && (char < '0' || char > '9')
	}), "-")
}

// ShowsTimeLeft reports whether posters show when the titles leave.
func (r *Rule) ShowsTimeLeft() bool { return r.has(ShowTimeLeft) }

// validateSteps doesn't quote values, since any value can be a misplaced secret.
func (r *Rule) validateSteps() []string {
	if len(r.Steps) == 0 {
		return []string{"steps is missing"}
	}
	var problems []string
	add := func(problem string) {
		if !slices.Contains(problems, problem) {
			problems = append(problems, problem)
		}
	}
	possible := r.possibleSteps()
	for _, step := range r.Steps {
		example, valued := valuedSteps[step.Name]
		switch {
		case !slices.Contains(steps, step.Name):
			add("steps may only have: " + strings.Join(possible, ", "))
		case !slices.Contains(possible, step.Name):
			add(fmt.Sprintf("the step %s doesn't work in a rule for %s, which may only have: %s", step.Name, r.For, strings.Join(possible, ", ")))
		case valued && step.Value == "":
			add(fmt.Sprintf("the step %s needs a value, such as { %s: %s }", step.Name, step.Name, example))
		case !valued && step.Value != "":
			add(fmt.Sprintf("the step %s takes no value", step.Name))
		case step.Name == AddTag && !tagPattern.MatchString(step.Value):
			add("the step add_tag may only have lowercase letters, numbers and -")
		case step.Name == TagWhileWaiting && r.Name != "" && r.WaitingTag() == "":
			add("the step tag_while_waiting makes a tag from the name of the rule, which needs letters from a to z or numbers for that")
		}
	}
	if len(r.valuesOf(SetProfile)) > 1 {
		add("the step set_quality_profile can only be there once")
	}
	if r.has(Delete) && (r.has(SetProfile) || r.has(AddTag)) {
		add("the steps set_quality_profile and add_tag don't work together with delete, since nothing is left to change")
	}
	return problems
}

func (r *Rule) steps() (before, after []Step) {
	manager := media.ServiceName(r.Manager)
	poster, remove := "its poster", "Delete it from "+manager+" with its files"
	if unit := r.unit(); unit != "" {
		poster, remove = "the "+unit+"'s poster", "Delete the "+unit+" in "+manager+" with its files"
	}
	for _, step := range r.Steps {
		if step.Name == AddToCollection {
			before = append(before, Step{step.Name, "Show in the collection " + step.Value})
			continue
		}
		if step.Name == TagWhileWaiting {
			before = append(before, Step{step.Name, tagText(r.WaitingTag(), manager)})
			continue
		}
		if step.Name == ShowTimeLeft {
			before = append(before, Step{step.Name, "Show the time left on " + poster})
			continue
		}
		after = append(after, Step{step.Name, map[string]string{
			Delete: remove, RemoveFromSeerr: "Remove it from Seerr",
			AddExclusion: "Add an import exclusion in " + manager,
			SetProfile:   profileText(step.Value, manager), AddTag: tagText(step.Value, manager),
		}[step.Name]})
	}
	if r.StillSeeding == "remove_torrent" {
		after = append(after, Step{RemoveTorrent, "Remove the torrent"})
	}
	return before, after
}

func profileText(profile, manager string) string {
	return "Change the quality profile to " + profile + " in " + manager
}

func tagText(tag, manager string) string { return "Add the tag " + tag + " in " + manager }
