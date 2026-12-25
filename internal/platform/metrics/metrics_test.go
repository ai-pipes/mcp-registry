package metrics

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// TestMetricNamesAreStable pins the names and label names of the mcp_registry_* metrics (stable
// surface within 3.x): after one call of each kernel.Metrics method the registry holds exactly
// these, with exactly these labels.
func TestMetricNamesAreStable(t *testing.T) {
	r, m := New("1.2.3", nil)
	m.CallFinished("gitea", "ok", 120*time.Millisecond)
	m.UpstreamError("gitea", "timeout")
	m.LimiterHit(kernel.LimiterQuota)
	m.CallLogWriteFailed()
	m.LeaseHeld("leader", true)
	m.EmbedWait(kernel.EmbedLaneQuery, 3*time.Millisecond)
	m.EcosystemFeedPolled("ok")
	m.EcosystemFeedSucceeded(time.Unix(1_800_000_000, 0))

	families, err := r.reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	sawGo := false
	for _, f := range families {
		name := f.GetName()
		if strings.HasPrefix(name, "go_") {
			sawGo = true
		}
		if !strings.HasPrefix(name, "mcp_registry_") {
			continue
		}
		var labels []string
		for _, l := range f.GetMetric()[0].GetLabel() {
			labels = append(labels, l.GetName())
		}
		slices.Sort(labels)
		got[name] = labels
	}
	want := map[string][]string{
		"mcp_registry_calls_total":                                   {"outcome", "server"},
		"mcp_registry_call_duration_seconds":                         {"outcome", "server"},
		"mcp_registry_upstream_errors_total":                         {"kind", "server"},
		"mcp_registry_limiter_hits_total":                            {"limiter"},
		"mcp_registry_call_log_write_failures_total":                 nil,
		"mcp_registry_build_info":                                    {"version"},
		"mcp_registry_lease_held":                                    {"name"},
		"mcp_registry_embed_wait_seconds":                            {"lane"},
		"mcp_registry_ecosystem_feed_polls_total":                    {"outcome"},
		"mcp_registry_ecosystem_feed_last_success_timestamp_seconds": nil,
	}
	if len(got) != len(want) {
		t.Fatalf("metrics = %v, want %v", got, want)
	}
	for name, labels := range want {
		if l, ok := got[name]; !ok || !slices.Equal(l, labels) {
			t.Fatalf("%s has labels %v (present %v), want %v", name, l, ok, labels)
		}
	}
	if !sawGo {
		t.Fatal("the Go runtime collector (go_*) is not registered")
	}
}

func scrape(t *testing.T, r *Registry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	b, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBuildInfoCarriesTheVersion(t *testing.T) {
	r, _ := New("2.3.0", nil)
	body := scrape(t, r)
	if !strings.Contains(body, `mcp_registry_build_info{version="2.3.0"} 1`+"\n") {
		t.Fatalf("no build info line in:\n%s", body)
	}
}

func TestCallsAreCountedWithTheirServerAndOutcome(t *testing.T) {
	r, m := New("v", nil)
	m.CallFinished("gitea", "ok", 30*time.Millisecond)
	m.CallFinished("gitea", "ok", 2*time.Second)
	m.CallFinished("", "denied:not_found", 0)
	body := scrape(t, r)
	for _, line := range []string{
		`mcp_registry_calls_total{outcome="ok",server="gitea"} 2`,
		`mcp_registry_calls_total{outcome="denied:not_found",server=""} 1`,
		`mcp_registry_call_duration_seconds_bucket{outcome="ok",server="gitea",le="0.05"} 1`,
		`mcp_registry_call_duration_seconds_bucket{outcome="ok",server="gitea",le="2.5"} 2`,
		`mcp_registry_call_duration_seconds_bucket{outcome="ok",server="gitea",le="60"} 2`,
	} {
		if !strings.Contains(body, line+"\n") {
			t.Fatalf("missing %q in:\n%s", line, body)
		}
	}
}

func TestLeaseHeldIsOneWhileHeldAndZeroOnceLost(t *testing.T) {
	r, m := New("v", nil)
	m.LeaseHeld("leader", true)
	if body := scrape(t, r); !strings.Contains(body, NameLeaseHeld+`{name="leader"} 1`+"\n") {
		t.Fatalf("no held lease in:\n%s", body)
	}
	m.LeaseHeld("leader", false)
	if body := scrape(t, r); !strings.Contains(body, NameLeaseHeld+`{name="leader"} 0`+"\n") {
		t.Fatalf("the lost lease still shows in:\n%s", body)
	}
}

// The server-side process metrics come from the standard collectors.
func TestNoPoolMeansNoDatabaseSeries(t *testing.T) {
	r, _ := New("v", nil)
	body := scrape(t, r)
	for _, name := range []string{NameOutboxPending, NameOutboxOldestPending, NameDBPoolConns} {
		if strings.Contains(body, name) {
			t.Fatalf("%s served without a pool", name)
		}
	}
}
