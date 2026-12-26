package rules_test

import (
	"slices"
	"testing"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

func TestPlanParts(t *testing.T) {
	// Episodes 2 and 3 of season 1 are in one file.
	managed := &media.ManagedItem{Files: map[media.EpisodeKey]media.EpisodeFile{
		{Season: 0, Episode: 1}: {ID: 1, Size: 1}, {Season: 1, Episode: 1}: {ID: 2, Size: 10},
		{Season: 1, Episode: 2}: {ID: 3, Size: 100}, {Season: 1, Episode: 3}: {ID: 3, Size: 100}, {Season: 2, Episode: 1}: {ID: 4, Size: 1000},
	}}
	season := func(number int, size int64) rules.SizedPart {
		return rules.SizedPart{Part: media.Part{Season: number, Whole: true}, Size: size}
	}
	episode := func(number int, size int64) rules.SizedPart {
		return rules.SizedPart{Part: media.Part{Season: 1, Episode: number}, Size: size}
	}
	for name, tt := range map[string]struct {
		files []int
		want  []rules.SizedPart
	}{
		"nothing":     {nil, nil},
		"seasons":     {[]int{1, 2, 3}, []rules.SizedPart{season(0, 1), season(1, 110)}},
		"episode":     {[]int{2, 4}, []rules.SizedPart{episode(1, 10), season(2, 1000)}},
		"shared file": {[]int{3}, []rules.SizedPart{episode(2, 100), episode(3, 0)}},
	} {
		plan := &rules.Plan{Managed: managed, Actions: []rules.Action{{Kind: rules.DeleteFiles, Files: tt.files}}}
		if got := plan.Parts(); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, tt.want)
		}
		plan.Whole = true
		if got := plan.Parts(); got != nil {
			t.Errorf("%s of a whole title: %+v", name, got)
		}
	}
}
