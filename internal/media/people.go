package media

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// KnownPerson is a person with all their accounts.
type KnownPerson struct {
	Person
	// Parts has the accounts that the services themselves link. More than one
	// means that the parts were linked by hand.
	Parts [][]NamedAccount
	// Removed is when the last of their accounts was removed, or zero if they
	// still have one.
	Removed time.Time
}

// NamedAccount is one account of a person.
type NamedAccount struct {
	Key string
	// Name is empty if no service told it.
	Name string
	// Removed is when it was removed, or zero if it wasn't.
	Removed time.Time
}

// AccountStatus is what a service says about an account.
type AccountStatus struct {
	Key string
	// Removed is zero if the account is still there.
	Removed time.Time
}

// removedOf returns when accounts were removed. One that is still there on
// another server isn't removed.
func removedOf(list []AccountStatus) map[string]time.Time {
	removed := map[string]time.Time{}
	for _, status := range list {
		at, known := removed[status.Key]
		switch {
		case status.Removed.IsZero():
			removed[status.Key] = time.Time{}
		case !known || !at.IsZero() && status.Removed.After(at):
			removed[status.Key] = status.Removed
		}
	}
	maps.DeleteFunc(removed, func(_ string, at time.Time) bool { return at.IsZero() })
	return removed
}

// setRemoved sets when the accounts and the person were removed. Requests don't
// tell whether an account in Seerr is still there, so those don't count.
func (p *KnownPerson) setRemoved(removed map[string]time.Time) {
	var last time.Time
	there := false
	for _, part := range p.Parts {
		for i := range part {
			part[i].Removed = removed[part[i].Key]
			if part[i].Removed.IsZero() && !strings.HasPrefix(part[i].Key, "seerr/") {
				there = true
			}
			if part[i].Removed.After(last) {
				last = part[i].Removed
			}
		}
	}
	if !there {
		p.Removed = last
	}
}

// People returns everyone with an account. Links are the accounts that were
// linked by hand, and removed has when accounts were removed.
func People(accounts, links []Account, removed map[string]time.Time) []KnownPerson {
	automatic, all := newPeople(accounts), newPeople(slices.Concat(accounts, links))
	people := map[string]*KnownPerson{}
	parts := map[string]int{}
	for _, key := range slices.Sorted(maps.Keys(all.accounts.parent)) {
		by := all.resolve(Account{Keys: []string{key}})
		person := people[by.ID]
		if person == nil {
			person = &KnownPerson{Person: by}
			people[by.ID] = person
		}
		root := automatic.accounts.find(key)
		if _, ok := parts[root]; !ok {
			parts[root] = len(person.Parts)
			person.Parts = append(person.Parts, nil)
		}
		part := &person.Parts[parts[root]]
		*part = append(*part, NamedAccount{Key: key, Name: all.own[key]})
	}
	list := make([]KnownPerson, 0, len(people))
	for _, person := range people {
		person.setRemoved(removed)
		list = append(list, *person)
	}
	slices.SortFunc(list, func(a, b KnownPerson) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return list
}

// Linked returns a copy of the snapshot in which more accounts belong to the
// same person.
func (s *Snapshot) Linked(more []Account) *Snapshot {
	people := newPeople(slices.Concat(s.Accounts, more))
	person := func(by Person) Person {
		if by.ID == "" {
			return by
		}
		return people.resolve(Account{Keys: []string{by.ID}, Name: by.Name})
	}
	linked := *s
	linked.people = people
	linked.Titles = make([]*Title, len(s.Titles))
	for i, title := range s.Titles {
		changed := *title
		changed.Requests, changed.Plays = slices.Clone(title.Requests), slices.Clone(title.Plays)
		for j := range changed.Requests {
			changed.Requests[j].By = person(changed.Requests[j].By)
		}
		for j := range changed.Plays {
			changed.Plays[j].By = person(changed.Plays[j].By)
		}
		linked.Titles[i] = &changed
	}
	return &linked
}

// SetGroups tells who is in each group, by the accounts of the members.
func (s *Snapshot) SetGroups(members map[string][]string) {
	people := s.people
	if people == nil {
		people = newPeople(s.Accounts)
	}
	s.Groups = map[string][]Person{}
	for name, keys := range members {
		list := []Person{}
		for _, key := range keys {
			person := people.resolve(Account{Keys: []string{key}})
			if !slices.ContainsFunc(list, func(p Person) bool { return p.ID == person.ID }) {
				list = append(list, person)
			}
		}
		s.Groups[name] = list
	}
}

// accountsOf returns every account in the sources once.
func accountsOf(src Sources) []Account {
	var list []Account
	index := map[string]int{}
	add := func(account Account) {
		if len(account.Keys) == 0 {
			return
		}
		i, ok := index[account.Keys[0]]
		if !ok {
			index[account.Keys[0]] = len(list)
			list = append(list, Account{slices.Clone(account.Keys), account.Name})
			return
		}
		list[i].Name = cmp.Or(list[i].Name, account.Name)
		for _, key := range account.Keys {
			if !slices.Contains(list[i].Keys, key) {
				list[i].Keys = append(list[i].Keys, key)
			}
		}
	}
	for _, account := range src.Links {
		add(account)
	}
	for _, request := range src.Requests {
		add(request.By)
	}
	for _, play := range src.Plays {
		add(play.By)
	}
	return list
}

type people struct {
	accounts *groups
	// own has the names of accounts, and names those of people.
	own, names map[string]string
}

// newPeople links accounts only by ID. Equal names on two services can be two
// people, and a wrong link could make a rule match.
func newPeople(accounts []Account) *people {
	p := &people{accounts: &groups{parent: map[string]string{}}, own: map[string]string{}, names: map[string]string{}}
	for _, account := range accounts {
		if len(account.Keys) == 0 {
			continue
		}
		p.accounts.join(account.Keys)
		if account.Name != "" && p.own[account.Keys[0]] == "" {
			p.own[account.Keys[0]] = account.Name
		}
	}
	for _, key := range slices.Sorted(maps.Keys(p.own)) {
		root := p.accounts.find(key)
		if p.names[root] == "" {
			p.names[root] = p.own[key]
		}
	}
	return p
}

// having returns everyone who has a known account on this kind of server.
func (p *people) having(kind string) map[string]bool {
	known := map[string]bool{}
	for key := range p.accounts.parent {
		if strings.HasPrefix(key, kind+":") {
			known[p.accounts.find(key)] = true
		}
	}
	return known
}

func (p *people) resolve(account Account) Person {
	if len(account.Keys) == 0 {
		return Person{Name: cmp.Or(account.Name, "unknown")}
	}
	root := p.accounts.find(account.Keys[0])
	return Person{ID: root, Name: cmp.Or(p.names[root], account.Name, root)}
}
