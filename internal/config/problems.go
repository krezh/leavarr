package config

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/krezh/leavarr/internal/rules"
)

// safeError is a message that contains no values from the config file.
type safeError string

func (e safeError) Error() string { return string(e) }

var unknownField = regexp.MustCompile(`^field (.+) not found in type (\S+)$`)

// strictTypes decide what a rule covers. Without a misspelled setting in them, a
// rule could remove more than it should.
var strictTypes = []string{
	reflect.TypeFor[rules.Libraries]().String(),
	reflect.TypeFor[rules.Condition]().String(),
}

// loadProblems describes YAML errors without the values the library quotes.
// Harmless is true if they are only unknown settings that can be ignored.
func loadProblems(err error) (problems []string, harmless bool) {
	if list, ok := errors.AsType[*yaml.LoadErrors](err); ok {
		harmless = true
		for _, e := range list.Errors {
			problems = append(problems, atLine(e.Mark.Line, describe(e)))
			match := unknownField.FindStringSubmatch(e.Message)
			harmless = harmless && match != nil && !slices.Contains(strictTypes, match[2])
		}
		return problems, harmless
	}
	if single, ok := errors.AsType[*yaml.LoadError](err); ok {
		return []string{atLine(single.Mark.Line, "not valid YAML")}, false
	}
	return []string{"not valid YAML"}, false
}

func describe(e *yaml.LoadError) string {
	if safe, ok := errors.AsType[safeError](e); ok {
		return safe.Error()
	}
	if match := unknownField.FindStringSubmatch(e.Message); match != nil {
		return fmt.Sprintf("unknown setting %q", match[1])
	}
	switch {
	case strings.HasPrefix(e.Message, "mapping key "):
		return "the same setting is written twice"
	case strings.Contains(e.Message, "no documents in stream"):
		return emptyFile
	case strings.Contains(e.Message, "expected single document"):
		return "the file must contain a single YAML document"
	}
	return "the value has the wrong type"
}

func atLine(line int, message string) string {
	if line == 0 {
		return message
	}
	return fmt.Sprintf("line %d: %s", line, message)
}
