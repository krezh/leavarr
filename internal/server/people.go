package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/services"
)

const maxLinkSize = 4 << 10

type person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Parts has the accounts that belong together without a link made by hand.
	Parts []accounts `json:"parts"`
	// Groups and Permissions are what was given to this person. The groups can
	// have more permissions.
	Groups      []string `json:"groups"`
	Permissions []string `json:"permissions"`
	// Removed is when the last of their accounts was removed.
	Removed time.Time `json:"removed,omitzero"`
}

type group struct {
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

type accounts struct {
	// Key is one of the accounts.
	Key      string    `json:"key"`
	Accounts []account `json:"accounts"`
}

type account struct {
	Service string    `json:"service"`
	Name    string    `json:"name,omitempty"`
	Removed time.Time `json:"removed,omitzero"`
}

func (s *server) people(w http.ResponseWriter, r *http.Request) {
	known, err := s.People.People(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	stored, err := s.Access.Groups(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	own, err := s.Access.Permissions(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	groups := []group{}
	for _, g := range stored {
		groups = append(groups, group{g.Name, append([]string{}, g.Permissions...)})
	}
	list := []person{}
	for _, k := range known {
		entry := person{ID: k.ID, Name: k.Name, Groups: []string{}, Permissions: []string{}, Removed: k.Removed}
		keys := keysOf(k)
		for _, g := range stored {
			if inGroup(keys, g) {
				entry.Groups = append(entry.Groups, g.Name)
			}
		}
		for _, permission := range permissions {
			if hasPermission(keys, own, permission) {
				entry.Permissions = append(entry.Permissions, permission)
			}
		}
		for _, part := range k.Parts {
			group := accounts{Key: part[0].Key}
			for _, a := range part {
				group.Accounts = append(group.Accounts, account{s.serviceOf(a.Key), a.Name, a.Removed})
			}
			entry.Parts = append(entry.Parts, group)
		}
		if s.Discord != nil {
			user, err := s.discordOf(r.Context(), keys)
			if err != nil {
				internalError(w, err)
				return
			}
			if user != nil {
				key := discordKey + user.ID
				entry.Parts = append(entry.Parts, accounts{key, []account{{Service: s.serviceOf(key), Name: user.Name}}})
			}
		}
		list = append(list, entry)
	}
	writeJSON(w, map[string]any{"people": list, "groups": groups})
}

func keysOf(person media.KnownPerson) []string {
	var keys []string
	for _, part := range person.Parts {
		for _, account := range part {
			keys = append(keys, account.Key)
		}
	}
	return keys
}

// serviceOf returns the name of the service that an account belongs to.
func (s *server) serviceOf(key string) string {
	service, _, _ := strings.Cut(key, ":")
	if service != "sso" {
		return media.ServiceName(service)
	}
	if s.SignIn != nil {
		if name := s.SignIn.Methods().SSO; name != "" {
			return name
		}
	}
	return "SSO"
}

func (s *server) link(w http.ResponseWriter, r *http.Request) {
	var body struct{ A, B string }
	if readJSON(w, r, &body) {
		changed(w, s.People.Link(r.Context(), body.A, body.B))
	}
}

func (s *server) separate(w http.ResponseWriter, r *http.Request) {
	var body struct{ Key string }
	if !readJSON(w, r, &body) {
		return
	}
	if id, ok := strings.CutPrefix(body.Key, discordKey); ok && s.Discord != nil {
		changed(w, s.Discord.DisconnectDiscord(r.Context(), id))
		return
	}
	changed(w, s.People.Separate(r.Context(), body.Key))
}

func readJSON(w http.ResponseWriter, r *http.Request, body any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLinkSize)).Decode(body); err != nil {
		badRequest(w)
		return false
	}
	return true
}

func changed(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrNoAccount):
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	case err != nil:
		internalError(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
