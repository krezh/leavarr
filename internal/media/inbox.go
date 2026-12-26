package media

import "time"

// The kinds of notifications in Leavarr.
const (
	InboxLeaving    = "leaving"
	InboxEnding     = "ending"
	InboxApproved   = "approved"
	InboxDenied     = "denied"
	InboxRequested  = "requested"
	InboxLimit      = "limit"
	InboxRemoval    = "removal"
	InboxConnection = "connection"
)

// InboxItem is a notification that someone sees in Leavarr.
type InboxItem struct {
	ID int64
	// Key says what it is about, so that it can be settled.
	Key string
	// Account is who gets it. It is empty if all admins do.
	Account string
	Kind    string
	Heading string
	Text    string
	// Title is the key of the title that it links to, if it does.
	Title string
	At    time.Time
	// SettledAt is when it was over, such as when a connection worked again.
	SettledAt time.Time
	// New is true until they have seen it.
	New bool
}
