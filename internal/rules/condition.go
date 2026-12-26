package rules

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

// Condition is either a group (all, any or not) or a comparison of a field.
type Condition struct {
	All []Condition `yaml:"all" json:"all,omitempty"`
	Any []Condition `yaml:"any" json:"any,omitempty"`
	Not *Condition  `yaml:"not" json:"not,omitempty"`

	Field string `yaml:"field" json:"field,omitempty"`
	Is    string `yaml:"is" json:"is,omitempty"`
	Value any    `yaml:"value" json:"value,omitempty"`
	Other string `yaml:"other" json:"other,omitempty"`
	// Group is the name of a group of people to compare with.
	Group string `yaml:"group" json:"group,omitempty"`
}

type comparison struct {
	types []valueType
	// operand says what is compared with: "" for nothing, "period" for a
	// length of time, or "value" for a value of the field's type.
	operand string
	other   bool
}

var comparisons = map[string]comparison{
	"empty":        {[]valueType{dateType, listType, peopleType, numberType}, "", false},
	"not_empty":    {[]valueType{dateType, listType, peopleType, numberType}, "", false},
	"older_than":   {[]valueType{dateType}, "period", false},
	"newer_than":   {[]valueType{dateType}, "period", false},
	"before":       {[]valueType{dateType}, "value", true},
	"after":        {[]valueType{dateType}, "value", true},
	"equals":       {[]valueType{numberType, sizeType, textType, boolType}, "value", true},
	"not_equals":   {[]valueType{numberType, sizeType, textType, boolType}, "value", true},
	"more_than":    {[]valueType{numberType, sizeType}, "value", true},
	"less_than":    {[]valueType{numberType, sizeType}, "value", true},
	"contains_any": {[]valueType{listType, peopleType}, "value", true},
	"contains_all": {[]valueType{listType, peopleType}, "value", true},
}

func (c *Condition) usesWatching() bool {
	return c.uses(func(name string) bool { return fields[name].watching })
}

// uses reports whether any field of the condition is one of these.
func (c *Condition) uses(is func(field string) bool) bool {
	return is(c.Field) || is(c.Other) || slices.ContainsFunc(c.children(), func(child *Condition) bool { return child.uses(is) })
}

func (c *Condition) children() []*Condition {
	var list []*Condition
	for i := range c.All {
		list = append(list, &c.All[i])
	}
	for i := range c.Any {
		list = append(list, &c.Any[i])
	}
	if c.Not != nil {
		list = append(list, c.Not)
	}
	return list
}

// validate returns problems without quoting values, since any value can be a
// misplaced secret.
func (c *Condition) validate(kind media.Kind) []string {
	parts := 0
	for _, set := range []bool{c.All != nil, c.Any != nil, c.Not != nil, c.Field != "" || c.Is != "" || c.Value != nil || c.Other != "" || c.Group != ""} {
		if set {
			parts++
		}
	}
	if parts != 1 {
		return []string{"each condition must have exactly one of all, any, not or field"}
	}
	if c.Field == "" && c.Is == "" && c.Value == nil && c.Other == "" && c.Group == "" {
		children := c.children()
		if len(children) == 0 {
			return []string{"all and any must have at least one condition"}
		}
		var problems []string
		for _, child := range children {
			problems = append(problems, child.validate(kind)...)
		}
		return problems
	}
	return c.validateComparison(kind)
}

func (c *Condition) validateComparison(kind media.Kind) []string {
	f, ok := fields[c.Field]
	if !ok {
		return []string{"a condition has an unknown field"}
	}
	if !works(c.Field, kind) {
		return []string{fmt.Sprintf("%s: this field doesn't work with this kind of media", c.Field)}
	}
	cmp, ok := comparisons[c.Is]
	if !ok {
		return []string{c.Field + ": is must be one of: " + strings.Join(slices.Sorted(maps.Keys(comparisons)), ", ")}
	}
	if !slices.Contains(cmp.types, f.valueType) {
		return []string{fmt.Sprintf("%s: %s doesn't work with a %s", c.Field, c.Is, f.valueType)}
	}
	if cmp.operand == "" {
		if c.Value != nil || c.Other != "" || c.Group != "" {
			return []string{fmt.Sprintf("%s: %s takes no value", c.Field, c.Is)}
		}
		return nil
	}
	if c.Group != "" {
		switch {
		case f.valueType != peopleType:
			return []string{fmt.Sprintf("%s: only fields with people can be compared with a group", c.Field)}
		case c.Value != nil || c.Other != "":
			return []string{fmt.Sprintf("%s: %s needs only one of other and group", c.Field, c.Is)}
		}
		return nil
	}
	if (c.Value != nil) == (c.Other != "") {
		if f.valueType == peopleType {
			return []string{fmt.Sprintf("%s: %s needs either other or group", c.Field, c.Is)}
		}
		if cmp.other {
			return []string{fmt.Sprintf("%s: %s needs either value or other", c.Field, c.Is)}
		}
		return []string{fmt.Sprintf("%s: %s needs a value", c.Field, c.Is)}
	}
	if c.Other != "" {
		other, ok := fields[c.Other]
		switch {
		case !cmp.other:
			return []string{fmt.Sprintf("%s: %s can't be used with other", c.Field, c.Is)}
		case !ok:
			return []string{c.Field + ": other has an unknown field"}
		case !works(c.Other, kind):
			return []string{fmt.Sprintf("%s: this field doesn't work with this kind of media", c.Other)}
		case other.valueType != f.valueType:
			return []string{fmt.Sprintf("%s: can't be compared with %s", c.Field, c.Other)}
		}
		return nil
	}
	if f.valueType == peopleType {
		return []string{fmt.Sprintf("%s: people can't be named, compare it with another field through other or with a group through group", c.Field)}
	}
	if _, ok := c.operand(f.valueType); !ok {
		help := map[valueType]string{
			dateType:   "a date such as 2026-01-31",
			numberType: "a number",
			sizeType:   "a size such as 50 GB",
			textType:   "text",
			boolType:   "true or false",
			listType:   "text or a list of texts",
		}[f.valueType]
		if cmp.operand == "period" {
			help = "a length of time such as 12h, 30d, 8w, 6mo or 1y"
		}
		return []string{fmt.Sprintf("%s: the value of %s must be %s", c.Field, c.Is, help)}
	}
	return nil
}

// operand converts the value to compare with.
func (c *Condition) operand(t valueType) (value, bool) {
	text, isText := c.Value.(string)
	switch {
	case comparisons[c.Is].operand == "period":
		_, ok := ParsePeriod(text)
		return value{}, ok && isText
	case t == dateType:
		if date, ok := c.Value.(time.Time); ok {
			return value{date: date}, true
		}
		date, err := time.ParseInLocation(time.DateOnly, text, time.Local)
		return value{date: date}, err == nil
	case t == numberType:
		switch n := c.Value.(type) {
		case int:
			return value{number: float64(n)}, true
		case float64:
			return value{number: n}, true
		}
		return value{}, false
	case t == sizeType:
		size, ok := parseSize(text)
		return value{number: size}, ok
	case t == textType:
		return value{text: text}, isText && text != ""
	case t == boolType:
		yes, ok := c.Value.(bool)
		return value{yes: yes}, ok
	case t == listType:
		if isText {
			return listValue(addTexts(nil, []string{text})), text != ""
		}
		items, ok := c.Value.([]any)
		if !ok || len(items) == 0 {
			return value{}, false
		}
		var texts []string
		for _, item := range items {
			text, ok := item.(string)
			if !ok || text == "" {
				return value{}, false
			}
			texts = append(texts, text)
		}
		return listValue(addTexts(nil, texts)), true
	}
	return value{}, false
}

// Result is the outcome of a condition. Unknown means that data is missing.
type Result string

// The possible results.
const (
	Yes     Result = "yes"
	No      Result = "no"
	Unknown Result = "unknown"
)

// Trace explains the result of a condition.
type Trace struct {
	Result Result `json:"result"`
	// Group is all, any or not if there are children.
	Group    string  `json:"group,omitempty"`
	Text     string  `json:"text"`
	Actual   string  `json:"actual,omitempty"`
	Children []Trace `json:"children,omitempty"`
}

func (c *Condition) evaluate(v *view, now time.Time) Trace {
	switch {
	case c.Not != nil:
		child := c.Not.evaluate(v, now)
		result := map[Result]Result{Yes: No, No: Yes, Unknown: Unknown}[child.Result]
		return Trace{Result: result, Group: "not", Text: capital(c.describe()), Children: []Trace{child}}
	case c.All != nil:
		return c.evaluateGroup("all", c.All, No, Yes, v, now)
	case c.Any != nil:
		return c.evaluateGroup("any", c.Any, Yes, No, v, now)
	}
	return c.compare(v, now)
}

func (c *Condition) evaluateGroup(name string, list []Condition, decisive, otherwise Result, v *view, now time.Time) Trace {
	trace := Trace{Result: otherwise, Group: name, Text: capital(c.describe())}
	for i := range list {
		child := list[i].evaluate(v, now)
		trace.Children = append(trace.Children, child)
		if child.Result == decisive || (child.Result == Unknown && trace.Result != decisive) {
			trace.Result = child.Result
		}
	}
	return trace
}

// compare returns unknown if it depends on views that may not count.
func (c *Condition) compare(v *view, now time.Time) Trace {
	trace, actual, other := c.measure(v, now)
	if trace.Result == Unknown || (!fields[c.Field].watching && !fields[c.Other].watching) {
		return trace
	}
	guess := func(plays []media.TitlePlay) *view {
		with := *v
		with.plays, with.guessing = slices.Concat(v.plays, plays), true
		return &with
	}
	if c.Field == "last_watched" || c.Other == "last_watched" {
		// Any of them could be the last one that counts.
		for i := range v.guesses {
			if with, _, _ := c.measure(guess(v.guesses[i:i+1]), now); with.Result != trace.Result {
				trace.Result = Unknown
				break
			}
		}
		return trace
	}
	_, mostActual, mostOther := c.measure(guess(v.guesses), now)
	if !c.certain(actual, mostActual, other, mostOther) {
		trace.Result = Unknown
	}
	return trace
}

// certain reports whether the result is the same for every value of both sides
// between the least and the most that they can be. More views never make a list
// or a number smaller.
func (c *Condition) certain(least, most, otherLeast, otherMost value) bool {
	missing := func(of, in value) bool {
		return slices.ContainsFunc(of.list, func(e entry) bool { return !in.has(e) })
	}
	switch c.Is {
	case "empty", "not_empty":
		return least.empty == most.empty
	case "contains_any":
		return slices.ContainsFunc(otherLeast.list, least.has) == slices.ContainsFunc(otherMost.list, most.has)
	case "contains_all":
		always := len(otherLeast.list) > 0 && !missing(otherMost, least)
		never := missing(otherLeast, most) || !slices.ContainsFunc(otherMost.list, most.has)
		return always || never
	}
	if least.empty || otherLeast.empty {
		return true
	}
	switch c.Is {
	case "more_than":
		return least.number > otherMost.number || most.number <= otherLeast.number
	case "less_than":
		return most.number < otherLeast.number || least.number >= otherMost.number
	}
	apart := most.number < otherLeast.number || least.number > otherMost.number
	return apart || (least.number == most.number && otherLeast.number == otherMost.number)
}

func (c *Condition) measure(v *view, now time.Time) (trace Trace, actual, other value) {
	f := fields[c.Field]
	get := func(f field) value {
		if f.watching && v.watchUnsure {
			return unknownValue
		}
		return f.get(v)
	}
	actual = get(f)
	if c.Other != "" {
		other = get(fields[c.Other])
	} else if c.Group != "" {
		other = v.group(c.Group)
	} else if c.Value != nil {
		other, _ = c.operand(f.valueType)
	}
	trace = Trace{Text: c.checkText(), Actual: c.actualText(v, actual, other, now), Result: No}
	switch {
	case actual.unknown || other.unknown:
		trace.Result = Unknown
	case c.holds(f.valueType, actual, other, now):
		trace.Result = Yes
	}
	return trace, actual, other
}

func (c *Condition) holds(t valueType, actual, other value, now time.Time) bool {
	switch c.Is {
	case "empty":
		return actual.empty
	case "not_empty":
		return !actual.empty
	case "contains_any":
		return slices.ContainsFunc(other.list, actual.has)
	case "contains_all":
		return len(other.list) > 0 && !slices.ContainsFunc(other.list, func(e entry) bool { return !actual.has(e) })
	}
	if actual.empty || other.empty {
		return false
	}
	switch c.Is {
	case "older_than", "newer_than":
		text, _ := c.Value.(string)
		period, _ := ParsePeriod(text)
		limit := period.before(now)
		if c.Is == "older_than" {
			return actual.date.Before(limit)
		}
		return actual.date.After(limit)
	case "before":
		return actual.date.Before(other.date)
	case "after":
		return actual.date.After(other.date)
	case "more_than":
		return actual.number > other.number
	case "less_than":
		return actual.number < other.number
	}
	equal := actual.number == other.number
	switch t {
	case textType:
		equal = strings.EqualFold(actual.text, other.text)
	case boolType:
		equal = actual.yes == other.yes
	}
	return equal == (c.Is == "equals")
}

func (v value) has(e entry) bool {
	return e.id != "" && slices.ContainsFunc(v.list, func(own entry) bool { return own.id == e.id })
}

func label(name string) string { return strings.ReplaceAll(name, "_", " ") }

func (v value) describe(t valueType, now time.Time) string {
	switch {
	case v.unknown:
		return "unknown"
	case v.empty && t == dateType:
		return "never"
	case v.empty:
		return "none"
	}
	switch t {
	case dateType:
		return age(v.date, now)
	case numberType:
		return strconv.FormatFloat(v.number, 'f', -1, 64)
	case sizeType:
		return fmt.Sprintf("%.1f GB", v.number/1e9)
	case textType:
		return v.text
	case boolType:
		if v.yes {
			return "yes"
		}
		return "no"
	}
	return names(v.list)
}
