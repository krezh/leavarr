package rules_test

import (
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

func parseLibraries(t *testing.T, libraries string) (rules.Rule, error) {
	t.Helper()
	text := strings.Replace(settings, `libraries: { include: ["*"] }`, libraries, 1)
	list, err := parseRules([]byte(text+"{ field: monitored, is: equals, value: true }"), connections)
	if err != nil {
		return rules.Rule{}, err
	}
	return list[0], nil
}

func TestLibraries(t *testing.T) {
	tests := []struct {
		libraries string
		title     []string
		covered   bool
	}{
		{`libraries: { include: ["*"] }`, []string{"A/B"}, true},
		{`libraries: { include: [movies] }`, []string{"Movies"}, true},
		{`libraries: { include: [Movies] }`, []string{"Movies 4K"}, false},
		{`libraries: { include: ["Movies*"] }`, []string{"Movies 4K"}, true},
		{`libraries: { include: ["Movies ?K"] }`, []string{"Movies 4K"}, true},
		{`libraries: { include: ["Movies (4K)"] }`, []string{"Movies (4K)"}, true},
		{`libraries: { include: [/4k$/] }`, []string{"Movies 4K"}, true},
		{`libraries: { include: ['/^(anime|tv)/'] }`, []string{"Movies"}, false},
		{`libraries: { exclude: ["-*"] }`, []string{"-Private"}, false},
		{`libraries: { exclude: ["-*"] }`, []string{"Movies"}, true},
		{`libraries: { exclude: ["-*"] }`, []string{"Movies", "-Private"}, false},
		{`libraries: { include: ["*"], exclude: [Kids] }`, []string{"Kids"}, false},
		{`libraries: { include: [Movies] }`, []string{"Movies", "Other"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.libraries+strings.Join(tt.title, ","), func(t *testing.T) {
			rule, err := parseLibraries(t, tt.libraries)
			if err != nil {
				t.Fatal(err)
			}
			title := &media.Title{Kind: media.Movie, Managed: []media.ManagedItem{{Manager: "radarr/main", HasFiles: true}}}
			for _, name := range tt.title {
				title.Library = append(title.Library, media.LibraryItem{Server: "plex/main", Libraries: []string{name}})
			}
			if _, covered := rule.Check(title, &media.Snapshot{}, time.Now()); covered != tt.covered {
				t.Errorf("covered = %t, want %t", covered, tt.covered)
			}
		})
	}
}

func TestInvalidLibraries(t *testing.T) {
	for libraries, want := range map[string]string{
		"":                                       "libraries is missing",
		"libraries: { include: [] }":             "libraries is missing",
		`libraries: { include: [""] }`:           "include number 1 is empty",
		"libraries: { exclude: [A, //] }":        "exclude number 2 is empty",
		"libraries: { exclude: ['/hunter2(/'] }": "exclude number 1 isn't a valid regular expression",
	} {
		if _, err := parseLibraries(t, libraries); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: err = %v, want it to contain %q", libraries, err, want)
		}
	}
}

func TestUnusedPattern(t *testing.T) {
	rule, err := parseLibraries(t, `libraries: { include: ["*"], exclude: [Kdis] }`)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := &media.Snapshot{Libraries: map[string][]string{"plex/main": {"Movies", "Kids"}, "plex/other": {"Kdis"}}}
	if got := rule.Warnings(snapshot); len(got) != 1 || !strings.Contains(got[0], "Kdis") {
		t.Errorf("warnings = %q", got)
	}
}
