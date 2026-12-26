package media

import (
	"fmt"
	"strings"
)

// MarshalText lets episodes be the keys of a JSON object.
func (e EpisodeKey) MarshalText() ([]byte, error) {
	return fmt.Appendf(nil, "%d/%d", e.Season, e.Episode), nil
}

// UnmarshalText reads what MarshalText wrote.
func (e *EpisodeKey) UnmarshalText(text []byte) error {
	_, err := fmt.Sscanf(string(text), "%d/%d", &e.Season, &e.Episode)
	return err
}

var serviceNames = map[string]string{
	"plex": "Plex", "jellyfin": "Jellyfin", "sonarr": "Sonarr", "radarr": "Radarr",
	"tracearr": "Tracearr", "seerr": "Seerr", "qbittorrent": "qBittorrent",
	"discord": "Discord",
}

// ServiceName returns the name of a connection for people to read, such as
// "Radarr" for "radarr/main" and "Radarr (4k)" for "radarr/4k".
func ServiceName(connection string) string {
	kind, name, _ := strings.Cut(connection, "/")
	if name == "main" || name == "" {
		return serviceNames[kind]
	}
	return fmt.Sprintf("%s (%s)", serviceNames[kind], name)
}
