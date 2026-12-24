//go:build compat

package compat_test

// The upstream watcher of MCP 2026-07-28 (design 2026-12-10, Part H): the gateway
// keeps a change stream open to each upstream that announced tools.listChanged (a
// subscriptions/listen stream in the 2026-07-28 era, the session's GET stream before it) and
// syncs the server as the scheduler about 10 s after a notification.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

func TestCatalogWatch(t *testing.T) {
	s := harness.Shared(t)
	admin := s.Admin(t)

	for _, c := range []struct {
		name string
		era  fakes.Era
	}{
		{"a 2026-07-28 upstream: subscriptions/listen", fakes.EraDual},
		{"a classic upstream: the GET stream", fakes.EraLegacyOnly},
	} {
		t.Run(c.name, func(t *testing.T) {
			up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo"), Era: c.era, ListChanged: true})
			v := catalogRegister(t, admin, fakes.ServerInput(up, harness.Unique("watch"), "none", fakes.WithTimeoutMs(5000)))
			erasExpectSynced(t, v, 1)
			lastAudit := countSQL(t, s, `select coalesce(max(id), 0) from platform.audit_log`)

			harness.EventuallyWithin(t, "the change stream", 30*time.Second, func() bool { return up.Streams() >= 1 })
			listed := up.ListRequests()
			up.SetTools(fakes.Tools("echo", "added_later"))
			up.NotifyToolsChanged()
			harness.EventuallyWithin(t, "the new tool", 45*time.Second, func() bool {
				_, tools := catalogTools(t, admin, v.Slug)
				return slices.Contains(catalogToolNames(tools), "added_later")
			})
			if up.ListRequests() <= listed {
				t.Fatalf("tools/list %d -> %d", listed, up.ListRequests())
			}
			awaitLogRecords(t, s, "the catalog sync record of the watcher", func(r map[string]any) bool {
				return r["msg"] == "catalog sync" && r["server"] == v.Slug && r["via"] == "list_changed"
			})
			syncs := auditRows(t, s, "where action = 'server.sync' and target = $1 and id > $2 order by id", v.Slug, lastAudit)
			if len(syncs) != 1 || syncs[0].ActorID != nil || syncs[0].Meta["via"] != "scheduler" || !strings.Contains(fmt.Sprint(syncs[0].Meta["tools"]), "added_later") {
				t.Fatalf("server.sync records: %+v", syncs)
			}
		})
	}

	t.Run("an upstream that announces no change notifications gets no stream", func(t *testing.T) {
		up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
		v := catalogRegister(t, admin, fakes.ServerInput(up, harness.Unique("watch"), "none", fakes.WithTimeoutMs(5000)))
		erasExpectSynced(t, v, 1)
		time.Sleep(15 * time.Second) // a reconciling pass would have run
		for _, r := range up.Requests() {
			if r.Method == "subscriptions/listen" || r.Header.Get("Accept") == "text/event-stream" {
				t.Fatalf("a change stream was asked for: %q %v", r.Method, r.Header)
			}
		}
	})
}
