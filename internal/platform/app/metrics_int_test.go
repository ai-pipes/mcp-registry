//go:build integration

package app

import (
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// startWithMetrics runs Run with METRICS_PORT set, on pre-made listeners for both ports.
func startWithMetrics(t *testing.T) (*instance, string) {
	t.Helper()
	url := pgtest.StartURL(t)
	mln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mln.Close() })
	cfg := baseConfig(url, newKey(t))
	cfg.MetricsPort = mln.Addr().(*net.TCPAddr).Port
	in := startInstance(t, cfg, func(o *Options) { o.metricsListener = mln })
	return in, "http://" + mln.Addr().String()
}

func TestMetricsServerStopsWithTheMainServer(t *testing.T) {
	in, metricsBase := startWithMetrics(t)
	if rec := in.logs.find(t, "metrics listening"); len(rec) != 1 {
		t.Fatalf("no metrics listening record; log:\n%s", in.logs.String())
	}

	code, body, _ := get(t, metricsBase+"/metrics")
	if code != http.StatusOK || !strings.Contains(body, `mcp_registry_build_info{version="9.9.9-test"} 1`) ||
		!strings.Contains(body, "mcp_registry_outbox_pending 0") || !strings.Contains(body, `mcp_registry_db_pool_conns{state="max"}`) {
		t.Fatalf("/metrics: %d\n%s", code, body)
	}
	// The metrics port serves /metrics only, and the main port does not serve metrics.
	if code, _, _ := get(t, metricsBase+"/healthz"); code != http.StatusNotFound {
		t.Fatalf("metrics port /healthz: %d, want 404", code)
	}
	if code, body, _ := get(t, in.base+"/metrics"); code != http.StatusNotFound || strings.Contains(body, "mcp_registry_") {
		t.Fatalf("main port /metrics: %d %q", code, body)
	}

	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	if _, _, err := fetch(metricsBase + "/metrics"); err == nil {
		t.Fatal("the metrics port still answers after the shutdown")
	}
}

// Without METRICS_PORT nothing but the main port is opened and no record mentions metrics.
func TestNoMetricsPortMeansNoMetricsListener(t *testing.T) {
	in := startInstance(t, baseConfig(pgtest.StartURL(t), newKey(t)), nil)
	if rec := in.logs.find(t, "metrics listening"); len(rec) != 0 {
		t.Fatalf("metrics listening without METRICS_PORT: %v", rec)
	}
}

func TestMetricsPortInUseIsFatal(t *testing.T) {
	url := pgtest.StartURL(t)
	busy, err := net.Listen("tcp", "0.0.0.0:0") //nolint:gosec // G102: the server binds every interface; the port in use must match it
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(url, newKey(t))
	cfg.MetricsPort = busy.Addr().(*net.TCPAddr).Port
	in := launch(t, cfg, func(o *Options) { o.listener = ln })
	if code := in.exit(); code != 1 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	var fatal int
	for _, r := range in.logs.records(t) {
		if levelOf(r) == levelFatal {
			fatal++
		}
	}
	if fatal != 1 || len(in.logs.find(t, "listening")) != 0 {
		t.Fatalf("records: %v", in.logs.messages(t))
	}
	eventuallyNoConnections(t, url)
}
