// Package media combines what the connected services know about each title.
package media

import "time"

// Kind is the kind of a title.
type Kind string

// The supported kinds.
const (
	Movie  Kind = "movie"
	Series Kind = "series"
)

// IDs identify a title across services. Zero values are unknown.
type IDs struct {
	TMDB int
	TVDB int
	IMDB string
}

// LibraryItem is a title on a media server.
type LibraryItem struct {
	Server    string
	Libraries []string
	// Sections has the server's own IDs of the libraries, in the same order.
	Sections []string
	ID       string
	Kind     Kind
	Title    string
	Year     int
	IDs      IDs
	Added    time.Time
	Released time.Time
	Genres   []string
	Rating   float64
	Size     int64
	// Files identifies the files of a movie, each as its ID, a colon and its size.
	// Of a series it has the episodes with theirs, but only if a rule could delete
	// it there.
	Files []string
	// OnDisk has the names of the files of a movie, or of the folders of a
	// series, as DiskName returns them.
	OnDisk      []string
	Resolution  string
	Collections []string
	Labels      []string
	// Poster identifies the poster, and changes with it. Empty means none.
	Poster string
	// Seasons has the seasons of a series, by number.
	Seasons map[int]LibrarySeason
	// Episodes has how the server numbers the episodes of a series, by its own ID
	// of each file.
	Episodes map[string][]EpisodeKey `json:",omitempty"`
	// EpisodeSizes has the sizes of the files of each, with 0 if one isn't known.
	// It is only there for Build.
	EpisodeSizes map[string][]int64 `json:"-"`
}

// LibrarySeason is a season on a media server.
type LibrarySeason struct{ ID, Poster string }

// EpisodeKey identifies an episode within its series.
type EpisodeKey struct{ Season, Episode int }

// NoNumber is the season or episode of a play if its source doesn't know it.
// Season 0 has the specials.
const NoNumber = -1

// Numbered reports whether it is surely known which episode it is. Some sources
// say 0 if they don't know the number.
func (e EpisodeKey) Numbered() bool { return e.Season >= 0 && e.Episode > 0 }

// ManagedItem is a title in Sonarr or Radarr.
type ManagedItem struct {
	Manager string
	// ID is the manager's own ID, and FileID that of a movie's file.
	ID, FileID int
	FileSize   int64
	// OnDisk is the name of a movie's file or a series' folder, as DiskName
	// returns it.
	OnDisk   string
	Kind     Kind
	Title    string
	Year     int
	IDs      IDs
	HasFiles bool
	// Added is when the manager got the title, which stays the same when files
	// are replaced.
	Added            time.Time
	Downloaded       time.Time
	LastEpisodeAdded time.Time
	// NextEpisode is when the next monitored episode airs, if it is known.
	NextEpisode time.Time
	Released    time.Time
	Size        int64
	Resolution  string
	Genres      []string
	Rating      float64
	Tags        []string
	// WaitingTags has the tags that rules only give titles while they wait. They
	// aren't among the others, so that they don't change what a rule matches.
	WaitingTags    []string `json:",omitempty"`
	QualityProfile string
	Monitored      bool
	Status         string
	Episodes       map[EpisodeKey]bool
	Downloads      []string
	// DownloadsUnknown is true if Downloads could miss some.
	DownloadsUnknown bool `json:",omitempty"`
	// Files has the file of every episode, also of specials.
	Files map[EpisodeKey]EpisodeFile
	// Known has every episode, also those without a file.
	Known map[EpisodeKey]bool
}

// LastFileAdded returns when the newest file was added, or zero if any of the
// dates isn't known, since that one could be the newest.
func (m *ManagedItem) LastFileAdded() time.Time {
	var last time.Time
	for _, file := range m.Files {
		if file.Added.IsZero() {
			return time.Time{}
		}
		if file.Added.After(last) {
			last = file.Added
		}
	}
	return last
}

// EpisodeFile is a file of a series. Several episodes can be in one file.
type EpisodeFile struct {
	ID   int
	Size int64
	// EpisodeID is the manager's own ID of the episode.
	EpisodeID int
	Added     time.Time
}

// Account identifies a person on one service, such as "plex:123". Accounts
// that belong to the same person are listed together.
type Account struct {
	Keys []string
	Name string
}

// Request is a request in Seerr.
type Request struct {
	// Server is the Seerr connection.
	Server string
	Kind   Kind
	IDs    IDs
	At     time.Time
	By     Account
}

// Play is one viewing of a movie or episode.
type Play struct {
	Server string
	ItemID string
	Kind   Kind
	Title  string
	Year   int
	IDs    IDs
	By     Account
	// Start is zero if it isn't known. At is the end, or else the start.
	Start time.Time
	At    time.Time
	// Open is true if the end isn't known.
	Open    bool
	Percent float64
	Watched bool
	Episode EpisodeKey
	// EpisodeID is the server's own ID of the episode, or empty if it isn't known.
	EpisodeID string
	// PriorEpisodeIDs names the other IDs previously reported for this history entry.
	PriorEpisodeIDs []string `json:",omitempty"`
	// Renumbered means that the same history entry has had conflicting episode IDs or numbers.
	Renumbered bool
	// Earlier has what the same history entry said before about its title, and of
	// which other series the server said that the episode is.
	Earlier []Earlier `json:",omitempty"`
	// Source and HistoryID identify the cached row that reported it.
	Source, HistoryID string `json:"-"`
}

// Torrent is a torrent in qBittorrent.
type Torrent struct {
	Server   string
	Hash     string
	Seeding  bool
	SeedTime time.Duration
	Ratio    float64
}

// Sources is everything loaded from the services.
type Sources struct {
	Library  []LibraryItem
	Managed  []ManagedItem
	Requests []Request
	Plays    []Play
	Torrents []Torrent
	// Links lists accounts known to belong to the same person.
	Links []Account
	// Status tells which accounts were removed.
	Status []AccountStatus
	// Before is the last result, or nil if there is none.
	Before *Snapshot
	// At is when this was loaded, or zero for now.
	At time.Time
	// Partial is true if a connection is missing.
	Partial bool
	// Orphans has the episodes of series that a server didn't list, by series.
	Orphans []LibraryItem
	// Covered has the media servers with a source of watch data.
	Covered map[string]bool
	// Libraries has the names of the libraries on each server.
	Libraries map[string][]string
	// HasTorrents is true if a torrent client is connected.
	HasTorrents bool
}

// Person is someone who requested or watched something.
type Person struct {
	ID   string
	Name string
}

// TitleRequest is a request with the person resolved.
type TitleRequest struct {
	By     Person
	At     time.Time
	Server string
	// IDs are those of the title in Seerr.
	IDs IDs
	// Unclear is true if some of its IDs are of another title.
	Unclear bool `json:",omitempty"`
}

// TitlePlay is a play with the person resolved.
type TitlePlay struct {
	Server string
	By     Person
	// Start, At and Open are the same as in Play.
	Start   time.Time `json:",omitzero"`
	At      time.Time
	Open    bool `json:",omitempty"`
	Percent float64
	Watched bool
	Episode EpisodeKey
	// EpisodeID is the server's own ID of the episode, or empty if it isn't known.
	EpisodeID string `json:",omitempty"`
	// Replaced is true if the server has another file for the episode since then.
	Replaced bool `json:",omitempty"`
	// Item is the ID of the copy that was watched, or empty if that isn't known.
	Item string `json:",omitempty"`
	// Unclear is true if it could be of another title, or the same view as
	// another one.
	Unclear bool `json:",omitempty"`
	// Restart is true if it could be the rest of another view of the same person.
	// MarkRestarts sets it.
	Restart bool `json:"-"`
}

// Title is a movie or series with everything known about it.
type Title struct {
	Key      string
	Kind     Kind
	Name     string
	Year     int
	Library  []LibraryItem
	Managed  []ManagedItem
	Requests []TitleRequest
	Plays    []TitlePlay
	Torrents []Torrent
	// Doubles has the media servers with another entry that could be the same
	// title.
	Doubles []string `json:",omitempty"`
	// Protections are added by Snapshot.Protect.
	Protections []Protection `json:"-"`
	// Votes are added by Snapshot.SetVotes.
	Votes []TitleVote `json:"-"`
	// Since has when each rule started to match, by the name of the rule.
	Since map[string]time.Time `json:"-"`
	// PartSince has the same for seasons and episodes. The key is the suffix of
	// the part.
	PartSince map[RuleKey]time.Time `json:"-"`
	// Removed has what Leavarr deleted of it before. It is added by
	// Snapshot.SetRemoved.
	Removed []Removal `json:"-"`
}

// RuleKey is one of the keys of a title that a rule matches. For a part of a
// series, the key ends with the suffix of the part.
type RuleKey struct{ Rule, Key string }

// Snapshot is the combined state of all services at one time.
type Snapshot struct {
	Titles      []*Title
	Covered     map[string]bool
	HasTorrents bool
	// Libraries has the names of the libraries on each server.
	Libraries map[string][]string
	// Groups is set by SetGroups.
	Groups map[string][]Person `json:"-"`
	people *people
	// Accounts has every account that the services know.
	Accounts []Account
	// Removed is when accounts were removed, by their key. Rules still count what
	// those people did.
	Removed map[string]time.Time `json:",omitempty"`
	// Former has the IDs that items on the media servers had before, by the key of
	// the item, without those that it has now. The history of an episode has no
	// IDs of its series.
	Former map[string][]IDs `json:",omitempty"`
	// FormerPlaces has where episodes on the media servers were before, in the
	// same way.
	FormerPlaces map[string][]Place `json:",omitempty"`
	// MovedAt is when each of those was first somewhere else.
	MovedAt map[string]time.Time `json:",omitempty"`
	// ServerFiles has the files of the episodes, by their key.
	ServerFiles map[string]ServerFile `json:",omitempty"`
	// Links has the IDs that items could have been, by the key of the item.
	Links map[string]map[string]Link `json:",omitempty"`
	// Past links all keys that were ever of one title, or of two that could have
	// been the same. It has one of them for each of the others.
	Past map[string]string `json:",omitempty"`
	// UnplacedPlays counts plays of titles that aren't in any library.
	UnplacedPlays int
}
