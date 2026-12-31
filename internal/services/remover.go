package services

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/store"
)

const (
	// maxFailures is how many titles in a row may fail before a run stops.
	maxFailures   = 3
	historyLimit  = 200
	recordTimeout = 30 * time.Second
	// actTimeout is how long a removal may keep others from changing anything.
	actTimeout = 5 * time.Minute
	// maxCheckTime is how long the check before a deletion may take. What it
	// found first could have changed otherwise, so it starts again.
	maxCheckTime = 10 * time.Second
	maxChecks    = 3
)

// RemovalStore keeps what was removed.
type RemovalStore interface {
	LockRemovals(ctx context.Context) (store.RemovalLock, error)
	Paused(ctx context.Context) (bool, error)
	SetPaused(ctx context.Context, paused bool) error
	AddRemoval(ctx context.Context, removal media.Removal) (int64, error)
	Removals(ctx context.Context, limit int) ([]media.Removal, error)
	Finished(ctx context.Context) (map[string][]media.Finished, error)
	StillInSeerr(ctx context.Context) ([]media.Removal, error)
	ForgottenBySeerr(ctx context.Context, id int64, step string) error
	FailedInSeerr(ctx context.Context, id int64, problem string) error
	SetRequestedAgain(ctx context.Context, id int64) error
	Collected(ctx context.Context) ([]media.Owned, error)
	AddCollected(ctx context.Context, c media.Owned) error
	RemoveCollected(ctx context.Context, c media.Collected) error
	PosterStore
}

// Limit is the most that one run may remove. A run that would remove more waits
// for an admin.
type Limit struct {
	Titles int   `json:"titles"`
	Size   int64 `json:"size"`
}

// Due is a title whose grace period is over, or the parts of a series.
type Due struct {
	Title *media.Title
	Match rules.Match
	plan  *rules.Plan
	// at is when the rule was applied.
	at time.Time
}

// Deletes reports whether files are deleted.
func (d *Due) Deletes() bool { return d.plan != nil && d.plan.Deletes() }

// Steps says what happens, in order.
func (d *Due) Steps() []string {
	steps := []string{}
	if d.plan != nil {
		for _, action := range d.plan.Actions {
			steps = append(steps, action.Text)
		}
	}
	return steps
}

// Key identifies exactly what happens: the title, the rule, its steps and the
// files. If any of it changes, an approval doesn't count any more.
func (d *Due) Key() string {
	sum := sha256.New()
	write := func(format string, args ...any) { _, _ = fmt.Fprintf(sum, format, args...) }
	write("%q %q %q %d %t", d.Match.Rule, d.Title.Kind, d.Title.Name, d.Match.Size, d.Match.SizeKnown)
	var copies []string
	for _, item := range d.Title.Library {
		copies = append(copies, fmt.Sprintf(" %q %q %q %+v %q %d %q %d", item.Server, item.ID, item.Title, item.IDs, item.Libraries, item.Size, item.Files, item.Added.Unix()))
	}
	slices.Sort(copies)
	write("%s", copies)
	if d.plan != nil {
		for _, action := range d.plan.Actions {
			write(" %#v", action)
		}
		if item := d.plan.Managed; item != nil {
			write(" %q %d %+v %d %d %d", item.Manager, item.ID, item.IDs, item.Added.Unix(), item.FileID, item.FileSize)
			for _, episode := range slices.SortedFunc(maps.Keys(item.Files), func(a, b media.EpisodeKey) int {
				return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Episode, b.Episode))
			}) {
				file := item.Files[episode]
				write(" %d/%d %d %d %d", episode.Season, episode.Episode, file.ID, file.EpisodeID, file.Size)
			}
		}
	}
	return d.Title.Key + d.Match.Suffix() + "#" + hex.EncodeToString(sum.Sum(nil)[:16])
}

// Skipped is a title that a run left alone.
type Skipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// RemovalStatus is what the remover is doing.
type RemovalStatus struct {
	Limit   Limit
	Paused  bool
	Running bool
	// Approved is true while an admin's approval waits for the next run.
	Approved bool
	// TooMany is true if the due titles are over the limit.
	TooMany bool
	Due     []Due
	Skipped []Skipped
	// Problems has what went wrong with collections and posters.
	Problems []string
	History  []media.Removal
}

// Remover removes titles when their grace period is over. It runs after every
// load of all connections in which all of them worked, so it never uses old
// data.
type Remover struct {
	loader *Loader
	store  RemovalStore
	limit  Limit
	// icon is nil if posters stay as they are.
	icon *config.TimeLeftIcon

	maxCheckTime time.Duration

	running sync.Mutex

	mu   sync.Mutex
	busy bool
	// approved has what an admin approved at approvedAt, or nil.
	approved   map[string]bool
	approvedAt time.Time
	skipped    []Skipped
	problems   []string
}

// NewRemover returns a remover that runs whenever the loader has loaded.
func NewRemover(loader *Loader, removals RemovalStore, limit Limit, icon *config.TimeLeftIcon) *Remover {
	r := &Remover{loader: loader, store: removals, limit: limit, icon: icon, maxCheckTime: maxCheckTime}
	loader.afterLoad = append(loader.afterLoad, func(ctx context.Context, ok bool) {
		if state := loader.State(); ok && state.usable() {
			r.Run(ctx)
			if err := loader.preparePosters(ctx, removals); err != nil && ctx.Err() == nil {
				slog.Error("can't prepare the posters", "error", err)
			}
		} else {
			// An approval is for what was due then, so it doesn't wait for long.
			r.takeApproval(state)
		}
	})
	return r
}

// takeApproval returns what an admin approved before this load started, and
// forgets it. What they approved later waits for the next load.
func (r *Remover) takeApproval(state State) map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.approved == nil || !state.since.After(r.approvedAt) {
		return nil
	}
	approved := r.approved
	r.approved = nil
	return approved
}

// due returns the titles to remove, those that waited longest first.
func (r *Remover) due(ctx context.Context, state State, now time.Time) ([]Due, error) {
	if state.Snapshot == nil || len(state.Failed()) > 0 {
		return nil, nil
	}
	finished, err := r.store.Finished(ctx)
	if err != nil {
		return nil, err
	}
	var list []Due
	for _, title := range state.Snapshot.Titles {
		if due, ok := r.dueTitle(title, state.Snapshot, finished, now); ok {
			list = append(list, due)
		}
	}
	slices.SortStableFunc(list, func(a, b Due) int { return a.Match.Leaves.Compare(b.Match.Leaves) })
	return list, nil
}

func (r *Remover) dueTitle(title *media.Title, snapshot *media.Snapshot, finished map[string][]media.Finished, now time.Time) (Due, bool) {
	var found Due
	for _, match := range rules.Decide(r.loader.rules, title, snapshot, now) {
		if match.State != rules.Leaving {
			continue
		}
		rule := rules.RuleOf(r.loader.rules, match)
		due, plan := rule.Due(title, snapshot, now)
		if plan == nil || len(plan.Actions) == 0 || r.isDone(rule, title, snapshot, finished, now) {
			continue
		}
		// A series that is due as a whole takes its parts along.
		if found.Title == nil || (found.Match.Unit != "" && due.Unit == "") {
			found = Due{Title: title, Match: due, plan: plan, at: now}
		}
	}
	return found, found.Title != nil
}

// isDone reports whether a rule that deletes nothing has done its steps. It
// would otherwise do the same again after every load.
func (r *Remover) isDone(rule *rules.Rule, title *media.Title, snapshot *media.Snapshot, finished map[string][]media.Finished, now time.Time) bool {
	if len(finished[rule.Name]) == 0 {
		return false
	}
	plan := rule.Plan(title, snapshot, now)
	if plan == nil || plan.Deletes() {
		return false
	}
	keys, manager := title.Keys(), managerOf(plan)
	return slices.ContainsFunc(finished[rule.Name], func(done media.Finished) bool {
		return done.At.After(title.Since[rule.Name]) && done.Manager == manager && media.Relate(keys, done.Keys) == media.SameTitle
	})
}

// managerOf returns the Sonarr or Radarr of a plan, or nothing.
func managerOf(plan *rules.Plan) string {
	if plan.Managed == nil {
		return ""
	}
	return plan.Managed.Manager
}

// sizeOf returns the size of everything that is deleted, and of how many titles
// it isn't known.
func sizeOf(list []Due) (size int64, unknown int) {
	for _, due := range list {
		if due.Deletes() {
			size += due.Match.Size
			if !due.Match.SizeKnown {
				unknown++
			}
		}
	}
	return size, unknown
}

func (r *Remover) tooMany(list []Due) bool {
	size, unknown := sizeOf(list)
	return len(list) > r.limit.Titles || size > r.limit.Size || unknown > 0
}

// Status returns what is due and what was removed.
func (r *Remover) Status(ctx context.Context) (RemovalStatus, error) {
	due, err := r.due(ctx, r.loader.State(), time.Now())
	if err != nil {
		return RemovalStatus{}, err
	}
	paused, err := r.store.Paused(ctx)
	if err != nil {
		return RemovalStatus{}, err
	}
	history, err := r.store.Removals(ctx, historyLimit)
	if err != nil {
		return RemovalStatus{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return RemovalStatus{
		Limit: r.limit, Paused: paused, Running: r.busy, Approved: r.approved != nil, TooMany: r.tooMany(due),
		Due: due, Skipped: slices.Clone(r.skipped), Problems: slices.Clone(r.problems), History: history,
	}, nil
}

// Paused reports whether an admin stopped all removals.
func (r *Remover) Paused(ctx context.Context) (bool, error) { return r.store.Paused(ctx) }

// Pause stops all removals or lets them continue. A stopped run finishes the
// title that it is working on.
func (r *Remover) Pause(ctx context.Context, paused bool) error {
	if paused {
		r.mu.Lock()
		r.approved = nil
		r.mu.Unlock()
	}
	return r.store.SetPaused(ctx, paused)
}

// Approve lets Leavarr remove these titles even if that is over the limit, once
// everything has loaded again.
func (r *Remover) Approve(keys []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.approved, r.approvedAt = map[string]bool{}, time.Now()
	for _, key := range keys {
		r.approved[key] = true
	}
}

// Run removes what is due. It waits for a run that is still busy.
func (r *Remover) Run(ctx context.Context) {
	r.running.Lock()
	defer r.running.Unlock()
	r.setBusy(true)
	defer r.setBusy(false)
	if err := r.run(ctx); err != nil && ctx.Err() == nil {
		slog.Error("removal stopped", "error", err)
	}
}

func (r *Remover) setBusy(busy bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.busy = busy
}

func (r *Remover) run(ctx context.Context) error {
	approved := r.takeApproval(r.loader.State())
	lock, err := r.store.LockRemovals(ctx)
	if err != nil {
		return fmt.Errorf("get the lock: %w", err)
	}
	if lock == nil {
		slog.Info("another copy of Leavarr is removing titles")
		return nil
	}
	defer lock.Release()
	if state := r.loader.State(); state.Snapshot != nil && len(state.Failed()) == 0 {
		problems, err := r.collect(ctx, state, time.Now())
		if err != nil {
			return fmt.Errorf("change the collections: %w", err)
		}
		more, err := r.drawIcons(ctx, state, time.Now())
		if err != nil {
			return fmt.Errorf("change the posters: %w", err)
		}
		r.mu.Lock()
		r.problems = append(problems, more...)
		r.mu.Unlock()
	}
	if paused, err := r.store.Paused(ctx); err != nil || paused {
		return err
	}
	if err := r.finishSeerr(ctx, lock); err != nil {
		return fmt.Errorf("finish earlier removals: %w", err)
	}
	state := r.loader.State()
	if !state.usable() {
		return nil
	}
	list, err := r.due(ctx, state, time.Now())
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.skipped = nil
	r.mu.Unlock()
	if !r.tooMany(list) {
		r.loader.notifier.forget(ctx, limitNotice)
	} else {
		if approved == nil {
			r.loader.notifier.limit(ctx, list, r.limit)
			slog.Warn("more is due than one run may remove, waiting for an admin", "titles", len(list))
			return nil
		}
		list = slices.DeleteFunc(list, func(due Due) bool { return !approved[due.Key()] })
	}

	failures := 0
	for _, due := range list {
		if err := lock.Held(ctx); err != nil {
			return fmt.Errorf("lost the lock: %w", err)
		}
		if paused, err := r.store.Paused(ctx); err != nil || paused {
			return err
		}
		ok, err := r.remove(ctx, lock, due)
		if err != nil {
			return err
		}
		if ok {
			failures = 0
			continue
		}
		if failures++; failures == maxFailures {
			return errors.New("too many titles in a row failed")
		}
	}
	return nil
}

func (r *Remover) skip(due Due, reason string) {
	slog.Info("title stays for now", "title", due.Title.Name, "reason", reason)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.skipped = append(r.skipped, Skipped{due.Title.Name, reason})
}

// still returns what is due of a title now, or why it has to stay if that isn't
// the same any more.
func (r *Remover) still(ctx context.Context, state State, due Due) (Due, string, error) {
	if state.Snapshot == nil || len(state.Failed()) > 0 {
		return Due{}, "", errors.New("a connection failed meanwhile")
	}
	if !state.usable() {
		return Due{}, "", errors.New("a connection loaded again meanwhile, the next full load continues")
	}
	finished, err := r.store.Finished(ctx)
	if err != nil {
		return Due{}, "", err
	}
	index := slices.IndexFunc(state.Snapshot.Titles, func(t *media.Title) bool { return t.Key == due.Title.Key })
	if index < 0 {
		return Due{}, "It is gone", nil
	}
	current, ok := r.dueTitle(state.Snapshot.Titles[index], state.Snapshot, finished, time.Now())
	if !ok || current.Match.Rule != due.Match.Rule {
		return Due{}, "It isn't due any more", nil
	}
	if current.Key() != due.Key() {
		return Due{}, "What leaves has changed", nil
	}
	return current, "", nil
}

func removalOf(due Due, state State) media.Removal {
	removal := media.Removal{
		Keys: due.Title.Keys(), Name: due.Title.Name, Year: due.Title.Year, Kind: due.Title.Kind,
		Rule: due.Match.Rule, Why: strings.Join(slices.DeleteFunc([]string{due.Match.Why, due.Match.Detail, due.Match.Kept}, func(s string) bool { return s == "" }), ". "),
		Episodes: due.plan.Episodes(), SeenAt: state.since, Manager: managerOf(due.plan),
	}
	if len(due.Title.Requests) > 0 {
		removal.RequestedFrom = due.Title.Requests[0].Server
	}
	return removal
}

// done returns the plan with only its first actions. If copies of the title are
// left, it also changes the size to that of the deleted ones.
func (d *Due) done(actions int) *rules.Plan {
	plan := *d.plan
	left := plan.Actions[actions:]
	plan.Actions = plan.Actions[:actions]
	if !slices.ContainsFunc(left, rules.Action.Deletes) {
		return &plan
	}
	plan.Whole = false
	d.Match.Size = 0
	for _, item := range d.Title.Library {
		if slices.ContainsFunc(plan.Actions, func(a rules.Action) bool {
			return a.Kind == rules.DeleteFromServer && a.Service == item.Server && a.Item == item.ID
		}) {
			d.Match.Size += item.Size
		}
	}
	return &plan
}

// remove checks one title again and then removes it. It returns false if
// something failed, and an error if the run has to stop.
func (r *Remover) remove(ctx context.Context, lock store.RemovalLock, due Due) (bool, error) {
	// Protections, votes and groups can have changed, also in another copy.
	if err := r.loader.Recount(ctx); err != nil {
		return false, err
	}
	state := r.loader.State()
	current, reason, err := r.still(ctx, state, due)
	if err != nil {
		return false, err
	}
	removal := media.Removal{}
	if reason == "" {
		removal = removalOf(current, state)
		_, reason, err = r.verify(ctx, current, current.plan.Actions, 0, false)
	}
	if err == nil && reason == "" {
		var failure error
		// Asking the services takes a while, so someone could have protected it.
		err = r.loader.hold(ctx, lock, func(state State) (err error) {
			if current, reason, err = r.still(ctx, state, due); err != nil || reason != "" {
				return err
			}
			removal = removalOf(current, state)
			reason, failure = r.act(ctx, lock, current, &removal)
			return nil
		})
		if err != nil {
			return false, err
		}
		err = failure
	}
	switch {
	case err == nil && reason != "":
		r.skip(due, reason)
		return true, nil
	case errors.Is(err, context.Canceled) && len(removal.Steps) == 0:
		// Nothing was changed, since only checks end when Leavarr stops.
		return false, ctx.Err()
	case err != nil:
		removal.Error = err.Error()
	default:
		// Seerr only comes after this is stored, and is tried until it works.
		removal.InSeerr = current.plan.Has(rules.RemoveFromSeerr)
	}
	return r.record(ctx, lock, current, removal, err)
}

// record stores what happened to a title, even if Leavarr is stopping, and tells
// everyone. If no files were deleted, it also finishes the title in Seerr. Later
// loads do that for the others. The cause is why it failed, if it did.
func (r *Remover) record(ctx context.Context, lock store.RemovalLock, due Due, removal media.Removal, cause error) (bool, error) {
	recording, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	var done *rules.Plan
	if removal.Deleted {
		done = due.done(len(removal.Steps))
		removal.Size = due.Match.Size
	}
	var err error
	if removal.ID, err = r.store.AddRemoval(recording, removal); err != nil {
		return false, fmt.Errorf("store the removal of %s: %w", removal.Name, err)
	}
	var stop error
	if removal.Deleted {
		stop = r.loader.removed(recording, due.Title, done)
	}
	if removal.InSeerr && !removal.Deleted {
		if cause = r.finishInSeerr(ctx, lock, removal); cause != nil {
			removal.Error = cause.Error()
		}
	}

	telling, finish := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer finish()
	if cause == nil {
		r.loader.notifier.forget(telling, removalNotices(removal)...)
		slog.Info("removed a title", "title", removal.Name, "rule", removal.Rule, "steps", removal.Steps)
	} else {
		slog.Error("can't remove a title", "title", removal.Name, "rule", removal.Rule, "error", cause)
		// Seerr is tried again after the next load.
		if !removal.InSeerr || (ctx.Err() == nil && !waits(cause)) {
			r.loader.notifier.failedRemoval(telling, removal, cause)
		}
	}
	if removal.Deleted {
		r.loader.webhooks.removed(telling, due.Title, due.Match, done)
		if done.Whole {
			r.loader.notifier.settle(telling, leavingNotice(due.Title, 0))
		}
		for _, part := range due.Match.Parts {
			r.loader.notifier.settle(telling, leavingNotice(due.Title, part.Since.Unix()))
		}
	}
	return cause == nil, stop
}

// act carries out the plan, but leaves Seerr for later. It returns why the title has to stay, if it does and nothing has happened yet.
// Once something has, it finishes even if Leavarr is stopping, since a service
// could do what it was asked without Leavarr knowing.
func (r *Remover) act(stopping context.Context, lock store.RemovalLock, due Due, removal *media.Removal) (string, error) {
	finishing, cancel := context.WithTimeout(context.WithoutCancel(stopping), actTimeout)
	defer cancel()
	starting, done := context.WithTimeout(stopping, actTimeout)
	defer done()
	for i, action := range due.plan.Actions {
		if action.Kind == rules.RemoveFromSeerr {
			break
		}
		allowed := holding(lock)
		if deletes := action.Deletes() || action.Kind == rules.RemoveTorrent; i == 0 || deletes {
			ctx := finishing
			if i == 0 {
				ctx = starting
			}
			started, reason, err := r.verify(ctx, due, []rules.Action{action}, i, removal.Deleted)
			if deletes {
				allowed = within(allowed, started, r.maxCheckTime)
			}
			switch {
			case err == nil && reason != "" && i == 0:
				return reason, nil
			case err == nil && reason != "":
				err = errors.New(reason)
			}
			if err != nil {
				return "", fmt.Errorf("%s: %w", action.Text, err)
			}
		}
		if err := r.change(finishing, allowed, action, due.plan, due.Title); err != nil {
			return "", fmt.Errorf("%s: %w", action.Text, err)
		}
		removal.Steps = append(removal.Steps, action.Done())
		removal.Deleted = removal.Deleted || action.Deletes()
	}
	return "", nil
}

// verify asks the services right before these actions of a plan. Done is how many
// actions of it are done, and deleted is true if some of the copies are gone
// already. It returns when the check started, and why the title has to stay, if
// it does.
func (r *Remover) verify(ctx context.Context, due Due, actions []rules.Action, done int, deleted bool) (started time.Time, reason string, err error) {
	for range maxChecks {
		started = time.Now()
		if reason, err = r.check(ctx, due, actions, done, deleted); err != nil || reason != "" {
			return started, reason, err
		}
		if time.Since(started) <= r.maxCheckTime {
			return started, "", nil
		}
	}
	return started, "", errTooSlow
}

var errTooSlow = errors.New("the services answer too slowly to be sure that nothing has changed")

// check looks at what is being watched last, since that changes the fastest.
func (r *Remover) check(ctx context.Context, due Due, actions []rules.Action, done int, deleted bool) (string, error) {
	title, managed := due.Title, due.plan.Managed
	if reason, err := r.inManager(ctx, title, managed); err != nil || reason != "" {
		return reason, err
	}
	if managed == nil {
		if reason, err := r.sameItems(ctx, title, due.plan, done, deleted); err != nil || reason != "" {
			return reason, err
		}
	} else {
		// The files in other managers count for the rule too, for example if they
		// are what someone voted about.
		for i := range title.Managed {
			item := &title.Managed[i]
			if !item.HasFiles && (item.Manager != managed.Manager || item.ID != managed.ID) {
				continue
			}
			if reason, err := r.changedIn(ctx, item); err != nil {
				return "", fmt.Errorf("check it in %s: %w", media.ServiceName(item.Manager), err)
			} else if reason != "" {
				return reason, nil
			}
		}
		for _, action := range actions {
			if action.Kind != rules.RemoveTorrent {
				continue
			}
			if reason, err := r.sharedTorrent(ctx, managed, action.Hashes); err != nil || reason != "" {
				return reason, err
			}
		}
	}
	if reason, err := r.sameTorrents(ctx, due, due.plan.Actions[:done]); err != nil || reason != "" {
		return reason, err
	}
	if rules.RuleOf(r.loader.rules, due.Match).UsesRequests() {
		if reason, err := r.sameRequests(ctx, title); err != nil || reason != "" {
			return reason, err
		}
	}
	reason, err := r.beingWatched(ctx, title)
	if err != nil {
		return "", fmt.Errorf("see what is being watched: %w", err)
	}
	return reason, nil
}

// sameRequests checks that every Seerr still has the same requests for a title.
// It returns why the title has to stay, if it does.
func (r *Remover) sameRequests(ctx context.Context, title *media.Title) (string, error) {
	var ids []int
	for _, request := range title.Requests {
		ids = append(ids, request.IDs.TMDB)
	}
	ids = append(ids, title.TMDB())
	slices.Sort(ids)
	for _, name := range r.seerrs() {
		c, _, err := r.client(name)
		if err != nil {
			return "", err
		}
		for _, id := range slices.Compact(ids) {
			if id == 0 {
				continue
			}
			var known seerrTitle
			if err := unlessGone(c.get(ctx, seerrPath(title.Kind, id), nil, &known)); err != nil {
				return "", fmt.Errorf("look for its requests in %s: %w", media.ServiceName(name), err)
			}
			var before, now []time.Time
			for _, request := range title.Requests {
				if request.Server == name && request.IDs.TMDB == id {
					before = append(before, request.At)
				}
			}
			for _, request := range known.MediaInfo.Requests {
				if request.Status != declined {
					now = append(now, request.CreatedAt)
				}
			}
			slices.SortFunc(before, time.Time.Compare)
			slices.SortFunc(now, time.Time.Compare)
			if !slices.EqualFunc(before, now, time.Time.Equal) {
				return "Its requests have changed in " + media.ServiceName(name) + " since the last load", nil
			}
		}
	}
	return "", nil
}

func connectionOf(connections []config.NamedConnection, name string) (config.NamedConnection, error) {
	index := slices.IndexFunc(connections, func(c config.NamedConnection) bool { return c.FullName() == name })
	if index < 0 {
		return config.NamedConnection{}, fmt.Errorf("there is no connection %q", name)
	}
	return connections[index], nil
}

func (r *Remover) client(name string) (*client, string, error) {
	return clientOf(r.loader.connections, name)
}

func clientOf(connections []config.NamedConnection, name string) (*client, string, error) {
	connection, err := connectionOf(connections, name)
	if err != nil {
		return nil, "", err
	}
	var c *client
	switch connection.Kind {
	case "plex":
		c, err = plexClient(connection.Connection)
	case "jellyfin":
		c, err = jellyfinClient(connection.Connection)
	default:
		c, err = newClient(connection.Connection, "X-Api-Key", "%s")
	}
	return c, connection.Kind, err
}

// playing is what someone is watching. The kind is as the server calls it, or
// empty if it doesn't say.
type playing struct{ item, kind string }

// couldBe reports whether it can be a movie or an episode of a series.
func (p playing) couldBe(kind media.Kind) bool {
	switch strings.ToLower(p.kind) {
	case "":
		return true
	case "movie":
		return kind == media.Movie
	case "episode":
		return kind == media.Series
	}
	return false
}

// nowPlaying asks a media server what is being watched.
func (c *client) nowPlaying(ctx context.Context, kind string) ([]playing, error) {
	var list []playing
	if kind == "plex" {
		var sessions struct {
			MediaContainer struct {
				Metadata []struct {
					RatingKey            text   `json:"ratingKey"`
					GrandparentRatingKey text   `json:"grandparentRatingKey"`
					Type                 string `json:"type"`
				}
			}
		}
		err := c.get(ctx, "/status/sessions", nil, &sessions)
		for _, m := range sessions.MediaContainer.Metadata {
			list = append(list, playing{string(cmp.Or(m.GrandparentRatingKey, m.RatingKey)), m.Type})
		}
		return list, err
	}
	var sessions []struct {
		NowPlayingItem *struct {
			ID       string `json:"Id"`
			SeriesID string `json:"SeriesId"`
			Type     string
		}
	}
	err := c.get(ctx, "/Sessions", nil, &sessions)
	for _, session := range sessions {
		if item := session.NowPlayingItem; item != nil {
			list = append(list, playing{plainID(cmp.Or(item.SeriesID, item.ID)), item.Type})
		}
	}
	return list, err
}

// beingWatched asks every media server, since one can have got the title since
// the last load, or have given it another ID. It returns why the title has to
// stay, if it does.
func (r *Remover) beingWatched(ctx context.Context, title *media.Title) (string, error) {
	listed, snapshot := map[string]bool{}, r.loader.State().Snapshot
	for _, other := range snapshot.Titles {
		for _, item := range other.Library {
			listed[item.Server+"/"+item.ID] = true
		}
	}
	for _, connection := range r.loader.connections {
		if connection.Kind != "plex" && connection.Kind != "jellyfin" {
			continue
		}
		server := connection.FullName()
		c, kind, err := r.client(server)
		if err != nil {
			return "", err
		}
		list, err := c.nowPlaying(ctx, kind)
		if err != nil {
			return "", err
		}
		for _, p := range list {
			if slices.ContainsFunc(title.Library, func(item media.LibraryItem) bool { return item.Server == server && item.ID == p.item }) {
				return "Someone is watching it", nil
			}
			if snapshot.WasLinked(title, server, p.item) {
				return "Someone is watching something on " + media.ServiceName(server) + " that could be the same title", nil
			}
			if !listed[server+"/"+p.item] && p.couldBe(title.Kind) {
				return "Someone is watching something on " + media.ServiceName(server) + " that wasn't there at the last load", nil
			}
		}
	}
	return "", nil
}

// inManager asks every Sonarr or Radarr whether it got the title or files of it
// since the last load. Managed is what the rule is about, or nil if no manager
// has files. It returns why the title has to stay, if it does.
func (r *Remover) inManager(ctx context.Context, title *media.Title, managed *media.ManagedItem) (string, error) {
	id := title.ManagerID()
	if managed != nil {
		if id = managed.IDs.TMDB; title.Kind == media.Series {
			id = managed.IDs.TVDB
		}
	}
	if id == 0 {
		return "Its ID isn't known", nil
	}
	kind, path, query := "radarr", "/api/v3/movie", url.Values{"tmdbId": {strconv.Itoa(id)}}
	if title.Kind == media.Series {
		kind, path, query = "sonarr", "/api/v3/series", url.Values{"tvdbId": {strconv.Itoa(id)}}
	}
	for _, connection := range r.loader.connections {
		if connection.Kind != kind {
			continue
		}
		name := connection.FullName()
		c, _, err := r.client(name)
		if err != nil {
			return "", err
		}
		var list []struct {
			arrCommon
			HasFile    bool `json:"hasFile"`
			Statistics struct {
				EpisodeFileCount int `json:"episodeFileCount"`
			} `json:"statistics"`
		}
		if err := c.get(ctx, path, query, &list); err != nil {
			return "", fmt.Errorf("look for it in %s: %w", media.ServiceName(name), err)
		}
		for _, item := range list {
			index := slices.IndexFunc(title.Managed, func(m media.ManagedItem) bool { return m.Manager == name && m.ID == item.ID })
			hasFiles := item.HasFile || item.Statistics.EpisodeFileCount > 0
			if index < 0 || (hasFiles && (managed == nil || !title.Managed[index].HasFiles)) {
				return "It is in " + media.ServiceName(name) + " now", nil
			}
		}
	}
	return "", nil
}

// sameItems checks that the media servers still have the same copies of a title,
// except those that the actions that are done deleted. It returns why the title
// has to stay, if it does. If something was deleted, another copy with the same
// files can be gone too. The episodes are only known if the plan deletes files.
func (r *Remover) sameItems(ctx context.Context, title *media.Title, plan *rules.Plan, done int, deleted bool) (string, error) {
	for _, known := range title.Library {
		if slices.ContainsFunc(plan.Actions[:done], func(action rules.Action) bool {
			return action.Kind == rules.DeleteFromServer && action.Service == known.Server && action.Item == known.ID
		}) {
			continue
		}
		service := media.ServiceName(known.Server)
		if known.ID == "" {
			return "", errors.New("its ID isn't known")
		}
		c, kind, err := r.client(known.Server)
		if err != nil {
			return "", err
		}
		moved := false
		var found []media.LibraryItem
		if kind == "plex" {
			var details struct{ MediaContainer struct{ Metadata []plexItem } }
			err = unlessGone(c.get(ctx, plexPath(known.ID), url.Values{"includeGuids": {"1"}}, &details))
			for _, m := range details.MediaContainer.Metadata {
				found = append(found, m.item(known.Server, title.Kind))
				moved = moved || (m.Section != "" && !slices.Contains(known.Sections, string(m.Section)))
			}
		} else {
			err = c.jellyfinItems(ctx, url.Values{"ids": {known.ID}, "fields": {"ProviderIds,MediaSources,DateCreated"}}, func(i jellyfinItem) {
				found = append(found, i.item(known.Server))
			})
		}
		if err != nil {
			return "", fmt.Errorf("check it on %s: %w", service, err)
		}
		if len(found) == 0 && deleted {
			continue
		}
		if len(found) == 1 && title.Kind == media.Series {
			if !plan.Deletes() {
				found[0].Files = known.Files
			} else if found[0].Files, err = c.episodeFiles(ctx, kind, known.ID); err != nil {
				return "", fmt.Errorf("look for new episodes on %s: %w", service, err)
			}
		}
		if moved || len(found) != 1 || found[0].ID != known.ID || found[0].Title != known.Title || found[0].IDs != known.IDs || found[0].Size != known.Size || !found[0].Added.Equal(known.Added) || !slices.Equal(found[0].Files, known.Files) {
			return "It has changed on " + service + " since the last load", nil
		}
	}
	return "", nil
}

// episodeFiles returns every episode of a series on a media server with its
// files, sorted.
func (c *client) episodeFiles(ctx context.Context, kind, id string) ([]string, error) {
	var list, seasons []string
	add := func(episode string, files []string) {
		list = append(list, fmt.Sprint(episode, "=", strings.Join(files, ",")))
	}
	if kind == "jellyfin" {
		query := url.Values{"parentId": {id}, "includeItemTypes": {"Episode"}, "fields": {"MediaSources"}}
		err := c.jellyfinItems(ctx, query, func(i jellyfinItem) { add(plainID(i.ID), i.item("").Files) })
		slices.Sort(list)
		return list, err
	}
	err := c.plexItems(ctx, plexPath(id)+"/children", url.Values{}, func(m plexItem) {
		// The entry for all episodes has no key.
		if m.RatingKey != "" {
			seasons = append(seasons, string(m.RatingKey))
		}
	})
	for _, season := range seasons {
		if err == nil {
			err = c.plexItems(ctx, plexPath(season)+"/children", url.Values{}, func(m plexItem) {
				add(string(m.RatingKey), m.item("", media.Series).Files)
			})
		}
	}
	slices.Sort(list)
	return list, err
}

// sameTorrents applies the rule again to what the torrents of the title do now,
// if that matters to it. Those that are gone because of the actions that are done
// count as they were before. It returns why the title has to stay, if it does.
func (r *Remover) sameTorrents(ctx context.Context, due Due, done []rules.Action) (string, error) {
	rule := rules.RuleOf(r.loader.rules, due.Match)
	if !rule.UsesTorrents() {
		return "", nil
	}
	downloads := make([][]string, len(due.Title.Managed))
	for i := range due.Title.Managed {
		item := &due.Title.Managed[i]
		c, _, err := r.client(item.Manager)
		if err == nil {
			downloads[i], err = c.downloadsOf(ctx, item)
		}
		if err != nil {
			return "", fmt.Errorf("look for its torrents in %s: %w", media.ServiceName(item.Manager), err)
		}
	}
	var torrents []media.Torrent
	for _, connection := range r.loader.connections {
		if connection.Kind != "qbittorrent" {
			continue
		}
		name := connection.FullName()
		c, _, err := r.client(name)
		if err != nil {
			return "", err
		}
		list, err := c.torrents(ctx, name)
		if err != nil {
			return "", fmt.Errorf("see what %s seeds: %w", media.ServiceName(name), err)
		}
		torrents = append(torrents, list...)
	}
	removed := func(torrent media.Torrent) bool {
		return slices.ContainsFunc(done, func(action rules.Action) bool {
			return action.Kind == rules.RemoveTorrent && action.Service == torrent.Server &&
				slices.ContainsFunc(action.Hashes, func(hash string) bool { return strings.EqualFold(hash, torrent.Hash) })
		})
	}
	for _, torrent := range due.Title.Torrents {
		there := slices.ContainsFunc(torrents, func(now media.Torrent) bool {
			return now.Server == torrent.Server && strings.EqualFold(now.Hash, torrent.Hash)
		})
		if !there && removed(torrent) {
			torrents = append(torrents, torrent)
		}
	}
	title := due.Title.WithDownloads(downloads, torrents)
	// At the same time as before, so that only the torrents can make a difference.
	match, plan := rule.Due(title, r.loader.State().Snapshot, due.at)
	if now := (Due{Title: title, Match: match, plan: plan}); plan == nil || now.Key() != due.Key() {
		return "Its torrents have changed since the last load", nil
	}
	return "", nil
}

// sharedTorrent asks every Sonarr and Radarr what came from these torrents. It
// returns why the title has to stay if that isn't only this one.
func (r *Remover) sharedTorrent(ctx context.Context, item *media.ManagedItem, hashes []string) (string, error) {
	for _, hash := range hashes {
		own := false
		for _, connection := range r.loader.connections {
			if connection.Kind != "sonarr" && connection.Kind != "radarr" {
				continue
			}
			name := connection.FullName()
			c, _, err := r.client(name)
			if err != nil {
				return "", err
			}
			// The managers look for exactly the same text. They write the hashes
			// of qBittorrent in upper case.
			spellings := []string{hash, strings.ToUpper(hash), strings.ToLower(hash)}
			for _, id := range item.Downloads {
				if strings.EqualFold(id, hash) {
					spellings = append(spellings, id)
				}
			}
			slices.Sort(spellings)
			for _, spelling := range slices.Compact(spellings) {
				records, err := c.allImports(ctx, spelling)
				if err != nil {
					return "", fmt.Errorf("look for its torrent in %s: %w", media.ServiceName(name), err)
				}
				for _, record := range records {
					if name != item.Manager || record.title() != item.ID {
						return "Something else in " + media.ServiceName(name) + " came from the same torrent", nil
					}
					own = true
				}
			}
		}
		if !own {
			return "Its torrent has changed since the last load", nil
		}
	}
	return "", nil
}

// changedIn checks that the manager still has the same title and files, and as
// many episodes to come. It returns why the title has to stay, if it does.
func (r *Remover) changedIn(ctx context.Context, item *media.ManagedItem) (string, error) {
	const otherFiles = "Its files have changed since the last load"
	c, _, err := r.client(item.Manager)
	if err != nil {
		return "", err
	}
	series := item.Kind == media.Series
	unknown, path := item.FileID == 0, "/api/v3/movie/"
	if series {
		unknown, path = len(item.Files) == 0, "/api/v3/series/"
		for _, file := range item.Files {
			unknown = unknown || file.ID == 0
		}
	}
	if item.ID == 0 || unknown {
		return "", errors.New("its ID isn't known")
	}
	var current struct {
		arrCommon
		NextAiring string `json:"nextAiring"`
	}
	// Without an answer, the ID differs.
	if err := unlessGone(c.get(ctx, fmt.Sprint(path, item.ID), nil, &current)); err != nil {
		return "", err
	}
	if current.ID != item.ID || current.TMDB != item.IDs.TMDB || current.TVDB != item.IDs.TVDB || !date(current.Added).Equal(item.Added) {
		return otherFiles, nil
	}
	if series {
		if current.Status != item.Status || !date(current.NextAiring).Equal(item.NextEpisode) {
			return "Whether more episodes are coming has changed since the last load", nil
		}
		var now media.ManagedItem
		if err := c.episodes(ctx, item.ID, &now); err != nil {
			return "", err
		}
		if !maps.EqualFunc(item.Files, now.Files, func(a, b media.EpisodeFile) bool {
			return a.ID == b.ID && a.EpisodeID == b.EpisodeID && a.Size == b.Size && a.Added.Equal(b.Added)
		}) {
			return otherFiles, nil
		}
		return "", nil
	}
	var files []arrFile
	if err := c.get(ctx, "/api/v3/moviefile", url.Values{"movieId": {strconv.Itoa(item.ID)}}, &files); err != nil {
		return "", err
	}
	if len(files) != 1 || files[0].ID != item.FileID || files[0].Size != item.FileSize || !date(files[0].DateAdded).Equal(item.Downloaded) {
		return otherFiles, nil
	}
	return "", nil
}
