package http_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// fakeExtension is an MCPExtension whose answers the test sets.
type fakeExtension struct {
	tools        []json.RawMessage
	methods      []string
	capabilities map[string]json.RawMessage
	extensions   map[string]json.RawMessage
	instructions string

	mu       sync.Mutex
	callErr  error
	served   []string // "<principal> <method> <params keys>" of every MCPServe
	called   []string // "<principal> <tool> <arguments>" of every handled MCPCallTool
	rpcCode  int
	rpcMsg   string
	serveErr error
}

func (f *fakeExtension) MCPTools() []json.RawMessage                 { return f.tools }
func (f *fakeExtension) MCPMethods() []string                        { return f.methods }
func (f *fakeExtension) MCPCapabilities() map[string]json.RawMessage { return f.capabilities }
func (f *fakeExtension) MCPExtensions() map[string]json.RawMessage   { return f.extensions }
func (f *fakeExtension) MCPInstructions() string                     { return f.instructions }

func (f *fakeExtension) MCPCallTool(_ context.Context, p identity.Principal, name string, args map[string]json.RawMessage) ([]byte, bool, error) {
	if name != "echo" {
		return nil, false, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.callErr != nil {
		return nil, true, f.callErr
	}
	f.called = append(f.called, p.UserID+" "+name+" "+string(args["text"]))
	return []byte(`{"content":[{"type":"text","text":"echoed <&>"}]}`), true, nil
}

func (f *fakeExtension) MCPServe(_ context.Context, p identity.Principal, method string, params map[string]json.RawMessage) ([]byte, int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	f.served = append(f.served, p.UserID+" "+method+" "+strings.Join(keys, ","))
	if f.serveErr != nil {
		return nil, 0, "", f.serveErr
	}
	if f.rpcCode != 0 {
		return nil, f.rpcCode, f.rpcMsg, nil
	}
	return []byte(`{"items":["` + method + `"]}`), 0, "", nil
}

const echoTool = `{"name":"echo", "description":"Echo.", "inputSchema":{"type":"object"}}`

func newFakeExtension() *fakeExtension {
	return &fakeExtension{
		tools:        []json.RawMessage{json.RawMessage(echoTool)},
		methods:      []string{"x/list", "x/get", "resources/read"},
		capabilities: map[string]json.RawMessage{"resources": json.RawMessage(`{"listChanged": false}`)},
		extensions:   map[string]json.RawMessage{"io.example/x": json.RawMessage(`{}`)},
		instructions: "Also x.",
	}
}

func recorded(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "no-extensions", filepath.Base(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestMCPWithoutExtensionsIsUnchanged compares the surface with the bytes recorded before /mcp took
// extensions (testdata/no-extensions): initialize, server/discover (without and with the tasks
// extension of the composition) and tools/list in both eras.
func TestMCPWithoutExtensionsIsUnchanged(t *testing.T) {
	discover := rpcBody(1, "server/discover", map[string]any{"_meta": envelopeWith(`{}`, nil)})
	for _, c := range []struct {
		file, serverExtensions string
		body                   string
		hdr                    []string
	}{
		{"init.json", "", initializeBody("2025-06-18"), nil},
		{"disc.json", "", discover, modernHeaders("server/discover")},
		{"disc-tasks.json", `{"io.modelcontextprotocol/tasks":{}}`, discover, modernHeaders("server/discover")},
		{"list.json", "", rpcBody(2, "tools/list", nil), nil},
		{"mlist.json", "", rpcBody(2, "tools/list", map[string]any{"_meta": envelopeWith(`{}`, nil)}), modernHeaders("tools/list")},
	} {
		for _, exts := range [][]gwhttp.MCPExtension{nil, {}} {
			e := newEnvExtended(t, func(o *gwhttp.Options) { o.ServerExtensions = json.RawMessage(c.serverExtensions) }, nil, exts)
			if got := string(e.post(t, aliceToken, c.body, c.hdr...).body); got != recorded(t, c.file) {
				t.Errorf("%s: %s\nwant %s", c.file, got, recorded(t, c.file))
			}
		}
	}
}

func resultJSON(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	var m struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &m); err != nil || m.Result == nil {
		t.Fatalf("no result: %v %.300s", err, body)
	}
	return m.Result
}

func TestMCPExtensionDispatch(t *testing.T) {
	x := newFakeExtension()
	e := newEnvExtended(t, func(o *gwhttp.Options) {
		o.ServerExtensions = json.RawMessage(`{"io.modelcontextprotocol/tasks":{}}`)
	}, nil, []gwhttp.MCPExtension{x})
	modernParams := func(extra map[string]any) map[string]any {
		p := map[string]any{"_meta": envelopeWith(`{}`, nil)}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}

	t.Run("tools/list is the four tools, then the extension's, compacted", func(t *testing.T) {
		four := recorded(t, "list.json")
		four = strings.TrimSuffix(strings.TrimPrefix(four, `{"result":`), `,"jsonrpc":"2.0","id":2}`)
		want := strings.TrimSuffix(four, `]}`) + `,{"name":"echo","description":"Echo.","inputSchema":{"type":"object"}}]}`
		r := e.post(t, aliceToken, rpcBody(2, "tools/list", nil))
		if got := string(r.body); got != `{"result":`+want+`,"jsonrpc":"2.0","id":2}` {
			t.Fatalf("tools/list %s", got)
		}
		if names := toolNames(r.msg.Result); !slices.Equal(names, append(slices.Clone(fourTools), "echo")) {
			t.Fatalf("names %v", names)
		}
		m := e.post(t, aliceToken, rpcBody(2, "tools/list", modernParams(nil)), modernHeaders("tools/list")...)
		if names := toolNames(m.msg.Result); !slices.Equal(names, append(slices.Clone(fourTools), "echo")) || m.msg.Result["ttlMs"] != float64(0) {
			t.Fatalf("modern tools/list %s", m.body)
		}
	})

	t.Run("tools/call of an extension's tool is its answer", func(t *testing.T) {
		r := e.post(t, aliceToken, rpcBody(3, "tools/call", map[string]any{"name": "echo", "arguments": map[string]any{"text": "hi"}}))
		if got := string(r.body); got != `{"result":{"content":[{"type":"text","text":"echoed <&>"}]},"jsonrpc":"2.0","id":3}` {
			t.Fatalf("classic %s", got)
		}
		m := e.post(t, aliceToken, rpcBody(3, "tools/call", modernParams(map[string]any{"name": "echo", "arguments": map[string]any{}})), modernHeaders("tools/call", "Mcp-Name: echo")...)
		if m.status != 200 || m.msg.Result["resultType"] != "complete" || resultText(m.msg.Result) != "echoed <&>" {
			t.Fatalf("modern %d %s", m.status, m.body)
		}
		x.mu.Lock()
		called := slices.Clone(x.called)
		x.mu.Unlock()
		if !slices.Equal(called, []string{`alice echo "hi"`, "alice echo "}) {
			t.Fatalf("called %q", called)
		}
		// A name nobody takes is still the gateway's protocol error.
		n := e.post(t, aliceToken, rpcBody(4, "tools/call", map[string]any{"name": "nope", "arguments": map[string]any{}}))
		if n.msg.Error == nil || n.msg.Error.Code != -32602 || n.msg.Error.Message != "Tool nope not found" {
			t.Fatalf("unknown tool %s", n.body)
		}
	})

	t.Run("an extension tool's error is Internal error. and the mcp tool failed record", func(t *testing.T) {
		x.mu.Lock()
		x.callErr = errors.New("secret detail")
		x.mu.Unlock()
		defer func() { x.mu.Lock(); x.callErr = nil; x.mu.Unlock() }()
		r := e.post(t, aliceToken, rpcBody(3, "tools/call", map[string]any{"name": "echo", "arguments": map[string]any{"text": "marker"}}))
		if got := string(r.body); got != `{"result":{"content":[{"type":"text","text":"Internal error."}],"isError":true},"jsonrpc":"2.0","id":3}` {
			t.Fatalf("%s", got)
		}
		logs := e.logText()
		if !strings.Contains(logs, `"msg":"mcp tool failed"`) || !strings.Contains(logs, `"tool":"echo"`) || strings.Contains(logs, "marker") || strings.Contains(logs, "secret detail") {
			t.Fatalf("logs %s", logs)
		}
	})

	t.Run("an extension's method is served in both eras", func(t *testing.T) {
		r := e.post(t, aliceToken, rpcBody(5, "x/list", map[string]any{"cursor": "c"}))
		if got := string(r.body); got != `{"result":{"items":["x/list"]},"jsonrpc":"2.0","id":5}` {
			t.Fatalf("classic %s", got)
		}
		m := e.post(t, aliceToken, rpcBody(6, "x/list", modernParams(nil)), modernHeaders("x/list")...)
		if got := string(m.body); m.status != 200 || got != `{"result":{"items":["x/list"],"resultType":"complete","ttlMs":0,"cacheScope":"private","_meta":{"io.modelcontextprotocol/serverInfo":{"name":"mcp-registry","version":"1.0.1"}}},"jsonrpc":"2.0","id":6}` {
			t.Fatalf("modern %d %s", m.status, got)
		}
		// Only a method ending in /list carries the cache hints.
		g := e.post(t, aliceToken, rpcBody(7, "x/get", modernParams(nil)), modernHeaders("x/get")...)
		if got := string(g.body); got != `{"result":{"items":["x/get"],"resultType":"complete","_meta":{"io.modelcontextprotocol/serverInfo":{"name":"mcp-registry","version":"1.0.1"}}},"jsonrpc":"2.0","id":7}` {
			t.Fatalf("modern x/get %s", got)
		}
		x.mu.Lock()
		served := slices.Clone(x.served)
		x.mu.Unlock()
		if len(served) < 3 || served[0] != "alice x/list cursor" || served[1] != "alice x/list _meta" {
			t.Fatalf("served %q", served)
		}
	})

	t.Run("an extension's JSON-RPC error and its failure", func(t *testing.T) {
		x.mu.Lock()
		x.rpcCode, x.rpcMsg = -32602, "Unknown skill"
		x.mu.Unlock()
		r := e.post(t, aliceToken, rpcBody(8, "x/get", nil))
		if got := string(r.body); got != `{"jsonrpc":"2.0","id":8,"error":{"code":-32602,"message":"Unknown skill"}}` {
			t.Fatalf("classic %s", got)
		}
		m := e.post(t, aliceToken, rpcBody(8, "x/get", modernParams(nil)), modernHeaders("x/get")...)
		if got := string(m.body); m.status != 200 || got != `{"jsonrpc":"2.0","id":8,"error":{"code":-32602,"message":"Unknown skill"}}` {
			t.Fatalf("modern %d %s", m.status, got)
		}
		x.mu.Lock()
		x.rpcCode, x.serveErr = 0, errors.New("secret detail")
		x.mu.Unlock()
		f := e.post(t, aliceToken, rpcBody(9, "x/get", nil))
		if got := string(f.body); got != `{"jsonrpc":"2.0","id":9,"error":{"code":-32603,"message":"Internal error"}}` {
			t.Fatalf("failure %s", got)
		}
		x.mu.Lock()
		x.serveErr = nil
		x.mu.Unlock()
		logs := e.logText()
		if !strings.Contains(logs, `"msg":"mcp method failed"`) || !strings.Contains(logs, `"method":"x/get"`) || strings.Contains(logs, "secret detail") {
			t.Fatalf("logs %s", logs)
		}
	})

	t.Run("capabilities and instructions take the extension's", func(t *testing.T) {
		init := resultJSON(t, e.post(t, aliceToken, initializeBody("2025-11-25")).body)
		if got := string(init["capabilities"]); got != `{"tools":{"listChanged":false},"resources":{"listChanged":false},"extensions":{"io.example/x":{}}}` {
			t.Errorf("initialize capabilities %s", got)
		}
		disc := resultJSON(t, e.post(t, aliceToken, rpcBody(1, "server/discover", modernParams(nil)), modernHeaders("server/discover")...).body)
		if got := string(disc["capabilities"]); got != `{"tools":{"listChanged":false},"resources":{"listChanged":false},"extensions":{"io.example/x":{},"io.modelcontextprotocol/tasks":{}}}` {
			t.Errorf("discover capabilities %s", got)
		}
		for what, res := range map[string]map[string]json.RawMessage{"initialize": init, "discover": disc} {
			var text string
			_ = json.Unmarshal(res["instructions"], &text)
			if text != gwhttp.Instructions+" Also x." {
				t.Errorf("%s instructions %q", what, text)
			}
		}
	})

	t.Run("a batch of two extension requests is answered in order", func(t *testing.T) {
		r := e.post(t, aliceToken, "["+rpcBody(1, "x/list", nil)+","+rpcBody(2, "x/get", nil)+"]")
		if got := string(r.body); got != `[{"result":{"items":["x/list"]},"jsonrpc":"2.0","id":1},{"result":{"items":["x/get"]},"jsonrpc":"2.0","id":2}]` {
			t.Fatalf("batch %d %s", r.status, got)
		}
	})
}

// TestMCPResourcesReadNamesTheURIInMcpName: under 2026-07-28 the Mcp-Name header of resources/read
// carries params.uri (the transport's standard headers: "Mcp-Name ... tools/call, resources/read,
// prompts/get ... params.name or params.uri"), checked as the tool name of tools/call is, when an
// extension serves resources/read.
func TestMCPResourcesReadNamesTheURIInMcpName(t *testing.T) {
	const uri = "skill://team/pdf/SKILL.md"
	read := rpcBody(1, "resources/read", map[string]any{"_meta": envelopeWith(`{}`, nil), "uri": uri})
	e := newEnvExtended(t, nil, nil, []gwhttp.MCPExtension{newFakeExtension()})
	for _, c := range []struct {
		name   string
		hdr    []string
		status int
		code   int
	}{
		{"the uri", modernHeaders("resources/read", "Mcp-Name: "+uri), 200, 0},
		{"the uri in Base64", modernHeaders("resources/read", "Mcp-Name: =?base64?"+base64.StdEncoding.EncodeToString([]byte(uri))+"?="), 200, 0},
		{"another uri", modernHeaders("resources/read", "Mcp-Name: skill://team/other/SKILL.md"), 400, -32020},
		{"no Mcp-Name", modernHeaders("resources/read"), 400, -32020},
		{"invalid Base64", modernHeaders("resources/read", "Mcp-Name: =?base64?***?="), 400, -32020},
	} {
		r := e.post(t, aliceToken, read, c.hdr...)
		if r.status != c.status || (c.code == 0) != (r.msg.Error == nil) || (c.code != 0 && r.msg.Error.Code != c.code) {
			t.Errorf("%s: %d %.300s", c.name, r.status, r.body)
		}
	}
	// Without an extension serving it, resources/read is the unknown method it was, whatever the header.
	plain := newEnv(t)
	if r := plain.post(t, aliceToken, read, modernHeaders("resources/read", "Mcp-Name: other")...); r.status != 404 || r.msg.Error == nil || r.msg.Error.Code != -32601 {
		t.Errorf("no extension: %d %s", r.status, r.body)
	}
}

func TestMCPExtensionCollisionsPanic(t *testing.T) {
	g := gwhttp.Guards{Bearer: func(h http.Handler) http.Handler { return h }, Principal: principalOf}
	build := func(exts ...gwhttp.MCPExtension) {
		gwhttp.MCPHandler(g, gwhttp.Deps{Extensions: exts}, gwhttp.Options{PublicURL: "http://localhost/"})
	}
	with := func(change func(*fakeExtension)) *fakeExtension {
		x := newFakeExtension()
		change(x)
		return x
	}
	// The control: one valid extension builds.
	build(newFakeExtension())
	for name, exts := range map[string][]gwhttp.MCPExtension{
		"a gateway tool name": {with(func(x *fakeExtension) { x.tools = []json.RawMessage{json.RawMessage(`{"name":"call_tool"}`)} })},
		"a tool name of another extension": {newFakeExtension(), with(func(x *fakeExtension) {
			x.methods, x.capabilities, x.extensions = nil, nil, nil
		})},
		"a capability of another extension": {newFakeExtension(), with(func(x *fakeExtension) {
			x.tools, x.methods, x.extensions = nil, nil, nil
		})},
		"a tool that is not an object":    {with(func(x *fakeExtension) { x.tools = []json.RawMessage{json.RawMessage(`["echo"]`)} })},
		"a tool without a string name":    {with(func(x *fakeExtension) { x.tools = []json.RawMessage{json.RawMessage(`{"name":5}`)} })},
		"a tool that is not JSON":         {with(func(x *fakeExtension) { x.tools = []json.RawMessage{json.RawMessage(`{"name":"a"`)} })},
		"the method tools/list":           {with(func(x *fakeExtension) { x.methods = []string{"tools/list"} })},
		"the method initialize":           {with(func(x *fakeExtension) { x.methods = []string{"initialize"} })},
		"the method ping":                 {with(func(x *fakeExtension) { x.methods = []string{"ping"} })},
		"the method tools/call":           {with(func(x *fakeExtension) { x.methods = []string{"tools/call"} })},
		"the method server/discover":      {with(func(x *fakeExtension) { x.methods = []string{"server/discover"} })},
		"the method subscriptions/listen": {with(func(x *fakeExtension) { x.methods = []string{"subscriptions/listen"} })},
		"the method tasks/get":            {with(func(x *fakeExtension) { x.methods = []string{"tasks/get"} })},
		"the method tasks/update":         {with(func(x *fakeExtension) { x.methods = []string{"tasks/update"} })},
		"the method tasks/cancel":         {with(func(x *fakeExtension) { x.methods = []string{"tasks/cancel"} })},
		"a method of another extension": {newFakeExtension(), with(func(x *fakeExtension) {
			x.tools, x.capabilities, x.extensions = nil, nil, nil
		})},
		"the capability tools": {with(func(x *fakeExtension) { x.capabilities = map[string]json.RawMessage{"tools": json.RawMessage(`{}`)} })},
		"the capability extensions": {with(func(x *fakeExtension) {
			x.capabilities = map[string]json.RawMessage{"extensions": json.RawMessage(`{}`)}
		})},
		"a capability that is not an object": {with(func(x *fakeExtension) {
			x.capabilities = map[string]json.RawMessage{"resources": json.RawMessage(`true`)}
		})},
		"an extension key of another extension": {newFakeExtension(), with(func(x *fakeExtension) {
			x.tools, x.methods, x.capabilities = nil, nil, nil
		})},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			build(exts...)
		}()
	}
	// An extension key the composition's server/discover extensions already hold.
	defer func() {
		if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "io.example/x is declared twice") {
			t.Errorf("a server extension key: %v", r)
		}
	}()
	gwhttp.MCPHandler(g, gwhttp.Deps{Extensions: []gwhttp.MCPExtension{newFakeExtension()}},
		gwhttp.Options{PublicURL: "http://localhost/", ServerExtensions: json.RawMessage(`{"io.example/x":{}}`)})
}

// The failure the gateway answers moved to httpx byte for byte: it is the domain's FailureResult as
// JavaScript writes it.
func TestTheMovedFailureIsTheDomainsFailureResult(t *testing.T) {
	for _, text := range []string{"Internal error.", "a <b> & \u2028 \u2029 \"q\" \\ é 😀", ""} {
		if got, want := string(httpx.Failure(text)), string(httpx.RawLineSeparators(domain.FailureResult(text).JSON())); got != want {
			t.Errorf("Failure(%q) = %s, want %s", text, got, want)
		}
	}
}
