package server

import (
	"net/http"
	"strings"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
)

type blockServer struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// Movies and Series have the names of the libraries.
	Movies []string `json:"movies"`
	Series []string `json:"series"`
}

type blockManager struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}

// blocks returns what a rule can be made of.
func (s *server) blocks(w http.ResponseWriter, r *http.Request) {
	groups, err := s.Access.Groups(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	names := []string{}
	for _, group := range groups {
		names = append(names, group.Name)
	}
	var movies, series map[string][]string
	if snapshot := s.State().Snapshot; snapshot != nil {
		movies, series = rules.LibrariesOf(snapshot, media.Movie), rules.LibrariesOf(snapshot, media.Series)
	}

	servers, managers := []blockServer{}, []blockManager{}
	has := map[string]bool{}
	for _, name := range s.Connections {
		kind, _, _ := strings.Cut(name, "/")
		has[kind] = true
		switch kind {
		case "plex", "jellyfin":
			servers = append(servers, blockServer{
				Name: name, Label: media.ServiceName(name),
				Movies: append([]string{}, movies[name]...), Series: append([]string{}, series[name]...),
			})
		case "sonarr", "radarr":
			managers = append(managers, blockManager{Name: name, Label: media.ServiceName(name), Kind: kind})
		}
	}
	steps := rules.Steps()
	if !has["seerr"] {
		delete(steps, rules.RemoveFromSeerr)
	}
	if !s.DrawsTimeLeft {
		delete(steps, rules.ShowTimeLeft)
	}
	writeJSON(w, map[string]any{
		"servers": servers, "managers": managers, "groups": names,
		"fields": rules.Fields(), "steps": steps, "torrents": has["qbittorrent"],
	})
}
