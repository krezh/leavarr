package rules_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/krezh/leavarr/internal/rules"
)

func TestSteps(t *testing.T) {
	parse := func(steps string) ([]rules.Rule, error) {
		return parseRules([]byte(strings.Replace(settings, "steps: [delete]", "steps: ["+steps+"]", 1)+"{ field: monitored, is: equals, value: true }"), connections)
	}
	for steps, want := range map[string]string{
		"hunter2":                    "steps may only have",
		"{ add_tag: a, hunter2: b }": "steps may only have",
		"{ add_tag: [hunter2] }":     "steps may only have",
		"unmonitor":                  "steps may only have",
		"delete, { add_tag: a }":     "don't work together with delete",
		"add_tag":                    "add_tag needs a value",
		"{ add_to_collection: ' ' }": "add_to_collection needs a value",
		"{ delete: hunter2 }":        "delete takes no value",
		"{ add_tag: Hunter2 }":       "lowercase",
		"{ tag_while_waiting: old }": "tag_while_waiting takes no value",
		"{ set_quality_profile: hunter2 }, { set_quality_profile: b }": "only be there once",
	} {
		if _, err := parse(steps); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(strings.ToLower(err.Error()), "hunter2") {
			t.Errorf("%s: %v", steps, err)
		}
	}
	list, err := parse("{ add_to_collection: Leaving soon }, tag_while_waiting, show_time_left, { set_quality_profile: HD }, { add_tag: old }, add_import_exclusion")
	if err != nil {
		t.Fatal(err)
	}
	overview := list[0].Overview()
	if want := []rules.Step{{Kind: "add_to_collection", Text: "Show in the collection Leaving soon"}, {Kind: "tag_while_waiting", Text: "Add the tag " + list[0].WaitingTag() + " in Radarr"}, {Kind: "show_time_left", Text: "Show the time left on its poster"}}; !slices.Equal(overview.Before, want) {
		t.Errorf("before = %+v", overview.Before)
	}
	if want := []rules.Step{
		{Kind: "set_quality_profile", Text: "Change the quality profile to HD in Radarr"},
		{Kind: "add_tag", Text: "Add the tag old in Radarr"}, {Kind: "add_import_exclusion", Text: "Add an import exclusion in Radarr"},
	}; !slices.Equal(overview.Steps, want) {
		t.Errorf("steps = %+v", overview.Steps)
	}
}

func TestWaitingTag(t *testing.T) {
	for name, want := range map[string]string{
		"Movies": "leavarr-movies", "Series and Anime": "leavarr-series-and-anime", " Gamla  filmer (4K)!": "leavarr-gamla-filmer-4k",
		"Séries & Ångest": "leavarr-series-angest", "映画": "",
	} {
		rule := rules.Rule{Name: name, Steps: []rules.RuleStep{{Name: rules.TagWhileWaiting}}}
		if got := rule.WaitingTag(); got != want {
			t.Errorf("%s: tag = %q, want %q", name, got, want)
		}
	}
	if got := (&rules.Rule{Name: "Movies"}).WaitingTag(); got != "" {
		t.Errorf("without the step: %q", got)
	}
	text := strings.Replace(settings, "steps: [delete]", "steps: [tag_while_waiting]", 1) + "{ field: monitored, is: equals, value: true }"
	list, err := parseRules([]byte(text), connections)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseRules([]byte(strings.Replace(text, "name: "+list[0].Name, "name: 映画", 1)), connections); err == nil || !strings.Contains(err.Error(), "needs letters from a to z") {
		t.Errorf("name without letters: %v", err)
	}
}
