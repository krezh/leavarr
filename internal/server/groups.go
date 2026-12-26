package server

import (
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/store"
)

const maxName = 50

// permissions has everything that people can be allowed to do without asking an
// admin.
var permissions = []string{protectLimited, protectForever}

const (
	protectLimited = "protect_limited"
	protectForever = "protect_forever"
)

func inGroup(keys []string, g store.Group) bool {
	return slices.ContainsFunc(keys, func(key string) bool { return slices.Contains(g.Members, key) })
}

// hasPermission reports whether accounts have a permission without a group.
func hasPermission(keys []string, own map[string][]string, permission string) bool {
	return slices.ContainsFunc(keys, func(key string) bool { return slices.Contains(own[key], permission) })
}

// viewer is a user with everything that decides what they can see and do.
type viewer struct {
	store.User
	// keys has all their accounts.
	keys []string
	may  map[string]bool
}

func (s *server) viewer(r *http.Request) (*viewer, error) {
	v := &viewer{User: currentUser(r), may: map[string]bool{}}
	v.keys = []string{v.Account}
	if v.Account != "" {
		people, err := s.People.People(r.Context())
		if err != nil {
			return nil, err
		}
		for _, person := range people {
			if keys := keysOf(person); slices.Contains(keys, v.Account) {
				v.keys = keys
			}
		}
	}
	if v.Admin {
		for _, permission := range permissions {
			v.may[permission] = true
		}
		return v, nil
	}
	groups, err := s.Access.Groups(r.Context())
	if err != nil {
		return nil, err
	}
	own, err := s.Access.Permissions(r.Context())
	if err != nil {
		return nil, err
	}
	for _, permission := range permissions {
		v.may[permission] = hasPermission(v.keys, own, permission) || slices.ContainsFunc(groups, func(g store.Group) bool {
			return inGroup(v.keys, g) && slices.Contains(g.Permissions, permission)
		})
	}
	return v, nil
}

func validPermissions(list []string) bool {
	return !slices.ContainsFunc(list, func(p string) bool { return !slices.Contains(permissions, p) })
}

func badRequest(w http.ResponseWriter) {
	http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
}

// setAccess replaces the groups and permissions of the person with an account.
func (s *server) setAccess(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key                 string
		Groups, Permissions []string
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !validPermissions(body.Permissions) {
		badRequest(w)
		return
	}
	people, err := s.People.People(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	index := slices.IndexFunc(people, func(p media.KnownPerson) bool { return slices.Contains(keysOf(p), body.Key) })
	if index < 0 {
		http.NotFound(w, r)
		return
	}
	err = s.Access.SetAccess(r.Context(), keysOf(people[index]), body.Groups, body.Permissions)
	if err == nil {
		err = s.People.Recount(r.Context())
	}
	changed(w, err)
}

// readName reads the name of something new. It returns false if it has answered
// that the name can't be used.
func readName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct{ Name string }
	if !readJSON(w, r, &body) {
		return "", false
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, unicode.IsControl) {
		badRequest(w)
		return "", false
	}
	return name, true
}

func (s *server) createGroup(w http.ResponseWriter, r *http.Request) {
	name, ok := readName(w, r)
	if !ok {
		return
	}
	created, err := s.Access.CreateGroup(r.Context(), name)
	if err == nil && !created {
		http.Error(w, "There is already a group with this name.", http.StatusConflict)
		return
	}
	if err == nil {
		err = s.People.Recount(r.Context())
	}
	changed(w, err)
}

func (s *server) setGroupPermissions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string
		Permissions []string
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !validPermissions(body.Permissions) {
		badRequest(w)
		return
	}
	found, err := s.Access.SetGroupPermissions(r.Context(), body.Name, append([]string{}, body.Permissions...))
	changedIfFound(w, r, found, err)
}

func (s *server) deleteGroup(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name string }
	if readJSON(w, r, &body) {
		found, err := s.Access.DeleteGroup(r.Context(), body.Name)
		if err == nil && found {
			err = s.People.Recount(r.Context())
		}
		changedIfFound(w, r, found, err)
	}
}

func changedIfFound(w http.ResponseWriter, r *http.Request, found bool, err error) {
	if err == nil && !found {
		http.NotFound(w, r)
		return
	}
	changed(w, err)
}
