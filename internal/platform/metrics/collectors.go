package metrics

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
)

// outboxScrapeBound is how long the outbox query of one scrape may take.
const outboxScrapeBound = time.Second

// outboxCollector reads the pending outbox events at scrape time. When the query fails or takes
// longer than outboxScrapeBound both series are left out of that scrape (no stale value, no error
// in the answer).
type outboxCollector struct {
	pool            *pgxpool.Pool
	pending, oldest *prometheus.Desc
}

func newOutboxCollector(pool *pgxpool.Pool) *outboxCollector {
	return &outboxCollector{
		pool:    pool,
		pending: prometheus.NewDesc(NameOutboxPending, "Outbox events not delivered yet.", nil, nil),
		oldest:  prometheus.NewDesc(NameOutboxOldestPending, "Age of the oldest undelivered outbox event in seconds (0 when none).", nil, nil),
	}
}

func (c *outboxCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.pending; ch <- c.oldest }

func (c *outboxCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), outboxScrapeBound)
	defer cancel()
	s, err := outbox.Pending(ctx, c.pool)
	if err != nil {
		return
	}
	ch <- prometheus.MustNewConstMetric(c.pending, prometheus.GaugeValue, float64(s.Pending))
	ch <- prometheus.MustNewConstMetric(c.oldest, prometheus.GaugeValue, s.OldestSeconds)
}

// poolCollector reports the database pool's connections (pgxpool.Stat, no query).
type poolCollector struct {
	pool  *pgxpool.Pool
	conns *prometheus.Desc
}

func newPoolCollector(pool *pgxpool.Pool) *poolCollector {
	return &poolCollector{
		pool:  pool,
		conns: prometheus.NewDesc(NameDBPoolConns, "Database pool connections by state (acquired, idle, total, max).", []string{"state"}, nil),
	}
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.conns }

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.pool.Stat()
	for _, v := range []struct {
		label string
		n     int32
	}{
		{"acquired", s.AcquiredConns()},
		{"idle", s.IdleConns()},
		{"total", s.TotalConns()},
		{"max", s.MaxConns()},
	} {
		ch <- prometheus.MustNewConstMetric(c.conns, prometheus.GaugeValue, float64(v.n), v.label)
	}
}
