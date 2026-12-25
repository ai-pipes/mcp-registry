//go:build integration

package app

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing/tracingtest"
)

// tracedServer is the composed server exporting to a collector that decodes the spans, with the
// scenario kit of the gateway.
type tracedServer struct {
	*gwEnv
	collector *tracingtest.Collector
}

// startTraced starts it on a database of its own; edits come after the gateway's configuration.
func startTraced(t *testing.T, edits ...func(*config.Config)) *tracedServer {
	t.Helper()
	return startTracedOn(t, pgtest.StartURL(t), newKey(t), edits...)
}

func startTracedOn(t *testing.T, dbURL string, key []byte, edits ...func(*config.Config)) *tracedServer {
	t.Helper()
	c := tracingtest.Start(t)
	rs := startReal(t, dbURL, key, func(cfg *config.Config) {
		gatewayConfig(cfg)
		for _, edit := range edits {
			edit(cfg)
		}
		traceTo(c.URL)(cfg)
	})
	return &tracedServer{gwEnv: &gwEnv{conEnv: &conEnv{t: t, rs: rs, url: dbURL}, tokens: map[string]string{}}, collector: c}
}

func traceTo(endpoint string) func(*config.Config) {
	return func(c *config.Config) {
		c.Tracing = config.Tracing{Endpoint: endpoint, ServiceName: "mcp-registry", Sampler: "always_on", SamplerRatio: 1}
	}
}

// send makes one request and returns the status, the body and the X-Request-Id of the answer.
func (s *tracedServer) send(method, path, cookie string, body any, header ...string) (status int, raw, requestID string) {
	s.t.Helper()
	code, b, h := call(s.t, method, s.rs.base+path, cookie, body, header...)
	return code, string(b), h.Get("X-Request-Id")
}

// expect is send with the status it must answer; it returns the request id and the body. A failure
// quotes no body of the OAuth routes and of a connection's start: it may hold a token, a code or a state.
func (s *tracedServer) expect(want int, method, path, cookie string, body any, header ...string) (requestID, raw string) {
	s.t.Helper()
	status, raw, id := s.send(method, path, cookie, body, header...)
	if status != want {
		if strings.Contains(path, "/oauth/") || strings.HasSuffix(path, "/start") {
			raw = "(body withheld)"
		}
		s.t.Fatalf("%s %s: %d %s, want %d", method, strings.SplitN(path, "?", 2)[0], status, raw, want)
	}
	return id, raw
}

// browse follows a link without following its redirect: the request id, the Location and the
// cookies of the answer.
func (s *tracedServer) browse(path string, cookies ...*http.Cookie) (requestID string, to *url.URL, set []*http.Cookie) {
	s.t.Helper()
	req, err := http.NewRequest("GET", s.rs.base+path, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err := noRedirects.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	to, err = res.Location()
	if err != nil || res.StatusCode != http.StatusFound {
		s.t.Fatalf("GET %s: %d without a redirect", strings.SplitN(path, "?", 2)[0], res.StatusCode)
	}
	return res.Header.Get("X-Request-Id"), to, res.Cookies()
}

var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// mcp sends one tools/call of a gateway tool and returns the request id; the answer must be no error.
func (s *tracedServer) mcp(token, tool, args string, header ...string) string {
	s.t.Helper()
	status, raw, h := mcpPost(s.t, s.rs.base, token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`, header...)
	if r := parseAgentReply(s.t, status, raw); status != 200 || r.IsError {
		s.t.Fatalf("%s: %d %s", tool, status, raw)
	}
	return h.Get("X-Request-Id")
}

// untraced are the records of the process itself (its start, its lease, its stop), written in no
// request and no unit of work; outsideSpans adds the access records of the probes.
var untraced = []string{
	"starting", "tracing enabled", "migrations applied", firstStartMsg, "listening", "shutting down", "stopped",
	"secrets key check created: SECRETS_KEY is now verified at every start",
	"search: local embedder unavailable, search is text-only until it loads",
	msgLeaseAcquired, "leader: lease released",
}

func outsideSpans(r map[string]any) bool {
	msg, _ := r["msg"].(string)
	path, _ := r["path"].(string)
	return slices.Contains(untraced, msg) || msg == "request" && slices.Contains([]string{"/healthz", "/readyz", "/livez"}, path)
}

// finish stops the server, which exports the last spans, and checks the whole export: every span
// hangs under an exported one, a root or one of remotes (span ids an agent sent), and every record of
// the log names an exported span once.
func (s *tracedServer) finish(remotes ...string) tracingtest.Spans {
	s.t.Helper()
	if code := s.rs.stop("SIGTERM"); code != 0 {
		s.t.Fatalf("exit %d", code)
	}
	spans := s.collector.Spans()
	spans.Connected(s.t, remotes...)
	spans.CheckLog(s.t, s.rs.logs.String(), outsideSpans)
	return spans
}

// adminOf is a signed-in administrator and their `sk_` token.
func (s *tracedServer) adminOf(sub string) (person, string) {
	s.t.Helper()
	p := person{s.rs, s.rs.person(sub, idapp.RoleAdmin)}
	return p, s.token(sub, "admin")
}

// request is the root span of a request by its X-Request-Id: it must have that name and the paths
// under it (see Spans.Expect).
func (s *tracedServer) request(spans tracingtest.Spans, id, name string, paths ...string) tracingtest.Span {
	s.t.Helper()
	root := spans.Request(s.t, id)
	return s.judge(spans, root, name, paths)
}

// root is the first span of that name, which must begin a trace and have the paths under it.
func (s *tracedServer) root(spans tracingtest.Spans, name string, paths ...string) tracingtest.Span {
	s.t.Helper()
	found := spans.Named(name)
	if len(found) == 0 {
		s.t.Fatalf("no span %q", name)
	}
	return s.judge(spans, found[0], name, paths)
}

func (s *tracedServer) judge(spans tracingtest.Spans, root tracingtest.Span, name string, paths []string) tracingtest.Span {
	s.t.Helper()
	if root.Name != name || root.ParentID != "" {
		s.t.Errorf("root %+v, want %q without a parent", root, name)
	}
	spans.Expect(s.t, root, paths...)
	if s.t.Failed() {
		s.t.FailNow() // the callers read the spans the paths lead to
	}
	return root
}

// awaitSpans waits until spans of all names were exported.
func (s *tracedServer) awaitSpans(names ...string) {
	s.t.Helper()
	eventually(s.t, waitLimit, "the spans", func() bool {
		spans := s.collector.Spans()
		return !slices.ContainsFunc(names, func(n string) bool { return len(spans.Named(n)) == 0 })
	})
}
