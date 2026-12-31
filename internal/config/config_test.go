package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/krezh/leavarr/internal/rules"
)

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "leavarr.yaml")
	data := `
database: { url: { env: DATABASE_URL } }
connections:
  plex:
    - name: main
      url: http://plex:32400
      api_key: { file: /secrets/plex }
  sonarr:
    - name: main
      url: http://sonarr:8989
      api_key: { env: SONARR_API_KEY }
    - name: 4k
      url: https://example.com/sonarr-4k
      api_key: { file: /secrets/sonarr-4k }
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := &Config{Database: Database{URL: SecretRef{Env: "DATABASE_URL"}}, Connections: Connections{
		Plex: []Connection{{"main", "http://plex:32400", SecretRef{File: "/secrets/plex"}}},
		Sonarr: []Connection{
			{"main", "http://sonarr:8989", SecretRef{Env: "SONARR_API_KEY"}},
			{"4k", "https://example.com/sonarr-4k", SecretRef{File: "/secrets/sonarr-4k"}},
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want os.ErrNotExist", err)
	}
}

const database = "database: { url: { env: DATABASE_URL } }\n"

func TestParseWithoutConnections(t *testing.T) {
	cfg, err := Parse([]byte(database))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, &Config{Database: Database{URL: SecretRef{Env: "DATABASE_URL"}}}) {
		t.Errorf("got %+v, want an empty config", cfg)
	}
}

func connection(url, apiKey string) string {
	return "connections:\n  radarr:\n    - name: main\n      url: " + url + "\n      api_key: " + apiKey + "\n" + database
}

// Every value that could be a misplaced secret contains "hunter2".
func TestParseProblems(t *testing.T) {
	const (
		okURL    = "http://radarr:7878"
		okKey    = "{ env: KEY }"
		badURL   = `radarr "main": url must look like http://host:port`
		wantRef  = "line 5: a secret must say where the secret is, as { file: /path } or { env: NAME }"
		badType  = "the value has the wrong type"
		onlyRoot = "connections:\n"
	)
	tests := []struct {
		name, data string
		want       []string
	}{
		{"empty", "", []string{"the file is empty"}},
		{"only comments", "# hunter2\n", []string{"the file is empty"}},
		{"invalid YAML", "connections: [hunter2\n", []string{"line 2: not valid YAML"}},
		{"unknown anchor", "connections: *hunter2\n", []string{"line 1: not valid YAML"}},
		{"two documents", "connections: {}\n---\nconnections: {}\n", []string{"the file must contain a single YAML document"}},
		{"duplicate setting", "connections: {}\nconnections: {}\n", []string{"line 2: the same setting is written twice"}},
		{"no database", "connections: {}\n", []string{"database: url is missing"}},
		{"database url as text", "database: { url: hunter2 }\n", []string{strings.Replace(wantRef, "line 5", "line 1", 1) + ", not the secret itself"}},
		{"no durations", "database: { url: { env: DB } }\nprotection: {}\n", []string{"protection: durations is missing"}},
		{"bad duration", "database: { url: { env: DB } }\nprotection: { durations: [30d, 0d] }\n", []string{"protection: durations may only have lengths of time such as 30d, 8w, 6mo or 1y"}},
		{"same duration", "database: { url: { env: DB } }\nprotection: { durations: [30d, 30d] }\n", []string{"protection: durations has the same length twice"}},
		{"bad load_every", "database: { url: { env: DB } }\nload_every: 30m\n", []string{"load_every must be a length of time such as 2h or 1d"}},
		{"load_every without a pause", "database: { url: { env: DB } }\nload_every: 0h\n", []string{"load_every must be a length of time such as 2h or 1d"}},
		{"no limit", "database: { url: { env: DB } }\nremoval: {}\n", []string{
			"removal: max_titles must be how many titles one run may remove, such as 10",
			"removal: max_size must be how much one run may remove, such as 500 GB",
			"removal needs load_every, since titles are only removed after loading",
		}},
		{"bad limit", "database: { url: { env: DB } }\nload_every: 2h\nremoval: { max_titles: -1, max_size: 0 GB }\n", []string{
			"removal: max_titles must be how many titles one run may remove, such as 10",
			"removal: max_size must be how much one run may remove, such as 500 GB",
		}},
		{"no channels", "database: { url: { env: DB } }\nnotifications: {}\n", []string{"notifications: leavarr, discord, discord_users and gotify are all missing"}},
		{"bad discord_users", "database: { url: { env: DB } }\nnotifications: { discord_users: { client_id: hunter2, send: [failed] } }\n", []string{
			"notifications: discord_users: client_id must be the number of the application",
			"notifications: discord_users: client_secret is missing",
			"notifications: discord_users: bot_token is missing",
			"notifications: discord_users: send may only have: leaving, protection_ending, protection_decided",
			"notifications: discord_users needs leavarr and sign_in, since people connect Discord in the notifications there",
		}},
		{"bad inbox", "database: { url: { env: DB } }\nnotifications: { leavarr: {} }\n", []string{"notifications: leavarr: send is missing"}},
		{"bad notifications", "database: { url: { env: DB } }\nnotifications: { leaving_before: 0d, discord: [{ name: a, send: [hunter2] }, { name: a, send: [leaving, protection_ending], webhook: { env: W } }], gotify: [{ url: hunter2 }] }\n", []string{
			`notifications: discord "a": send may only have: leaving, protection_ending, protection_decided, protection_requested, limit_reached, failed`,
			`notifications: discord "a": webhook is missing`,
			`notifications: discord "a": name is used more than once`,
			"notifications: gotify number 1: name is missing",
			"notifications: gotify number 1: send is missing",
			"notifications: gotify number 1: url must look like http://host:port",
			"notifications: gotify number 1: token is missing",
			"notifications: leaving_before must be how long before leaving is sent, such as 7d",
			"notifications: ending_before must be how long before protection_ending is sent, such as 7d",
			"notifications: leaving and limit_reached need removal, since nothing leaves without it",
		}},
		{"bad webhooks", "database: { url: { env: DB } }\nwebhooks: [{ name: a, url: { env: A }, send: [removed] }, { name: a, send: [hunter2] }, {}]\n", []string{
			`webhooks: "a": removed needs removal, since nothing is removed without it`,
			`webhooks: "a": name is used more than once`,
			`webhooks: "a": url is missing`,
			`webhooks: "a": send may only have: removed, protected`,
			"webhooks: number 3: name is missing",
			"webhooks: number 3: url is missing",
			"webhooks: number 3: send is missing",
		}},
		{"unknown setting and a mistake", "databse: {}\n", []string{`line 1: unknown setting "databse"`, "database: url is missing"}},
		{"wrong type", onlyRoot + "  plex: hunter2\n", []string{"line 2: " + badType}},
		{"list item of wrong type", onlyRoot + "  plex:\n    - hunter2\n", []string{"line 3: " + badType}},

		{"key as text", connection(okURL, "hunter2"), []string{wantRef + ", not the secret itself"}},
		{"key as number", connection(okURL, "12345"), []string{wantRef + ", not the secret itself"}},
		{"key as list", connection(okURL, "[hunter2]"), []string{wantRef + ", not the secret itself"}},
		{"key under another name", connection(okURL, "{ value: hunter2 }"), []string{wantRef}},
		{"key from two places", connection(okURL, "{ file: /hunter2, env: hunter2 }"), []string{wantRef + ", with only one of them"}},
		{"key without a place", connection(okURL, "{ env: }"), []string{wantRef}},
		{"key in the file setting", connection(okURL, "{ file: hunter2 }"), []string{"line 5: the file of a secret must be an absolute path"}},
		{"key left empty", connection(okURL, ""), []string{`radarr "main": api_key is missing`}},

		{"url left empty", connection("", okKey), []string{`radarr "main": url is missing`}},
		{"url without scheme", connection("hunter2:7878", okKey), []string{badURL}},
		{"url with other scheme", connection("ftp://hunter2", okKey), []string{badURL}},
		{"url without host", connection("http://:7878", okKey), []string{badURL}},
		{"url that can't be parsed", connection("'http://hunter2:%zz'", okKey), []string{badURL}},
		{"url with password", connection("http://me:hunter2@radarr", okKey), []string{`radarr "main": url must not contain a username or password`}},
		{"url with key", connection("http://radarr?apikey=hunter2", okKey), []string{`radarr "main": url must not contain ? or #`}},

		{"all problems at once", `
connections:
  sonarr:
    - name: main
      url: http://a
      api_key: { env: A }
    - name: Main
      url: http://b
      api_key: { env: B }
    - url: http://c
  radarr:
    - name: main
      url: http://d
      api_key: { env: D }
    - name: 4k
`, []string{
			"database: url is missing",
			`sonarr "Main": name is used more than once`,
			"sonarr number 3: name is missing",
			"sonarr number 3: api_key is missing",
			`radarr "4k": url is missing`,
			`radarr "4k": api_key is missing`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.data))
			var invalid *Error
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want *Error", err)
			}
			if !slices.Equal(invalid.Problems, tt.want) {
				t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(invalid.Problems, "\n"), strings.Join(tt.want, "\n"))
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("error contains a value from the file: %v", err)
			}
		})
	}
}

func TestUnknownSettings(t *testing.T) {
	const text = `database: { url: { env: DB } }
conections: {}
connections:
  qbittorrent: [{ name: hunter2 }]
  plex: [{ name: main, url: "http://plex", api_key: { env: A } }]
  radarr: [{ name: main, url: "http://radarr", api_key: { env: B }, colour: red }]
rules:
  - name: One
    for: movies
    servers: [plex/main]
    libraries: { include: ["*"] }
    manager: radarr/main
    grace_period: 60d
    missing_watch_data: skip
    not_in_manager: skip
    still_seeding: ignore
    steps: [delete]
    when: { field: added, is: older_than, value: 1y }
`
	cfg, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`line 2: unknown setting "conections"`, `line 4: unknown setting "qbittorrent"`,
		`line 6: unknown setting "colour"`, `line 16: unknown setting "still_seeding"`,
	}
	if !slices.Equal(cfg.Ignored, want) {
		t.Errorf("ignored = %q, want %q", cfg.Ignored, want)
	}
	if len(cfg.Rules) != 1 || cfg.Rules[0].When.Value != "1y" || !slices.Equal(cfg.Connections.Names(), []string{"plex/main", "radarr/main"}) {
		t.Errorf("config = %+v", cfg)
	}

	// What a rule covers must be exactly what the file says.
	for setting, replace := range map[string][2]string{
		"exlude": {`include: ["*"]`, `include: ["*"], exlude: [Kids]`},
		"never":  {"when: { field: added, is: older_than, value: 1y }", "when: { all: [{ field: added, is: older_than, value: 1y }], never: { field: monitored, is: equals, value: true } }"},
	} {
		_, err := Parse([]byte(strings.Replace(text, replace[0], replace[1], 1)))
		if err == nil || !strings.Contains(err.Error(), "unknown setting \""+setting+"\"") {
			t.Errorf("%s: %v", setting, err)
		}
	}
}

func TestParseRule(t *testing.T) {
	const rule = `name: One
for: movies
servers: [plex/main]
libraries: { include: ["*"] }
manager: radarr/main
grace_period: 60d
missing_watch_data: skip
not_in_manager: skip
steps: [delete]
when: { field: added, is: older_than, value: 1y }
`
	connections := []string{"plex/main", "radarr/main"}
	got, err := ParseRule([]byte(rule), nil, connections)
	if err != nil || got.Name != "One" || got.When.Value != "1y" {
		t.Fatalf("rule = %+v, %v", got, err)
	}
	if _, err := ParseRule([]byte(rule), []rules.Rule{*got}, connections); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Errorf("same name twice: %v", err)
	}
}
