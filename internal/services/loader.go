package services

import (
	"context"
	"encoding/json"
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
)

// part is what one service contributes.
type part struct {
	version string
	library []media.LibraryItem
	// libraries has the names of the libraries with movies or series.
	libraries []string
	managed   []media.ManagedItem
	requests  []media.Request
	torrents  []media.Torrent
	links     []media.Account
	watch     []watchSource
	warnings  []string
}

// watchSource has the plays of one media server.
type watchSource struct {
	kind  string
	name  string
	plays []media.Play
}

type loadFunc func(context.Context, string, config.Connection, env) (*part, error)

var loaders = map[string]loadFunc{
	"plex":        loadPlex,
	"jellyfin":    loadJellyfin,
	"sonarr":      loadSonarr,
	"radarr":      loadRadarr,
	"tracearr":    loadTracearr,
	"seerr":       loadSeerr,
	"qbittorrent": loadQBittorrent,
}

// Status is the state of one connection.
type Status struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	OK       bool     `json:"ok"`
	Version  string   `json:"version,omitempty"`
	Error    string   `json:"error,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// Progress is how far a connection has loaded.
type Progress struct {
	Label string `json:"label"`
	Done  bool   `json:"done"`
	Views int    `json:"views,omitempty"`
}

// State is the result of the last load.
type State struct {
	Loading  bool      `json:"loading"`
	LoadedAt time.Time `json:"loadedAt,omitzero"`
	Statuses []Status  `json:"connections"`
	// Progress has every connection while they load.
	Progress []Progress `json:"progress,omitempty"`
	// Snapshot has everything of the last load, or nil if there is none.
	Snapshot *media.Snapshot `json:"-"`
	// UnplacedPlays counts plays of titles that aren't in any library.
	UnplacedPlays int `json:"unplacedPlays"`
	// RetryAt is when the connections that failed load again.
	RetryAt time.Time `json:"retryAt,omitzero"`
	// Failures is how often loading failed in a row.
	Failures int `json:"-"`

	// since is when the oldest part of it started to load.
	since time.Time
	// mixed is true if only what had failed before was loaded.
	mixed bool
	// restored is true if it is from before Leavarr started.
	restored bool
}

// Failed returns the connections that didn't load.
func (s State) Failed() []string {
	var names []string
	for _, status := range s.Statuses {
		if !status.OK {
			names = append(names, status.Label)
		}
	}
	return names
}

// usable reports whether it is a full load in which everything worked. Nothing
// is removed otherwise.
func (s State) usable() bool {
	return s.Snapshot != nil && len(s.Failed()) == 0 && !s.mixed && !s.restored
}

// Loader loads all connections and keeps the last result.
type Loader struct {
	connections []config.NamedConnection
	rules       []rules.Rule
	cache       Cache
	fetches     chan struct{}

	// changing is held while the links, protections and countdowns are read and
	// applied.
	changing changeLock

	mu    sync.Mutex
	state State
	// loaded is the snapshot without links made by hand, protections and
	// countdowns.
	loaded  *media.Snapshot
	posters map[string]media.LibraryItem

	// afterLoad is called after every load, with whether all of it worked.
	afterLoad []func(ctx context.Context, ok bool)
	// notifier is nil if nothing is sent.
	notifier *Notifier
	// webhooks is nil if there are none.
	webhooks *Webhooks

	// parts has what worked in a load that failed, so that only the rest has to
	// load again. The oldest of it is from partsAt.
	parts      []*part
	partsAt    time.Time
	failures   int
	retry      *time.Timer
	retryDelay func(failures int) time.Duration

	// running has the loads with everything that follows them. None starts once
	// stopped is true.
	running sync.WaitGroup
	stopped bool
	// again is true if everything has to load once more after the current load.
	again bool
}

var errStopping = errors.New("leavarr is stopping")

// changeLock is a mutex that nobody has to wait for longer than they want.
type changeLock chan struct{}

func (l changeLock) lock(ctx context.Context) error {
	select {
	case l <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l changeLock) unlock() { <-l }

const (
	firstRetry = 5 * time.Minute
	lastRetry  = time.Hour
	// maxPartAge is how old a part may be when the failed connections work.
	maxPartAge = time.Hour
)

func retryDelay(failures int) time.Duration { return backOff(firstRetry, failures) }

// backOff doubles the time between retries, to be easy on servers that
// struggle.
func backOff(delay time.Duration, failures int) time.Duration {
	for ; failures > 1 && delay < lastRetry; failures-- {
		delay *= 2
	}
	return min(delay, lastRetry)
}

// NewLoader returns a loader for the connections, which keeps track of since
// when the rules match titles.
func NewLoader(connections []config.NamedConnection, list []rules.Rule, cache Cache) *Loader {
	return &Loader{
		connections: connections, rules: list, cache: cache,
		fetches: make(chan struct{}, posterFetches), changing: make(changeLock, 1),
		state: State{Statuses: []Status{}}, retryDelay: retryDelay,
	}
}

// savedLoad is a load as it is stored. Increase savedVersion when a change to
// it or to media.Snapshot makes older ones unusable.
type savedLoad struct {
	State
	Snapshot *media.Snapshot
}

const savedVersion = 5

// key identifies the connections that a stored load belongs to.
func (l *Loader) key() string {
	key := strconv.Itoa(savedVersion)
	for _, connection := range l.connections {
		key += fmt.Sprintf(" %q=%q", connection.FullName(), connection.URL)
	}
	return key
}

// Restore continues with the last complete load, so there is something to show
// while the connections load again.
func (l *Loader) Restore(ctx context.Context) error {
	key, data, err := l.cache.LastLoad(ctx)
	if err != nil {
		return fmt.Errorf("read the last load: %w", err)
	}
	if key != l.key() {
		return nil
	}
	var saved savedLoad
	if err := json.Unmarshal(data, &saved); err != nil {
		return fmt.Errorf("read the last load: %w", err)
	}
	state := saved.State
	state.Snapshot, state.restored = saved.Snapshot, true
	return l.set(ctx, state)
}

// set replaces the result with a new one, to which it adds the links made by
// hand, the protections and the countdowns.
func (l *Loader) set(ctx context.Context, state State) error {
	if err := l.changing.lock(ctx); err != nil {
		return err
	}
	defer l.changing.unlock()
	loaded := state.Snapshot
	if state.usable() {
		if err := l.clearVotes(ctx, state); err != nil {
			return fmt.Errorf("clear old votes: %w", err)
		}
	}
	complete, err := l.complete(ctx, state, loaded)
	if err != nil {
		return err
	}
	state.Snapshot = complete
	posters := postersOf(loaded)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.state, l.loaded, l.posters = state, loaded, posters
	return nil
}

// clearVotes removes the votes from before this load for titles of which it shows
// no copy, whoever deleted them. They were about files that are gone.
func (l *Loader) clearVotes(ctx context.Context, state State) error {
	votes, err := l.cache.Votes(ctx)
	if err != nil || len(votes) == 0 {
		return err
	}
	var copies [][]string
	for _, title := range state.Snapshot.Titles {
		if title.HasCopy() {
			copies = append(copies, title.Keys())
		}
	}
	var old []int64
	for _, vote := range votes {
		if vote.At.Before(state.since) && !slices.ContainsFunc(copies, func(keys []string) bool {
			return media.Relate(keys, vote.Keys) == media.SameTitle
		}) {
			old = append(old, vote.ID)
		}
	}
	if len(old) == 0 {
		return nil
	}
	return l.cache.ClearVotes(ctx, old)
}

func (l *Loader) complete(ctx context.Context, state State, loaded *media.Snapshot) (*media.Snapshot, error) {
	signedIn, links, err := l.cache.Accounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the linked accounts: %w", err)
	}
	protections, err := l.cache.Protections(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the protections: %w", err)
	}
	snapshot := loaded.Linked(slices.Concat(signedIn, links))
	snapshot.Protect(protections)
	groups, err := l.cache.Groups(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the groups: %w", err)
	}
	members := map[string][]string{}
	for _, group := range groups {
		members[group.Name] = group.Members
	}
	snapshot.SetGroups(members)
	deleted, err := l.cache.Deleted(ctx)
	if err != nil {
		return nil, fmt.Errorf("read what was deleted: %w", err)
	}
	snapshot.SetRemoved(deleted)
	votes, err := l.cache.Votes(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the votes: %w", err)
	}
	snapshot.SetVotes(votes)
	countdowns, err := l.cache.Countdowns(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the countdowns: %w", err)
	}
	// With missing or old data, it isn't sure what the rules match.
	// PostgreSQL doesn't store nanoseconds.
	now := time.Now().Truncate(time.Second)
	if len(state.Failed()) == 0 && !state.restored {
		before := countdowns
		countdowns = rules.Count(l.rules, snapshot, before, now)
		if !maps.EqualFunc(before, countdowns, time.Time.Equal) {
			if err := l.cache.SaveCountdowns(ctx, countdowns); err != nil {
				return nil, fmt.Errorf("store the countdowns: %w", err)
			}
		}
	}
	rules.SetSince(l.rules, snapshot, countdowns, now)
	return snapshot, nil
}

func (l *Loader) save(ctx context.Context, state State) error {
	data, err := json.Marshal(savedLoad{state, state.Snapshot})
	if err != nil {
		return err
	}
	return l.cache.SaveLoad(ctx, l.key(), data, slices.Collect(maps.Keys(postersOf(state.Snapshot))))
}

// State returns the last result.
func (l *Loader) State() State {
	l.mu.Lock()
	defer l.mu.Unlock()
	state := l.state
	state.Progress = slices.Clone(state.Progress)
	return state
}

func (l *Loader) report(index int, change func(*Progress)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change(&l.state.Progress[index])
}

// Load loads everything again, unless that is already happening. If it fails,
// the connections that failed load again after a while.
func (l *Loader) Load(ctx context.Context) { l.load(ctx, false) }

// LoadAgain loads everything, also if that is already happening: then it starts
// once more afterwards. It doesn't wait.
func (l *Loader) LoadAgain(ctx context.Context) {
	l.mu.Lock()
	l.again = true
	l.mu.Unlock()
	go l.Load(ctx)
}

// begin counts something that Stop waits for, unless Leavarr is stopping.
func (l *Loader) begin() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.stopped {
		l.running.Add(1)
	}
	return !l.stopped
}

func (l *Loader) load(ctx context.Context, onlyFailed bool) {
	if !l.begin() {
		return
	}
	defer l.running.Done()
	for more := true; more; onlyFailed = false {
		ok, started := l.loadParts(ctx, onlyFailed)
		if !started {
			return
		}
		for _, do := range l.afterLoad {
			do(ctx, ok)
		}
		l.mu.Lock()
		more = l.again && !l.stopped && ctx.Err() == nil
		l.mu.Unlock()
	}
}

// Stop keeps new loads from starting, and waits until what is running has
// finished, with removals and messages. It returns false if that takes longer
// than the context allows.
func (l *Loader) Stop(ctx context.Context) bool {
	l.mu.Lock()
	l.stopped = true
	if l.retry != nil {
		l.retry.Stop()
	}
	l.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.running.Wait()
		if l.notifier != nil {
			l.notifier.sending.Wait()
		}
		if l.webhooks != nil {
			l.webhooks.sending.Wait()
		}
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// loadParts returns whether every connection has loaded. It starts nothing while
// another load is running.
func (l *Loader) loadParts(ctx context.Context, onlyFailed bool) (ok, started bool) {
	l.mu.Lock()
	if l.state.Loading {
		l.mu.Unlock()
		return false, false
	}
	l.state.Loading, l.again = true, l.again && onlyFailed
	if l.retry != nil {
		l.retry.Stop()
	}
	if !onlyFailed || l.parts == nil {
		l.parts, l.partsAt = make([]*part, len(l.connections)), time.Now()
	}
	parts, partsAt := slices.Clone(l.parts), l.partsAt
	l.mu.Unlock()

	mixed := slices.ContainsFunc(parts, func(p *part) bool { return p != nil })
	failed := l.fetch(ctx, parts)
	if !slices.Contains(parts, nil) && time.Since(partsAt) > maxPartAge {
		clear(parts)
		partsAt, mixed = time.Now(), false
		failed = l.fetch(ctx, parts)
	}
	err := l.use(ctx, parts, failed, State{since: partsAt, mixed: mixed})
	if err != nil {
		// Without the links and protections, a title could leave by mistake.
		slog.Error("can't use the loaded data", "error", err)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.state.Loading, l.state.Progress = false, nil
	if err == nil && len(failed) == 0 {
		l.parts, l.failures, l.state.RetryAt = nil, 0, time.Time{}
		return true, true
	}
	if err != nil {
		// What was there before is still shown, but nothing is removed with it.
		l.state.mixed, l.state.since = true, partsAt
	}
	l.parts, l.partsAt = parts, partsAt
	if ctx.Err() != nil {
		return false, true
	}
	l.failures++
	l.state.Failures = l.failures
	delay := l.retryDelay(l.failures)
	l.state.RetryAt = time.Now().Add(delay)
	l.retry = time.AfterFunc(delay, func() {
		if ctx.Err() == nil {
			l.load(ctx, true)
		}
	})
	return false, true
}

// fetch loads the parts that aren't there and returns the errors of those that
// fail, by index.
func (l *Loader) fetch(ctx context.Context, parts []*part) map[int]error {
	l.mu.Lock()
	l.state.Progress = make([]Progress, len(l.connections))
	for i, connection := range l.connections {
		l.state.Progress[i] = Progress{Label: media.ServiceName(connection.FullName()), Done: parts[i] != nil}
	}
	l.mu.Unlock()

	errs := make([]error, len(l.connections))
	var group sync.WaitGroup
	for i, connection := range l.connections {
		if parts[i] != nil {
			continue
		}
		group.Go(func() {
			name := connection.FullName()
			parts[i], errs[i] = loaders[connection.Kind](ctx, name, connection.Connection, env{l.cache, func(views int) {
				l.report(i, func(p *Progress) { p.Views = views })
			}})
			l.report(i, func(p *Progress) { p.Done = true })
			if errs[i] != nil {
				parts[i] = nil
				slog.Warn("connection failed", "connection", name, "error", errs[i])
			}
		})
	}
	group.Wait()
	failed := map[int]error{}
	for i, err := range errs {
		if err != nil {
			failed[i] = err
		}
	}
	return failed
}

// use combines the parts and replaces the last result. The state says how they
// were loaded.
func (l *Loader) use(ctx context.Context, parts []*part, failed map[int]error, state State) error {
	sources, warnings := combine(l.connections, parts)
	l.mu.Lock()
	before := l.loaded
	l.mu.Unlock()
	sources.Former = before.ItemIDs()
	snapshot, conflicts := media.BuildWithConflicts(sources)
	statuses := make([]Status, len(l.connections))
	for i, connection := range l.connections {
		name := connection.FullName()
		if ids := conflicts[name]; len(ids) > 0 {
			if err := l.rememberConflicts(ctx, name+" "+connection.URL, ids); err != nil {
				return fmt.Errorf("store conflicting episode numbers for %s: %w", name, err)
			}
		}
		statuses[i] = Status{Name: name, Label: media.ServiceName(name)}
		if p := parts[i]; p != nil {
			statuses[i].OK, statuses[i].Version = true, p.version
			statuses[i].Summary, statuses[i].Warnings = p.summary(), slices.Concat(p.warnings, warnings[i])
		} else {
			statuses[i].Error = failed[i].Error()
		}
	}
	slog.Info("loaded connections", "titles", len(snapshot.Titles), "unplaced_plays", snapshot.UnplacedPlays)

	state.LoadedAt, state.Statuses = time.Now(), statuses
	state.Snapshot, state.UnplacedPlays = snapshot, snapshot.UnplacedPlays
	if len(failed) == 0 {
		l.addEpisodes(ctx, snapshot)
		l.addNumbers(ctx, snapshot)
		if err := l.save(ctx, state); err != nil {
			slog.Warn("can't store the loaded data", "error", err)
		}
	}
	state.Loading = true
	return l.set(ctx, state)
}

// addEpisodes asks the media servers for the episodes of the series that rules
// could delete there, also of the copies that would stay. A series stays if that
// fails, since it then looks changed.
func (l *Loader) addEpisodes(ctx context.Context, snapshot *media.Snapshot) {
	for _, title := range snapshot.Titles {
		if title.Kind != media.Series || !slices.ContainsFunc(l.rules, func(rule rules.Rule) bool { return len(rule.DeletesOnServers(title)) > 0 }) {
			continue
		}
		for i := range title.Library {
			item := &title.Library[i]
			c, kind, err := clientOf(l.connections, item.Server)
			if err == nil {
				item.Files, err = c.episodeFiles(ctx, kind, item.ID)
			}
			if err != nil {
				item.Files = []string{"unknown"}
				slog.Warn("can't list the episodes of a series", "title", title.Name, "connection", item.Server, "error", err)
			}
		}
	}
}

// addNumbers asks the media servers how they number the episodes of the series
// for which that matters to a rule. If that fails, it isn't known.
func (l *Loader) addNumbers(ctx context.Context, snapshot *media.Snapshot) {
	for _, title := range snapshot.Titles {
		var servers []string
		for i := range l.rules {
			servers = append(servers, l.rules[i].NeedsEpisodes(title)...)
		}
		for i := range title.Library {
			item := &title.Library[i]
			if !slices.Contains(servers, item.Server) {
				continue
			}
			c, kind, err := clientOf(l.connections, item.Server)
			if err == nil {
				item.Episodes, err = c.episodeNumbers(ctx, kind, item.ID)
			}
			if err != nil {
				item.Episodes = nil
				slog.Warn("can't see how the episodes of a series are numbered", "title", title.Name, "connection", item.Server, "error", err)
			}
		}
	}
}

// episodeNumbers returns the episodes of a series on a media server.
func (c *client) episodeNumbers(ctx context.Context, kind, id string) (map[media.EpisodeKey]bool, error) {
	episodes := map[media.EpisodeKey]bool{}
	if kind == "plex" {
		err := c.plexItems(ctx, plexPath(id)+"/allLeaves", url.Values{}, func(m plexItem) {
			episodes[media.EpisodeKey{Season: numberOf(m.ParentIndex), Episode: numberOf(m.Index)}] = true
		})
		return episodes, err
	}
	err := c.jellyfinItems(ctx, url.Values{"parentId": {id}, "includeItemTypes": {"Episode"}}, func(i jellyfinItem) {
		// Those have no file.
		if i.LocationType == "Virtual" {
			return
		}
		first := numberOf(i.IndexNumber)
		last := first
		if i.IndexNumberEnd != nil {
			last = max(first, *i.IndexNumberEnd)
		}
		for episode := first; episode <= last; episode++ {
			episodes[media.EpisodeKey{Season: numberOf(i.ParentIndexNumber), Episode: episode}] = true
		}
	})
	return episodes, err
}

func (p *part) summary() string {
	plays := 0
	for _, source := range p.watch {
		plays += len(source.plays)
	}
	managed := "movie"
	if len(p.managed) > 0 && p.managed[0].Kind == media.Series {
		managed = "series"
	}
	for _, count := range []struct {
		n         int
		one, many string
	}{
		{len(p.library), "title", "titles in " + strings.Join(p.libraries, ", ")},
		{len(p.managed), managed, strings.TrimSuffix(managed, "s") + "s"},
		{len(p.requests), "request", "requests"},
		{len(p.torrents), "torrent", "torrents"},
		{plays, "view", "views"},
	} {
		if count.n == 1 {
			return "1 " + count.one
		}
		if count.n > 0 {
			return thousands(count.n) + " " + count.many
		}
	}
	return "Nothing found"
}

// thousands writes a number with commas, such as 32,618.
func thousands(n int) string {
	text := strconv.Itoa(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// combine also returns warnings about the parts, by index.
func combine(connections []config.NamedConnection, parts []*part) (media.Sources, map[int][]string) {
	warnings := map[int][]string{}
	src := media.Sources{Covered: map[string]bool{}, Libraries: map[string][]string{}}
	for i, p := range parts {
		if connections[i].Kind == "qbittorrent" {
			src.HasTorrents = true
		}
		if p == nil {
			continue
		}
		src.Library = append(src.Library, p.library...)
		src.Libraries[connections[i].FullName()] = p.libraries
		src.Managed = append(src.Managed, p.managed...)
		src.Requests = append(src.Requests, p.requests...)
		src.Torrents = append(src.Torrents, p.torrents...)
		src.Links = append(src.Links, p.links...)
		for _, source := range p.watch {
			server := findServer(source, p.watch, connections)
			if server == "" {
				warnings[i] = append(warnings[i], fmt.Sprintf("can't tell which connection its server %q is, give only the connection the same name", source.name))
				continue
			}
			src.Covered[server] = true
			for _, play := range source.plays {
				play.Server, play.Source = server, connections[i].FullName()
				src.Plays = append(src.Plays, play)
			}
		}
	}
	return src, warnings
}

// findServer returns the connection of the media server that a watch source
// reports on. Tracearr doesn't give the server's own ID, so its servers are
// matched by name, or by kind if there is only one of that kind.
func findServer(source watchSource, siblings []watchSource, connections []config.NamedConnection) string {
	var sameKind []config.NamedConnection
	sameName := 0
	for _, sibling := range siblings {
		if sibling.kind == source.kind && strings.EqualFold(sibling.name, source.name) {
			sameName++
		}
	}
	if sameName > 1 {
		return ""
	}
	var named []string
	for _, connection := range connections {
		if connection.Kind == source.kind {
			if strings.EqualFold(connection.Name, source.name) {
				named = append(named, connection.FullName())
			}
			sameKind = append(sameKind, connection)
		}
	}
	if len(named) == 1 {
		return named[0]
	}
	reported := 0
	for _, sibling := range siblings {
		if sibling.kind == source.kind {
			reported++
		}
	}
	if len(sameKind) == 1 && reported == 1 {
		return sameKind[0].FullName()
	}
	return ""
}
