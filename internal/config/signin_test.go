package config

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const signIn = `sign_in:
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
connections:
  plex: [{ name: main, url: "http://plex", api_key: { env: A } }]
  radarr: [{ name: main, url: "http://radarr", api_key: { env: A } }]
` + database

func TestSignIn(t *testing.T) {
	cfg, err := Parse([]byte(signIn))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SignIn.SSO.AdminGroup != "admins" || !slices.Equal(cfg.SignIn.Servers, []string{"plex/main"}) {
		t.Errorf("sign_in = %+v", cfg.SignIn)
	}
	if _, err := Parse([]byte(strings.Replace(signIn, "[plex/main]", "[]", 1))); err != nil {
		t.Errorf("without servers: %v", err)
	}

	for _, tt := range []struct{ old, replacement, want string }{
		{"  servers: [plex/main]\n", "", "servers is missing, use [] if only admins can sign in"},
		{"[plex/main]", "[plex/other]", "servers can only have plex and jellyfin connections, such as plex/main"},
		{"[plex/main]", "[radarr/main]", "servers can only have plex and jellyfin connections, such as plex/main"},
		{"[plex/main]", "[plex/main, plex/main]", "servers has the same connection twice"},
		{"30d", "0d", "session must be a length of time such as 12h or 30d"},
		{"30d", "soon", "session must be a length of time such as 12h or 30d"},
		{"  session: 30d\n", "", "session is missing"},
		{"https://leavarr.example", "https://leavarr.example/app", "url must not contain a path"},
		{"https://leavarr.example", "leavarr.example", "url must look like http://host:port"},
		{"    admin_group: admins\n", "", "sso: admin_group is missing"},
		{"    groups_claim: groups\n", "", "sso: groups_claim is missing"},
		{"    client_secret: { env: SSO }\n", "", "sso: client_secret is missing"},
		{"https://sso.example/leavarr/", "", "sso: issuer: url is missing"},
	} {
		_, err := Parse([]byte(strings.Replace(signIn, tt.old, tt.replacement, 1)))
		invalid, ok := errors.AsType[*Error](err)
		if !ok || !slices.Equal(invalid.Problems, []string{"sign_in: " + tt.want}) {
			t.Errorf("%q instead of %q: %v, want %q", tt.replacement, tt.old, err, tt.want)
		}
	}
}
