package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// User is a person who is signed in.
type User struct {
	// Account is the account they signed in with, such as "plex:42".
	Account string
	Name    string
	Admin   bool
	// Libraries has the libraries they can open, such as "plex/main/1", or
	// "jellyfin/main/*" for all of a server. It is empty for admins, who see
	// everything.
	Libraries []string
}

// Session is a sign-in in one browser.
type Session struct {
	User
	// RenewAt is when the session must be renewed, or zero if it can't be.
	RenewAt time.Time
	// PlexID and PlexKey belong to the browser's own sign-in at Plex.
	PlexID  string
	PlexKey []byte
	// Policy says which settings decided about the sign-in. The session ends
	// when they change.
	Policy string
}

// ClientID returns the ID that this installation uses at Jellyfin.
func (s *Store) ClientID(ctx context.Context) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, "SELECT client_id::text FROM installation").Scan(&id)
	return id, err
}

// StartSignIn stores a sign-in that isn't finished, by the hash of its token.
func (s *Store) StartSignIn(ctx context.Context, hash, data []byte, expires time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM sign_ins WHERE expires_at < now()"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO sign_ins (hash, data, expires_at) VALUES ($1, $2, $3)", hash, data, expires)
		return err
	})
}

// TakeSignIn returns what StartSignIn stored and removes it, so it only works
// once. It returns false if there is nothing.
func (s *Store) TakeSignIn(ctx context.Context, hash []byte) ([]byte, bool, error) {
	var data []byte
	err := s.pool.QueryRow(ctx, "WITH taken AS (DELETE FROM sign_ins WHERE hash = $1 RETURNING data, expires_at) SELECT data FROM taken WHERE expires_at > now()", hash).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return data, err == nil, err
}

// SaveSession stores a session by the hash of its token, and remembers the
// account.
func (s *Store) SaveSession(ctx context.Context, hash []byte, session Session, expires time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE expires_at < now()"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO accounts (key, name) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET name = excluded.name`, session.Account, session.Name); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO sessions (hash, account, name, admin, expires_at, renew_at, plex_id, plex_key, libraries, policy)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			hash, session.Account, session.Name, session.Admin, expires, orNull(session.RenewAt), session.PlexID, session.PlexKey, append([]string{}, session.Libraries...), session.Policy)
		return err
	})
}

// RenewSession updates a session, unless it ended in the meantime. If expires is
// zero, it ends when it already would.
func (s *Store) RenewSession(ctx context.Context, hash []byte, user User, renew, expires time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE sessions SET account = $2, name = $3, admin = $4, renew_at = $5, expires_at = coalesce($6, expires_at), libraries = $7 WHERE hash = $1",
		hash, user.Account, user.Name, user.Admin, orNull(renew), orNull(expires), append([]string{}, user.Libraries...))
	return err
}

const sessionColumns = "account, name, admin, renew_at, plex_id, plex_key, libraries, policy"

// Session returns a session. It returns false if there is none.
func (s *Store) Session(ctx context.Context, hash []byte) (Session, bool, error) {
	return scanSession(s.pool.QueryRow(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE hash = $1 AND expires_at > now()", hash))
}

// DeleteSession ends a session and returns it. It returns false if there is none.
func (s *Store) DeleteSession(ctx context.Context, hash []byte) (Session, bool, error) {
	return scanSession(s.pool.QueryRow(ctx, "DELETE FROM sessions WHERE hash = $1 RETURNING "+sessionColumns, hash))
}

func scanSession(row pgx.Row) (Session, bool, error) {
	var session Session
	var renew *time.Time
	err := row.Scan(&session.Account, &session.Name, &session.Admin, &renew, &session.PlexID, &session.PlexKey, &session.Libraries, &session.Policy)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, false, nil
	}
	if renew != nil {
		session.RenewAt = *renew
	}
	return session, err == nil, err
}

func orNull(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}
