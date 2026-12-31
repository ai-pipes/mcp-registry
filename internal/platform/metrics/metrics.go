// Package metrics is the Prometheus side of kernel.Metrics and the `/metrics` handler served on
// METRICS_PORT. It is the only package that imports the Prometheus client (prometheus-outside-metrics:
// go-arch-lint and depguard). The metric names and their labels are stable within 3.x: add new
// ones, never rename.
//
// Labels carry only enumerated values (outcome, kind, limiter, state) and the slug of a server
// found in the catalog, never a person, a token, an argument or a name an agent typed: the number
// of series stays bounded.
package metrics

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The metric names (stable surface within 3.x).
const (
	NameCalls                = "mcp_registry_calls_total"
	NameCallDuration         = "mcp_registry_call_duration_seconds"
	NameUpstreamErrors       = "mcp_registry_upstream_errors_total"
	NameLimiterHits          = "mcp_registry_limiter_hits_total"
	NameCallLogWriteFailures = "mcp_registry_call_log_write_failures_total"
	NameOutboxPending        = "mcp_registry_outbox_pending"
	NameOutboxOldestPending  = "mcp_registry_outbox_oldest_pending_seconds"
	NameDBPoolConns          = "mcp_registry_db_pool_conns"
	NameBuildInfo            = "mcp_registry_build_info"
	NameLeaseHeld            = "mcp_registry_lease_held"
	NameEmbedWait            = "mcp_registry_embed_wait_seconds"
	NameEcosystemFeedPolls   = "mcp_registry_ecosystem_feed_polls_total"
	NameEcosystemFeedSuccess = "mcp_registry_ecosystem_feed_last_success_timestamp_seconds"
)

// callDurationBuckets are the buckets of mcp_registry_call_duration_seconds, in seconds: an
// upstream call takes from tens of milliseconds to the longest call timeout.
var callDurationBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// embedWaitBuckets are the buckets of mcp_registry_embed_wait_seconds: a free slot is a few
// microseconds, a query queued behind one passage up to about a second, a passage behind a long
// backlog of others longer.
var embedWaitBuckets = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Registry holds the process's metrics (its own registry, not the client's global one).
type Registry struct {
	reg            *prometheus.Registry
	calls          *prometheus.CounterVec
	callDuration   *prometheus.HistogramVec
	upstreamErrors *prometheus.CounterVec
	limiterHits    *prometheus.CounterVec
	callLogFailed  prometheus.Counter
	leaseHeld      *prometheus.GaugeVec
	embedWait      *prometheus.HistogramVec
	feedPolls      *prometheus.CounterVec
	// feedSuccess has no labels: a vector, so the series is absent until the feed was read once.
	feedSuccess *prometheus.GaugeVec
}

var _ kernel.Metrics = (*Registry)(nil)

// New builds the registry: the counters the modules report through the returned kernel.Metrics,
// the build information, the Go runtime and process collectors, and, when pool is not nil, the
// outbox and connection-pool gauges read at scrape time. It does no I/O.
func New(version string, pool *pgxpool.Pool) (*Registry, kernel.Metrics) {
	r := &Registry{
		reg: prometheus.NewRegistry(),
		calls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: NameCalls, Help: "call_tool calls by catalog server (empty when the tool was not found) and outcome.",
		}, []string{"server", "outcome"}),
		callDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: NameCallDuration, Help: "Duration of call_tool calls in seconds, by catalog server and outcome.",
			Buckets: callDurationBuckets,
		}, []string{"server", "outcome"}),
		upstreamErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: NameUpstreamErrors, Help: "Failed upstream requests of call_tool by catalog server and error kind (a retry after a 401 counts again).",
		}, []string{"server", "kind"}),
		limiterHits: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: NameLimiterHits, Help: "Requests refused (or audit records held back) by a limiter.",
		}, []string{"limiter"}),
		callLogFailed: prometheus.NewCounter(prometheus.CounterOpts{
			Name: NameCallLogWriteFailures, Help: "Call-log rows that could not be written.",
		}),
		leaseHeld: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: NameLeaseHeld, Help: "1 while this replica holds the named lease (leader: it runs the scheduled jobs), else 0.",
		}, []string{"name"}),
		embedWait: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: NameEmbedWait, Help: "Time a text waited for a run slot of the local embedder (EMBED_CONCURRENCY), in seconds, by lane (query, passage).",
			Buckets: embedWaitBuckets,
		}, []string{"lane"}),
		feedPolls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: NameEcosystemFeedPolls, Help: "Polls of the agents registry's events feed by outcome (ok, unavailable, refused, resynced).",
		}, []string{"outcome"}),
		feedSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: NameEcosystemFeedSuccess, Help: "Unix time this replica last read and applied the agents registry's events feed.",
		}, nil),
	}
	buildInfo := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: NameBuildInfo, Help: "The gateway's version; always 1.", ConstLabels: prometheus.Labels{"version": version},
	})
	buildInfo.Set(1)
	r.reg.MustRegister(r.calls, r.callDuration, r.upstreamErrors, r.limiterHits, r.callLogFailed, r.leaseHeld, r.embedWait, r.feedPolls, r.feedSuccess, buildInfo,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	if pool != nil {
		r.reg.MustRegister(newOutboxCollector(pool), newPoolCollector(pool))
	}
	return r, r
}

// Handler serves the registry in the Prometheus text format (or what the scraper negotiates). A
// collector that fails is left out of the answer; the rest is still served.
func (r *Registry) Handler() http.Handler {
	return promhttp.HandlerFor(r.reg, promhttp.HandlerOpts{ErrorHandling: promhttp.ContinueOnError})
}

// CallFinished implements kernel.Metrics.
func (r *Registry) CallFinished(server, outcome string, d time.Duration) {
	r.calls.WithLabelValues(server, outcome).Inc()
	r.callDuration.WithLabelValues(server, outcome).Observe(d.Seconds())
}

// UpstreamError implements kernel.Metrics.
func (r *Registry) UpstreamError(server, kind string) {
	r.upstreamErrors.WithLabelValues(server, kind).Inc()
}

// LimiterHit implements kernel.Metrics.
func (r *Registry) LimiterHit(limiter string) { r.limiterHits.WithLabelValues(limiter).Inc() }

// CallLogWriteFailed implements kernel.Metrics.
func (r *Registry) CallLogWriteFailed() { r.callLogFailed.Inc() }

// LeaseHeld implements kernel.Metrics.
func (r *Registry) LeaseHeld(name string, held bool) {
	v := 0.0
	if held {
		v = 1
	}
	r.leaseHeld.WithLabelValues(name).Set(v)
}

// EmbedWait implements kernel.Metrics.
func (r *Registry) EmbedWait(lane string, d time.Duration) {
	r.embedWait.WithLabelValues(lane).Observe(d.Seconds())
}

// EcosystemFeedPolled implements kernel.Metrics.
func (r *Registry) EcosystemFeedPolled(outcome string) { r.feedPolls.WithLabelValues(outcome).Inc() }

// EcosystemFeedSucceeded implements kernel.Metrics.
func (r *Registry) EcosystemFeedSucceeded(at time.Time) {
	r.feedSuccess.WithLabelValues().Set(float64(at.UnixMilli()) / 1000)
}
