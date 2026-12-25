//go:build integration

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5"
)

// mcpFake is the smallest upstream MCP server over Streamable HTTP that a synchronisation talks
// to: initialize, notifications/initialized and tools/list, as JSON. It records the Authorization
// header of every tools/list.
type mcpFake struct {
	srv *httptest.Server

	mu      sync.Mutex
	tools   []string
	schema  string // the inputSchema of every tool; empty means {"type":"object"}
	suffix  string // appended to every description: a change the sync must notice
	down    bool
	reject  bool // answer every request 401
	auths   []string
	hold    chan struct{} // when set, tools/list blocks until it is closed or the request ends
	listed  atomic.Int32  // tools/list requests that arrived
	arrived chan struct{} // one signal per tools/list request

	// call answers tools/call (the gateway's call_tool tests); nil answers 202 like any other
	// method. It runs outside the lock.
	call        func(c upstreamCall) callAnswer
	calls       []upstreamCall // every tools/call that arrived, in order
	callArrived chan struct{}  // one signal per tools/call request

	// listChanged: initialize announces tools.listChanged and a GET opens an event stream that
	// notify writes notifications/tools/list_changed on (the watcher's tests); otherwise GET is 405.
	listChanged bool
	// modern: the fake speaks MCP 2026-07-28 only: it answers server/discover and refuses initialize.
	modern  bool
	streams map[chan struct{}]bool
}

// upstreamCall is one tools/call as the fake saw it: the Authorization header, the tool name and
// the raw arguments, and the trace context the request carried.
type upstreamCall struct {
	Auth string
	Name string
	Args string

	Traceparent, Tracestate string
}

// callAnswer is what the fake sends for a tools/call: a non-zero Status answers with that bare
// HTTP status (401 rejects the credential); otherwise Result is the JSON-RPC result object, or
// RPCError the JSON-RPC error object (code and message). Hold, when set, blocks the answer until it
// is closed or the request ends (a call in flight at shutdown).
type callAnswer struct {
	Status   int
	Result   string
	RPCError string
	Hold     chan struct{}
}

func newMCPFake(t *testing.T, tools ...string) *mcpFake {
	t.Helper()
	f := &mcpFake{tools: tools, arrived: make(chan struct{}, 64), callArrived: make(chan struct{}, 256)}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *mcpFake) url() string { return f.srv.URL + "/mcp" }

func (f *mcpFake) setReject(v bool) { f.mu.Lock(); f.reject = v; f.mu.Unlock() }

func (f *mcpFake) setDown(v bool) { f.mu.Lock(); f.down = v; f.mu.Unlock() }

func (f *mcpFake) setHold(c chan struct{}) { f.mu.Lock(); f.hold = c; f.mu.Unlock() }

func (f *mcpFake) setCall(fn func(upstreamCall) callAnswer) { f.mu.Lock(); f.call = fn; f.mu.Unlock() }

// seenCalls is a copy of the tools/call requests that arrived.
func (f *mcpFake) seenCalls() []upstreamCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *mcpFake) authHeaders() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.auths)
}

func (f *mcpFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodGet && f.announces() {
		f.stream(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "no stream", http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var in struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ProtocolVersion string          `json:"protocolVersion"`
			Name            string          `json:"name"`
			Arguments       json.RawMessage `json:"arguments"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &in)
	f.mu.Lock()
	down, hold, tools, suffix, reject := f.down, f.hold, slices.Clone(f.tools), f.suffix, f.reject
	callFn, schema, modern := f.call, f.schema, f.modern
	if schema == "" {
		schema = `{"type":"object"}`
	}
	if in.Method == "tools/call" {
		f.calls = append(f.calls, upstreamCall{
			Auth: r.Header.Get("Authorization"), Name: in.Params.Name, Args: string(in.Params.Arguments),
			Traceparent: r.Header.Get("traceparent"), Tracestate: r.Header.Get("tracestate"),
		})
	}
	if in.Method == "tools/list" {
		f.auths = append(f.auths, r.Header.Get("Authorization"))
	}
	f.mu.Unlock()
	if reject {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	if down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	reply := func(result string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, in.ID, result)
	}
	switch {
	case modern && in.Method == "initialize":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32022,"message":"unsupported","data":{"supported":["2026-07-28"]}}}`, in.ID)
		return
	case modern && in.Method == "server/discover":
		reply(`{"supportedVersions":["2026-07-28"],"capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1"},"resultType":"complete"}`)
		return
	}
	switch in.Method {
	case "initialize":
		tools := `{}`
		if f.announces() {
			tools = `{"listChanged":true}`
		}
		reply(fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"tools":%s},"serverInfo":{"name":"fake","version":"1"}}`, in.Params.ProtocolVersion, tools))
	case "tools/list":
		f.listed.Add(1)
		select {
		case f.arrived <- struct{}{}:
		default:
		}
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		parts := make([]string, len(tools))
		for i, n := range tools {
			parts[i] = fmt.Sprintf(`{"name":%q,"description":"the %s tool%s","inputSchema":%s}`, n, n, suffix, schema)
		}
		reply(`{"tools":[` + strings.Join(parts, ",") + `]}`)
	case "tools/call":
		select {
		case f.callArrived <- struct{}{}:
		default:
		}
		if callFn == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		a := callFn(upstreamCall{Auth: r.Header.Get("Authorization"), Name: in.Params.Name, Args: string(in.Params.Arguments)})
		if a.Hold != nil {
			select {
			case <-a.Hold:
			case <-r.Context().Done():
				return
			}
		}
		switch {
		case a.Status != 0:
			http.Error(w, "refused", a.Status)
		case a.RPCError != "":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":%s}`, in.ID, a.RPCError)
		default:
			reply(a.Result)
		}
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func (f *mcpFake) setModern(v bool) { f.mu.Lock(); f.modern = v; f.mu.Unlock() }

func (f *mcpFake) setListChanged(v bool) { f.mu.Lock(); f.listChanged = v; f.mu.Unlock() }

func (f *mcpFake) announces() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listChanged
}

// openStreams is the number of GET event streams open now.
func (f *mcpFake) openStreams() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.streams)
}

// notify writes notifications/tools/list_changed on every open stream.
func (f *mcpFake) notify() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.streams {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (f *mcpFake) stream(w http.ResponseWriter, r *http.Request) {
	c := make(chan struct{}, 8)
	f.mu.Lock()
	if f.streams == nil {
		f.streams = map[chan struct{}]bool{}
	}
	f.streams[c] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.streams, c)
		f.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	w.(http.Flusher).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c:
			_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n")
			w.(http.Flusher).Flush()
		}
	}
}

// admin is the REST client of one signed-in person.
type person struct {
	s      *realServer
	cookie string
}

// do sends the request and decodes a JSON answer into any (nil for an empty body).
func (p person) do(method, path string, body any) (int, any, string) {
	p.s.t.Helper()
	status, raw, _ := call(p.s.t, method, p.s.base+path, p.cookie, body)
	var v any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &v); err != nil {
			p.s.t.Fatalf("%s %s: not JSON: %s", method, path, raw)
		}
	}
	return status, v, string(raw)
}

func serverBody(slug, url string, auth map[string]any) map[string]any {
	return map[string]any{"slug": slug, "name": slug, "description": "d", "url": url, "auth": auth, "access": map[string]any{"kind": "all"}}
}

func refsOf(v any) []string {
	var out []string
	for _, e := range v.([]any) {
		for _, tl := range e.(map[string]any)["tools"].([]any) {
			out = append(out, tl.(map[string]any)["ref"].(string))
		}
	}
	slices.Sort(out)
	return out
}

func catalogConfig(c *config.Config) {
	c.UpstreamMaxResponseBytes = 1 << 20
	c.SyncMaxTools = 2000
	c.SyncIntervalHours = 6
}

func outboxTypes(t *testing.T, url string) map[string]int {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	rows, err := conn.Query(context.Background(), `select type, count(*)::int from platform.outbox where processed_at is null group by type`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			t.Fatal(err)
		}
		out[typ] = n
	}
	return out
}

func TestCatalogOnTheComposedServer(t *testing.T) {
	url := pgtest.StartURL(t)
	rs := startReal(t, url, newKey(t), catalogConfig)
	admin := person{rs, rs.person("alice", idapp.RoleAdmin)}
	member := person{rs, rs.person("bob", idapp.RoleMember)}
	up := newMCPFake(t, "alpha", "beta")

	t.Run("a none server is created, synchronised and visible to members", func(t *testing.T) {
		status, v, raw := admin.do("POST", "/api/servers", serverBody("files", up.url(), map[string]any{"kind": "none"}))
		if status != 201 {
			t.Fatalf("POST /api/servers: %d %s", status, raw)
		}
		view := v.(map[string]any)
		if view["toolCount"] != float64(2) || view["lastSyncError"] != nil || view["lastSyncAt"] == nil {
			t.Fatalf("view: %s", raw)
		}
		status, v, raw = member.do("GET", "/api/catalog", nil)
		if status != 200 || !slices.Equal(refsOf(v), []string{"files.alpha", "files.beta"}) {
			t.Fatalf("GET /api/catalog as a member: %d %s", status, raw)
		}
	})

	t.Run("the events wait in the outbox, unprocessed", func(t *testing.T) {
		got := outboxTypes(t, url)
		if got["catalog.tools_changed"] != 1 || got["catalog.server_changed"] < 1 {
			t.Fatalf("outbox: %v", got)
		}
	})

	t.Run("a shared secret reaches the upstream and never comes back", func(t *testing.T) {
		const secret = "s3cr3t-value-for-the-upstream"
		body := serverBody("vault", up.url(), map[string]any{"kind": "shared_secret", "header": "Authorization", "template": "Bearer {secret}"})
		body["secret"] = secret
		status, _, raw := admin.do("POST", "/api/servers", body)
		if status != 201 || !strings.Contains(raw, `"secretSet":true`) {
			t.Fatalf("POST: %d %s", status, raw)
		}
		if got := up.authHeaders(); got[len(got)-1] != "Bearer "+secret {
			t.Fatalf("the upstream saw %q", got)
		}
		for _, path := range []string{"/api/servers", "/api/servers/vault", "/api/catalog"} {
			_, _, raw := admin.do("GET", path, nil)
			if strings.Contains(raw, secret) {
				t.Errorf("GET %s returns the secret", path)
			}
		}
		if strings.Contains(rs.logs.String(), secret) {
			t.Error("the log has the secret")
		}
	})

	t.Run("a member cannot reach the administration", func(t *testing.T) {
		for _, c := range [][2]string{{"GET", "/api/servers"}, {"POST", "/api/servers"}, {"GET", "/api/servers/files"}, {"POST", "/api/servers/files/sync"}, {"PUT", "/api/servers/files/tools/alpha/hidden"}} {
			if status, _, raw := member.do(c[0], c[1], map[string]any{}); status != 403 {
				t.Errorf("%s %s as a member: %d %s", c[0], c[1], status, raw)
			}
		}
	})

	t.Run("an sk_ token is refused on the catalog and the administration", func(t *testing.T) {
		created, err := idapp.CreateToken(context.Background(), rs.deps, domain.Principal{UserID: adminID(t, rs, "alice"), Role: domain.RoleAdmin, Groups: []string{}, Via: domain.ViaSession}, idapp.CreateTokenInput{Name: "t"})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/api/servers", "/api/catalog", "/api/servers/files/tools"} {
			for name, cookie := range map[string]string{"alone": "", "next to an admin session": admin.cookie} {
				status, raw, _ := call(t, "GET", rs.base+path, cookie, nil, "Authorization", "Bearer "+created.Token.Reveal())
				if status != 401 || !strings.Contains(string(raw), "tokens do not work on the web API") {
					t.Errorf("GET %s with a token %s: %d %s", path, name, status, raw)
				}
			}
		}
	})

	t.Run("a hidden tool leaves the catalog and stays in the administration", func(t *testing.T) {
		if status, _, raw := admin.do("PUT", "/api/servers/files/tools/alpha/hidden", map[string]any{"hidden": true}); status != 204 {
			t.Fatalf("hide: %d %s", status, raw)
		}
		_, v, _ := member.do("GET", "/api/catalog", nil)
		if slices.Contains(refsOf(v), "files.alpha") {
			t.Fatalf("members still see the hidden tool: %v", refsOf(v))
		}
		_, v, _ = admin.do("GET", "/api/servers/files/tools", nil)
		if len(v.([]any)) != 2 {
			t.Fatalf("admin tools: %v", v)
		}
	})

	t.Run("a failed synchronisation answers 502 and leaves the tools", func(t *testing.T) {
		up.setDown(true)
		defer up.setDown(false)
		status, _, raw := admin.do("POST", "/api/servers/files/sync", nil)
		if status != 502 || !strings.Contains(raw, "sync_failed") {
			t.Fatalf("sync with the upstream down: %d %s", status, raw)
		}
		_, v, _ := admin.do("GET", "/api/servers/files/tools", nil)
		if len(v.([]any)) != 2 {
			t.Fatalf("tools after a failed sync: %v", v)
		}
		_, v, _ = admin.do("GET", "/api/servers/files", nil)
		if v.(map[string]any)["lastSyncError"] == nil {
			t.Fatal("lastSyncError not recorded")
		}
		if status, _, raw := admin.do("POST", "/api/servers/files/sync", nil); status != 502 {
			t.Fatalf("again: %d %s", status, raw)
		}
	})
	if status, _, raw := admin.do("POST", "/api/servers/files/sync", nil); status != 200 {
		t.Fatalf("sync after recovery: %d %s", status, raw)
	}

	t.Run("a personal-auth server nobody connected needs a connection", func(t *testing.T) {
		before := up.listed.Load()
		status, v, raw := admin.do("POST", "/api/servers", serverBody("personal", up.url(), map[string]any{"kind": "pat_user", "header": "Authorization", "template": "Bearer {secret}"}))
		if status != 201 || v.(map[string]any)["lastSyncError"] != "An administrator needs to connect this server" {
			t.Fatalf("create: %d %s", status, raw)
		}
		status, _, raw = admin.do("POST", "/api/servers/personal/sync", nil)
		if status != 400 || !strings.Contains(raw, "needs_connection") {
			t.Fatalf("sync: %d %s", status, raw)
		}
		if up.listed.Load() != before {
			t.Fatal("the upstream was contacted without credentials")
		}
	})
}

func adminID(t *testing.T, rs *realServer, sub string) string {
	t.Helper()
	res, err := idapp.ProvisionUser(context.Background(), rs.deps, idapp.ProvisionInput{Sub: sub, Name: sub, Role: idapp.RoleKeep})
	if err != nil {
		t.Fatal(err)
	}
	return res.ID
}

// The synchronisation job runs at start, after the listener is up and without holding it back,
// logs what the scheduler of TypeScript logs, and gives way to the shutdown.
func TestScheduledSyncAtStart(t *testing.T) {
	url := pgtest.StartURL(t)
	key := newKey(t)
	up := newMCPFake(t, "alpha")
	first := startReal(t, url, key, catalogConfig)
	admin := person{first, first.person("alice", idapp.RoleAdmin)}
	for slug, auth := range map[string]map[string]any{
		"files":    {"kind": "none"},
		"personal": {"kind": "pat_user", "header": "Authorization", "template": "Bearer {secret}"},
	} {
		if status, _, raw := admin.do("POST", "/api/servers", serverBody(slug, up.url(), auth)); status != 201 {
			t.Fatalf("create %s: %d %s", slug, status, raw)
		}
	}
	if code := first.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d", code)
	}

	t.Run("a sync in flight does not hold the server back and the shutdown cancels it", func(t *testing.T) {
		hold := make(chan struct{})
		up.setHold(hold)
		for len(up.arrived) > 0 {
			<-up.arrived
		}
		held := startReal(t, url, key, catalogConfig) // returns once `listening` is logged
		select {
		case <-up.arrived:
		case <-time.After(waitLimit):
			t.Fatalf("the job never asked the upstream\n%s", held.logs.String())
		}
		if status, body, _ := get(t, held.base+"/api/auth/methods"); status != 200 {
			t.Fatalf("while the first sync runs: %d %s", status, body)
		}
		if status, body, _ := get(t, held.base+"/healthz"); status != 200 {
			t.Fatalf("/healthz while the first sync runs: %d %s", status, body)
		}
		if code := held.stop("SIGTERM"); code != 0 {
			t.Fatalf("exit %d\n%s", code, held.logs.String())
		}
		if n := len(held.logs.find(t, "catalog sync: done")) + len(held.logs.find(t, "catalog sync: run failed")); n != 0 {
			t.Fatalf("a cancelled run logged %d records\n%s", n, held.logs.String())
		}
		up.setHold(nil)
	})

	t.Run("the finished run is logged with its failures", func(t *testing.T) {
		before := up.listed.Load()
		again := startReal(t, url, key, catalogConfig)
		again.waitFor("catalog sync: done")
		rec := again.logs.find(t, "catalog sync: done")[0]
		failed, _ := rec["failed"].([]any)
		if rec["servers"] != float64(2) || len(failed) != 1 || levelOf(rec) != levelInfo {
			t.Fatalf("record: %v", rec)
		}
		f := failed[0].(map[string]any)
		if f["server"] != "personal" || f["code"] != "needs_connection" || len(f) != 2 {
			t.Fatalf("failed: %v", failed)
		}
		if up.listed.Load() != before+1 {
			t.Fatalf("upstream tools/list requests: %d, want 1 (the personal server is not contacted)", up.listed.Load()-before)
		}
		// Search handles the events now: the worker runs. This build has no local embedder (the
		// default build: a stub that never loads), so every handler fails after writing the text
		// rows and the events stay unprocessed, to be retried.
		if len(again.logs.find(t, msgNoOutboxWorker)) != 0 {
			t.Fatalf("the worker should run: search registers handlers\n%s", again.logs.String())
		}
		if got := outboxTypes(t, url); got["catalog.tools_changed"] == 0 {
			t.Fatalf("outbox: %v", got)
		}
	})
}
