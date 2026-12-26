// Package store keeps Leavarr's data in PostgreSQL.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/krezh/leavarr/internal/media"
)

const (
	startTimeout = time.Minute
	retryDelay   = 2 * time.Second
	// minConnections is enough for a removal while a change waits for it.
	minConnections = 3
	// migrationLock keeps two copies of Leavarr from migrating at once.
	migrationLock = 7_305_141
	// removalLock keeps two copies of Leavarr from removing titles at once.
	removalLock = 7_305_142
	// changeLock keeps protections, votes, groups and links as they are while a
	// title is removed.
	changeLock = 7_305_143
)

// migrations are applied in order. Released ones must never change.
var migrations = []string{`
	CREATE TABLE loads (
		id boolean PRIMARY KEY DEFAULT true CHECK (id),
		key text NOT NULL,
		data bytea NOT NULL
	);
	CREATE TABLE play_syncs (
		source text PRIMARY KEY,
		since timestamptz NOT NULL,
		full_at timestamptz NOT NULL
	);
	CREATE TABLE plays (
		source text NOT NULL REFERENCES play_syncs ON DELETE CASCADE,
		id text NOT NULL,
		play json NOT NULL,
		PRIMARY KEY (source, id)
	);
	CREATE TABLE posters (
		id text PRIMARY KEY,
		type text NOT NULL,
		data bytea NOT NULL
	);
`, `
	ALTER TABLE play_syncs ADD COLUMN cursor text NOT NULL DEFAULT '';
`, `
	CREATE TABLE installation (
		id boolean PRIMARY KEY DEFAULT true CHECK (id),
		client_id uuid NOT NULL DEFAULT gen_random_uuid()
	);
	INSERT INTO installation DEFAULT VALUES;
	CREATE TABLE sign_ins (
		hash bytea PRIMARY KEY,
		data bytea NOT NULL,
		expires_at timestamptz NOT NULL
	);
	CREATE TABLE sessions (
		hash bytea PRIMARY KEY,
		account text NOT NULL,
		name text NOT NULL,
		admin boolean NOT NULL,
		expires_at timestamptz NOT NULL
	);
`, `
	ALTER TABLE sessions
		ADD COLUMN renew_at timestamptz,
		ADD COLUMN plex_id text NOT NULL DEFAULT '',
		ADD COLUMN plex_key bytea;
`, `
	CREATE TABLE accounts (
		key text PRIMARY KEY,
		name text NOT NULL
	);
	INSERT INTO accounts SELECT DISTINCT ON (account) account, name FROM sessions ORDER BY account, expires_at DESC;
	CREATE TABLE links (
		key text PRIMARY KEY,
		person text NOT NULL
	);
`, `
	CREATE TABLE groups (
		name text PRIMARY KEY,
		permissions text[] NOT NULL DEFAULT '{}'
	);
	CREATE UNIQUE INDEX ON groups (lower(name));
	CREATE TABLE members (
		group_name text REFERENCES groups ON DELETE CASCADE,
		key text,
		PRIMARY KEY (group_name, key)
	);
	CREATE TABLE permissions (
		key text PRIMARY KEY,
		permissions text[] NOT NULL
	);
`, `
	CREATE TABLE protections (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		keys text[] NOT NULL,
		name text NOT NULL,
		season int,
		episode int CHECK (episode IS NULL OR season IS NOT NULL),
		until timestamptz,
		account text NOT NULL,
		by_name text NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now()
	);
	ALTER TABLE sessions ADD COLUMN libraries text[] NOT NULL DEFAULT '{}';
	-- Find out which libraries people can open.
	UPDATE sessions SET renew_at = now() WHERE NOT admin AND plex_id <> '';
	DELETE FROM sessions WHERE NOT admin AND plex_id = '';
`, `
	ALTER TABLE protections
		ADD COLUMN duration text NOT NULL DEFAULT '',
		ADD COLUMN state text NOT NULL DEFAULT 'approved' CHECK (state IN ('approved', 'pending', 'denied')),
		ADD COLUMN decided_by text NOT NULL DEFAULT '',
		ADD COLUMN reason text NOT NULL DEFAULT '';
`, `
	CREATE TABLE countdowns (
		rule  text NOT NULL,
		key   text NOT NULL,
		since timestamptz NOT NULL,
		PRIMARY KEY (rule, key)
	);
`, `
	CREATE TABLE votes (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		keys text[] NOT NULL,
		account text NOT NULL,
		by_name text NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now()
	);
`, `
	CREATE TABLE removals (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		keys text[] NOT NULL,
		name text NOT NULL,
		year int NOT NULL,
		kind text NOT NULL,
		rule text NOT NULL,
		why text NOT NULL,
		size bigint NOT NULL,
		steps text[] NOT NULL,
		error text NOT NULL,
		removed_at timestamptz NOT NULL DEFAULT now()
	);
	CREATE TABLE removal_settings (
		id boolean PRIMARY KEY DEFAULT true CHECK (id),
		paused boolean NOT NULL DEFAULT false
	);
	INSERT INTO removal_settings DEFAULT VALUES;
`, `
	ALTER TABLE removals ADD COLUMN requested_from text NOT NULL DEFAULT '', ADD COLUMN requested_again timestamptz;
	CREATE TABLE collected (
		server text NOT NULL,
		collection text NOT NULL,
		item text NOT NULL,
		PRIMARY KEY (server, collection, item)
	);
`, `
	CREATE TABLE notices (
		channel text NOT NULL,
		key text NOT NULL,
		sent_at timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (channel, key)
	);
`, `
	ALTER TABLE removals ADD COLUMN in_seerr boolean NOT NULL DEFAULT false;
`, `
	CREATE TABLE inbox (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		key text NOT NULL,
		account text NOT NULL,
		kind text NOT NULL,
		heading text NOT NULL,
		text text NOT NULL,
		title text NOT NULL,
		at timestamptz NOT NULL DEFAULT now(),
		settled_at timestamptz
	);
	CREATE INDEX ON inbox (account, id);
	CREATE INDEX ON inbox (key) WHERE settled_at IS NULL;
	CREATE TABLE inbox_seen (
		account text PRIMARY KEY,
		id bigint NOT NULL
	);
`, `
	CREATE TABLE drawn_posters (
		server text NOT NULL,
		item text NOT NULL,
		source text NOT NULL,
		locked boolean NOT NULL,
		drawn text[] NOT NULL,
		look text NOT NULL,
		tag text NOT NULL,
		type text NOT NULL,
		original bytea NOT NULL,
		PRIMARY KEY (server, item)
	);
`, `
	CREATE TABLE discord_users (
		id text PRIMARY KEY,
		account text NOT NULL UNIQUE,
		name text NOT NULL,
		refused boolean NOT NULL
	);
`, `
	CREATE TABLE api_keys (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		name text NOT NULL,
		hash bytea NOT NULL UNIQUE,
		used_at timestamptz
	);
	CREATE UNIQUE INDEX ON api_keys (lower(name));
	-- What webhooks still have to get.
	CREATE TABLE deliveries (
		id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		webhook text NOT NULL,
		body bytea NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now()
	);
`, `
	ALTER TABLE removals ADD COLUMN deleted boolean NOT NULL DEFAULT false;
	UPDATE removals SET deleted = EXISTS (SELECT FROM unnest(steps) AS step WHERE step LIKE 'Deleted %');
`, `
	-- The manager and episodes of older removals aren't known.
	ALTER TABLE removals ADD COLUMN manager text, ADD COLUMN episodes text[] NOT NULL DEFAULT '{}', ADD COLUMN seen_at timestamptz;
	ALTER TABLE sessions ADD COLUMN policy text NOT NULL DEFAULT '';
`, `
	ALTER TABLE protections
		DROP CONSTRAINT protections_state_check,
		ADD CONSTRAINT protections_state_check CHECK (state IN ('approved', 'pending', 'denied', 'dismissed'));
`, `
	-- Plays without the number of a season or an episode were stored with 0. This
	-- lets the next load fetch all plays again.
	UPDATE play_syncs SET full_at = '2000-01-01' WHERE full_at > '2000-01-01';
`, `
	-- It isn't known in which collections these were.
	DELETE FROM collected;
	ALTER TABLE collected ADD COLUMN collection_id text NOT NULL, ADD COLUMN keys text[] NOT NULL;
	ALTER TABLE removals ADD COLUMN seerr_failed_at timestamptz;
`, `
	-- Plays were stored without their start.
	UPDATE play_syncs SET full_at = '2000-01-01' WHERE full_at > '2000-01-01';
`, `
	-- Plays were stored without the server's own ID of the episode.
	UPDATE play_syncs SET full_at = '2000-01-01' WHERE full_at > '2000-01-01';
`}

// Store is a connection to the database.
type Store struct {
	pool *pgxpool.Pool
	// changing lets one change at a time wait for a removal, so that waiting
	// changes can't take every connection that the removal needs.
	changing chan struct{}
}

// Sync says how far the plays of a source were fetched.
type Sync struct {
	// Since is where the next fetch starts.
	Since time.Time
	// FullAt is when everything was last fetched, or zero if the first fetch
	// hasn't finished.
	FullAt time.Time
	// Cursor is where the first fetch continues.
	Cursor string
}

// Image is a stored picture.
type Image struct {
	Type string
	Data []byte
}

// Open connects to the database and brings its tables up to date. It waits a
// while for the database to start. URL is called for every new connection, so
// a changed password is picked up.
func Open(ctx context.Context, url func() (string, error)) (*Store, error) {
	parse := func() (*pgxpool.Config, error) {
		text, err := url()
		if err != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
		parsed, err := pgxpool.ParseConfig(text)
		if err != nil {
			// The error can contain the password.
			return nil, errors.New("database: the url must look like postgres://user:password@host:5432/name")
		}
		return parsed, nil
	}
	options, err := parse()
	if err != nil {
		return nil, err
	}
	options.MaxConns = max(options.MaxConns, minConnections)
	options.BeforeConnect = func(_ context.Context, connection *pgx.ConnConfig) error {
		current, err := parse()
		if err != nil {
			return err
		}
		connection.User, connection.Password = current.ConnConfig.User, current.ConnConfig.Password
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, options)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	s := &Store{pool, make(chan struct{}, 1)}
	for deadline := time.Now().Add(startTimeout); ; {
		err := s.migrate(ctx)
		if err == nil {
			return s, nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			pool.Close()
			return nil, fmt.Errorf("database: %w", err)
		}
		slog.Warn("waiting for the database", "error", err)
		select {
		case <-ctx.Done():
		case <-time.After(retryDelay):
		}
	}
}

// Close closes all connections.
func (s *Store) Close() { s.pool.Close() }

func (s *Store) migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrationLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS migrations (number int PRIMARY KEY)"); err != nil {
			return err
		}
		var done int
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(number), 0) FROM migrations").Scan(&done); err != nil {
			return err
		}
		if done > len(migrations) {
			return errors.New("it was used by a newer version of Leavarr")
		}
		for i := done; i < len(migrations); i++ {
			if _, err := tx.Exec(ctx, migrations[i]); err != nil {
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO migrations VALUES ($1)", i+1); err != nil {
				return err
			}
		}
		return nil
	})
}

// LastLoad returns what SaveLoad stored, or an empty key if there is nothing.
func (s *Store) LastLoad(ctx context.Context) (key string, data []byte, err error) {
	err = s.pool.QueryRow(ctx, "SELECT key, data FROM loads").Scan(&key, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil
	}
	return key, data, err
}

// SaveLoad stores the result of loading the connections, and removes posters
// other than the given ones. Key says what the data belongs to.
func (s *Store) SaveLoad(ctx context.Context, key string, data []byte, posters []string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO loads (key, data) VALUES ($1, $2)
			ON CONFLICT (id) DO UPDATE SET key = excluded.key, data = excluded.data`, key, data); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM posters WHERE NOT id = ANY($1)", append([]string{}, posters...))
		return err
	})
}

// Plays returns the stored plays of a source by ID.
func (s *Store) Plays(ctx context.Context, source string) (map[string]media.Play, Sync, error) {
	var sync Sync
	plays := map[string]media.Play{}
	err := s.pool.QueryRow(ctx, "SELECT since, full_at, cursor FROM play_syncs WHERE source = $1", source).Scan(&sync.Since, &sync.FullAt, &sync.Cursor)
	if errors.Is(err, pgx.ErrNoRows) {
		return plays, Sync{}, nil
	}
	if err != nil {
		return nil, Sync{}, err
	}
	rows, err := s.pool.Query(ctx, "SELECT id, play FROM plays WHERE source = $1", source)
	if err != nil {
		return nil, Sync{}, err
	}
	var id string
	var data []byte
	_, err = pgx.ForEachRow(rows, []any{&id, &data}, func() error {
		var play media.Play
		if err := json.Unmarshal(data, &play); err != nil {
			return err
		}
		plays[id] = play
		return nil
	})
	return plays, sync, err
}

// SavePlays adds or updates plays of a source. With replace, it first removes
// the plays that are already stored.
func (s *Store) SavePlays(ctx context.Context, source string, plays map[string]media.Play, sync Sync, replace bool) error {
	ids := make([]string, 0, len(plays))
	texts := make([]string, 0, len(plays))
	for id, play := range plays {
		data, err := json.Marshal(play)
		if err != nil {
			return err
		}
		ids, texts = append(ids, id), append(texts, string(data))
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO play_syncs (source, since, full_at, cursor) VALUES ($1, $2, $3, $4)
			ON CONFLICT (source) DO UPDATE SET since = excluded.since, full_at = excluded.full_at, cursor = excluded.cursor`,
			source, sync.Since, sync.FullAt, sync.Cursor); err != nil {
			return err
		}
		if replace {
			if _, err := tx.Exec(ctx, "DELETE FROM plays WHERE source = $1", source); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO plays SELECT $1, id, play::json FROM unnest($2::text[], $3::text[]) AS p (id, play)
			ON CONFLICT (source, id) DO UPDATE SET play = excluded.play`, source, ids, texts)
		return err
	})
}

// Poster returns a stored poster. It returns false if there is none.
func (s *Store) Poster(ctx context.Context, id string) (Image, bool, error) {
	var image Image
	err := s.pool.QueryRow(ctx, "SELECT type, data FROM posters WHERE id = $1", id).Scan(&image.Type, &image.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return Image{}, false, nil
	}
	return image, err == nil, err
}

// SavePoster stores a poster.
func (s *Store) SavePoster(ctx context.Context, id string, image Image) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO posters (id, type, data) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET type = excluded.type, data = excluded.data`, id, image.Type, image.Data)
	return err
}
