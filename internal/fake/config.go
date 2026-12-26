package fake

import "strings"

// Config returns a config file that connects to the services at base and has
// rules for movies and series. The key is read from keyFile.
func Config(base, keyFile string) string {
	var b strings.Builder
	b.WriteString("database:\n  url: { env: LEAVARR_TEST_DATABASE_URL }\nconnections:\n")
	for _, kind := range []string{"plex", "jellyfin", "sonarr", "radarr", "tracearr", "seerr", "qbittorrent"} {
		b.WriteString("  " + kind + ":\n    - name: main\n      url: " + base + "/" + kind + "\n      api_key: { file: " + keyFile + " }\n")
	}
	return b.String() + Rules
}

// Rules is the rules section of Config.
const Rules = `rules:
  - name: Movies
    for: movies
    servers: [plex/main, jellyfin/main]
    libraries: { include: [Movies, /^film/] }
    manager: radarr/main
    grace_period: 60d
    missing_watch_data: skip
    not_in_manager: skip
    still_seeding: wait
    steps: [delete]
    when:
      any:
        - all:
            - { field: requested, is: equals, value: true }
            - { field: watched_by, is: contains_any, other: requested_by }
            - { field: downloaded, is: older_than, value: 30d }
        - all:
            - { field: requested, is: equals, value: true }
            - { field: downloaded, is: older_than, value: 60d }
            - { field: last_watched, is: empty }
        - { field: last_watched, is: older_than, value: 1y }
        - all:
            - { field: last_watched, is: empty }
            - { field: added, is: older_than, value: 1y }
  - name: Series
    for: series
    servers: [plex/main, jellyfin/main]
    libraries: { include: ["*"] }
    manager: sonarr/main
    grace_period: 60d
    missing_watch_data: skip
    not_in_manager: skip
    still_seeding: wait
    returning_series: wait
    steps: [delete]
    when:
      any:
        - all:
            - { field: requested, is: equals, value: true }
            - { field: last_watched, is: older_than, value: 60d }
        - all:
            - { field: requested, is: equals, value: true }
            - { field: episodes_watched, is: equals, value: 0 }
            - { field: last_episode_added, is: older_than, value: 60d }
        - all:
            - { field: requested, is: equals, value: true }
            - { field: watched_every_episode, is: contains_any, other: requested_by }
        - { field: last_watched, is: older_than, value: 1y }
        - all:
            - { field: last_watched, is: empty }
            - { field: added, is: older_than, value: 2y }
`
