package server

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

const specialsStay = "Specials always stay"

// partState is what every rule together means for a season or an episode.
type partState struct {
	State  rules.State `json:"state"`
	Leaves time.Time   `json:"leaves,omitzero"`
	Reason string      `json:"reason,omitempty"`
	// Why is only there for admins.
	Why  string `json:"why,omitempty"`
	Kept string `json:"kept,omitempty"`
}

type seasonState struct {
	Season int   `json:"season"`
	Size   int64 `json:"size"`
	partState
	// Episodes is only there if a rule is about episodes, newest first.
	Episodes []episodeState `json:"episodes,omitempty"`
}

type episodeState struct {
	Episode int `json:"episode"`
	partState
}

var stateOrder = []rules.State{rules.Leaving, rules.LeftOut, rules.Stays}

func compareStates(a, b partState) int {
	return cmp.Or(cmp.Compare(slices.Index(stateOrder, a.State), slices.Index(stateOrder, b.State)), a.Leaves.Compare(b.Leaves))
}

// seasonStates returns what happens to every season, newest first. It is empty
// if no rule is about seasons or episodes of this title.
func seasonStates(v *viewer, title *media.Title, matches []rules.Match) []seasonState {
	unit := ""
	states := map[media.Part]partState{}
	add := func(part media.Part, state partState) {
		if known, ok := states[part]; !ok || compareStates(state, known) < 0 {
			states[part] = state
		}
	}
	for _, match := range matches {
		if len(match.Parts) > 0 && unit != "episode" {
			unit = match.Unit
		}
		for _, p := range match.Parts {
			state := partState{State: p.State, Leaves: p.Leaves, Reason: p.Reason, Kept: p.Kept}
			if v.Admin {
				state.Why = p.Why
			}
			add(p.Part, state)
		}
	}
	if unit == "" {
		return nil
	}
	whole := slices.IndexFunc(matches, func(m rules.Match) bool { return m.Unit == "" && m.State == rules.Leaving })

	sizes, episodes := map[int]map[int]int64{}, map[int][]int{}
	for _, item := range title.Managed {
		for episode, file := range item.Files {
			if sizes[episode.Season] == nil {
				sizes[episode.Season] = map[int]int64{}
			}
			sizes[episode.Season][file.ID] = file.Size
			if !slices.Contains(episodes[episode.Season], episode.Episode) {
				episodes[episode.Season] = append(episodes[episode.Season], episode.Episode)
			}
		}
	}
	stateOf := func(parts ...media.Part) partState {
		best := partState{State: rules.Stays}
		if parts[0].Season == 0 {
			best.Why = specialsStay
		}
		for i, part := range parts {
			if state, ok := states[part]; ok && (i == 0 || compareStates(state, best) < 0) {
				best = state
			}
		}
		if whole >= 0 && best.State != rules.LeftOut {
			state := partState{State: rules.Leaving, Leaves: matches[whole].Leaves, Kept: matches[whole].Kept}
			if v.Admin {
				state.Why = matches[whole].Why
			}
			if compareStates(state, best) < 0 {
				best = state
			}
		}
		return best
	}
	var list []seasonState
	for _, number := range slices.Backward(slices.Sorted(maps.Keys(episodes))) {
		at := media.Part{Season: number, Whole: true}
		season := seasonState{Season: number, partState: stateOf(at)}
		for _, size := range sizes[number] {
			season.Size += size
		}
		if unit == "episode" && number > 0 {
			slices.Sort(episodes[number])
			for _, episode := range slices.Backward(episodes[number]) {
				season.Episodes = append(season.Episodes, episodeState{episode, stateOf(media.Part{Season: number, Episode: episode}, at)})
			}
		}
		list = append(list, season)
	}
	return list
}

// entry is a title or a part of it that leaves.
type entry struct {
	name string
	size int64
}

// leavingEntries returns what leaves, by a key that stays the same.
func leavingEntries(title *media.Title, match rules.Match) map[string]entry {
	if match.State != rules.Leaving {
		return nil
	}
	if match.Unit == "" {
		return map[string]entry{title.Key: {title.Name, match.Size}}
	}
	list := map[string]entry{}
	for _, p := range match.Parts {
		if p.State == rules.Leaving {
			name := media.PartsText([]media.Part{p.Part})
			if p.Kept != "" {
				name = "part of " + name
			}
			list[title.Key+p.Suffix()] = entry{title.Name + ", " + name, p.Size}
		}
	}
	return list
}
