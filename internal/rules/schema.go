package rules

import (
	"maps"
	"slices"

	"github.com/krezh/leavarr/internal/media"
)

// Schema is a part of a JSON Schema, draft 7.
type Schema = map[string]any

// fieldHelp explains every field to people who write a rule.
var fieldHelp = map[string]string{
	"last_watched":          "When anyone last watched it, since Sonarr or Radarr got it. Empty if nobody has.",
	"play_count":            "How often it was watched, also partly.",
	"percent_watched":       "The furthest anyone got, from 0 to 100.",
	"watched_by":            "Everyone who finished the movie, or an episode of the series.",
	"episodes_watched":      "How many different episodes anyone has watched.",
	"watched_every_episode": "Everyone who has watched every episode that is there.",
	"added":                 "When the media server first got it.",
	"release_date":          "When it was released or first aired.",
	"year":                  "The year it is from.",
	"genre":                 "Its genres.",
	"rating":                "Its rating, from 0 to 10.",
	"resolution":            "The resolution of the file, such as 1080p.",
	"size":                  "How much space its files take.",
	"collections":           "The collections it is in on the media servers.",
	"labels":                "Its labels on the media servers.",
	"downloaded":            "When Sonarr or Radarr got the file.",
	"last_episode_added":    "When Sonarr last got an episode.",
	"newer_seasons":         "How many newer seasons have files. It is 0 for the newest one.",
	"newer_episodes":        "How many newer episodes have a file. It is 0 for the newest one.",
	"tags":                  "Its tags in Sonarr or Radarr.",
	"quality_profile":       "Its quality profile in Sonarr or Radarr.",
	"monitored":             "Whether Sonarr or Radarr monitors it.",
	"series_status":         "Its status in Sonarr, such as ended or continuing.",
	"requested":             "Whether anyone requested it in Seerr.",
	"requested_by":          "Everyone who requested it in Seerr.",
	"request_date":          "When it was last requested. Empty if nobody has.",
	"voted_by":              "Everyone who voted to remove it.",
	"votes":                 "How many people voted to remove it.",
	"seeding":               "Whether any of its torrents still seeds.",
	"seed_time":             "How many days its torrents have seeded, by the one with the least.",
	"ratio":                 "The ratio of its torrents, by the lowest.",
}

var comparisonHelp = map[string]string{
	"empty":        "There is nothing.",
	"not_empty":    "There is something.",
	"older_than":   "Longer ago than a length of time.",
	"newer_than":   "Less long ago than a length of time.",
	"before":       "Before a date or another field.",
	"after":        "After a date or another field.",
	"equals":       "The same as a value or another field.",
	"not_equals":   "Not the same as a value or another field.",
	"more_than":    "More than a value or another field.",
	"less_than":    "Less than a value or another field.",
	"contains_any": "Has at least one of these.",
	"contains_all": "Has all of these.",
}

var stepHelp = map[string]string{
	Delete:          "Delete it from Sonarr or Radarr together with its files.",
	RemoveFromSeerr: "Remove it from Seerr, so it can be requested again.",
	AddExclusion:    "Keep import lists from adding it again.",
	SetProfile:      "Change its quality profile in Sonarr or Radarr.",
	AddTag:          "Add a tag in Sonarr or Radarr.",
	AddToCollection: "Show it in this collection while it waits.",
	TagWhileWaiting: "Give it this tag in Sonarr or Radarr while it waits. Conditions don't see the tag.",
	ShowTimeLeft:    "Show on its poster when it leaves. Needs time_left_icon.",
}

// TextSchema is a text that isn't empty.
func TextSchema(help string) Schema {
	return Schema{"type": "string", "minLength": 1, "description": help}
}

// PatternSchema is a text that matches a regular expression. Editors show the
// message if it doesn't.
func PatternSchema(pattern, message, help string) Schema {
	return Schema{"type": "string", "pattern": pattern, "patternErrorMessage": message, "description": help}
}

const periodMessage = "This must be a length of time such as 12h, 30d, 8w, 6mo or 1y."

// ServerSchema is the name of a media server connection.
func ServerSchema() Schema {
	return PatternSchema("^(plex|jellyfin)/.", "This must be a plex or jellyfin connection, such as plex/main.", "The name of a media server connection, such as plex/main.")
}

// PeriodSchema is a length of time.
func PeriodSchema(help string) Schema {
	return PatternSchema(periodPattern.String(), periodMessage, help)
}

// PausePeriodSchema is a length of time that isn't zero.
func PausePeriodSchema(help string) Schema {
	return PatternSchema(`^0{0,3}[1-9]\d{0,3}(h|d|w|mo|y)$`, periodMessage, help)
}

// SizeSchema is an amount of space.
func SizeSchema(help string) Schema {
	return PatternSchema(sizePattern.String(), "This must be a size such as 500 MB, 50 GB or 2 TB.", help)
}

// ChoiceSchema is one of the choices, which are pairs of a value and what it
// means.
func ChoiceSchema(help string, choices ...[2]string) Schema {
	var values, meanings []string
	for _, choice := range choices {
		values, meanings = append(values, choice[0]), append(meanings, choice[1])
	}
	return Schema{"type": "string", "enum": values, "enumDescriptions": meanings, "description": help}
}

// ListSchema is a list with at least one item.
func ListSchema(help string, item Schema) Schema {
	return Schema{"type": "array", "minItems": 1, "items": item, "description": help}
}

// ObjectSchema has only these settings.
func ObjectSchema(help string, settings Schema, required ...string) Schema {
	schema := Schema{"type": "object", "additionalProperties": false, "properties": settings, "description": help}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func explained(names []string, help map[string]string) [][2]string {
	var list [][2]string
	for _, name := range names {
		list = append(list, [2]string{name, help[name]})
	}
	return list
}

// Schemas returns the definitions of a rule and its conditions, by name. They
// refer to each other under #/definitions.
func Schemas() Schema {
	return Schema{
		"rule":              ruleSchema(),
		"movie_condition":   conditionSchema(media.Movie, "movie_condition"),
		"series_condition":  conditionSchema(media.Series, "series_condition"),
		"season_condition":  conditionSchema(seasonKind, "season_condition"),
		"episode_condition": conditionSchema(episodeKind, "episode_condition"),
	}
}

func ruleSchema() Schema {
	pattern := TextSchema("A name with * and ? as wildcards, or a regular expression between slashes. Case doesn't matter.")
	var plain []string
	valued := Schema{}
	for _, step := range steps {
		if _, ok := valuedSteps[step]; !ok {
			plain = append(plain, step)
			continue
		}
		valued[step] = TextSchema(stepHelp[step])
	}
	for _, step := range []string{AddTag, TagWhileWaiting} {
		valued[step] = PatternSchema(tagPattern.String(), "A tag may only have lowercase letters, numbers and -.", stepHelp[step])
	}
	step := ObjectSchema("A step with a value.", valued)
	step["minProperties"], step["maxProperties"] = 1, 1

	rule := ObjectSchema("Selects titles and says what to do with them.", Schema{
		"name": TextSchema("The name of the rule. Changing it starts every grace period again."),
		"for": ChoiceSchema("What the rule is about.", [2]string{"movies", "Movies in Radarr."}, [2]string{"series", "Whole series in Sonarr."},
			[2]string{"seasons", "Seasons in Sonarr. The series stays."}, [2]string{"episodes", "Episodes in Sonarr. The series stays."}),
		"servers":   ListSchema("The media servers whose titles and views count.", ServerSchema()),
		"libraries": librariesSchema(pattern),
		"manager":   TextSchema("The Sonarr or Radarr connection that has the titles, such as radarr/main."),

		"grace_period": PeriodSchema("How long a title must match before it leaves, such as 60d. Units are h, d, w, mo and y."),
		"missing_watch_data": ChoiceSchema("What happens when it isn't known who watched a title.",
			[2]string{"skip", "The title stays."}, [2]string{"count_as_unwatched", "It counts as never watched."}),
		"not_in_manager": ChoiceSchema("What happens to a title that isn't in the manager.",
			[2]string{"skip", "The title stays."}, [2]string{"delete_from_server", "The media server deletes it."}),
		"still_seeding": ChoiceSchema("What happens while a torrent of the title still seeds.",
			[2]string{"wait", "The title stays until it is done."}, [2]string{"remove_torrent", "The torrent is removed too."}, [2]string{"ignore", "The torrent stays as it is."}),
		"returning_series": ChoiceSchema("What happens to a series that gets more episodes. Only for series.",
			[2]string{"wait", "The series stays."}, [2]string{"ignore", "It can leave anyway."}),
		"steps": ListSchema("What happens to a title that leaves.", Schema{"anyOf": []Schema{
			ChoiceSchema("A step.", explained(plain, stepHelp)...), step,
		}}),
		"when": Schema{"description": "Which titles match."},
	}, "name", "for", "servers", "libraries", "manager", "grace_period", "missing_watch_data", "not_in_manager", "still_seeding", "steps", "when")

	only := func(kind string, then Schema) Schema {
		return Schema{"if": Schema{"properties": Schema{"for": Schema{"const": kind}}, "required": []string{"for"}}, "then": then}
	}
	rule["allOf"] = []Schema{
		only("movies", Schema{"properties": Schema{
			"manager":          PatternSchema("^radarr/.", "A rule for movies needs a radarr connection, such as radarr/main.", "The Radarr connection that has the movies."),
			"returning_series": false,
			"when":             Schema{"$ref": "#/definitions/movie_condition"},
		}}),
		only("series", Schema{"properties": Schema{
			"manager": PatternSchema("^sonarr/.", "A rule for series needs a sonarr connection, such as sonarr/main.", "The Sonarr connection that has the series."),
			"when":    Schema{"$ref": "#/definitions/series_condition"},
		}, "required": []string{"returning_series"}}),
		only("seasons", partRuleSchema("seasons", "season_condition")),
		only("episodes", partRuleSchema("episodes", "episode_condition")),
	}
	return rule
}

// partRuleSchema is what a rule about parts of series can have.
func partRuleSchema(what, condition string) Schema {
	var plain []string
	valued := Schema{}
	for _, step := range partSteps[what] {
		if _, ok := valuedSteps[step]; ok {
			valued[step] = true
		} else {
			plain = append(plain, step)
		}
	}
	return Schema{"properties": Schema{
		"manager":          PatternSchema("^sonarr/.", "A rule for "+what+" needs a sonarr connection, such as sonarr/main.", "The Sonarr connection that has the series."),
		"returning_series": false,
		"not_in_manager":   ChoiceSchema("What happens to a series that isn't in Sonarr.", [2]string{"skip", "The series stays."}),
		"still_seeding": ChoiceSchema("What happens while a torrent of the series still seeds.",
			[2]string{"wait", "Everything stays until it is done."}, [2]string{"ignore", "The torrent stays as it is."}),
		"steps": Schema{"items": Schema{"anyOf": []Schema{
			ChoiceSchema("A step.", explained(plain, stepHelp)...), {"type": "object", "additionalProperties": false, "properties": valued},
		}}},
		"when": Schema{"$ref": "#/definitions/" + condition},
	}}
}

func librariesSchema(pattern Schema) Schema {
	libraries := ObjectSchema("The libraries the rule covers. It needs include, exclude or both.", Schema{
		"include": ListSchema("Only these libraries. Without it, all of them.", pattern),
		"exclude": ListSchema("Never these libraries.", pattern),
	})
	libraries["minProperties"] = 1
	return libraries
}

var valueSchemas = map[valueType]Schema{
	dateType:   PatternSchema(`^\d{4}-\d{2}-\d{2}$`, "This must be a date such as 2026-01-31.", "A date such as 2026-01-31."),
	numberType: {"type": "number", "description": "A number."},
	sizeType:   SizeSchema("A size such as 50 GB."),
	textType:   TextSchema("A text."),
	boolType:   {"type": "boolean", "description": "true or false."},
	listType: {"anyOf": []Schema{
		TextSchema("A text."), ListSchema("Several texts.", TextSchema("A text.")),
	}, "description": "A text or a list of texts."},
}

func conditionSchema(kind media.Kind, name string) Schema {
	self := Schema{"$ref": "#/definitions/" + name}
	byType := map[valueType][]string{}
	var all []string
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		if works(field, kind) {
			all = append(all, field)
			byType[fields[field].valueType] = append(byType[fields[field].valueType], field)
		}
	}
	comparisonNames := slices.Sorted(maps.Keys(comparisons))

	condition := ObjectSchema("Either all, any or not with more conditions, or a field to compare.", Schema{
		"all":   ListSchema("Every one of these must be true.", self),
		"any":   ListSchema("At least one of these must be true.", self),
		"not":   self,
		"field": ChoiceSchema("What is compared.", explained(all, fieldHelp)...),
		"is":    Schema{"type": "string", "description": "How it is compared. What is possible depends on the field."},
		"value": Schema{"description": "What it is compared with."},
		"other": Schema{"type": "string", "description": "Another field to compare with, instead of a value."},
		"group": TextSchema("A group of people to compare with. Groups are made in Leavarr."),
	})
	condition["oneOf"] = []Schema{
		{"required": []string{"all"}}, {"required": []string{"any"}}, {"required": []string{"not"}}, {"required": []string{"field", "is"}},
	}
	condition["dependencies"] = Schema{
		"is": []string{"field"}, "value": []string{"field"}, "other": []string{"field"}, "group": []string{"field"},
	}

	var parts []Schema
	add := func(fieldNames, is []string, then Schema) {
		when, required := Schema{"field": Schema{"enum": fieldNames}}, []string{"field"}
		if is != nil {
			when["is"], required = Schema{"enum": is}, append(required, "is")
		}
		parts = append(parts, Schema{"if": Schema{"properties": when, "required": required}, "then": then})
	}
	for _, t := range []valueType{dateType, numberType, sizeType, textType, boolType, listType, peopleType} {
		var possible, alone, periods, valued []string
		for _, is := range comparisonNames {
			if c := comparisons[is]; slices.Contains(c.types, t) {
				possible = append(possible, is)
				switch c.operand {
				case "":
					alone = append(alone, is)
				case "period":
					periods = append(periods, is)
				default:
					valued = append(valued, is)
				}
			}
		}
		names := byType[t]
		add(names, nil, Schema{"properties": Schema{"is": ChoiceSchema("How it is compared.", explained(possible, comparisonHelp)...)}})
		if alone != nil {
			add(names, alone, Schema{"properties": Schema{"value": false, "other": false, "group": false}})
		}
		if periods != nil {
			add(names, periods, Schema{"properties": Schema{
				"value": PeriodSchema("A length of time such as 12h, 30d, 8w, 6mo or 1y."), "other": false, "group": false,
			}, "required": []string{"value"}})
		}
		other := ChoiceSchema("Another field to compare with.", explained(names, fieldHelp)...)
		if t == peopleType {
			add(names, valued, Schema{
				"properties": Schema{"value": false, "other": other},
				"oneOf":      []Schema{{"required": []string{"other"}}, {"required": []string{"group"}}},
			})
			continue
		}
		add(names, valued, Schema{
			"properties": Schema{"value": valueSchemas[t], "other": other, "group": false},
			"oneOf":      []Schema{{"required": []string{"value"}}, {"required": []string{"other"}}},
		})
	}
	condition["allOf"] = parts
	return condition
}
