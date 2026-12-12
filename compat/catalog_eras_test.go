//go:build compat

package compat_test

// The upstream client of MCP 2026-07-28 (design 2026-12-10, Part A; deviation mcp-2026): the image
// under test detects the era of each upstream with server/discover, speaks 2026-07-28 to a modern
// one and the classic protocol to a legacy one, stores the version at sync (ServerView
// protocolVersion), re-probes when a cached era stops working, mirrors x-mcp-header arguments
// into Mcp-Param-* headers and answers an input_required result for a classic agent with a text
// (the relay to a modern agent is TestGatewayInputRelay). The reference (2.4.0)
// speaks only the classic protocol (initialize) and shows no version. Each decided branch has the
// reference's beside it.

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// erasServer registers a server of auth kind none on a new fake upstream of the given era (the
// registration syncs it at once) and returns its view as registered, the upstream with its
// requests of the registration still recorded, and the display name product texts use.
func erasServer(t *testing.T, admin *harness.Client, era fakes.Era, tools []fakes.Tool) (catalogView, *fakes.Upstream, string) {
	t.Helper()
	if tools == nil {
		tools = fakes.Tools("echo")
	}
	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: tools, Era: era})
	slug := harness.Unique("era")
	body := fakes.ServerInput(up, slug, "none", fakes.WithTimeoutMs(5000))
	name, _ := body["name"].(string)
	return catalogRegister(t, admin, body), up, name
}

// erasMethods lists the JSON-RPC methods of the requests the upstream received, in order (GET and
// DELETE have none and are left out).
func erasMethods(up *fakes.Upstream) []string {
	var out []string
	for _, r := range up.Requests() {
		if r.Method != "" {
			out = append(out, r.Method)
		}
	}
	return out
}

// erasExpectSynced checks that a registration synced the tools.
func erasExpectSynced(t *testing.T, v catalogView, tools int) {
	t.Helper()
	if v.LastSyncError != nil || v.ToolCount != tools {
		t.Fatalf("registration: toolCount %d, lastSyncError %q, want %d tools and no error", v.ToolCount, v.syncError(), tools)
	}
}

// erasExpectVersion checks the version the stack is expected to show (none for the reference). The
// subtests check it last, so that each decided branch is first judged on its own behaviour.
func erasExpectVersion(t *testing.T, s *harness.Stack, v catalogView, decidedVersion string) {
	t.Helper()
	if s.Fixed(harness.DevMCP2026) {
		if v.ProtocolVersion == nil || *v.ProtocolVersion != decidedVersion {
			t.Fatalf("protocolVersion %v, want %q", erasDeref(v.ProtocolVersion), decidedVersion)
		}
	} else if v.ProtocolVersion != nil {
		t.Fatalf("protocolVersion %q: the reference has no such field", *v.ProtocolVersion)
	}
}

func erasDeref(p *string) string {
	if p == nil {
		return "<absent>"
	}
	return *p
}

// erasCallEcho calls echo with {"text":"hi"} and expects the upstream's echo back.
func erasCallEcho(t *testing.T, led *mcpLedger, p gwPerson, slug string) {
	t.Helper()
	res := p.call(led, slug+".echo", map[string]any{"text": "hi"})
	if res.IsError || catalogText(res) != `{"text":"hi"}` {
		t.Fatalf("call_tool %s.echo: isError %v text %q, want the echo", slug, res.IsError, catalogText(res))
	}
}

func TestCatalogUpstreamEras(t *testing.T) {
	s := harness.Shared(t)
	admin := s.Admin(t)
	led := newMCPLedger(t, s)
	alice := gwNewPerson(t, s, led)
	decided := s.Fixed(harness.DevMCP2026)

	t.Run("legacy-only: syncs and serves a call in the classic era", func(t *testing.T) {
		v, up, _ := erasServer(t, admin, fakes.EraLegacyOnly, nil)
		erasExpectSynced(t, v, 1)
		methods := erasMethods(up)
		if !slices.Contains(methods, "initialize") || !slices.Contains(methods, "tools/list") {
			t.Fatalf("the sync's requests %v: a classic upstream is reached through initialize", methods)
		}
		if decided {
			if len(methods) == 0 || methods[0] != "server/discover" || slices.Index(methods, "server/discover") >= slices.Index(methods, "initialize") {
				t.Fatalf("the sync's requests %v: the era is detected with server/discover first", methods)
			}
		} else if slices.Contains(methods, "server/discover") {
			t.Fatalf("the sync's requests %v: the reference never sends server/discover", methods)
		}
		up.Reset()
		erasCallEcho(t, led, alice, v.Slug)
		if methods := erasMethods(up); !slices.Contains(methods, "initialize") || slices.Contains(methods, "server/discover") {
			t.Fatalf("the call's requests %v: a classic call, the era known (no new probe)", methods)
		}
		for _, r := range up.Requests() {
			if r.Header.Get("Mcp-Method") != "" || r.Header.Get("MCP-Protocol-Version") == "2026-07-28" {
				t.Fatalf("a classic request %q carries a modern header: Mcp-Method %q, MCP-Protocol-Version %q", r.Method, r.Header.Get("Mcp-Method"), r.Header.Get("MCP-Protocol-Version"))
			}
		}
		erasExpectVersion(t, s, v, "2025-11-25")
	})

	t.Run("dual-era: syncs and serves a call", func(t *testing.T) {
		v, up, _ := erasServer(t, admin, fakes.EraDual, nil)
		erasExpectSynced(t, v, 1)
		methods := erasMethods(up)
		if decided {
			if !slices.Equal(methods, []string{"server/discover", "tools/list"}) {
				t.Fatalf("the sync's requests %v, want server/discover then tools/list (no initialize)", methods)
			}
		} else if !slices.Contains(methods, "initialize") || slices.Contains(methods, "server/discover") {
			t.Fatalf("the sync's requests %v: the reference speaks the classic era only", methods)
		}
		up.Reset()
		erasCallEcho(t, led, alice, v.Slug)
		calls := up.Calls()
		if len(calls) != 1 {
			t.Fatalf("the upstream saw %d tools/call, want 1", len(calls))
		}
		h := calls[0].Header
		if decided {
			if h.Get("MCP-Protocol-Version") != "2026-07-28" || h.Get("Mcp-Method") != "tools/call" || h.Get("Mcp-Name") != "echo" {
				t.Fatalf("modern tools/call headers: MCP-Protocol-Version %q, Mcp-Method %q, Mcp-Name %q", h.Get("MCP-Protocol-Version"), h.Get("Mcp-Method"), h.Get("Mcp-Name"))
			}
			if methods := erasMethods(up); !slices.Equal(methods, []string{"tools/call"}) {
				t.Fatalf("the call's requests %v, want only tools/call (era cached, no session)", methods)
			}
		} else if h.Get("MCP-Protocol-Version") == "2026-07-28" || h.Get("Mcp-Method") != "" {
			t.Fatalf("the reference sent a modern header: MCP-Protocol-Version %q, Mcp-Method %q", h.Get("MCP-Protocol-Version"), h.Get("Mcp-Method"))
		}
		erasExpectVersion(t, s, v, "2026-07-28")
	})

	t.Run("modern-only", func(t *testing.T) {
		v, up, _ := erasServer(t, admin, fakes.EraModernOnly, nil)
		if !decided {
			// The reference's initialize is refused with 400: the sync fails as an unreachable upstream.
			if v.ToolCount != 0 || v.LastSyncError == nil || *v.LastSyncError != catalogMsgUnreachable || v.ProtocolVersion != nil {
				t.Fatalf("reference: toolCount %d, lastSyncError %q, protocolVersion %v, want 0 tools and %q", v.ToolCount, v.syncError(), erasDeref(v.ProtocolVersion), catalogMsgUnreachable)
			}
			if methods := erasMethods(up); len(methods) == 0 || methods[0] != "initialize" || slices.Contains(methods, "server/discover") {
				t.Fatalf("reference: requests %v", methods)
			}
			return
		}
		erasExpectSynced(t, v, 1)
		if methods := erasMethods(up); slices.Contains(methods, "initialize") {
			t.Fatalf("the sync's requests %v: a modern upstream gets no initialize", methods)
		}
		up.Reset()
		erasCallEcho(t, led, alice, v.Slug)
		erasExpectVersion(t, s, v, "2026-07-28")
	})

	t.Run("era switch: a cached era that stops working is probed again", func(t *testing.T) {
		v, up, _ := erasServer(t, admin, fakes.EraDual, nil)
		erasExpectSynced(t, v, 1)
		up.Reset()
		up.SetEra(fakes.EraLegacyOnly)
		erasCallEcho(t, led, alice, v.Slug)
		methods := erasMethods(up)
		if decided {
			// The cached modern call is refused, one server/discover finds the classic era and the
			// call is sent again in it.
			discover := slices.Index(methods, "server/discover")
			if n := erasCountOf(methods, "server/discover"); n != 1 || discover < 1 || methods[0] != "tools/call" ||
				!slices.Contains(methods[discover:], "initialize") || methods[len(methods)-1] != "tools/call" {
				t.Fatalf("the call's requests %v, want the refused modern tools/call, one server/discover, initialize, tools/call", methods)
			}
		} else if slices.Contains(methods, "server/discover") || !slices.Contains(methods, "initialize") {
			t.Fatalf("reference: the call's requests %v (classic all along)", methods)
		}
		if got := gwOutcomes(gwRows(t, s, v.Slug)); !slices.Equal(got, []string{"ok"}) {
			t.Fatalf("call log outcomes %v, want [ok]", got)
		}
		// A call writes nothing: the version changes at the next sync.
		erasExpectVersion(t, s, catalogGet(t, admin, v.Slug), "2026-07-28")
		catalogSyncOK(t, admin, v.Slug)
		erasExpectVersion(t, s, catalogGet(t, admin, v.Slug), "2025-11-25")
	})

	t.Run("x-mcp-header: the argument rides in Mcp-Param-*", func(t *testing.T) {
		tool := fakes.Tool{
			Name:        "regional",
			Description: "A tool whose region argument is mirrored into a header.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"region": map[string]any{"type": "string", "x-mcp-header": "Region"}},
			},
		}
		v, up, _ := erasServer(t, admin, fakes.EraDual, []fakes.Tool{tool})
		erasExpectSynced(t, v, 1)
		up.Reset()
		res := alice.call(led, v.Slug+".regional", map[string]any{"region": "eu-west"})
		if res.IsError || catalogText(res) != `{"region":"eu-west"}` {
			t.Fatalf("call_tool: isError %v text %q", res.IsError, catalogText(res))
		}
		calls := up.Calls()
		if len(calls) != 1 {
			t.Fatalf("the upstream saw %d tools/call, want 1", len(calls))
		}
		got := calls[0].Header.Values("Mcp-Param-Region")
		if decided {
			if !slices.Equal(got, []string{"eu-west"}) {
				t.Fatalf("Mcp-Param-Region %q, want [eu-west]", got)
			}
		} else if len(got) != 0 {
			t.Fatalf("reference: Mcp-Param-Region %q, want none", got)
		}
		erasExpectVersion(t, s, v, "2026-07-28")
	})

	t.Run("input_required", func(t *testing.T) {
		v, up, name := erasServer(t, admin, fakes.EraDual, nil)
		erasExpectSynced(t, v, 1)
		up.SetRawResult("echo", json.RawMessage(`{"resultType":"input_required","inputRequests":{"region":{"method":"elicitation/create","params":{"message":"Which region?","requestedSchema":{"type":"object","properties":{"region":{"type":"string"}}}}}},"requestState":"opaque-1"}`))
		got := mcpToolsCall(t, led, s.Anonymous(), alice.token, "call_tool", map[string]any{"tool": v.Slug + ".echo", "arguments": map[string]any{"text": "hi"}})
		delete(got, "_meta")
		rows := gwOutcomes(gwRows(t, s, v.Slug))
		if decided {
			want := map[string]any{"content": []any{map[string]any{"type": "text", "text": name + " asked for user input, which your client's protocol version does not support."}}, "isError": true}
			if !reflect.DeepEqual(got, want) || !slices.Equal(rows, []string{"upstream_error"}) {
				t.Fatalf("result %v (call log %v), want %v and [upstream_error]", got, rows, want)
			}
		} else if want := map[string]any{"content": []any{}}; !reflect.DeepEqual(got, want) || !slices.Equal(rows, []string{"ok"}) {
			// The reference projects the result as any other: no content becomes [], the rest is dropped.
			t.Fatalf("reference: result %v (call log %v), want %v and [ok]", got, rows, want)
		}
		erasExpectVersion(t, s, v, "2026-07-28")
	})
}

func erasCountOf(list []string, s string) int {
	n := 0
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}
