package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// DrawnPoster is a poster on a media server that Leavarr replaced with one that
// has an icon.
type DrawnPoster struct {
	Server, Item string
	// Source is what Plex calls the original, or empty on Jellyfin.
	Source string
	// Locked is true if Plex may not replace the original by itself.
	Locked bool
	// Drawn has the SHA-1 of every poster that was drawn on the original. The
	// current one is among them, unless someone else changed the poster.
	Drawn []string
	// Look says what was drawn last. It is empty until the server has it.
	Look string
	// Tag is the media server's version of the poster with the icon, or empty
	// until a load has seen it.
	Tag string
}

// DrawnPosters returns every poster that has an icon.
func (s *Store) DrawnPosters(ctx context.Context) ([]DrawnPoster, error) {
	rows, err := s.pool.Query(ctx, "SELECT server, item, source, locked, drawn, look, tag FROM drawn_posters ORDER BY server, item")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[DrawnPoster])
}

// AddDrawnPoster keeps the original of a poster that gets an icon.
func (s *Store) AddDrawnPoster(ctx context.Context, p DrawnPoster, original Image) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO drawn_posters (server, item, source, locked, drawn, look, tag, type, original) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (server, item) DO UPDATE SET source = excluded.source, locked = excluded.locked, drawn = excluded.drawn,
			look = excluded.look, tag = excluded.tag, type = excluded.type, original = excluded.original`,
		p.Server, p.Item, p.Source, p.Locked, p.Drawn, p.Look, p.Tag, original.Type, original.Data)
	return err
}

// UpdateDrawnPoster stores what was drawn and keeps the original.
func (s *Store) UpdateDrawnPoster(ctx context.Context, p DrawnPoster) error {
	_, err := s.pool.Exec(ctx, "UPDATE drawn_posters SET drawn = $3, look = $4, tag = $5 WHERE server = $1 AND item = $2", p.Server, p.Item, p.Drawn, p.Look, p.Tag)
	return err
}

// Original is a poster without its icon.
type Original struct {
	Image
	// Tag is that of the DrawnPoster.
	Tag string
}

// OriginalPoster returns a poster without its icon. It returns false if the
// poster has none.
func (s *Store) OriginalPoster(ctx context.Context, server, item string) (Original, bool, error) {
	var original Original
	err := s.pool.QueryRow(ctx, "SELECT type, original, tag FROM drawn_posters WHERE server = $1 AND item = $2", server, item).Scan(&original.Type, &original.Data, &original.Tag)
	if errors.Is(err, pgx.ErrNoRows) {
		return Original{}, false, nil
	}
	return original, err == nil, err
}

// RemoveDrawnPoster forgets a poster that has no icon any more.
func (s *Store) RemoveDrawnPoster(ctx context.Context, server, item string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM drawn_posters WHERE server = $1 AND item = $2", server, item)
	return err
}
