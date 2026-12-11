package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// refusalServer answers JSON-RPC over plain HTTP: refuse decides, per method, whether to refuse
// (it then writes the whole answer itself); every other request gets a legacy answer
// (initialize, the initialized notification, tools/list, tools/call). release is closed before
// the server closes, so a refusal that stalls its body never holds the test.
type refusalServer struct {
	srv     *httptest.Server
	release chan struct{}
	mu      sync.Mutex
	methods []string
}

func newRefusalServer(t *testing.T, refuse func(w http.ResponseWriter, method string, release <-chan struct{}) bool) *refusalServer {
	t.Helper()
	s := &refusalServer{release: make(chan struct{})}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var in struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &in)
		s.mu.Lock()
		s.methods = append(s.methods, in.Method)
		s.mu.Unlock()
		if refuse(w, in.Method, s.release) {
			return
		}
		var result string
		switch in.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"s","version":"1"}}`
		case "tools/list":
			result = `{"tools":[{"name":"t","inputSchema":{"type":"object"}}]}`
		case "tools/call":
			result = `{"content":[{"type":"text","text":"ok"}]}`
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, in.ID, result)
	}))
	t.Cleanup(s.srv.Close)
	t.Cleanup(func() { close(s.release) }) // runs first
	return s
}

func (s *refusalServer) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.methods...)
}

func (s *refusalServer) target(protocol string, limit int64) kernel.UpstreamTarget {
	return kernel.UpstreamTarget{
		URL:              s.srv.URL + "/mcp",
		Timeout:          10 * time.Second,
		MaxResponseBytes: limit,
		Protocol:         protocol,
	}
}

// stall writes the status and the first chunk of a body (no Content-Length: chunked), then holds
// the rest until the test ends.
func stall(w http.ResponseWriter, status int, release <-chan struct{}) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, "the first part of a refusal")
	w.(http.Flusher).Flush()
	<-release
}

// chunked writes a body of n bytes in pieces, flushed, so it carries no Content-Length.
func chunked(w http.ResponseWriter, status int, n int) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(status)
	piece := strings.Repeat("x", 1024)
	for written := 0; written < n; written += len(piece) {
		_, _ = io.WriteString(w, piece)
		w.(http.Flusher).Flush()
	}
}

// The guard never reads a 5xx body (as the SDK never did): a 503 whose chunked body stalls fails
// at once as transport, not at the operation's deadline.
func TestA5xxBodyThatStallsFailsFastAsTransport(t *testing.T) {
	s := newRefusalServer(t, func(w http.ResponseWriter, method string, release <-chan struct{}) bool {
		if method != "tools/call" {
			return false
		}
		stall(w, http.StatusServiceUnavailable, release)
		return true
	})
	start := time.Now()
	_, err := newClient().CallTool(context.Background(), s.target("2026-07-28", mib), "t", nil, nil)
	_ = wantKind(t, err, kernel.UpstreamTransport)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %s: the stalled body was waited for", d)
	}
	if got := s.sent(); len(got) != 1 || got[0] != "tools/call" {
		t.Fatalf("sent %v, want one tools/call (a 5xx is no re-probe trigger)", got)
	}
}

// A 429 answer to the probe means legacy by its status alone: its body (stalled here) is not read.
func TestA429ProbeFallsBackToLegacyWithoutReadingItsBody(t *testing.T) {
	s := newRefusalServer(t, func(w http.ResponseWriter, method string, release <-chan struct{}) bool {
		if method != "server/discover" {
			return false
		}
		stall(w, http.StatusTooManyRequests, release)
		return true
	})
	start := time.Now()
	listed, err := newClient().ListTools(context.Background(), s.target("", mib))
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %s: the stalled body was waited for", d)
	}
	if len(listed.Tools) != 1 || listed.Protocol != "2025-11-25" {
		t.Fatalf("listed %d tool(s) over %q, want 1 over the legacy 2025-11-25", len(listed.Tools), listed.Protocol)
	}
	want := []string{"server/discover", "initialize", "notifications/initialized", "tools/list"}
	if got := s.sent(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("sent %v, want %v", got, want)
	}
}

// The guard's own read of a 4xx body counts against the byte budget: a chunked body over it is
// too_large. A 401 with a long body (within the budget) is still unauthorized.
func TestTheGuardsRefusalReadKeepsTheBudgetAndThe401(t *testing.T) {
	t.Run("4xx over the budget", func(t *testing.T) {
		s := newRefusalServer(t, func(w http.ResponseWriter, method string, _ <-chan struct{}) bool {
			if method != "tools/call" {
				return false
			}
			chunked(w, http.StatusBadRequest, 64*1024)
			return true
		})
		_, err := newClient().CallTool(context.Background(), s.target("2026-07-28", 8*1024), "t", nil, nil)
		_ = wantKind(t, err, kernel.UpstreamTooLarge)
	})
	t.Run("401 with a long body", func(t *testing.T) {
		s := newRefusalServer(t, func(w http.ResponseWriter, method string, _ <-chan struct{}) bool {
			if method != "tools/call" {
				return false
			}
			chunked(w, http.StatusUnauthorized, 256*1024)
			return true
		})
		_, err := newClient().CallTool(context.Background(), s.target("2026-07-28", mib), "t", nil, nil)
		_ = wantKind(t, err, kernel.UpstreamUnauthorized)
		if got := s.sent(); len(got) != 1 {
			t.Fatalf("sent %v, want one tools/call (a 401 is no re-probe trigger)", got)
		}
	})
}
