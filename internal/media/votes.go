package media

import (
	"slices"
	"time"
)

// Vote says that someone wants a title removed. Only rules decide what that
// means.
type Vote struct {
	ID int64
	// Keys identify the title, as in Protection.
	Keys []string
	// Account and By are who voted.
	Account, By string
	At          time.Time
}

// TitleVote is a vote with the person resolved.
type TitleVote struct {
	By      Person
	Account string
}

// SetVotes sets the votes of every title. Votes that are older than all of its
// files were for an earlier copy.
func (s *Snapshot) SetVotes(list []Vote) {
	people := s.people
	if people == nil {
		people = newPeople(s.Accounts)
	}
	byKey := map[string][]int{}
	for i, vote := range list {
		for _, key := range vote.Keys {
			byKey[key] = append(byKey[key], i)
		}
	}
	for _, title := range s.Titles {
		title.Votes = nil
		keys := title.Keys()
		for _, i := range indexesOf(title, byKey) {
			if Relate(keys, list[i].Keys) != SameTitle || !title.hasCopyFrom(list[i].At) {
				continue
			}
			by := people.resolve(Account{Keys: []string{list[i].Account}, Name: list[i].By})
			title.Votes = append(title.Votes, TitleVote{by, list[i].Account})
		}
	}
}

// Voters returns everyone who voted to remove the title once, also if they did
// it with two accounts.
func (t *Title) Voters() []Person {
	var list []Person
	for _, vote := range t.Votes {
		if !slices.ContainsFunc(list, func(p Person) bool { return p.ID == vote.By.ID }) {
			list = append(list, vote.By)
		}
	}
	return list
}
