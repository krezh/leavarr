package rules

import (
	"regexp"
	"strconv"
	"time"
)

// Period is a length of time in calendar units.
type Period struct{ years, months, days, hours int }

var periodPattern = regexp.MustCompile(`^(\d{1,4})(h|d|w|mo|y)$`)

// ParsePeriod reads a period such as 12h, 30d, 2w, 6mo or 1y.
func ParsePeriod(text string) (Period, bool) {
	match := periodPattern.FindStringSubmatch(text)
	if match == nil {
		return Period{}, false
	}
	n, _ := strconv.Atoi(match[1])
	switch match[2] {
	case "h":
		return Period{hours: n}, true
	case "d":
		return Period{days: n}, true
	case "w":
		return Period{days: 7 * n}, true
	case "mo":
		return Period{months: n}, true
	default:
		return Period{years: n}, true
	}
}

// String returns the period for people to read, such as "30 days".
func (p Period) String() string { return p.words() }

func (p Period) before(t time.Time) time.Time {
	return t.AddDate(-p.years, -p.months, -p.days).Add(-time.Duration(p.hours) * time.Hour)
}

// After returns the time that is this period after t.
func (p Period) After(t time.Time) time.Time {
	return t.AddDate(p.years, p.months, p.days).Add(time.Duration(p.hours) * time.Hour)
}

var sizePattern = regexp.MustCompile(`^(\d+(?:\.\d+)?) ?(MB|GB|TB)$`)

// ParseSize converts a size such as "50 GB" to bytes.
func ParseSize(text string) (int64, bool) {
	size, ok := parseSize(text)
	return int64(size), ok
}

func parseSize(text string) (float64, bool) {
	match := sizePattern.FindStringSubmatch(text)
	if match == nil {
		return 0, false
	}
	n, _ := strconv.ParseFloat(match[1], 64)
	return n * map[string]float64{"MB": 1e6, "GB": 1e9, "TB": 1e12}[match[2]], true
}
