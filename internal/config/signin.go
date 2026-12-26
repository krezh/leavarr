package config

import (
	"net/url"
	"slices"
	"strings"

	"github.com/krezh/leavarr/internal/rules"
)

// SignIn says who can open Leavarr.
type SignIn struct {
	// URL is where people open Leavarr.
	URL     string `yaml:"url"`
	Session string `yaml:"session"`
	// Servers has the media servers whose users can sign in.
	Servers []string `yaml:"servers"`
	SSO     SSO      `yaml:"sso"`
}

// SSO is the OpenID Connect provider that admins sign in with.
type SSO struct {
	Name         string    `yaml:"name"`
	Issuer       string    `yaml:"issuer"`
	ClientID     string    `yaml:"client_id"`
	ClientSecret SecretRef `yaml:"client_secret"`
	GroupsClaim  string    `yaml:"groups_claim"`
	AdminGroup   string    `yaml:"admin_group"`
}

func (s *SignIn) validate(connections []string) []string {
	var problems []string
	add := func(problem string) { problems = append(problems, "sign_in: "+problem) }

	if problem := checkURL(s.URL); problem != "" {
		add(problem)
	} else if u, _ := url.Parse(s.URL); strings.Trim(u.Path, "/") != "" {
		add("url must not contain a path")
	}
	if s.Session == "" {
		add("session is missing")
	} else if length, ok := rules.ParsePeriod(s.Session); !ok || length == (rules.Period{}) {
		add("session must be a length of time such as 12h or 30d")
	}
	if s.Servers == nil {
		add("servers is missing, use [] if only admins can sign in")
	}
	for i, server := range s.Servers {
		kind, _, _ := strings.Cut(server, "/")
		switch {
		case !slices.Contains(connections, server) || (kind != "plex" && kind != "jellyfin"):
			add("servers can only have plex and jellyfin connections, such as plex/main")
		case slices.Contains(s.Servers[:i], server):
			add("servers has the same connection twice")
		}
	}
	for _, setting := range []struct{ name, value string }{
		{"name", s.SSO.Name},
		{"client_id", s.SSO.ClientID},
		{"groups_claim", s.SSO.GroupsClaim},
		{"admin_group", s.SSO.AdminGroup},
	} {
		if setting.value == "" {
			add("sso: " + setting.name + " is missing")
		}
	}
	if problem := checkURL(s.SSO.Issuer); problem != "" {
		add("sso: issuer: " + problem)
	}
	if s.SSO.ClientSecret == (SecretRef{}) {
		add("sso: client_secret is missing")
	}
	return problems
}
