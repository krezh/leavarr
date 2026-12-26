// Package metrics tells Prometheus how Leavarr is doing.
package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/krezh/leavarr/internal/media"
	"github.com/krezh/leavarr/internal/rules"
	"github.com/krezh/leavarr/internal/services"
	"github.com/krezh/leavarr/internal/store"
)

// readTimeout is shorter than the 10 seconds that Prometheus waits.
const readTimeout = 5 * time.Second

var (
	removals = prometheus.NewDesc("leavarr_removals_total", "Titles, or parts of series, that a rule removed.", []string{"rule"}, nil)
	freed    = prometheus.NewDesc("leavarr_freed_bytes_total", "Space that the removals of a rule freed.", []string{"rule"}, nil)
	waiting  = prometheus.NewDesc("leavarr_waiting_requests", "Protection requests that wait for an admin.", nil, nil)
	up       = prometheus.NewDesc("leavarr_connection_up", "Whether a connection worked in the last load.", []string{"connection"}, nil)
)

// Store has the numbers that are kept in the database.
type Store interface {
	RemovalTotals(ctx context.Context) ([]store.RemovalTotal, error)
	Protections(ctx context.Context) ([]media.Protection, error)
}

type collector struct {
	store Store
	state func() services.State
	rules []rules.Rule
}

// New returns the handler of the page that Prometheus reads.
func New(stored Store, state func() services.State, list []rules.Rule) http.Handler {
	registry := prometheus.NewRegistry()
	registry.MustRegister(&collector{stored, state, list})
	mux := http.NewServeMux()
	// Without the database, the connections are still there.
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{
		ErrorLog:      slog.NewLogLogger(slog.Default().Handler(), slog.LevelError),
		ErrorHandling: promhttp.ContinueOnError,
	}))
	return mux
}

func (c *collector) Describe(descs chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{removals, freed, waiting, up} {
		descs <- desc
	}
}

func (c *collector) Collect(metrics chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	for _, status := range c.state().Statuses {
		value := 0.0
		if status.OK {
			value = 1
		}
		metrics <- prometheus.MustNewConstMetric(up, prometheus.GaugeValue, value, status.Name)
	}
	c.collectRemovals(ctx, metrics)
	protections, err := c.store.Protections(ctx)
	if err != nil {
		metrics <- prometheus.NewInvalidMetric(waiting, err)
		return
	}
	pending := 0
	for _, p := range protections {
		if p.State == media.Pending {
			pending++
		}
	}
	metrics <- prometheus.MustNewConstMetric(waiting, prometheus.GaugeValue, float64(pending))
}

func (c *collector) collectRemovals(ctx context.Context, metrics chan<- prometheus.Metric) {
	totals, err := c.store.RemovalTotals(ctx)
	if err != nil {
		metrics <- prometheus.NewInvalidMetric(removals, err)
		return
	}
	// Rules that removed nothing yet start at 0, so the first removal counts as
	// an increase. Those that are gone from the config keep their numbers.
	byRule := map[string]store.RemovalTotal{}
	for _, rule := range c.rules {
		byRule[rule.Name] = store.RemovalTotal{}
	}
	for _, total := range totals {
		byRule[total.Rule] = total
	}
	for rule, total := range byRule {
		metrics <- prometheus.MustNewConstMetric(removals, prometheus.CounterValue, float64(total.Count), rule)
		metrics <- prometheus.MustNewConstMetric(freed, prometheus.CounterValue, float64(total.Size), rule)
	}
}
