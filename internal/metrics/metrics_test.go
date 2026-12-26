package metrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/store"
)

type numbers struct{ err error }

func (n numbers) RemovalTotals(context.Context) ([]store.RemovalTotal, error) {
	return []store.RemovalTotal{{Rule: "Movies", Count: 3, Size: 4096}, {Rule: `Old "rule"`, Count: 1, Size: 1}}, n.err
}

func (n numbers) Protections(context.Context) ([]media.Protection, error) {
	return []media.Protection{{State: media.Pending, Name: "Hidden Title", By: "secret_sam"}, {State: media.Approved}, {State: media.Pending}, {State: media.Denied}}, n.err
}

func state() services.State {
	return services.State{Statuses: []services.Status{{Name: "plex/main", OK: true}, {Name: "sonarr/main", Error: "hunter2"}}}
}

var list = []rules.Rule{{Name: "Movies"}, {Name: "Series"}}

const connections = `# HELP leavarr_connection_up Whether a connection worked in the last load.
# TYPE leavarr_connection_up gauge
leavarr_connection_up{connection="plex/main"} 1
leavarr_connection_up{connection="sonarr/main"} 0
`

const stored = `# HELP leavarr_freed_bytes_total Space that the removals of a rule freed.
# TYPE leavarr_freed_bytes_total counter
leavarr_freed_bytes_total{rule="Movies"} 4096
leavarr_freed_bytes_total{rule="Old \"rule\""} 1
leavarr_freed_bytes_total{rule="Series"} 0
# HELP leavarr_removals_total Titles, or parts of series, that a rule removed.
# TYPE leavarr_removals_total counter
leavarr_removals_total{rule="Movies"} 3
leavarr_removals_total{rule="Old \"rule\""} 1
leavarr_removals_total{rule="Series"} 0
# HELP leavarr_waiting_requests Protection requests that wait for an admin.
# TYPE leavarr_waiting_requests gauge
leavarr_waiting_requests 2
`

func get(handler http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestMetrics(t *testing.T) {
	handler := New(numbers{}, state, list)
	if rec := get(handler, "/metrics"); rec.Code != 200 || rec.Body.String() != connections+stored {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	if rec := get(handler, "/api/status"); rec.Code != 404 {
		t.Errorf("another page: %d", rec.Code)
	}
	if rec := get(New(numbers{errors.New("hunter2")}, state, list), "/metrics"); rec.Code != 200 || rec.Body.String() != connections {
		t.Errorf("without the database: %d %s", rec.Code, rec.Body)
	}
	if problems, err := testutil.CollectAndLint(&collector{numbers{}, state, list}); err != nil || len(problems) > 0 {
		t.Error(problems, err)
	}
}
