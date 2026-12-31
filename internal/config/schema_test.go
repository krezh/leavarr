package config_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v4"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/fake"
	"github.com/krezh/leavarr/internal/rules"
)

const everything = `
sign_in:
  url: https://leavarr.example
  session: 30d
  servers: [plex/main]
  sso:
    name: SSO
    issuer: https://sso.example/leavarr/
    client_id: leavarr
    client_secret: { env: SSO }
    groups_claim: groups
    admin_group: admins
protection: { durations: [30d, 6mo] }
removal: { max_titles: 5, max_size: 500 GB }
time_left_icon: { servers: [plex/main, jellyfin/main], show_before: 30d, position: top_left, text: "Leaves {date}", background: "#b3261e", color: "#ffffff" }
load_every: 2h
notifications:
  leaving_before: 7d
  ending_before: 3d
  leavarr: { send: [leaving, protection_ending, failed] }
  discord: [{ name: admins, webhook: { file: /webhook }, send: [limit_reached] }]
  discord_users: { client_id: "12", client_secret: { env: SECRET }, bot_token: { file: /bot }, send: [leaving, protection_ending, protection_decided] }
  gotify: [{ name: phone, url: "https://gotify.example", token: { env: GOTIFY }, send: [failed] }]
webhooks: [{ name: home-assistant, url: { env: HOME_ASSISTANT }, send: [removed, protected] }]
`

func rule(kind, manager, when string) string {
	text := "rules: [{ name: Test, for: " + kind + ", servers: [plex/main], libraries: { exclude: [Kids] }, manager: " + manager +
		"/main, grace_period: 0d, missing_watch_data: skip, not_in_manager: skip, still_seeding: ignore, steps: [{ add_tag: old }], when: " + when
	if kind == "series" {
		text += ", returning_series: ignore"
	}
	return text + " }]"
}

func TestSchema(t *testing.T) {
	data, err := config.Schema()
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	validate := func(t *testing.T, text string) error {
		t.Helper()
		var content any
		if err := yaml.Load([]byte(text), &content); err != nil {
			t.Fatal(err)
		}
		return resolved.Validate(plain(t, content))
	}

	base := strings.TrimSuffix(fake.Config("http://services", "/key"), fake.Rules)
	movies := func(when string) string { return base + rule("movies", "radarr", when) }
	parts := func(kind, steps, when string) string {
		return base + strings.Replace(rule(kind, "sonarr", when), "[{ add_tag: old }]", steps, 1)
	}
	for name, text := range map[string]string{
		"smallest":      "database: { url: { env: DB } }",
		"sample":        fake.Config("http://services", "/key") + everything,
		"series":        base + rule("series", "sonarr", "{ not: { field: series_status, is: equals, value: ended } }"),
		"seasons":       parts("seasons", "[delete, { add_to_collection: Leaving soon }]", "{ all: [{ field: newer_seasons, is: more_than, value: 0 }, { field: watched_every_episode, is: contains_any, other: requested_by }] }"),
		"episodes":      parts("episodes", "[delete]", "{ all: [{ field: newer_episodes, is: more_than, value: 2 }, { field: downloaded, is: older_than, value: 30d }] }"),
		"date":          movies("{ field: added, is: before, value: 2026-01-31 }"),
		"size":          movies("{ field: size, is: more_than, value: 50 GB }"),
		"other field":   movies("{ field: added, is: before, other: request_date }"),
		"group":         movies("{ field: watched_by, is: contains_all, group: family }"),
		"list":          movies("{ field: genre, is: contains_any, value: [Horror, Drama] }"),
		"text for list": movies("{ field: tags, is: contains_any, value: old }"),
		"nested":        movies("{ any: [{ all: [{ field: monitored, is: equals, value: true }] }, { field: ratio, is: more_than, value: 1.5 }] }"),
	} {
		if _, err := config.Parse([]byte(text)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := validate(t, text); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	valid := movies("{ field: added, is: older_than, value: 1y }")
	replaced := func(old, replacement string) string {
		if !strings.Contains(valid, old) {
			t.Fatalf("%q isn't in the config", old)
		}
		return strings.Replace(valid, old, replacement, 1)
	}
	icon := func(old, replacement string) string {
		text := `
load_every: 2h
removal: { max_titles: 5, max_size: 500 GB }
time_left_icon: { servers: [plex/main], show_before: 30d, position: top_left, text: "Leaves {date}", background: "#b3261e", color: "#ffffff" }`
		if !strings.Contains(text, old) {
			t.Fatalf("%q isn't in the config", old)
		}
		return valid + strings.Replace(text, old, replacement, 1)
	}
	if text := icon("Leaves {date}", "{left}"); validate(t, text) != nil {
		t.Error("the schema doesn't accept an icon")
	}
	for name, text := range map[string]string{
		"icon without removal":    icon("removal: { max_titles: 5, max_size: 500 GB }", ""),
		"icon server":             icon("plex/main", "radarr/main"),
		"icon position":           icon("top_left", "middle"),
		"icon placeholder":        icon("{date}", "{day}"),
		"icon text":               icon("Leaves {date}", ""),
		"icon color":              icon("#b3261e", "red"),
		"icon period":             icon("30d", "0d"),
		"no database":             "load_every: 2h",
		"unknown setting":         valid + "\nload_evry: 2h",
		"secret as text":          "database: { url: hunter2 }",
		"secret from two":         "database: { url: { env: DB, file: /db } }",
		"secret path":             "database: { url: { file: db } }",
		"zero period":             valid + "\nload_every: 0h",
		"removal alone":           valid + "\nremoval: { max_titles: 5, max_size: 500 GB }",
		"no channel":              valid + "\nnotifications: { ending_before: 3d }",
		"notice":                  valid + "\nnotifications: { leavarr: { send: [everything] } }",
		"connection url":          replaced("http://services/plex", "services"),
		"kind":                    replaced("for: movies", "for: shows"),
		"manager of seasons":      replaced("for: movies", "for: seasons"),
		"step for seasons":        parts("seasons", "[remove_from_seerr]", "{ field: newer_seasons, is: more_than, value: 0 }"),
		"tag for seasons":         parts("seasons", "[{ add_tag: old }]", "{ field: newer_seasons, is: more_than, value: 0 }"),
		"waiting tag for seasons": parts("seasons", "[{ tag_while_waiting: leaving }]", "{ field: newer_seasons, is: more_than, value: 0 }"),
		"icon for episodes":       parts("episodes", "[show_time_left]", "{ field: newer_episodes, is: more_than, value: 0 }"),
		"field for seasons":       parts("seasons", "[delete]", "{ field: newer_episodes, is: more_than, value: 0 }"),
		"field for episodes":      parts("episodes", "[delete]", "{ field: watched_every_episode, is: empty }"),
		"newer series":            base + rule("series", "sonarr", "{ field: newer_seasons, is: more_than, value: 0 }"),
		"returning seasons":       strings.Replace(parts("seasons", "[delete]", "{ field: newer_seasons, is: more_than, value: 0 }"), "steps:", "returning_series: ignore, steps:", 1),
		"torrent of seasons":      strings.Replace(parts("seasons", "[delete]", "{ field: newer_seasons, is: more_than, value: 0 }"), "still_seeding: ignore", "still_seeding: remove_torrent", 1),
		"manager":                 replaced("manager: radarr/main", "manager: sonarr/main"),
		"no returning_series":     replaced("for: movies", "for: series"),
		"returning movie":         replaced("grace_period: 0d", "grace_period: 0d, returning_series: wait"),
		"missing setting":         replaced("still_seeding: ignore, ", ""),
		"empty libraries":         replaced("{ exclude: [Kids] }", "{}"),
		"step":                    replaced("{ add_tag: old }", "unmonitor"),
		"step without value":      replaced("{ add_tag: old }", "add_tag"),
		"tag":                     replaced("add_tag: old", "add_tag: Too Old"),
		"field":                   movies("{ field: nope, is: empty }"),
		"field of series":         movies("{ field: episodes_watched, is: equals, value: 1 }"),
		"no comparison":           movies("{ field: added }"),
		"lone value":              movies("{ value: 1 }"),
		"two kinds":               movies("{ any: [{ field: added, is: empty }], field: added, is: empty }"),
		"empty list":              movies("{ all: [] }"),
		"nested mistake":          movies("{ any: [{ not: { field: nope, is: empty } }] }"),
		"comparison":              movies("{ field: monitored, is: older_than, value: 1d }"),
		"useless value":           movies("{ field: added, is: empty, value: 1d }"),
		"period":                  movies("{ field: added, is: older_than, value: 30 }"),
		"value type":              movies("{ field: size, is: more_than, value: 50 }"),
		"person":                  movies("{ field: watched_by, is: contains_any, value: hunter2 }"),
		"group of text":           movies("{ field: genre, is: contains_any, group: family }"),
		"two operands":            movies("{ field: watched_by, is: contains_any, other: requested_by, group: family }"),
		"other type":              movies("{ field: added, is: before, other: genre }"),
	} {
		if _, err := config.Parse([]byte(text)); err == nil {
			t.Errorf("%s: the config is valid", name)
		}
		if err := validate(t, text); err == nil {
			t.Errorf("%s: the schema accepts it", name)
		}
	}
}

// plain turns YAML content into what an editor sees.
func plain(t *testing.T, content any) any {
	t.Helper()
	switch content := content.(type) {
	case time.Time:
		return content.Format(time.DateOnly)
	case map[string]any:
		for key, value := range content {
			content[key] = plain(t, value)
		}
	case map[any]any:
		result := map[string]any{}
		for key, value := range content {
			result[key.(string)] = plain(t, value)
		}
		return result
	case []any:
		for i, value := range content {
			content[i] = plain(t, value)
		}
	}
	return content
}

// TestSchemaSettings compares the settings in the schema with those that are
// read.
func TestSchemaSettings(t *testing.T) {
	data, err := config.Schema()
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	at := func(path string) map[string]any {
		part := schema
		for _, key := range strings.Split(path, ".") {
			if key != "" {
				part, _ = part[key].(map[string]any)
			}
		}
		return part
	}
	for path, value := range map[string]any{
		"":                          config.Config{},
		"properties.database":       config.Database{},
		"properties.sign_in":        config.SignIn{},
		"properties.protection":     config.Protection{},
		"properties.removal":        config.Removal{},
		"properties.time_left_icon": config.TimeLeftIcon{},
		"properties.notifications":  config.Notifications{},
		"properties.connections":    config.Connections{},
		"properties.webhooks.items": config.Webhook{},

		"properties.sign_in.properties.sso":                 config.SSO{},
		"properties.notifications.properties.leavarr":       config.Inbox{},
		"properties.notifications.properties.discord.items": config.Discord{},
		"properties.notifications.properties.discord_users": config.DiscordUsers{},
		"properties.notifications.properties.gotify.items":  config.Gotify{},
		"properties.connections.properties.plex.items":      config.Connection{},

		"definitions.rule":                      rules.Rule{},
		"definitions.rule.properties.libraries": rules.Libraries{},
		"definitions.movie_condition":           rules.Condition{},
		"definitions.series_condition":          rules.Condition{},
	} {
		var want, got []string
		for field := range reflect.TypeOf(value).Fields() {
			if name, _, _ := strings.Cut(field.Tag.Get("yaml"), ","); name != "-" {
				want = append(want, name)
			}
		}
		settings, _ := at(path)["properties"].(map[string]any)
		for name := range settings {
			got = append(got, name)
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%q has %v, want %v", path, got, want)
		}
	}
}

func TestSchemaFile(t *testing.T) {
	want, err := config.Schema()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile("../../config.schema.json"); err != nil || string(got) != string(want) {
		t.Errorf("config.schema.json is out of date, run: go run ./cmd/leavarr schema > config.schema.json (%v)", err)
	}
}
