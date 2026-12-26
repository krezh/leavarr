package store

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/media"
)

// Nobody can protect a title while it is removed.
func TestHoldChanges(t *testing.T) {
	ctx := context.Background()
	connect := open(t)
	s, other := connect(), connect()
	lock, err := s.LockRemovals(ctx)
	if err != nil || lock == nil {
		t.Fatalf("lock = %v, %v", lock, err)
	}
	defer lock.Release()
	release, err := lock.HoldChanges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	protected := make(chan error, 1)
	go func() {
		_, err := other.AddProtection(ctx, media.Protection{Keys: []string{"a"}, State: media.Approved}, nil)
		protected <- err
	}()
	// However many wait, the removal can still use the database.
	waiting, stop := context.WithCancel(ctx)
	var group sync.WaitGroup
	for range 2 * s.pool.Config().MaxConns {
		group.Go(func() { _, _ = s.DeleteGroup(waiting, "Family") })
	}
	defer group.Wait()
	defer stop()
	select {
	case err := <-protected:
		t.Fatalf("protected during a removal: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if list, err := other.Protections(ctx); err != nil || len(list) != 0 {
		t.Errorf("protections = %v, %v", list, err)
	}
	soon, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	if _, err := s.Protections(soon); err != nil {
		t.Errorf("the removal can't use the database: %v", err)
	}
	release()
	if err := <-protected; err != nil {
		t.Error(err)
	}
}

func TestDeleted(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	seen := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	add := func(key, manager, failure string, deleted bool, episodes ...media.EpisodeKey) {
		t.Helper()
		if _, err := s.AddRemoval(ctx, media.Removal{
			Keys: []string{key}, Rule: "Series", Manager: manager, Error: failure, Deleted: deleted, Episodes: episodes, SeenAt: seen,
		}); err != nil {
			t.Fatal(err)
		}
	}
	one, two := media.EpisodeKey{Season: 1, Episode: 1}, media.EpisodeKey{Season: 0, Episode: 12}
	add("kept", "sonarr/main", "", false, one)
	// Each of them has its own time and episodes, so all of them stay.
	add("parts", "sonarr/main", "HTTP 500", true, one)
	add("parts", "sonarr/main", "", true, two)
	add("whole", "sonarr/main", "HTTP 500", true)
	add("whole", "sonarr/main", "", false, two)
	add("other", "sonarr/main", "HTTP 500", true, one)
	add("other", "sonarr/4k", "", true, two)
	add("failed", "sonarr/main", "HTTP 500", false, one)

	list, err := s.Deleted(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][][]media.EpisodeKey{}
	for _, r := range list {
		got[r.Keys[0]] = append(got[r.Keys[0]], r.Episodes)
		if !r.SeenAt.Equal(seen) || r.Manager == "" {
			t.Errorf("removal = %+v", r)
		}
	}
	want := map[string][][]media.EpisodeKey{"parts": {{one}, {two}}, "whole": {nil}, "other": {{one}, {two}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("deleted = %v, want %v", got, want)
	}
}

func TestRemovals(t *testing.T) {
	ctx := context.Background()
	connect := open(t)
	s, other := connect(), connect()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	add := func(r media.Removal) int64 {
		t.Helper()
		id, err := s.AddRemoval(ctx, r)
		check(err)
		return id
	}

	lock, err := s.LockRemovals(ctx)
	check(err)
	if lock == nil {
		t.Fatal("no lock")
	}
	check(lock.Held(ctx))
	if second, err := other.LockRemovals(ctx); err != nil || second != nil {
		t.Errorf("two copies have the lock: %v, %v", second, err)
	}
	lock.Release()
	if lock.Held(ctx) == nil {
		t.Error("the lock is held after its release")
	}
	again, err := other.LockRemovals(ctx)
	check(err)
	if again == nil {
		t.Fatal("the lock wasn't released")
	}
	again.Release()

	for _, want := range []bool{false, true, false} {
		check(s.SetPaused(ctx, want))
		if got, err := other.Paused(ctx); err != nil || got != want {
			t.Errorf("paused = %v, %v, want %v", got, err, want)
		}
	}

	failed := media.Removal{Keys: []string{"a", "b"}, Name: "Film", Year: 2000, Kind: media.Movie, Rule: "Movies", Why: "Old", Error: "HTTP 500", Steps: []string{"Add a tag"}}
	add(failed)
	add(failed)
	if list, err := s.Removals(ctx, 10); err != nil || len(list) != 1 || len(list[0].Steps) != 1 {
		t.Errorf("tried twice = %+v, %v", list, err)
	}
	if finished, err := s.Finished(ctx); err != nil || len(finished) != 0 {
		t.Errorf("finished = %v, %v", finished, err)
	}
	done := failed
	done.Error, done.Size, done.Steps = "", 5, []string{"Delete the file"}
	add(done)
	last := add(media.Removal{Keys: []string{"c"}, Name: "Other", Kind: media.Series, Rule: "Movies"})
	list, err := s.Removals(ctx, 10)
	check(err)
	if len(list) != 2 || list[0].Name != "Other" || list[0].ID != last || list[1].Size != 5 || !reflect.DeepEqual(list[1].Steps, []string{"Add a tag", "Delete the file"}) || list[1].Year != 2000 || list[1].At.IsZero() {
		t.Errorf("removals = %+v", list)
	}
	finished, err := s.Finished(ctx)
	check(err)
	if movies := finished["Movies"]; len(movies) != 2 || !slices.Equal(movies[0].Keys, []string{"a", "b"}) || movies[0].At.IsZero() || !slices.Equal(movies[1].Keys, []string{"c"}) {
		t.Errorf("finished = %v", finished)
	}

	if !list[0].RequestedAgain.IsZero() {
		t.Error("requested again before anyone asked")
	}
	check(s.SetRequestedAgain(ctx, list[0].ID))
	list, err = s.Removals(ctx, 1)
	check(err)
	if list[0].RequestedAgain.IsZero() {
		t.Error("not requested again")
	}
	left := media.Removal{Keys: []string{"d"}, Name: "Left", Kind: media.Movie, Rule: "Movies", Steps: []string{"Deleted"}, Error: "HTTP 500", InSeerr: true}
	check(s.FailedInSeerr(ctx, add(left), "HTTP 503"))
	waiting, err := s.StillInSeerr(ctx)
	check(err)
	if len(waiting) != 1 || waiting[0].Name != "Left" || !waiting[0].InSeerr || waiting[0].Error != "HTTP 503" {
		t.Fatalf("still in Seerr = %+v", waiting)
	}
	if finished, err := s.Finished(ctx); err != nil || len(finished["Movies"]) != 3 {
		t.Errorf("finished = %v, %v", finished, err)
	}
	check(s.ForgottenBySeerr(ctx, waiting[0].ID, "Removed it from Seerr"))
	if waiting, err := s.StillInSeerr(ctx); err != nil || len(waiting) != 0 {
		t.Errorf("still in Seerr = %+v, %v", waiting, err)
	}
	list, err = s.Removals(ctx, 1)
	check(err)
	if list[0].Error != "" || len(list[0].Steps) != 2 {
		t.Errorf("forgotten = %+v", list[0])
	}
	check(s.SetRequestedAgain(ctx, add(left)))
	if waiting, err := s.StillInSeerr(ctx); err != nil || len(waiting) != 0 {
		t.Errorf("still in Seerr after a new request = %+v, %v", waiting, err)
	}
	// What failed comes after what wasn't tried yet, and the oldest failure first.
	var ids []int64
	for _, name := range []string{"1", "2", "3"} {
		left.Name, left.Keys = name, []string{name}
		ids = append(ids, add(left))
	}
	check(s.FailedInSeerr(ctx, ids[1], "HTTP 500"))
	check(s.FailedInSeerr(ctx, ids[0], "HTTP 500"))
	waiting, err = s.StillInSeerr(ctx)
	check(err)
	if len(waiting) != 3 || waiting[0].ID != ids[2] || waiting[1].ID != ids[1] || waiting[2].ID != ids[0] {
		t.Errorf("order in Seerr = %+v", waiting)
	}
	// The media server gave its item's ID to another title.
	first := media.Removal{Keys: []string{"item/plex/main/1", "movie/tmdb/1"}, Name: "First", Kind: media.Movie, Rule: "Movies", Steps: []string{"Added a tag"}, Error: "HTTP 500"}
	add(first)
	second := first
	second.Keys, second.Name, second.Steps, second.Error = []string{"item/plex/main/1", "movie/tmdb/2"}, "Second", nil, ""
	add(second)
	list, err = s.Removals(ctx, 2)
	check(err)
	if list[0].Name != "Second" || len(list[0].Steps) != 0 || list[1].Name != "First" {
		t.Errorf("removals of two titles = %+v", list)
	}
	collected := media.Owned{Collected: media.Collected{Server: "plex/main", Collection: "Leaving soon", Item: "1"}, In: "90", Keys: []string{"movie/tmdb/1"}}
	check(s.AddCollected(ctx, collected))
	collected.In = "91"
	check(s.AddCollected(ctx, collected))
	if got, err := s.Collected(ctx); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], collected) {
		t.Errorf("collected = %v, %v", got, err)
	}
	check(s.RemoveCollected(ctx, collected.Collected))
	if got, err := s.Collected(ctx); err != nil || len(got) != 0 {
		t.Errorf("collected = %v, %v", got, err)
	}

	check(s.AddVote(ctx, media.Vote{Keys: []string{"a", "x"}, Account: "1"}))
	check(s.AddVote(ctx, media.Vote{Keys: []string{"c"}, Account: "1"}))
	votes, err := s.Votes(ctx)
	if err != nil || len(votes) != 2 {
		t.Fatalf("votes = %v, %v", votes, err)
	}
	check(s.ClearVotes(ctx, []int64{votes[0].ID}))
	if votes, err := s.Votes(ctx); err != nil || len(votes) != 1 || votes[0].Keys[0] != "c" {
		t.Errorf("votes = %v, %v", votes, err)
	}
}
