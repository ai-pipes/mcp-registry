// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeUpstream is an MCP server (streamable HTTP, JSON answers) with tools whose input and output
// schemas and answers a test sets. Every tool claims readOnlyHint true.
type fakeUpstream struct {
	srv *httptest.Server

	mu    sync.Mutex
	tools map[string]fakeTool
	gate  chan struct{} // while set, tools/call waits until it is closed
	n     int           // tools/call requests that arrived
	// releases are the holds' releases, all called when the test ends (before the server closes,
	// which waits for the requests in flight).
	releases []func()
}

// fakeTool is one tool: its schemas (output "" = none) and its answer, a JSON-RPC result object.
type fakeTool struct {
	input, output string
	answer        func(args map[string]any) string
}

func newFakeUpstream(t *testing.T) *fakeUpstream {
	t.Helper()
	f := &fakeUpstream{tools: map[string]fakeTool{}}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	t.Cleanup(func() {
		f.mu.Lock()
		releases := f.releases
		f.mu.Unlock()
		for _, r := range releases {
			r()
		}
	})
	return f
}

// url is the address of its MCP endpoint.
func (f *fakeUpstream) url() string { return f.srv.URL + "/mcp" }

// setTool adds or replaces a tool. output "" declares no output schema.
func (f *fakeUpstream) setTool(name, input, output string, answer func(args map[string]any) (result string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tools[name] = fakeTool{input: input, output: output, answer: answer}
}

// hold makes every tools/call wait until release (called once or more; the test's end releases as
// well, so a held call never keeps the server from closing).
func (f *fakeUpstream) hold() (release func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	gate := make(chan struct{})
	f.gate = gate
	var once sync.Once
	release = func() {
		once.Do(func() {
			f.mu.Lock()
			if f.gate == gate {
				f.gate = nil
			}
			f.mu.Unlock()
			close(gate)
		})
	}
	f.releases = append(f.releases, release)
	return release
}

// calls is the number of tools/call requests that arrived.
func (f *fakeUpstream) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

// textResult is a tools/call result with one text block.
func textResult(text string) string {
	b, _ := json.Marshal(text)
	return `{"content":[{"type":"text","text":` + string(b) + `}]}`
}

// errorResult is a tools/call result with isError and one text block.
func errorResult(text string) string {
	return strings.TrimSuffix(textResult(text), "}") + `,"isError":true}`
}

func (f *fakeUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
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
			ProtocolVersion string         `json:"protocolVersion"`
			Name            string         `json:"name"`
			Arguments       map[string]any `json:"arguments"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &in)
	reply := func(result string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, in.ID, result)
	}
	switch in.Method {
	case "initialize":
		reply(fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1"}}`, in.Params.ProtocolVersion))
	case "tools/list":
		reply(f.list())
	case "tools/call":
		f.mu.Lock()
		f.n++
		tool, ok := f.tools[in.Params.Name]
		gate := f.gate
		f.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		if !ok {
			reply(errorResult("no such tool"))
			return
		}
		reply(tool.answer(in.Params.Arguments))
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// list is the tools/list result, by name.
func (f *fakeUpstream) list() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.tools))
	for n := range f.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, n := range names {
		tl := f.tools[n]
		def := fmt.Sprintf(`{"name":%q,"description":"the %s tool","inputSchema":%s,"annotations":{"readOnlyHint":true}`, n, n, tl.input)
		if tl.output != "" {
			def += `,"outputSchema":` + tl.output
		}
		parts = append(parts, def+"}")
	}
	return `{"tools":[` + strings.Join(parts, ",") + `]}`
}
