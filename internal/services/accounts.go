package services

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/store"
)

// ErrNoAccount means that nobody has this account.
var ErrNoAccount = errors.New("no such account")

// People returns everyone that the services know or who signed in.
func (l *Loader) People(ctx context.Context) ([]media.KnownPerson, error) {
	signedIn, links, err := l.cache.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var accounts []media.Account
	var removed map[string]time.Time
	if l.loaded != nil {
		accounts, removed = l.loaded.Accounts, l.loaded.Removed
	}
	return media.People(slices.Concat(accounts, signedIn), links, removed), nil
}

// Link makes the people with these two accounts one person.
func (l *Loader) Link(ctx context.Context, a, b string) error {
	return l.relink(ctx, func(people []media.KnownPerson) error {
		var keys []string
		for _, key := range []string{a, b} {
			person, _ := find(people, key)
			if person == nil {
				return ErrNoAccount
			}
			for _, part := range person.Parts {
				keys = append(keys, keysOf(part)...)
			}
		}
		slices.Sort(keys)
		return l.cache.Link(ctx, slices.Compact(keys))
	})
}

// Separate undoes linking an account by hand. Accounts that a service links to
// it stay with it.
func (l *Loader) Separate(ctx context.Context, key string) error {
	return l.relink(ctx, func(people []media.KnownPerson) error {
		_, part := find(people, key)
		if part == nil {
			return ErrNoAccount
		}
		return l.cache.Unlink(ctx, keysOf(part))
	})
}

func (l *Loader) relink(ctx context.Context, link func([]media.KnownPerson) error) error {
	return l.change(ctx, func() error {
		people, err := l.People(ctx)
		if err != nil {
			return err
		}
		return link(people)
	})
}

// Protect stores a protection. It replaces what the same person, who has these
// accounts, requested earlier. The error is media.ErrDenied if an admin denied
// it before.
func (l *Loader) Protect(ctx context.Context, protection media.Protection, accounts ...string) error {
	var replaced []media.Protection
	err := l.change(ctx, func() (err error) {
		// A load may have finished while the request waited for changing.
		state := l.State()
		var title *media.Title
		if state.Snapshot != nil && len(state.Failed()) == 0 {
			for _, candidate := range state.Snapshot.Titles {
				if media.Relate(candidate.Keys(), protection.Keys) == media.SameTitle {
					title = candidate
					break
				}
			}
		}
		if title == nil || !protection.Exists(title) {
			return media.ErrPartGone
		}

		counts, err := l.cache.Countdowns(ctx)
		if err != nil {
			return err
		}
		markers := rules.ProtectionMarkers(l.rules, title, protection, counts)
		replaced, err = l.cache.AddProtection(ctx, protection, markers, accounts...)
		return err
	})
	if err != nil {
		return err
	}
	for _, old := range replaced {
		if old.State == media.Pending {
			l.notifier.settle(ctx, requestNotice(old))
		}
	}
	if protection.State == media.Pending {
		l.notifier.requested(ctx, protection)
	}
	l.webhooks.protected(ctx, protection)
	return nil
}

// Protections returns the protections of all titles, also of those that aren't
// there any more.
func (l *Loader) Protections(ctx context.Context) ([]media.Protection, error) {
	return l.cache.Protections(ctx)
}

// DecideProtection approves or denies a protection. It returns false if that
// one isn't waiting for approval any more.
func (l *Loader) DecideProtection(ctx context.Context, protection media.Protection) (bool, error) {
	var found bool
	err := l.change(ctx, func() (err error) {
		found, err = l.cache.DecideProtection(ctx, protection)
		return err
	})
	if err == nil && found {
		l.notifier.decided(ctx, protection)
		l.webhooks.protected(ctx, protection)
	}
	return found, err
}

// EndProtection removes a protection.
func (l *Loader) EndProtection(ctx context.Context, id int64) error {
	all, err := l.cache.Protections(ctx)
	if err != nil {
		return err
	}
	if err := l.change(ctx, func() error { return l.cache.EndProtection(ctx, id) }); err != nil {
		return err
	}
	for _, p := range all {
		if p.ID == id && p.State == media.Pending {
			l.notifier.settle(ctx, requestNotice(p))
		}
	}
	return nil
}

// Vote stores a vote to remove a title.
func (l *Loader) Vote(ctx context.Context, vote media.Vote) error {
	vote.At = time.Now()
	return l.change(ctx, func() error { return l.cache.AddVote(ctx, vote) })
}

// RemoveVotes removes the votes of accounts for the title with these keys.
func (l *Loader) RemoveVotes(ctx context.Context, keys, accounts []string) error {
	return l.change(ctx, func() error { return l.cache.RemoveVotes(ctx, keys, accounts) })
}

// removed takes out what was deleted, until the connections load again.
func (l *Loader) removed(ctx context.Context, title *media.Title, plan *rules.Plan) error {
	return l.change(ctx, func() error {
		l.mu.Lock()
		defer l.mu.Unlock()
		loaded := *l.loaded
		loaded.Remember()
		loaded.Titles = nil
		for _, t := range l.loaded.Titles {
			if t.Key == title.Key {
				t = afterPlan(t, plan)
			}
			if t != nil {
				loaded.Titles = append(loaded.Titles, t)
			}
		}
		l.loaded = &loaded
		return nil
	})
}

// afterPlan returns what is left of a title, or nil if there is no other copy.
func afterPlan(title *media.Title, plan *rules.Plan) *media.Title {
	for _, action := range plan.Actions {
		switch action.Kind {
		case rules.DeleteFiles:
			title = title.Without(action.Service, action.Files)
		case rules.Delete:
			title = title.WithoutManaged(plan.Managed.Manager, plan.Managed.ID)
		case rules.DeleteFromServer:
			title = title.WithoutItem(action.Service, action.Item)
		}
	}
	managed := slices.ContainsFunc(title.Managed, func(item media.ManagedItem) bool { return item.HasFiles })
	// A media server can still list what the manager deleted.
	if managed || !plan.Whole || plan.OtherCopies || (plan.Managed == nil && len(title.Library) > 0) {
		return title
	}
	return nil
}

// Recount applies the rules again without loading anything, since what they
// match depends on the time and the groups.
func (l *Loader) Recount(ctx context.Context) error {
	if !l.begin() {
		return errStopping
	}
	defer l.running.Done()
	return l.change(ctx, func() error { return nil })
}

// change stores something and applies it to what is loaded.
func (l *Loader) change(ctx context.Context, save func() error) error {
	if err := l.changing.lock(ctx); err != nil {
		return err
	}
	defer l.changing.unlock()
	if err := save(); err != nil {
		return err
	}
	// The change is stored, so it must be applied even if the browser left.
	return l.apply(context.WithoutCancel(ctx))
}

// hold applies what is stored, and then runs do while nobody can protect a
// title or change anything else that matters for a removal.
func (l *Loader) hold(ctx context.Context, lock store.RemovalLock, do func(State) error) error {
	if err := l.changing.lock(ctx); err != nil {
		return err
	}
	defer l.changing.unlock()
	release, err := lock.HoldChanges(ctx)
	if err != nil {
		return err
	}
	defer release()
	if err := l.apply(ctx); err != nil {
		return err
	}
	return do(l.State())
}

func (l *Loader) apply(ctx context.Context) error {
	l.mu.Lock()
	state, loaded := l.state, l.loaded
	l.mu.Unlock()
	if loaded == nil {
		return nil
	}
	complete, err := l.complete(ctx, state, loaded)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.state.Snapshot = complete
	return nil
}

func find(people []media.KnownPerson, key string) (*media.KnownPerson, []media.NamedAccount) {
	for i := range people {
		for _, part := range people[i].Parts {
			if slices.Contains(keysOf(part), key) {
				return &people[i], part
			}
		}
	}
	return nil, nil
}

func keysOf(part []media.NamedAccount) []string {
	keys := make([]string, len(part))
	for i, account := range part {
		keys[i] = account.Key
	}
	return keys
}
