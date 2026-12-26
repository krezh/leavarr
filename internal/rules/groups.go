package rules

import (
	"fmt"
	"slices"

	"github.com/krezh/leavarr/internal/media"
)

// groups returns the names of the groups in the condition.
func (c *Condition) groups() []string {
	var names []string
	if c.Group != "" {
		names = append(names, c.Group)
	}
	for _, child := range c.children() {
		names = append(names, child.groups()...)
	}
	return names
}

// Problems says why a rule does nothing. The groups aren't in the config, so
// this can't be found out when it is read.
func (r *Rule) Problems(snapshot *media.Snapshot) []string {
	var problems []string
	names := r.When.groups()
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			continue
		}
		if members, ok := snapshot.Groups[name]; !ok {
			problems = append(problems, fmt.Sprintf("there is no group %q", name))
		} else if len(members) == 0 {
			problems = append(problems, fmt.Sprintf("the group %q is empty", name))
		}
	}
	return problems
}

func (v *view) group(name string) value {
	var list []entry
	for _, person := range v.groups[name] {
		list = addPerson(list, person)
	}
	if len(list) == 0 {
		return unknownValue
	}
	return listValue(list)
}
