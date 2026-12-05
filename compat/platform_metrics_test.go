//go:build compat

package compat_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// metricsPort is the METRICS_PORT of the scenario (the port Prometheus exporters commonly use).
const metricsPort = 9464

// TestPlatformMetrics judges METRICS_PORT on a stack that sets it and publishes that port: the
// image under test serves GET /metrics there (the build information and a call counted by its
// catalog server and outcome); the main port never serves metrics. The reference does not know the
// variable: nothing answers on the port.
func TestPlatformMetrics(t *testing.T) {
	s := harness.Start(t, harness.Options{
		Env:        map[string]string{"METRICS_PORT": "9464"},
		ExtraPorts: []int{metricsPort},
	})
	admin := s.Admin(t)
	led := newMCPLedger(t, s)
	alice := gwNewPerson(t, s, led)
	e := gwNewServer(t, led, admin, nil, "none")
	if res := alice.call(led, e.ref("echo"), map[string]any{"text": "hi"}); res.IsError {
		t.Fatalf("call_tool %s answered an error: %+v", e.ref("echo"), res.Content)
	}

	// The main port: /metrics is no metrics endpoint on either image (the plain 404 of an unknown path).
	onMain := s.Anonymous().Do(t, "GET", "/metrics", nil)
	if onMain.Status != 404 || string(onMain.Body) != "Not found" {
		t.Errorf("GET /metrics on the main port: %d %.200q, want the plain 404", onMain.Status, onMain.Body)
	}

	client := harness.NewHTTPClient(nil)
	url := s.PortURL(metricsPort) + "/metrics"
	if !s.Fixed(harness.DevMetricsEndpoint) {
		// The reference: no listener behind the published port, so no HTTP answer at all.
		res, err := client.Get(url)
		if err == nil {
			_ = res.Body.Close()
			t.Fatalf("GET %s answered %d: the reference has no metrics listener", url, res.StatusCode)
		}
		return
	}

	var version struct {
		Version string `json:"version"`
	}
	r := admin.Do(t, "GET", "/api/version", nil)
	if r.Status != 200 {
		t.Fatalf("GET /api/version: %d %s", r.Status, r.Body)
	}
	r.JSON(t, "VersionResponse", &version)

	res, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("GET %s: %d %q\n%.500s", url, res.StatusCode, res.Header.Get("Content-Type"), text)
	}
	for _, line := range []string{
		`mcp_registry_build_info{version="` + version.Version + `"} 1`,
		`mcp_registry_calls_total{outcome="ok",server="` + e.slug + `"} 1`,
	} {
		if !strings.Contains(text, "\n"+line+"\n") {
			t.Errorf("GET %s lacks the line %q", url, line)
		}
	}
	for _, name := range []string{"mcp_registry_call_duration_seconds_bucket", "mcp_registry_outbox_pending", "mcp_registry_db_pool_conns", "go_goroutines", "process_"} {
		if !strings.Contains(text, "\n"+name) {
			t.Errorf("GET %s lacks %s", url, name)
		}
	}
	// No person, token or argument reaches a label.
	for _, leak := range []string{alice.id, alice.tokenID, `"hi"`} {
		if strings.Contains(text, leak) {
			t.Errorf("GET %s carries %q", url, leak)
		}
	}
	// Only /metrics: another path of the metrics port is a 404.
	other, err := client.Get(s.PortURL(metricsPort) + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz on the metrics port: %v", err)
	}
	_ = other.Body.Close()
	if other.StatusCode != http.StatusNotFound {
		t.Errorf("GET /healthz on the metrics port: %d, want 404", other.StatusCode)
	}
}
