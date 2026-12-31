package server

import (
	"context"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/store"
)

// people knows one person and records changes.
type people struct {
	changes   []string
	protected []media.Protection
	stored    []media.Protection
	decided   []media.Protection
}

func (*people) People(context.Context) ([]media.KnownPerson, error) {
	return []media.KnownPerson{{
		Person: media.Person{ID: "plex:42", Name: "Alex"},
		Parts:  [][]media.NamedAccount{{{Key: "plex:42"}, {Key: "seerr/4k:3", Name: "Alex"}}, {{Key: "sso:a:b", Name: "alex"}}},
	}, {
		Person: media.Person{ID: "plex:77", Name: "Robin"}, Removed: time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC),
		Parts: [][]media.NamedAccount{{{Key: "plex:77", Removed: time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC)}}},
	}}, nil
}

func (p *people) Link(_ context.Context, a, b string) error {
	if b == "nobody" {
		return services.ErrNoAccount
	}
	p.changes = append(p.changes, a+" to "+b)
	return nil
}

func (p *people) Separate(_ context.Context, key string) error {
	p.changes = append(p.changes, "separate "+key)
	return nil
}

func (p *people) Protect(_ context.Context, protection media.Protection, accounts ...string) error {
	earlier := slices.DeleteFunc(slices.Clone(p.stored), func(old media.Protection) bool { return !slices.Contains(protection.Keys, old.Keys[0]) })
	replaced, err := protection.Replaces(earlier, accounts)
	if err != nil {
		return err
	}
	for _, old := range replaced {
		p.changes = append(p.changes, fmt.Sprint("replace ", old.ID))
	}
	p.protected = append(p.protected, protection)
	return nil
}

func (p *people) Protections(context.Context) ([]media.Protection, error) { return p.stored, nil }

func (p *people) DecideProtection(_ context.Context, protection media.Protection) (bool, error) {
	p.decided = append(p.decided, protection)
	return true, nil
}

func (p *people) EndProtection(_ context.Context, id int64) error {
	p.changes = append(p.changes, fmt.Sprint("end ", id))
	return nil
}

func (p *people) Vote(_ context.Context, vote media.Vote) error {
	p.changes = append(p.changes, fmt.Sprint("vote ", vote.Keys[0], " ", vote.Account, " ", vote.By))
	return nil
}

func (p *people) RemoveVotes(_ context.Context, keys, accounts []string) error {
	p.changes = append(p.changes, fmt.Sprint("take back ", keys[0], accounts))
	return nil
}

func (p *people) Recount(context.Context) error {
	p.changes = append(p.changes, "recount")
	return nil
}

func (*people) Groups(context.Context) ([]store.Group, error) {
	return []store.Group{{Name: "Family", Permissions: []string{"protect_limited"}, Members: []string{"sso:a:b"}}, {Name: "Friends", Members: []string{"plex:1"}}}, nil
}

func (*people) Permissions(context.Context) (map[string][]string, error) {
	return map[string][]string{"seerr/4k:3": {"protect_forever"}, "plex:1": {"protect_limited"}}, nil
}

func (p *people) CreateGroup(_ context.Context, name string) (bool, error) {
	p.changes = append(p.changes, "create "+name)
	return name != "Family", nil
}

func (p *people) SetGroupPermissions(_ context.Context, name string, permissions []string) (bool, error) {
	p.changes = append(p.changes, fmt.Sprint("group ", name, permissions))
	return name == "Family", nil
}

func (p *people) DeleteGroup(_ context.Context, name string) (bool, error) {
	p.changes = append(p.changes, "delete "+name)
	return name == "Family", nil
}

func (p *people) SetAccess(_ context.Context, keys, groups, permissions []string) error {
	p.changes = append(p.changes, fmt.Sprint("access ", keys, groups, permissions))
	return nil
}

func TestPeople(t *testing.T) {
	known := &people{}
	handler, err := New(Options{Assets: fstest.MapFS{"index.html": {}}, People: known, Access: known})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"GET", "/api/people", "", 200, `{"groups":[{"name":"Family","permissions":["protect_limited"]},{"name":"Friends","permissions":[]}],"people":[{"id":"plex:42","name":"Alex","parts":[{"key":"plex:42","accounts":[{"service":"Plex"},{"service":"Seerr (4k)","name":"Alex"}]},{"key":"sso:a:b","accounts":[{"service":"SSO","name":"alex"}]}],"groups":["Family"],"permissions":["protect_forever"]},{"id":"plex:77","name":"Robin","parts":[{"key":"plex:77","accounts":[{"service":"Plex","removed":"2026-05-04T00:00:00Z"}]}],"groups":[],"permissions":[],"removed":"2026-05-04T00:00:00Z"}]}`},
		{"POST", "/api/people/link", `{"a":"x","b":"y"}`, 204, ""},
		{"POST", "/api/people/link", `{"a":"x","b":"nobody"}`, 404, "Not Found"},
		{"POST", "/api/people/link", "x", 400, "Bad Request"},
		{"POST", "/api/people/separate", `{"key":"x"}`, 204, ""},
		{"POST", "/api/people/access", `{"key":"sso:a:b","groups":["Family"],"permissions":["protect_forever"]}`, 204, ""},
		{"POST", "/api/people/access", `{"key":"sso:a:b","permissions":["admin"]}`, 400, "Bad Request"},
		{"POST", "/api/people/access", `{"key":"nobody"}`, 404, "404 page not found"},
		{"POST", "/api/groups/create", `{"name":" Kids "}`, 204, ""},
		{"POST", "/api/groups/create", `{"name":"Family"}`, 409, "There is already a group with this name."},
		{"POST", "/api/groups/create", `{"name":"  "}`, 400, "Bad Request"},
		{"POST", "/api/groups/create", `{"name":"` + strings.Repeat("a", 51) + `"}`, 400, "Bad Request"},
		{"POST", "/api/groups/permissions", `{"name":"Family","permissions":["protect_limited"]}`, 204, ""},
		{"POST", "/api/groups/permissions", `{"name":"Family","permissions":["admin"]}`, 400, "Bad Request"},
		{"POST", "/api/groups/permissions", `{"name":"nope"}`, 404, "404 page not found"},
		{"POST", "/api/groups/delete", `{"name":"Family"}`, 204, ""},
		{"POST", "/api/groups/delete", `{"name":"nope"}`, 404, "404 page not found"},
	} {
		request := httptest.NewRequest(step.method, step.path, strings.NewReader(step.body))
		request.Host = "localhost"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, request)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != step.status || got != step.want {
			t.Errorf("%s %s = %d %s", step.path, step.body, rec.Code, got)
		}
	}
	want := `x to y
separate x
access [plex:42 seerr/4k:3 sso:a:b] [Family] [protect_forever]
recount
create Kids
recount
create Family
group Family[protect_limited]
group nope[]
delete Family
recount
delete nope`
	if got := strings.Join(known.changes, "\n"); got != want {
		t.Errorf("changes:\n%s\nwant:\n%s", got, want)
	}
}
