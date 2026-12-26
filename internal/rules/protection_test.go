package rules_test

import (
	"strings"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

func TestProtection(t *testing.T) {
	series := strings.NewReplacer("movies", "series", "radarr", "sonarr", "    steps:", "    returning_series: ignore\n    steps:").Replace(settings)
	list, err := parseRules([]byte(series+"{ field: last_watched, is: empty }"), connections)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	n := func(number int) *int { return &number }
	// Episodes 2 and 3 of season 1 are in one file.
	files := map[media.EpisodeKey]media.EpisodeFile{
		{Season: 0, Episode: 1}: {ID: 1, Size: 1}, {Season: 1, Episode: 1}: {ID: 2, Size: 10},
		{Season: 1, Episode: 2}: {ID: 3, Size: 100}, {Season: 1, Episode: 3}: {ID: 3, Size: 100}, {Season: 2, Episode: 1}: {ID: 4, Size: 1000},
	}
	season := func(number int) media.Protection { return media.Protection{Season: n(number)} }
	for name, tt := range map[string]struct {
		protections []media.Protection
		noFiles     bool
		kept        string
		size        int64
	}{
		"nothing":              {nil, false, "", 1111},
		"everything":           {[]media.Protection{{}}, false, "Protected", 0},
		"for a while":          {[]media.Protection{{Until: now.Add(time.Hour)}}, false, "Protected", 0},
		"ended":                {[]media.Protection{{Until: now.Add(-time.Hour)}}, false, "", 1111},
		"one season":           {[]media.Protection{season(1)}, false, "Season 1 is protected and stays", 1001},
		"shared file":          {[]media.Protection{{Season: n(1), Episode: n(3)}}, false, "Season 1 episode 3 is protected and stays", 1011},
		"overlapping":          {[]media.Protection{season(1), {Season: n(1), Episode: n(3)}, season(1)}, false, "Season 1 and season 1 episode 3 are protected and stay", 1001},
		"every season":         {[]media.Protection{season(0), season(1), season(2)}, false, "Protected", 0},
		"specials":             {[]media.Protection{season(0)}, false, "Specials are protected and stay", 1110},
		"season without files": {[]media.Protection{season(7)}, false, "", 1111},
		"asked":                {[]media.Protection{{State: media.Pending}}, false, "Waiting for approval", 0},
		"asked again":          {[]media.Protection{{State: media.Pending}, {}}, false, "Protected", 0},
		"denied":               {[]media.Protection{{State: media.Denied}}, false, "", 1111},
		"asked for part":       {[]media.Protection{{Season: n(2), State: media.Pending}, season(1)}, false, "Season 1 is protected and stays. Season 2 stays until an admin decides", 1},
		"asked for the rest":   {[]media.Protection{season(1), season(2), {Season: n(0), State: media.Pending}}, false, "Waiting for approval", 0},
		"unknown files":        {[]media.Protection{season(1)}, true, "Protected", 0},
	} {
		title := &media.Title{
			Kind:        media.Series,
			Library:     []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Shows"}}},
			Managed:     []media.ManagedItem{{Manager: "sonarr/main", HasFiles: true, Size: 1111, Files: files}},
			Protections: tt.protections,
		}
		if tt.noFiles {
			title.Managed[0].Files = nil
		}
		match, _ := list[0].Check(title, &media.Snapshot{Covered: map[string]bool{"plex/main": true}}, now)
		if tt.size == 0 {
			if match.State != rules.LeftOut || match.Reason != tt.kept {
				t.Errorf("%s: %+v", name, match)
			}
		} else if match.State != rules.Leaving || match.Kept != tt.kept || match.Size != tt.size {
			t.Errorf("%s: %s %q %d, want %q %d", name, match.State, match.Kept, match.Size, tt.kept, tt.size)
		}
	}
}
