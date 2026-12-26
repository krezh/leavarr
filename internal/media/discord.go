package media

// DiscordUser is a Discord account that someone connected to get messages.
type DiscordUser struct {
	ID string
	// Account is the account they were signed in with.
	Account string
	Name    string
	// Refused is true if Discord doesn't let Leavarr message them.
	Refused bool
}
