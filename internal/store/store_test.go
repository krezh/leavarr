package store

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/krezh/leavarr/internal/media"
)

// open returns a store in a schema of its own.
func open(t *testing.T) func() *Store {
	t.Helper()
	url := os.Getenv("LEAVARR_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("LEAVARR_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("test_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close(ctx)
	})
	separator := "?"
	if strings.Contains(url, "?") {
		separator = "&"
	}
	return func() *Store {
		s, err := Open(ctx, func() (string, error) { return url + separator + "search_path=" + schema, nil })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	}
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	connect := open(t)
	s := connect()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	if key, _, err := s.LastLoad(ctx); key != "" || err != nil {
		t.Errorf("LastLoad of an empty database = %q, %v", key, err)
	}
	check(s.SavePoster(ctx, "keep", Image{"image/webp", []byte{0, 1}}))
	check(s.SavePoster(ctx, "old", Image{"image/webp", []byte{2}}))
	check(s.SaveLoad(ctx, "a", []byte("1"), nil))
	check(s.SavePoster(ctx, "keep", Image{"image/webp", []byte{0, 1}}))
	check(s.SaveLoad(ctx, "b", []byte("2"), []string{"keep"}))

	now := time.Now().UTC().Truncate(time.Second)
	sync := Sync{Since: now.Add(-time.Hour), FullAt: now}
	one := media.Play{Title: "One \x00 'x'", At: now, Episode: media.EpisodeKey{Season: 1, Episode: 2}}
	two := media.Play{Title: "Two", At: now, By: media.Account{Keys: []string{"plex:1"}}}
	check(s.SavePlays(ctx, "a", map[string]media.Play{"1": two, "2": two}, sync, false))
	check(s.SavePlays(ctx, "a", map[string]media.Play{"1": one}, sync, false))
	check(s.SavePlays(ctx, "b", map[string]media.Play{"1": two}, sync, false))
	check(s.SavePlays(ctx, "b", nil, sync, true))
	check(s.SavePlays(ctx, "unfinished", nil, Sync{Since: now, Cursor: "next"}, false))

	// Another start must find everything.
	s = connect()
	if key, data, err := s.LastLoad(ctx); key != "b" || string(data) != "2" || err != nil {
		t.Errorf("LastLoad = %q, %q, %v", key, data, err)
	}
	if image, ok, err := s.Poster(ctx, "keep"); !ok || len(image.Data) != 2 || err != nil {
		t.Errorf("Poster = %v, %t, %v", image, ok, err)
	}
	if _, ok, err := s.Poster(ctx, "old"); ok || err != nil {
		t.Errorf("old poster: %t, %v", ok, err)
	}
	plays, got, err := s.Plays(ctx, "a")
	if err != nil || !got.Since.Equal(sync.Since) || !got.FullAt.Equal(sync.FullAt) {
		t.Errorf("sync = %+v, %v", got, err)
	}
	if want := map[string]media.Play{"1": one, "2": two}; !reflect.DeepEqual(plays, want) {
		t.Errorf("plays = %+v, want %+v", plays, want)
	}
	if _, got, err := s.Plays(ctx, "unfinished"); !got.FullAt.IsZero() || got.Cursor != "next" || err != nil {
		t.Errorf("unfinished sync = %+v, %v", got, err)
	}
	if plays, _, err := s.Plays(ctx, "b"); len(plays) != 0 || err != nil {
		t.Errorf("replaced plays = %v, %v", plays, err)
	}
}

func TestOpenHidesThePassword(t *testing.T) {
	_, err := Open(context.Background(), func() (string, error) { return "postgres://me:hunter2@host:port/x", nil })
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("err = %v", err)
	}
}
