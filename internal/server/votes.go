package server

import (
	"cmp"
	"net/http"
	"slices"

	"github.com/krezh/leavarr/internal/media"
)

type votes struct {
	Count int  `json:"count"`
	Mine  bool `json:"mine"`
	// By is only there for admins.
	By []string `json:"by,omitempty"`
}

func votesOf(v *viewer, title *media.Title) *votes {
	voters := title.Voters()
	if len(voters) == 0 {
		return nil
	}
	result := &votes{Count: len(voters)}
	for _, vote := range title.Votes {
		result.Mine = result.Mine || slices.Contains(v.keys, vote.Account)
	}
	if v.Admin {
		for _, voter := range voters {
			result.By = append(result.By, voter.Name)
		}
	}
	return result
}

// vote adds or takes back someone's vote to remove a title.
func (s *server) vote(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key, Identity string
		Vote          *bool
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Vote == nil {
		badRequest(w)
		return
	}
	v, err := s.viewer(r)
	if err != nil {
		internalError(w, err)
		return
	}
	title := s.meant(w, r, v, body.Key, body.Identity)
	if title == nil {
		return
	}
	if *body.Vote {
		err = s.People.Vote(r.Context(), media.Vote{Keys: title.Keys(), Account: v.Account, By: cmp.Or(v.Name, "Admin")})
	} else {
		err = s.People.RemoveVotes(r.Context(), title.Keys(), v.keys)
	}
	changed(w, err)
}
