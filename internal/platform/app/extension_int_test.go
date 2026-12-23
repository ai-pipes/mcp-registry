//go:build integration

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
	"github.com/jackc/pgx/v5"
)

const extEventType = "ext.ping"

// An extension takes part in the server (a route, a scheduled job, an outbox handler for its own
// event type) and in the CLI (a command), next to the core's modules.
func TestAnExtensionJoinsTheServerAndTheCLI(t *testing.T) {
	url := pgtest.StartURL(t)
	key := newKey(t)
	cfg := baseConfig(url, key)

	var jobs, handled atomic.Int32
	var sawCore atomic.Bool
	ext := func(_ Runtime, core Core) Module {
		sawCore.Store(core.Gateway != nil && core.Identity != nil)
		return Module{
			Routes: []httpx.Route{{Method: http.MethodGet, Path: "/api/ext/ping", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})}},
			Jobs:     []scheduler.Job{{Name: "ext-job", Run: func(context.Context) error { jobs.Add(1); return nil }}},
			Handlers: map[string]outbox.Handler{extEventType: func(context.Context, map[string]any) error { handled.Add(1); return nil }},
			Emits:    []string{extEventType},
			Commands: []CLICommand{{Name: "ext-ping", Usage: "  mcp-registry ext-ping\n", Run: func(_ context.Context, cio CLIIO, _ []string) error {
				_, _ = io.WriteString(cio.Stdout, "pong\n")
				return nil
			}}},
		}
	}

	in := startInstance(t, cfg, func(o *Options) {
		o.modules = func(Runtime) []Module { return nil } // the platform alone, plus the extension
		o.Extensions = []Extension{ext}
	})
	if !sawCore.Load() {
		t.Error("the extension did not get the core services")
	}
	resp, err := http.Get(in.base + "/api/ext/ping")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("GET /api/ext/ping = %d", resp.StatusCode)
	}
	waitUntil(t, "the scheduled job runs at start", func() bool { return jobs.Load() >= 1 })

	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	tx, err := conn.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := outbox.Append(context.Background(), tx, []kernel.Event{{Type: extEventType, Payload: map[string]any{}}}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the extension's outbox handler gets its event", func() bool { return handled.Load() >= 1 })

	var out, errOut bytes.Buffer
	code := RunCLI(context.Background(), CLIOptions{
		Config: cfg, Version: "9.9.9-test", Args: []string{"ext-ping"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
		Extensions: []Extension{ext},
		modules:    func(Runtime) []Module { return nil },
	})
	if code != 0 || out.String() != "pong\n" {
		t.Errorf("ext-ping: exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// An extension's module adds a tool to /mcp: listed after the core's (the artifacts' get_skill
// last), and its tools/call reaches the extension with the principal of the caller's token.
func TestAnExtensionAddsAnMCPTool(t *testing.T) {
	cfg := baseConfig(pgtest.StartURL(t), newKey(t))
	echo := &stubMCP{tool: "ext_echo"}
	ext := func(Runtime, Core) Module { return Module{MCPExtensions: []gwhttp.MCPExtension{echo}} }
	in := startInstance(t, cfg, func(o *Options) {
		o.modules = nil // the default modules, then the extension
		o.Extensions = []Extension{ext}
	})
	token := createToken(t, cfg)

	code, body, _ := mcpPost(t, in.base, token, toolsList)
	var list struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &list); code != http.StatusOK || err != nil {
		t.Fatalf("tools/list: %d %s", code, body)
	}
	var names []string
	for _, tl := range list.Result.Tools {
		names = append(names, tl.Name)
	}
	if n := len(names); n < 2 || names[n-2] != "get_skill" || names[n-1] != "ext_echo" {
		t.Fatalf("tools %v, want ext_echo right after get_skill", names)
	}

	code, body, _ = mcpPost(t, in.base, token, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ext_echo","arguments":{}}}`)
	if code != http.StatusOK || !strings.Contains(string(body), `"echo"`) {
		t.Fatalf("tools/call ext_echo: %d %s", code, body)
	}
	calls := echo.principals()
	if len(calls) != 1 || calls[0].Name != "Agent Owner" || calls[0].Via != identity.ViaToken || calls[0].TokenID == "" {
		t.Fatalf("the extension saw %+v, want the token's principal", calls)
	}
}
