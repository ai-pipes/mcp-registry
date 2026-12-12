package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// wantMeta is the params._meta of every modern request (Global Constraints).
const wantMeta = `{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"mcp-registry","version":"1.0.0"},"io.modelcontextprotocol/clientCapabilities":{}}`

// paramsOf decodes a request body's params as a generic object.
func paramsOf(t *testing.T, r seen) map[string]any {
	t.Helper()
	var body struct {
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Fatalf("%s: %v", r.Body, err)
	}
	return body.Params
}

func sameJSON(t *testing.T, got any, want string) bool {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(got, w)
}

func modernTarget(f *fake, over ...func(*kernel.UpstreamTarget)) kernel.UpstreamTarget {
	return target(f, append([]func(*kernel.UpstreamTarget){func(t *kernel.UpstreamTarget) { t.Protocol = "2026-07-28" }}, over...)...)
}

// checkModernRequest asserts what every modern request carries.
func checkModernRequest(t *testing.T, r seen) {
	t.Helper()
	if got := r.Header.Get("Mcp-Protocol-Version"); got != "2026-07-28" {
		t.Errorf("%s: MCP-Protocol-Version = %q", r.RPC, got)
	}
	if got := r.Header.Get("Mcp-Method"); got != r.RPC {
		t.Errorf("%s: Mcp-Method = %q", r.RPC, got)
	}
	if got := r.Header.Get("Mcp-Session-Id"); got != "" {
		t.Errorf("%s: Mcp-Session-Id = %q", r.RPC, got)
	}
	if got := r.Header.Get("Authorization"); got != "Bearer tok-1" {
		t.Errorf("%s: Authorization = %q", r.RPC, got)
	}
	if !sameJSON(t, paramsOf(t, r)["_meta"], wantMeta) {
		t.Errorf("%s: _meta = %v", r.RPC, paramsOf(t, r)["_meta"])
	}
}

func TestModernListAndCall(t *testing.T) {
	for _, mode := range []string{"modern json", "modern sse", "dual"} {
		t.Run(mode, func(t *testing.T) {
			f := newFake(t)
			f.set(func(c *cfg) {
				c.tools, c.pageSize = rawTools(5), 2
				c.modern, c.dual, c.sse = mode != "dual", mode == "dual", mode == "modern sse"
				c.session = "never-issued" // only initialize would issue it
			})
			c := newClient()
			listed, err := c.ListTools(context.Background(), target(f))
			if err != nil {
				t.Fatal(err)
			}
			if listed.Protocol != "2026-07-28" || len(listed.Tools) != 5 || len(listed.Dropped) != 0 {
				t.Fatalf("listed: protocol %q, %d tools, dropped %v", listed.Protocol, len(listed.Tools), listed.Dropped)
			}
			for i, tool := range listed.Tools {
				if tool.Name != fmt.Sprintf("tool_%d", i) {
					t.Fatalf("tool %d is %s", i, tool.Name)
				}
			}
			want := []string{"POST server/discover", "POST tools/list", "POST tools/list", "POST tools/list"}
			if got := f.methods(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("ListTools sent %v, want %v", got, want)
			}
			reqs := f.requests()
			for _, r := range reqs {
				checkModernRequest(t, r)
			}
			if p := paramsOf(t, reqs[0]); len(p) != 1 {
				t.Errorf("discover params = %v, want _meta only", p)
			}
			if p := paramsOf(t, reqs[1]); len(p) != 1 {
				t.Errorf("first page params = %v, want _meta only", p)
			}
			for i, cursor := range map[int]string{2: "2", 3: "4"} {
				if p := paramsOf(t, reqs[i]); p["cursor"] != cursor || len(p) != 2 {
					t.Errorf("page %d params = %v, want cursor %q beside _meta", i, p, cursor)
				}
			}

			// a call on a stored modern version: no probe, no handshake, the result as sent
			result := `{"content":[{"type":"text","text":"hi"}],"structuredContent":{"n":12345678901234567890},"isError":false,"resultType":"complete","ttlMs":0,"_meta":{"k":"v"},"extra":[1,2]}`
			f.set(func(c *cfg) { c.callResult = json.RawMessage(result) })
			f.mu.Lock()
			f.reqs = nil
			f.mu.Unlock()
			got, err := callTool(context.Background(), c, modernTarget(f), "tool_1", nil, json.RawMessage(`{"big": 12345678901234567890, "f": 1.0}`))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != result {
				t.Fatalf("result changed:\n got  %s\n want %s", got, result)
			}
			if got := f.methods(); fmt.Sprint(got) != "[POST tools/call]" {
				t.Fatalf("CallTool sent %v", got)
			}
			call := f.requests()[0]
			checkModernRequest(t, call)
			if got := call.Header.Get("Mcp-Name"); got != "tool_1" {
				t.Errorf("Mcp-Name = %q", got)
			}
			if !strings.Contains(string(call.Body), `"arguments":{"big":12345678901234567890,"f":1.0}`) {
				t.Errorf("arguments not sent as given: %s", call.Body)
			}
			if p := paramsOf(t, call); p["name"] != "tool_1" || len(p) != 3 {
				t.Errorf("call params = %v", p)
			}
		})
	}
}

// A call whose era is not stored probes first, then speaks the era found.
func TestCallWithoutAStoredVersionProbes(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	if _, err := callTool(context.Background(), newClient(), target(f), "t", nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.methods(); fmt.Sprint(got) != "[POST server/discover POST tools/call]" {
		t.Fatalf("sent %v", got)
	}
}

func TestLegacyUpstreamsFallBack(t *testing.T) {
	for _, mode := range []string{"", "404html", "405", "rpc-json", "rpc-sse"} {
		t.Run("discover="+mode, func(t *testing.T) {
			f := newFake(t)
			f.set(func(c *cfg) { c.tools, c.discover, c.session = rawTools(2), mode, "sess-1" })
			c := newClient()
			listed, err := c.ListTools(context.Background(), target(f))
			if err != nil {
				t.Fatal(err)
			}
			if listed.Protocol != "2025-11-25" || len(listed.Tools) != 2 {
				t.Fatalf("protocol %q, %d tools", listed.Protocol, len(listed.Tools))
			}
			// the legacy session the fallback opened is ended with one DELETE once the operation is done
			if d := deletesOf(t, f, 1); len(d) != 1 || d[0].Header.Get("Mcp-Session-Id") != "sess-1" {
				t.Fatalf("the fallback's session is ended with one DELETE: %v", f.methods())
			}
			want := []string{"POST server/discover", "POST initialize", "POST notifications/initialized", "POST tools/list", "DELETE"}
			if got := f.methods(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("sent %v, want %v", got, want)
			}
			reqs := f.requests()
			probe := reqs[0]
			if got := probe.Header.Get("Authorization"); got != "Bearer tok-1" {
				t.Errorf("the probe carried Authorization = %q", got)
			}
			if got := probe.Header.Get("X-Extra"); got != "yes" {
				t.Errorf("the probe carried X-Extra = %q", got)
			}
			if probe.Header.Get("Mcp-Protocol-Version") != "2026-07-28" || probe.Header.Get("Mcp-Method") != "server/discover" {
				t.Errorf("probe headers: %v", probe.Header)
			}
			// the legacy exchange is today's: initialize without a version header, then the
			// negotiated one with the session, and none of the modern headers
			if got := reqs[1].Header.Get("Mcp-Protocol-Version"); got != "" {
				t.Errorf("initialize carried Mcp-Protocol-Version %q", got)
			}
			if p := paramsOf(t, reqs[1]); p["_meta"] != nil || p["protocolVersion"] != "2025-11-25" {
				t.Errorf("initialize params = %v", p)
			}
			for _, r := range reqs[1:] {
				if r.Header.Get("Mcp-Method") != "" || r.Header.Get("Mcp-Name") != "" {
					t.Errorf("%s carried a modern header: %v", r.RPC, r.Header)
				}
				if strings.Contains(string(r.Body), "_meta") {
					t.Errorf("%s carried _meta: %s", r.RPC, r.Body)
				}
			}
			for _, r := range reqs[2:] {
				if r.Header.Get("Mcp-Protocol-Version") != "2025-11-25" || r.Header.Get("Mcp-Session-Id") != "sess-1" {
					t.Errorf("%s: %v", r.RPC, r.Header)
				}
			}

			// a call of unknown era (a client with nothing cached) probes and falls back the same
			// way; a stored legacy one does not probe
			f.mu.Lock()
			f.reqs = nil
			f.mu.Unlock()
			if _, err := callTool(context.Background(), newClient(), target(f), "t", nil, nil); err != nil {
				t.Fatal(err)
			}
			if d := deletesOf(t, f, 1); len(d) != 1 {
				t.Fatalf("the call's fallback session is ended with one DELETE: %v", f.methods())
			}
			want = []string{"POST server/discover", "POST initialize", "POST notifications/initialized", "POST tools/call", "DELETE"}
			if got := f.methods(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("CallTool sent %v, want %v", got, want)
			}
			f.mu.Lock()
			f.reqs = nil
			f.mu.Unlock()
			if _, err := callTool(context.Background(), newClient(), target(f, func(t *kernel.UpstreamTarget) { t.Protocol = "2025-06-18" }), "t", nil, nil); err != nil {
				t.Fatal(err)
			}
			if d := deletesOf(t, f, 1); len(d) != 1 {
				t.Fatalf("the stored legacy call's session is ended with one DELETE: %v", f.methods())
			}
			want = []string{"POST initialize", "POST notifications/initialized", "POST tools/call", "DELETE"}
			if got := f.methods(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("CallTool with a stored legacy version sent %v, want %v", got, want)
			}
		})
	}
}

// The probe's answer decides the era by the rules of Builder-check 3.
func TestProbeAnswersDecideTheEra(t *testing.T) {
	rpcErrBody := func(code int, data string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":%d,"message":"m","data":%s}}`, code, data)
	}
	cases := []struct {
		name     string
		status   int
		body     string
		protocol string
	}{
		{"-32020 at 400", 400, rpcErrBody(-32020, `null`), "2026-07-28"},
		{"-32021 at 400", 400, rpcErrBody(-32021, `null`), "2026-07-28"},
		{"-32022 naming the modern version", 400, rpcErrBody(-32022, `{"supported":["2026-07-28"]}`), "2026-07-28"},
		{"-32022 naming only legacy versions", 400, rpcErrBody(-32022, `{"supported":["2025-06-18"]}`), "2025-11-25"},
		{"-32020 at 400 with a null id", 400, `{"jsonrpc":"2.0","error":{"code":-32020,"message":"m"},"id":null}`, "2026-07-28"},
		{"-32021 at 400 without an id", 400, `{"jsonrpc":"2.0","error":{"code":-32021,"message":"m"}}`, "2026-07-28"},
		{"-32022 at 400 with a null id naming the modern version", 400, `{"jsonrpc":"2.0","error":{"code":-32022,"message":"m","data":{"supported":["2026-07-28"]}},"id":null}`, "2026-07-28"},
		{"-32601 at 404", 404, rpcErrBody(-32601, `null`), "2025-11-25"},
		{"session required at 400", 400, rpcErrBody(-32000, `null`), "2025-11-25"},
		{"200 unparsable", 200, `not json`, "2025-11-25"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.set(func(c *cfg) {
				c.tools, c.discoverStatus, c.discoverBody = rawTools(1), tc.status, tc.body
				// a modern verdict meets a server that refuses initialize and every request without
				// the modern headers, so the list proves they were sent; a legacy one meets a
				// server whose initialize works
				c.modern = tc.protocol == "2026-07-28"
				c.dual = !c.modern
			})
			listed, err := newClient().ListTools(context.Background(), target(f))
			if err != nil {
				t.Fatal(err)
			}
			if listed.Protocol != tc.protocol {
				t.Fatalf("protocol = %q, want %q (sent %v)", listed.Protocol, tc.protocol, f.methods())
			}
			if tc.protocol == "2026-07-28" && f.count("initialize") != 0 {
				t.Fatalf("a modern server got initialize: %v", f.methods())
			}
		})
	}
}

func TestProbe401IsUnauthorized(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) {
		c.failOn, c.failStatus, c.failBody = "server/discover", 401, `{"jsonrpc":"2.0","id":1,"error":{"code":-32020,"message":"x"}}`
	})
	_, err := newClient().ListTools(context.Background(), target(f))
	_ = wantKind(t, err, kernel.UpstreamUnauthorized)
	if got := f.methods(); fmt.Sprint(got) != "[POST server/discover]" {
		t.Fatalf("sent %v", got)
	}
}

func TestProbe5xxAndTimeoutFail(t *testing.T) {
	for _, status := range []int{429, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f := newFake(t)
			f.set(func(c *cfg) { c.failOn, c.failStatus = "server/discover", status })
			c := newClient()
			_, err := c.ListTools(context.Background(), target(f))
			_ = wantKind(t, err, kernel.UpstreamTransport)
			if got := f.methods(); fmt.Sprint(got) != "[POST server/discover]" {
				t.Fatalf("sent %v", got)
			}
			// nothing cached: a call with no stored version probes again
			f.reset()
			_, err = callTool(context.Background(), c, target(f), "t", nil, nil)
			_ = wantKind(t, err, kernel.UpstreamTransport)
			if got := f.methods(); fmt.Sprint(got) != "[POST server/discover]" {
				t.Fatalf("call sent %v, want only the probe (no cached era)", got)
			}
		})
	}
	t.Run("slow", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.discoverDelay = 5 * time.Second })
		_, err := newClient().ListTools(context.Background(), target(f, func(tg *kernel.UpstreamTarget) { tg.Timeout = 200 * time.Millisecond }))
		_ = wantKind(t, err, kernel.UpstreamTimeout)
		if got := f.methods(); fmt.Sprint(got) != "[POST server/discover]" {
			t.Fatalf("sent %v", got)
		}
	})
	t.Run("too large", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) {
			c.modern = true
			c.discoverResult = `{"supportedVersions":["2026-07-28"],"capabilities":{"tools":{}},"pad":"` + strings.Repeat("x", 100_000) + `"}`
		})
		_, err := newClient().ListTools(context.Background(), target(f, func(tg *kernel.UpstreamTarget) { tg.MaxResponseBytes = 64 << 10 }))
		_ = wantKind(t, err, kernel.UpstreamTooLarge)
		if got := f.methods(); fmt.Sprint(got) != "[POST server/discover]" {
			t.Fatalf("sent %v", got)
		}
	})
}

func TestUnsupportedVersionsFail(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*cfg)
		want  []string
	}{
		{"discover result", func(c *cfg) {
			c.modern = true
			c.discoverResult = `{"supportedVersions":["1999-01-01","garbage",7,"2000-01-01","2001-01-01","2002-01-01","2003-01-01","2004-01-01"],"capabilities":{"tools":{}}}`
		}, []string{"1999-01-01", "2000-01-01", "2001-01-01", "2002-01-01", "2003-01-01"}},
		{"-32022 data", func(c *cfg) {
			c.discoverStatus = 400
			c.discoverBody = `{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"m","data":{"supported":["2030-01-01","x"]}}}`
		}, []string{"2030-01-01"}},
		{"empty list", func(c *cfg) {
			c.modern = true
			c.discoverResult = `{"supportedVersions":[],"capabilities":{}}`
		}, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.set(tc.setup)
			_, err := newClient().ListTools(context.Background(), target(f))
			ue := wantKind(t, err, kernel.UpstreamTransport)
			if ue.Versions == nil || !reflect.DeepEqual(ue.Versions, tc.want) {
				t.Fatalf("versions = %#v, want %#v", ue.Versions, tc.want)
			}
			if got := f.methods(); fmt.Sprint(got) != "[POST server/discover]" {
				t.Fatalf("sent %v: no fallback after an unsupported answer", got)
			}
		})
	}
}

func TestDroppedXMCPHeaderTools(t *testing.T) {
	tools := []json.RawMessage{
		json.RawMessage(`{"name":"ok","inputSchema":{"type":"object","properties":{"r":{"type":"string","x-mcp-header":"Region"}}}}`),
		json.RawMessage(`{"name":"empty","inputSchema":{"type":"object","properties":{"r":{"type":"string","x-mcp-header":""}}}}`),
		json.RawMessage(`{"name":"plain","inputSchema":{"type":"object"}}`),
		json.RawMessage(`{"name":"number","inputSchema":{"type":"object","properties":{"n":{"type":"number","x-mcp-header":"N"}}}}`),
	}
	f := newFake(t)
	f.set(func(c *cfg) { c.tools, c.pageSize, c.modern = tools, 3, true })
	listed, err := newClient().ListTools(context.Background(), target(f))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	if fmt.Sprint(names) != "[ok plain]" {
		t.Errorf("tools = %v", names)
	}
	want := []kernel.UpstreamDroppedTool{{Name: "empty", Reason: "empty"}, {Name: "number", Reason: "type"}}
	if !reflect.DeepEqual(listed.Dropped, want) {
		t.Errorf("dropped = %+v, want %+v", listed.Dropped, want)
	}

	// a legacy upstream's tools are never judged by the modern rule
	f2 := newFake(t)
	f2.set(func(c *cfg) { c.tools = tools })
	listed, err = newClient().ListTools(context.Background(), target(f2))
	if err != nil || len(listed.Tools) != 4 || listed.Dropped != nil {
		t.Fatalf("legacy: err %v, %d tools, dropped %v", err, len(listed.Tools), listed.Dropped)
	}
}

const paramSchema = `{"type":"object","properties":{
	"region":{"type":"string","x-mcp-header":"Region"},
	"count":{"type":"integer","x-mcp-header":"Count"},
	"flag":{"type":"boolean","x-mcp-header":"Flag"},
	"note":{"type":"string","x-mcp-header":"Note"},
	"gone":{"type":"string","x-mcp-header":"Gone"},
	"nested":{"type":"object","properties":{"id":{"type":"string","x-mcp-header":"Inner-Id"}}}}}`

func TestModernCallSendsParamHeaders(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	args := `{"region":"eu-west","count":1e3,"flag":false,"note":"héllo","gone":null,"nested":{"id":"x y"}}`
	if _, err := callTool(context.Background(), newClient(), modernTarget(f), "naïve tool", json.RawMessage(paramSchema), json.RawMessage(args)); err != nil {
		t.Fatal(err)
	}
	r := f.requests()[0]
	want := map[string]string{
		"Mcp-Param-Region":   "eu-west",
		"Mcp-Param-Count":    "1000",
		"Mcp-Param-Flag":     "false",
		"Mcp-Param-Note":     "=?base64?aMOpbGxv?=",
		"Mcp-Param-Inner-Id": "x y",
		"Mcp-Name":           "=?base64?bmHDr3ZlIHRvb2w=?=",
		"Mcp-Method":         "tools/call",
	}
	for k, v := range want {
		if got := r.Header.Values(k); len(got) != 1 || got[0] != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if got := r.Header.Values("Mcp-Param-Gone"); len(got) != 0 {
		t.Errorf("a null argument sent Mcp-Param-Gone %q", got)
	}
	// a legacy call sends none of them
	f2 := newFake(t)
	if _, err := callTool(context.Background(), newClient(), target(f2), "t", json.RawMessage(paramSchema), json.RawMessage(args)); err != nil {
		t.Fatal(err)
	}
	for _, r := range f2.requests() {
		for k := range r.Header {
			if strings.HasPrefix(k, "Mcp-Param-") || k == "Mcp-Name" || (k == "Mcp-Method" && r.RPC != "server/discover") {
				t.Errorf("legacy %s carried %s", r.RPC, k)
			}
		}
	}
}

func TestModernProtocolHeadersWinOverTargetHeaders(t *testing.T) {
	headers := func(tg *kernel.UpstreamTarget) {
		tg.Headers = hdr(map[string]string{
			"Authorization":    "Bearer tok-1",
			"Mcp-Name":         "secret",
			"mcp-method":       "forged",
			"Mcp-Param-Region": "target-region",
			"Mcp-Param-Other":  "kept",
		})
	}
	args := json.RawMessage(`{"region":"eu"}`)

	// legacy: the target's headers go as today
	legacy := newFake(t)
	if _, err := callTool(context.Background(), newClient(), target(legacy, headers, func(tg *kernel.UpstreamTarget) { tg.Protocol = "2025-11-25" }), "tool_0", json.RawMessage(paramSchema), args); err != nil {
		t.Fatal(err)
	}
	for _, r := range legacy.requests() {
		if r.Header.Get("Mcp-Name") != "secret" || r.Header.Get("Mcp-Method") != "forged" || r.Header.Get("Mcp-Param-Region") != "target-region" {
			t.Errorf("legacy %s: %v", r.RPC, r.Header)
		}
	}

	// modern: the protocol's values win, a target header the call does not set stays
	modern := newFake(t)
	modern.set(func(c *cfg) { c.modern = true })
	if _, err := callTool(context.Background(), newClient(), modernTarget(modern, headers), "tool_0", json.RawMessage(paramSchema), args); err != nil {
		t.Fatal(err)
	}
	r := modern.requests()[0]
	for k, v := range map[string]string{"Mcp-Name": "tool_0", "Mcp-Method": "tools/call", "Mcp-Param-Region": "eu", "Mcp-Param-Other": "kept", "Authorization": "Bearer tok-1"} {
		if got := r.Header.Values(k); len(got) != 1 || got[0] != v {
			t.Errorf("modern %s = %q, want %q", k, got, v)
		}
	}
}

// A modern SSE answer cut after an event that carries an id is not resumed: no GET (with
// Last-Event-ID) follows, and the operation is a transport failure. The legacy era, which resumes,
// is the control: the same cut there is followed by a GET.
func TestModernStreamIsNotResumed(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern, c.sse, c.cutAfterEvent = true, true, true })
	_, err := callTool(context.Background(), newClient(), modernTarget(f), "t", nil, nil)
	_ = wantKind(t, err, kernel.UpstreamTransport)
	if got := f.methods(); fmt.Sprint(got) != "[POST tools/call]" {
		t.Fatalf("sent %v, want the call alone (no resumption)", got)
	}

	legacy := newFake(t)
	legacy.set(func(c *cfg) { c.sse, c.cutAfterEvent = true, true })
	_, _ = callTool(context.Background(), newClient(), target(legacy, func(tg *kernel.UpstreamTarget) { tg.Protocol = "2025-11-25" }), "t", nil, nil)
	resumed := false
	for _, r := range legacy.requests() {
		if r.HTTP == http.MethodGet && r.Header.Get("Last-Event-Id") == "ev-1" {
			resumed = true
		}
	}
	if !resumed {
		t.Fatalf("control: the legacy era did not resume the cut stream: %v", legacy.methods())
	}
}
