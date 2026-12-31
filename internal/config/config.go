// Package config loads and validates Leavarr's config file.
package config

import (
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/krezh/leavarr/internal/rules"
)

const emptyFile = "the file is empty"

// Config is the content of the config file.
type Config struct {
	Database   Database    `yaml:"database"`
	SignIn     *SignIn     `yaml:"sign_in"`
	Protection *Protection `yaml:"protection"`
	// Removal is nil if Leavarr may not remove anything.
	Removal *Removal `yaml:"removal"`
	// TimeLeftIcon is nil if nothing is drawn on posters.
	TimeLeftIcon *TimeLeftIcon `yaml:"time_left_icon"`
	// Notifications is nil if nothing is sent.
	Notifications *Notifications `yaml:"notifications"`
	Webhooks      []Webhook      `yaml:"webhooks"`
	// LoadEvery is how often the connections load again, such as "2h". Without
	// it, they only load at the start and when an admin asks for it.
	LoadEvery   string       `yaml:"load_every"`
	Connections Connections  `yaml:"connections"`
	Rules       []rules.Rule `yaml:"rules"`
	// Ignored describes the settings in the file that Leavarr doesn't know.
	Ignored []string `yaml:"-"`
}

// Database is the PostgreSQL database that keeps all data.
type Database struct {
	// URL contains the password, so it is a secret.
	URL SecretRef `yaml:"url"`
}

// Protection says how people can protect titles from removal.
type Protection struct {
	// Durations has the lengths of time to choose from, besides forever.
	Durations []string `yaml:"durations"`
}

func (p *Protection) validate() []string {
	if len(p.Durations) == 0 {
		return []string{"protection: durations is missing"}
	}
	for i, text := range p.Durations {
		if period, ok := rules.ParsePeriod(text); !ok || period == (rules.Period{}) {
			return []string{"protection: durations may only have lengths of time such as 30d, 8w, 6mo or 1y"}
		}
		if slices.Contains(p.Durations[:i], text) {
			return []string{"protection: durations has the same length twice"}
		}
	}
	return nil
}

// Removal lets Leavarr remove titles.
type Removal struct {
	// MaxTitles and MaxSize are the most that one run may remove without an
	// admin.
	MaxTitles int    `yaml:"max_titles"`
	MaxSize   string `yaml:"max_size"`
}

func (r *Removal) validate(loadEvery string) []string {
	var problems []string
	if r.MaxTitles < 1 {
		problems = append(problems, "removal: max_titles must be how many titles one run may remove, such as 10")
	}
	if size, ok := rules.ParseSize(r.MaxSize); !ok || size <= 0 {
		problems = append(problems, "removal: max_size must be how much one run may remove, such as 500 GB")
	}
	if loadEvery == "" {
		problems = append(problems, "removal needs load_every, since titles are only removed after loading")
	}
	return problems
}

// Connections lists the services Leavarr talks to, by kind.
type Connections struct {
	Plex     []Connection `yaml:"plex"`
	Jellyfin []Connection `yaml:"jellyfin"`
	Sonarr   []Connection `yaml:"sonarr"`
	Radarr   []Connection `yaml:"radarr"`
	Tracearr []Connection `yaml:"tracearr"`
	Seerr    []Connection `yaml:"seerr"`
}

// Connection is one service. Its name is unique within its kind.
type Connection struct {
	Name   string    `yaml:"name"`
	URL    string    `yaml:"url"`
	APIKey SecretRef `yaml:"api_key"`
}

// NamedConnection is a connection with its kind.
type NamedConnection struct {
	Kind string
	Connection
}

// FullName returns the name used in rules, such as "plex/main".
func (c NamedConnection) FullName() string { return c.Kind + "/" + c.Name }

// All returns every connection.
func (c *Connections) All() []NamedConnection {
	var all []NamedConnection
	for _, kind := range []struct {
		name string
		list []Connection
	}{
		{"plex", c.Plex},
		{"jellyfin", c.Jellyfin},
		{"sonarr", c.Sonarr},
		{"radarr", c.Radarr},
		{"tracearr", c.Tracearr},
		{"seerr", c.Seerr},
	} {
		for _, connection := range kind.list {
			all = append(all, NamedConnection{kind.name, connection})
		}
	}
	return all
}

// Names returns the full names of every connection.
func (c *Connections) Names() []string {
	var names []string
	for _, connection := range c.All() {
		names = append(names, connection.FullName())
	}
	return names
}

// Error lists every problem found in a config file. It never contains values
// from the file other than names, since any value can be a misplaced secret.
type Error struct {
	Problems []string
}

func (e *Error) Error() string {
	return "invalid config: " + strings.Join(e.Problems, "; ")
}

// Load reads and validates the config file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return Parse(data)
}

// Parse validates the content of a config file. It returns an *Error if the
// content is invalid.
func Parse(data []byte) (*Config, error) {
	cfg, ignored, err := load[Config](data)
	if err != nil {
		return nil, err
	}
	cfg.Ignored = ignored
	var problems []string
	if cfg.Database.URL == (SecretRef{}) {
		problems = append(problems, "database: url is missing")
	}
	if cfg.SignIn != nil {
		problems = append(problems, cfg.SignIn.validate(cfg.Connections.Names())...)
	}
	if cfg.Protection != nil {
		problems = append(problems, cfg.Protection.validate()...)
	}
	if cfg.Removal != nil {
		problems = append(problems, cfg.Removal.validate(cfg.LoadEvery)...)
	}
	if cfg.TimeLeftIcon != nil {
		problems = append(problems, cfg.TimeLeftIcon.validate(cfg.Connections.Names(), cfg.Removal != nil)...)
	} else if slices.ContainsFunc(cfg.Rules, func(r rules.Rule) bool { return r.ShowsTimeLeft() }) {
		problems = append(problems, "time_left_icon is missing, and the step show_time_left needs it")
	}
	if cfg.Notifications != nil {
		problems = append(problems, cfg.Notifications.validate(cfg.Removal != nil, cfg.SignIn != nil)...)
	}
	problems = append(problems, validateWebhooks(cfg.Webhooks, cfg.Removal != nil)...)
	if period, ok := rules.ParsePeriod(cfg.LoadEvery); cfg.LoadEvery != "" && (!ok || period == (rules.Period{})) {
		problems = append(problems, "load_every must be a length of time such as 2h or 1d")
	}
	problems = append(problems, cfg.Connections.validate()...)
	problems = append(problems, rules.Validate(cfg.Rules, cfg.Connections.Names())...)
	if len(problems) > 0 {
		return nil, &Error{Problems: append(ignored, problems...)}
	}
	return cfg, nil
}

// ParseRule validates a single rule that is used together with the others.
// Connections has the full names of the configured connections.
func ParseRule(data []byte, others []rules.Rule, connections []string) (*rules.Rule, error) {
	rule, ignored, err := load[rules.Rule](data)
	if err != nil {
		return nil, err
	}
	problems := append(ignored, rules.Validate(append(others[:len(others):len(others)], *rule), connections)...)
	if len(problems) > 0 {
		return nil, &Error{Problems: problems}
	}
	return rule, nil
}

// load also returns the unknown settings that it ignored.
func load[T any](data []byte) (content *T, ignored []string, err error) {
	content = new(T)
	if err := yaml.Load(data, content, yaml.WithKnownFields()); err != nil {
		problems, harmless := loadProblems(err)
		if !harmless {
			return nil, nil, &Error{Problems: problems}
		}
		ignored, content = problems, new(T)
		if err := yaml.Load(data, content); err != nil {
			problems, _ := loadProblems(err)
			return nil, nil, &Error{Problems: problems}
		}
	}
	return content, ignored, nil
}

func (c *Connections) validate() []string {
	var problems []string
	seen := map[string]bool{}
	number := map[string]int{}
	for _, connection := range c.All() {
		// Tracearr's servers are matched by name without looking at the case.
		name := strings.ToLower(connection.FullName())
		number[connection.Kind]++
		label := fmt.Sprintf("%s %q", connection.Kind, connection.Name)
		switch {
		case connection.Name == "":
			label = fmt.Sprintf("%s number %d", connection.Kind, number[connection.Kind])
			problems = append(problems, label+": name is missing")
		case seen[name]:
			problems = append(problems, label+": name is used more than once")
		}
		seen[name] = true

		if problem := checkURL(connection.URL); problem != "" {
			problems = append(problems, label+": "+problem)
		}
		if connection.APIKey == (SecretRef{}) {
			problems = append(problems, label+": api_key is missing")
		}
	}
	return problems
}

func checkURL(raw string) string {
	if raw == "" {
		return "url is missing"
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "":
		return "url must look like http://host:port"
	case u.User != nil:
		return "url must not contain a username or password"
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return "url must not contain ? or #"
	}
	return ""
}
