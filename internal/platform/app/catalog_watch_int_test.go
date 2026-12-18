//go:build integration

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// The watcher's bound: a reconciling pass (10 s) plus the debounce window (10 s) and slack.
const watchLimit = 45 * time.Second

func watchConfig(c *config.Config) {
	catalogConfig(c)
	c.UpstreamWatch = true
}

// A legacy upstream that announces tools.listChanged: the leader opens its GET stream after the
// server is created, and a notification syncs the server as the scheduler.
func TestWatcherSyncsOnListChanged(t *testing.T) {
	url := pgtest.StartURL(t)
	up := newMCPFake(t, "alpha")
	up.setListChanged(true)
	rs := startReal(t, url, newKey(t), watchConfig)
	admin := person{rs, rs.person("alice", idapp.RoleAdmin)}
	if status, _, raw := admin.do("POST", "/api/servers", serverBody("files", up.url(), map[string]any{"kind": "none"})); status != 201 {
		t.Fatalf("create: %d %s", status, raw)
	}
	eventually(t, watchLimit, "the stream", func() bool { return up.openStreams() == 1 })
	listed := up.listed.Load()
	up.setTools("alpha", "beta")
	up.notify()
	eventually(t, watchLimit, "the tool", func() bool {
		status, body, _ := admin.do("GET", "/api/servers/files/tools", nil)
		return status == 200 && slices.Contains(toolNames(body), "beta")
	})
	if n := up.listed.Load() - listed; n != 1 {
		t.Fatalf("%d tools/list after the notification, want 1", n)
	}
	// The sync stores the tools (ApplySnapshot) before its state and its record (saveState, then
	// the log), so the tool is visible a few milliseconds before the record: wait for it.
	syncVia := func() []any {
		var via []any
		for _, r := range rs.logs.find(t, "catalog sync") {
			via = append(via, r["via"])
		}
		return via
	}
	eventually(t, watchLimit, "the catalog sync record", func() bool { return len(syncVia()) > 0 })
	if via := syncVia(); !slices.Equal(via, []any{"list_changed"}) {
		t.Fatalf("catalog sync records: %v\n%s", via, rs.logs.String())
	}
	// the sync changed last_sync_at: the stream is reopened once, not doubled
	time.Sleep(12 * time.Second) //nolint:forbidigo // a reconciling pass must have run
	if n := up.openStreams(); n != 1 {
		t.Fatalf("%d streams", n)
	}
}

func toolNames(body any) []string {
	var out []string
	list, _ := body.([]any)
	for _, v := range list {
		if m, ok := v.(map[string]any); ok {
			if n, ok := m["name"].(string); ok {
				out = append(out, n)
			}
		}
	}
	return out
}

// Only the leader holds the stream; when it stops, the replica that takes the lead opens it.
func TestWatcherStopsWithTheLead(t *testing.T) {
	url := pgtest.StartURL(t)
	up := newMCPFake(t, "alpha")
	up.setListChanged(true)
	cfg := replicaConfig(url, newKey(t))
	watchConfig(&cfg)
	ins := startReplicas(t, cfg, steadyLease(realModules), steadyLease(realModules))
	cli(t, cfg, "create-user", "--sub", "boss", "--name", "Boss", "--admin")
	raw, _ := json.Marshal(serverBody("files", up.url(), map[string]any{"kind": "none"}))
	file := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cli(t, cfg, "create-server", "--json", file, "--as", "boss")
	eventually(t, watchLimit, "the stream", func() bool { return up.openStreams() == 1 })
	time.Sleep(3 * time.Second) //nolint:forbidigo // a follower must not open a second one
	if n := up.openStreams(); n != 1 {
		t.Fatalf("%d streams across two replicas", n)
	}
	leader, follower := ins[0], ins[1]
	if !leads(t, leader) {
		leader, follower = follower, leader
	}
	if code := leader.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	eventually(t, watchLimit, "the other replica's stream", func() bool {
		return leads(t, follower) && up.openStreams() == 1
	})
}

func TestUpstreamWatchOffOpensNothing(t *testing.T) {
	url := pgtest.StartURL(t)
	up := newMCPFake(t, "alpha")
	up.setListChanged(true)
	rs := startReal(t, url, newKey(t), catalogConfig)
	admin := person{rs, rs.person("alice", idapp.RoleAdmin)}
	if status, _, raw := admin.do("POST", "/api/servers", serverBody("files", up.url(), map[string]any{"kind": "none"})); status != 201 {
		t.Fatalf("create: %d %s", status, raw)
	}
	time.Sleep(12 * time.Second) //nolint:forbidigo // a reconciling pass would have run
	if n := up.openStreams(); n != 0 {
		t.Fatalf("%d streams with UPSTREAM_WATCH=off", n)
	}
}
