package rules

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func (p Period) words() string {
	switch {
	case p.years > 0:
		return plural(p.years, "year")
	case p.months > 0:
		return plural(p.months, "month")
	case p.hours > 0:
		return plural(p.hours, "hour")
	case p.days > 0 && p.days%7 == 0:
		return plural(p.days/7, "week")
	}
	return plural(p.days, "day")
}

// age says how long ago a date was. Unset dates are "never".
func age(t, now time.Time) string {
	if t.IsZero() {
		return "never"
	}
	switch days := int(now.Sub(t).Hours() / 24); {
	case days < 1:
		return "today"
	case days <= 90:
		return plural(days, "day") + " ago"
	case days < 730:
		return plural(int(float64(days)/30.4+0.5), "month") + " ago"
	default:
		return plural(int(float64(days)/365+0.5), "year") + " ago"
	}
}

func capital(text string) string {
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// join writes a list as "a, b, and c".
func join(list []string, word string) string {
	if len(list) < 2 {
		return strings.Join(list, "")
	}
	last := len(list) - 1
	comma := ","
	if last == 1 && !strings.Contains(list[0], ",") {
		comma = ""
	}
	return strings.Join(list[:last], ", ") + comma + " " + word + " " + list[last]
}

var dateWords = map[string]string{
	"last_watched":       "last watched",
	"added":              "added",
	"release_date":       "released",
	"downloaded":         "downloaded",
	"last_episode_added": "the newest episode was added",
	"request_date":       "requested",
}

// phrases has comparisons with a better wording than the general one.
var phrases = map[string]struct{ rule, check string }{
	"requested equals true":                           {"requested", "Someone requested it"},
	"requested equals false":                          {"not requested", "Nobody requested it"},
	"last_watched empty":                              {"never watched", "Nobody has watched it"},
	"last_watched not_empty":                          {"watched at least once", "Someone has watched it"},
	"play_count equals 0":                             {"never watched", "Nobody has watched it"},
	"episodes_watched equals 0":                       {"no episode watched", "Nobody has watched an episode"},
	"watched_by contains_any requested_by":            {"watched by the person who requested it", "The requester has watched it"},
	"watched_by contains_all requested_by":            {"watched by everyone who requested it", "Every requester has watched it"},
	"watched_every_episode contains_any requested_by": {"the person who requested it has watched every episode", "The requester has watched every episode"},
	"watched_every_episode contains_all requested_by": {"everyone who requested it has watched every episode", "Every requester has watched every episode"},
	"voted_by empty":                                  {"nobody voted to remove it", "Nobody voted to remove it"},
	"voted_by not_empty":                              {"someone voted to remove it", "Someone voted to remove it"},
	"voted_by contains_any requested_by":              {"the person who requested it voted to remove it", "The requester voted to remove it"},
	"voted_by contains_all requested_by":              {"everyone who requested it voted to remove it", "Every requester voted to remove it"},
	"voted_by contains_any watched_by":                {"someone who watched it voted to remove it", "Someone who watched it voted to remove it"},
	"voted_by contains_all watched_by":                {"everyone who watched it voted to remove it", "Everyone who watched it voted to remove it"},
	"votes equals 0":                                  {"nobody voted to remove it", "Nobody voted to remove it"},
	"monitored equals true":                           {"monitored", "Monitored"},
	"monitored equals false":                          {"not monitored", "Not monitored"},
	"seeding equals true":                             {"still seeding", "Still seeding"},
	"seeding equals false":                            {"not seeding", "Not seeding"},
}

// id identifies a comparison in phrases.
func (c *Condition) id() string {
	field, is, value := c.Field, c.Is, c.Value
	if yes, ok := value.(bool); ok && is == "not_equals" {
		is, value = "equals", !yes
	}
	id := field + " " + is
	if c.Other != "" {
		return id + " " + c.Other
	}
	if c.Group != "" {
		return id + " group"
	}
	if value != nil {
		id += " " + fmt.Sprint(value)
	}
	return id
}

func (c *Condition) period() Period {
	text, _ := c.Value.(string)
	period, _ := ParsePeriod(text)
	return period
}

// notWatchedFor reports whether this is not and last_watched newer_than, which
// also matches what nobody ever watched.
func (c *Condition) notWatchedFor() bool {
	return c.Not != nil && c.Not.Field == "last_watched" && c.Not.Is == "newer_than"
}

// describe writes the condition as part of a sentence.
func (c *Condition) describe() string {
	switch {
	case c.Not != nil && c.Not.Field == "voted_by" && c.Not.Group != "" && c.Not.Is == "contains_any":
		return "nobody in " + c.Not.Group + " voted to remove it"
	case c.Not != nil && c.Not.Group != "" && !slices.Contains([]string{"watched_every_episode", "voted_by"}, c.Not.Field):
		return "not " + c.Not.describe()
	case c.notWatchedFor():
		return "not watched in the last " + c.Not.period().words()
	case c.Not != nil:
		return "not (" + c.Not.describe() + ")"
	case c.All != nil:
		return joinConditions(c.All, "and")
	case c.Any != nil:
		return joinConditions(c.Any, "or")
	}
	if phrase, ok := phrases[c.id()]; ok {
		return phrase.rule
	}
	if c.Group != "" {
		who := "anyone in "
		if c.Is == "contains_all" {
			who = "everyone in "
		}
		someone := strings.Replace(who, "any", "some", 1) + c.Group
		if c.Field == "voted_by" {
			return someone + " voted to remove it"
		}
		if c.Field != "watched_every_episode" {
			return label(c.Field) + " " + who + c.Group
		}
		return someone + " has watched every episode"
	}
	subject, isDate := dateWords[c.Field]
	if n, ok := c.operand(numberType); ok && c.Field == "votes" {
		words := map[string]string{"equals": "", "not_equals": "not ", "more_than": "more than ", "less_than": "fewer than "}[c.Is]
		return words + votesText(n.number)
	}
	if unit, ok := map[string]string{"newer_seasons": "season", "newer_episodes": "episode"}[c.Field]; ok && c.Is == "more_than" {
		if n, ok := c.operand(numberType); ok && n.number == 0 {
			return "not the newest " + unit
		} else if ok && n.number == float64(int(n.number)) {
			return strconv.Itoa(int(n.number)+1) + " or more newer " + unit + "s"
		}
	}
	switch {
	case c.Is == "older_than":
		return subject + " over " + c.period().words() + " ago"
	case c.Is == "newer_than":
		return subject + " in the last " + c.period().words()
	case c.Is == "empty":
		return "no " + label(c.Field)
	case c.Is == "not_empty":
		return "has " + label(c.Field)
	case !isDate:
		subject = label(c.Field)
	}
	operand, many := label(c.Other), true
	if c.Other == "" {
		operand, many = operandText(c.Value)
	}
	words := map[string]string{
		"before": "before", "after": "after", "equals": "is", "not_equals": "is not",
		"more_than": "is more than", "less_than": "is less than", "contains_any": "has", "contains_all": "has",
	}[c.Is]
	if many && c.Is == "contains_any" {
		words = "has any of"
	} else if many && c.Is == "contains_all" {
		words = "has all of"
	}
	return subject + " " + words + " " + operand
}

func votesText(n float64) string {
	text := value{number: n}.describe(numberType, time.Time{}) + " vote"
	if n != 1 {
		text += "s"
	}
	return text + " to remove it"
}

func joinConditions(list []Condition, word string) string {
	var parts []string
	for i := range list {
		text := list[i].describe()
		if len(list) > 1 && len(list[i].All)+len(list[i].Any) > 1 {
			text = "(" + text + ")"
		}
		parts = append(parts, text)
	}
	return join(parts, word)
}

func operandText(value any) (text string, many bool) {
	switch v := value.(type) {
	case time.Time:
		return v.Format(time.DateOnly), false
	case []any:
		var items []string
		for _, item := range v {
			items = append(items, fmt.Sprint(item))
		}
		return strings.Join(items, ", "), len(items) > 1
	}
	return fmt.Sprint(value), false
}

// checkText writes the condition as a statement about a title.
func (c *Condition) checkText() string {
	if phrase, ok := phrases[c.id()]; ok {
		return phrase.check
	}
	return capital(c.describe())
}

func names(list []entry) string {
	var names []string
	for _, e := range list {
		names = append(names, e.name)
	}
	return strings.Join(names, ", ")
}

func (v *view) requesters() []entry { return fields["requested_by"].get(v).list }

// episodesWatched counts the episodes that exist and were watched. With by, it
// only counts views of those people and returns the most any of them watched.
func (v *view) episodesWatched(by []entry) (watched, total int) {
	seen := map[string]map[media.EpisodeKey]bool{}
	for _, play := range v.plays {
		if !play.Watched || (v.managed != nil && !v.managed.Episodes[play.Episode]) {
			continue
		}
		person := ""
		if by != nil {
			person = play.By.ID
			if !(value{list: by}).has(entry{id: person}) {
				continue
			}
		}
		if seen[person] == nil {
			seen[person] = map[media.EpisodeKey]bool{}
		}
		seen[person][play.Episode] = true
		watched = max(watched, len(seen[person]))
	}
	if v.managed != nil {
		total = len(v.managed.Episodes)
	}
	return watched, total
}

func episodesText(watched, total int) string {
	if total == 0 {
		return strconv.Itoa(watched)
	}
	return fmt.Sprintf("%d of %d", watched, total)
}

// actualText says what the condition found for a title.
func (c *Condition) actualText(v *view, actual, other value, now time.Time) string {
	views := func() string {
		if len(v.plays) == 0 {
			return "no views"
		}
		return plural(len(v.plays), "view")
	}
	f := fields[c.Field]
	switch {
	case actual.unknown:
		return "unknown"
	case c.Field == "requested" && actual.yes:
		return "requested by " + names(v.requesters())
	case c.Field == "requested":
		return "not requested"
	case c.Field == "last_watched" && (c.Is == "empty" || c.Is == "not_empty"), c.Field == "play_count":
		return views()
	case c.Field == "watched_by" && len(actual.list) > 0:
		return "watched by " + names(actual.list)
	case c.Field == "watched_by":
		return "nobody has finished it"
	case c.Field == "requested_by" && c.Group != "" && actual.empty:
		return "not requested"
	case c.Field == "requested_by" && c.Group != "":
		return "requested by " + names(actual.list)
	case c.Field == "watched_every_episode" && c.Group != "" && actual.empty:
		return "nobody has watched every episode"
	case c.Field == "watched_every_episode" && c.Group != "":
		return "every episode watched by " + names(actual.list)
	case c.Field == "votes" && c.Other == "":
		return votesText(actual.number)
	case c.Field == "voted_by" && actual.empty:
		return "nobody voted"
	case c.Field == "voted_by":
		return "voted by " + names(actual.list)
	case c.Field == "episodes_watched" && c.Other == "":
		return plural(int(actual.number), "episode") + " watched"
	case c.Field == "watched_every_episode" && c.Other == "requested_by" && len(other.list) == 0:
		return "not requested"
	case c.Field == "watched_every_episode" && c.Other == "requested_by":
		return episodesText(v.episodesWatched(v.requesters())) + " episodes watched"
	}
	text := actual.describe(f.valueType, now)
	if c.Other != "" {
		text += "; " + label(c.Other) + ": " + other.describe(f.valueType, now)
	}
	return text
}

// deciding returns the comparisons that made a matching condition match.
func (c *Condition) deciding(trace Trace) []*Condition {
	switch {
	case c.All != nil:
		var list []*Condition
		for i := range c.All {
			list = append(list, c.All[i].deciding(trace.Children[i])...)
		}
		return list
	case c.Any != nil:
		for i := range c.Any {
			if trace.Children[i].Result == Yes {
				return c.Any[i].deciding(trace.Children[i])
			}
		}
	}
	return []*Condition{c}
}

// showsVoters reports whether it helps to know who voted if this matches.
func (c *Condition) showsVoters() bool {
	return c.Field == "voted_by" || (c.Field == "votes" && c.Is != "less_than" && c.Is != "not_equals")
}

// reasons says why a matching title matches, and what else counted.
func (r *Rule) reasons(v *view, trace Trace, now time.Time) (why, detail string) {
	left := r.When.deciding(trace)
	take := func(wanted func(*Condition) bool) *Condition {
		for i, c := range left {
			if wanted(c) {
				left = append(left[:i:i], left[i+1:]...)
				return c
			}
		}
		return nil
	}
	is := func(ids ...string) func(*Condition) bool {
		return func(c *Condition) bool {
			for _, id := range ids {
				if c.id() == id {
					return true
				}
			}
			return false
		}
	}
	both := func(field string) string {
		var list []entry
		for _, e := range fields[field].get(v).list {
			if (value{list: v.requesters()}).has(e) {
				list = append(list, e)
			}
		}
		if len(list) > 1 {
			return names(list) + " requested it and have watched "
		}
		return names(list) + " requested it and has watched "
	}

	var details []string
	requested := take(is("requested equals true")) != nil
	who := names(v.requesters()) + " requested it"
	never := is("last_watched empty", "play_count equals 0", "episodes_watched equals 0")
	if take(is("watched_by contains_any requested_by", "watched_by contains_all requested_by")) != nil {
		why, requested = both("watched_by")+"it", false
	} else if take(is("watched_every_episode contains_any requested_by", "watched_every_episode contains_all requested_by")) != nil {
		why, requested = both("watched_every_episode")+"every episode", false
		details = append(details, episodesText(v.episodesWatched(v.requesters()))+" episodes")
	} else if c := take(never); c != nil {
		why = capital(phrases[c.id()].rule)
		if requested {
			why, requested = who+", but "+strings.ToLower(phrases[c.id()].check), false
		}
	}

	facts := func(c *Condition) []string {
		if voters := fields["voted_by"].get(v); c.showsVoters() && !voters.empty {
			return []string{names(voters.list) + " voted to remove it"}
		}
		if c.notWatchedFor() {
			last, limit := fields["last_watched"].get(v), "limit is "+c.Not.period().words()
			if last.empty {
				return []string{"never watched", limit}
			}
			return []string{"last watched " + age(last.date, now), limit}
		}
		if c.Is != "older_than" {
			return []string{c.describe()}
		}
		text := dateWords[c.Field] + " " + age(fields[c.Field].get(v).date, now)
		return []string{strings.TrimPrefix(strings.Replace(text, " was added", " added", 1), "the "), "limit is " + c.period().words()}
	}
	if why == "" {
		first := take(func(c *Condition) bool { return c.Field == "last_watched" && c.Is == "older_than" || c.notWatchedFor() })
		if first == nil {
			first = take(func(*Condition) bool { return true })
		}
		if first == nil {
			return who, ""
		}
		list := facts(first)
		why = capital(list[0])
		if requested {
			details = append(details, who)
		}
		details = append(details, list[1:]...)
	} else if requested {
		details = append(details, who)
	}
	for _, c := range left {
		details = append(details, facts(c)...)
	}
	return why, capital(strings.Join(details, ", "))
}

// facts lists what is known about a title.
func (v *view) facts(now time.Time) []Setting {
	or := func(text, empty string) string {
		if text == "" {
			return empty
		}
		return text
	}
	list := []Setting{
		{"Last watched", age(fields["last_watched"].get(v).date, now)},
		{"Watched by", or(names(fields["watched_by"].get(v).list), "nobody")},
	}
	if v.title.Kind == media.Series {
		list = append(list, Setting{"Episodes watched", episodesText(v.episodesWatched(nil))})
	} else {
		list = append(list, Setting{"Views", strconv.Itoa(len(v.plays))})
	}
	list = append(list, Setting{"Requested by", or(names(v.requesters()), "nobody")})
	if added := fields["added"].get(v); !added.unknown {
		list = append(list, Setting{"Added", age(added.date, now)})
	}
	if v.managed == nil {
		return list
	}
	what, date := "downloaded ", v.managed.Downloaded
	if v.title.Kind == media.Series {
		what, date = "newest episode ", v.managed.LastEpisodeAdded
	}
	text := "there"
	if !date.IsZero() {
		text = what + age(date, now)
	}
	manager := media.ServiceName(v.managed.Manager)
	list = append(list, Setting{manager, text})
	if len(v.oldPlays) > 0 {
		what, last := "from before it was added to "+manager, lastPlay(v.oldPlays)
		if !last.Before(v.managed.Added) {
			what = "of files that are gone"
		}
		list = append(list, Setting{"Not counted", fmt.Sprintf("%s %s, last %s", plural(len(v.oldPlays), "view"), what, age(last, now))})
	}
	if v.title.Kind == media.Series {
		more := "not expected"
		if v.managed.NextEpisode.After(now) {
			more = "next one on " + v.managed.NextEpisode.Local().Format("2 January 2006")
		} else if v.returning(now) {
			more = "expected, no date yet"
		}
		list = append(list, Setting{"More episodes", more})
	}
	return list
}
