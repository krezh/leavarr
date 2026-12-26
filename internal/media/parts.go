package media

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Part is a season of a series, or one episode.
type Part struct {
	Season, Episode int
	// Whole is true for a season.
	Whole bool
}

// Suffix identifies the part within its series, such as "/s1e4".
func (p Part) Suffix() string {
	if p.Whole {
		return fmt.Sprintf("/s%d", p.Season)
	}
	return fmt.Sprintf("/s%de%d", p.Season, p.Episode)
}

// PartOf returns the season of an episode, or the episode itself.
func PartOf(episode EpisodeKey, whole bool) Part {
	if whole {
		return Part{Season: episode.Season, Whole: true}
	}
	return Part{Season: episode.Season, Episode: episode.Episode}
}

// PartsText names the parts, such as "seasons 1 to 3" or "14 episodes".
func PartsText(parts []Part) string {
	switch {
	case len(parts) == 0:
		return ""
	case !parts[0].Whole && len(parts) == 1:
		return fmt.Sprintf("season %d episode %d", parts[0].Season, parts[0].Episode)
	case !parts[0].Whole:
		return fmt.Sprintf("%d episodes", len(parts))
	case len(parts) == 1:
		return fmt.Sprintf("season %d", parts[0].Season)
	}
	var numbers []int
	for _, part := range parts {
		numbers = append(numbers, part.Season)
	}
	return "seasons " + rangesText(numbers)
}

// ExactText names every part, such as "season 1 episodes 2 and 5". It is for when
// someone has to know exactly what is meant.
func ExactText(parts []Part) string {
	episodes := map[int][]int{}
	for _, part := range parts {
		if part.Whole {
			return PartsText(parts)
		}
		episodes[part.Season] = append(episodes[part.Season], part.Episode)
	}
	var texts []string
	for _, season := range slices.Sorted(maps.Keys(episodes)) {
		word := "episodes"
		if len(episodes[season]) == 1 {
			word = "episode"
		}
		texts = append(texts, fmt.Sprintf("season %d %s %s", season, word, rangesText(episodes[season])))
	}
	return strings.Join(texts, "; ")
}

// rangesText lists numbers, such as "1 to 3, 5 and 7".
func rangesText(numbers []int) string {
	slices.Sort(numbers)
	var ranges []string
	for i := 0; i < len(numbers); {
		end := i
		for end+1 < len(numbers) && numbers[end+1] == numbers[end]+1 {
			end++
		}
		if end-i >= 2 {
			ranges = append(ranges, fmt.Sprintf("%d to %d", numbers[i], numbers[end]))
		} else {
			for _, number := range numbers[i : end+1] {
				ranges = append(ranges, strconv.Itoa(number))
			}
		}
		i = end + 1
	}
	last := len(ranges) - 1
	if last == 0 {
		return ranges[0]
	}
	return strings.Join(ranges[:last], ", ") + " and " + ranges[last]
}
