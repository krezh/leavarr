package services

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krezh/leavarr/internal/fake"
)

func TestRetryDelay(t *testing.T) {
	var got []time.Duration
	for failures := 1; failures <= 6; failures++ {
		got = append(got, retryDelay(failures))
	}
	if want := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRetry(t *testing.T) {
	var mu sync.Mutex
	down, asked := true, map[string]int{}
	services := fake.Handler()
	cache := newMemory()
	_, loader := newLoader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		service, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		mu.Lock()
		// Those are only asked for once everything is loaded.
		if !strings.HasSuffix(r.URL.Path, "/allLeaves") {
			asked[service]++
		}
		broken := down && service == "tracearr"
		mu.Unlock()
		if broken {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		services.ServeHTTP(w, r)
	}), fake.Key, cache)
	retries := make(chan int, 10)
	loader.retryDelay = func(failures int) time.Duration {
		retries <- failures
		return time.Hour
	}
	ctx := t.Context()
	count := func(service string) int {
		mu.Lock()
		defer mu.Unlock()
		return asked[service]
	}
	set := func(value bool) {
		mu.Lock()
		defer mu.Unlock()
		down = value
	}

	loader.Load(ctx)
	state := loader.State()
	if !slices.Equal(state.Failed(), []string{"Tracearr"}) || state.Loading || time.Until(state.RetryAt) < 50*time.Minute || cache.data != nil {
		t.Fatalf("a server is down: %+v", state)
	}
	plex, tracearr := count("plex"), count("tracearr")

	loader.load(ctx, true)
	if count("plex") != plex || count("tracearr") <= tracearr || len(loader.State().Failed()) != 1 {
		t.Errorf("the retry asked %v, state %+v", asked, loader.State())
	}
	if a, b := <-retries, <-retries; a != 1 || b != 2 {
		t.Errorf("failures = %d, %d", a, b)
	}

	// The next one is started by the timer.
	loader.retryDelay = func(int) time.Duration { return time.Millisecond }
	loader.load(ctx, true)
	set(false)
	deadline := time.Now().Add(10 * time.Second)
	for state = loader.State(); state.Loading || len(state.Failed()) > 0; state = loader.State() {
		if time.Now().After(deadline) {
			t.Fatalf("still failing: %+v", state)
		}
		time.Sleep(time.Millisecond)
	}
	if count("plex") != plex || !state.RetryAt.IsZero() || state.Progress != nil || cache.data == nil {
		t.Errorf("after the retry: asked %v, state %+v", asked, state)
	}
	for _, status := range state.Statuses {
		if !status.OK || len(status.Warnings) > 0 {
			t.Errorf("%+v", status)
		}
	}
	if len(state.Snapshot.Titles) < 5 || !state.Snapshot.Covered["plex/main"] {
		t.Errorf("snapshot = %+v", state.Snapshot)
	}

	// What worked is too old by the time the server is back.
	set(true)
	loader.retryDelay = func(int) time.Duration { return time.Hour }
	loader.Load(ctx)
	if count("plex") <= plex {
		t.Error("a normal load must ask every server")
	}
	loader.mu.Lock()
	loader.partsAt = loader.partsAt.Add(-2 * maxPartAge)
	loader.mu.Unlock()
	set(false)
	plex = count("plex")
	loader.load(ctx, true)
	if state = loader.State(); count("plex") <= plex || len(state.Failed()) > 0 {
		t.Errorf("old parts were used: %v, %+v", asked, state)
	}

	// Nothing is planned once Leavarr stops.
	set(true)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	loader.Load(stopped)
	if state = loader.State(); !state.RetryAt.IsZero() || state.Loading {
		t.Errorf("stopped: %+v", state)
	}
}
