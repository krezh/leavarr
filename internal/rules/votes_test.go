package rules_test

import (
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

func TestVotes(t *testing.T) {
	alex, sam := media.Person{ID: "plex:1", Name: "Alex"}, media.Person{ID: "plex:2", Name: "Sam"}
	now := time.Now()
	both := []media.TitleVote{{By: alex, Account: "plex:1"}, {By: alex, Account: "sso:a"}, {By: sam, Account: "plex:2"}}
	for _, tt := range []struct {
		when   string
		votes  []media.TitleVote
		state  rules.State
		why    string
		actual string
	}{
		{"{ field: votes, is: more_than, value: 1 }", both, rules.Leaving, "Alex, Sam voted to remove it", "2 votes to remove it"},
		{"{ field: votes, is: more_than, value: 1 }", both[:2], rules.Stays, "", "1 vote to remove it"},
		{"{ field: votes, is: equals, value: 0 }", nil, rules.Leaving, "Nobody voted to remove it", "0 votes to remove it"},
		{"{ field: voted_by, is: contains_any, other: requested_by }", both[:1], rules.Leaving, "Alex voted to remove it", "voted by Alex"},
		{"{ field: voted_by, is: contains_any, other: requested_by }", both[2:], rules.Stays, "", "voted by Sam"},
		{"{ field: voted_by, is: contains_all, other: watched_by }", both[:2], rules.Stays, "", "voted by Alex"},
		{"{ field: voted_by, is: contains_all, other: watched_by }", both, rules.Leaving, "Alex, Sam voted to remove it", "voted by Alex, Sam"},
		{"{ field: voted_by, is: contains_any, group: family }", both[2:], rules.Leaving, "Sam voted to remove it", "voted by Sam"},
		{"{ field: voted_by, is: contains_any, group: family }", nil, rules.Stays, "", "nobody voted"},
	} {
		list, err := parseRules([]byte(settings+tt.when), connections)
		if err != nil {
			t.Fatal(err)
		}
		title := &media.Title{
			Kind:     media.Movie,
			Library:  []media.LibraryItem{{Server: "plex/main", Libraries: []string{"Movies"}}},
			Managed:  []media.ManagedItem{{Manager: "radarr/main", HasFiles: true}},
			Requests: []media.TitleRequest{{By: alex, At: now}},
			Plays:    []media.TitlePlay{{Server: "plex/main", By: alex, At: now, Watched: true}, {Server: "plex/main", By: sam, At: now, Watched: true}},
			Votes:    tt.votes,
		}
		snapshot := &media.Snapshot{Covered: map[string]bool{"plex/main": true}, Groups: map[string][]media.Person{"family": {sam}}}
		match, _ := list[0].Check(title, snapshot, now)
		if match.State != tt.state || match.Why != tt.why || match.Trace.Actual != tt.actual {
			t.Errorf("%s with %d votes: %s, %q, %q", tt.when, len(tt.votes), match.State, match.Why, match.Trace.Actual)
		}
	}
}
