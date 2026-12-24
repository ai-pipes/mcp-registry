package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// testMCPLimit is MCP_MAX_BODY_BYTES in these tests: above the 1 MiB of the other routes.
const testMCPLimit = 3 << 20

func testConfig() config.Config {
	return config.Config{PublicURL: "http://localhost:3000", TrustProxyHops: 1, MCPMaxBodyBytes: testMCPLimit}
}

func testHandler(t *testing.T, routes []httpx.Route, prefixes ...httpx.Prefix) http.Handler {
	t.Helper()
	cfg := config.Config{PublicURL: "http://localhost:3000", TrustProxyHops: 1, MCPMaxBodyBytes: testMCPLimit}
	return handler(cfg, discardLogger(), kernel.NoTracer, nil, t.TempDir(), routes, prefixes, nil, modulePaths{})
}

func do(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Everything except /mcp and /mcp/... is capped at 1 MiB; those have MCP_MAX_BODY_BYTES (a later
// milestone brings the routes, the limit is in the chain already).
func TestBodyLimits(t *testing.T) {
	drain := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			httpx.WriteDomainError(w, r, err)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	var routes []httpx.Route
	for _, p := range []string{"/mcp", "/mcp/sub", "/mcpx", "/other"} {
		routes = append(routes, httpx.Route{Method: "POST", Path: p, Handler: drain})
	}
	h := testHandler(t, routes)
	for _, tc := range []struct {
		path        string
		size, limit int
	}{
		{"/mcp", restBodyLimit + 1, testMCPLimit},
		{"/mcp/sub", restBodyLimit + 1, testMCPLimit},
		{"/mcpx", restBodyLimit, restBodyLimit},
		{"/other", restBodyLimit, restBodyLimit},
	} {
		for _, declared := range []bool{true, false} {
			for _, size := range []int{tc.size, tc.limit, tc.limit + 1} {
				var body io.Reader = strings.NewReader(strings.Repeat("a", size))
				if !declared {
					body = io.NopCloser(body)
				}
				r := httptest.NewRequest("POST", tc.path, body)
				if !declared {
					r.ContentLength = -1
				}
				r.Header.Set("Origin", "http://localhost:3000")
				want := 200
				if size > tc.limit {
					want = 413
				}
				if w := do(h, r); w.Code != want {
					t.Errorf("POST %s, %d bytes, declared=%v: %d, want %d", tc.path, size, declared, w.Code, want)
				}
			}
		}
	}
}

// compat: TestPlatformStaticFilesAndSPA (`/healthz/x`), the TypeScript route is app.get only.
func TestHealthzIsGetOnly(t *testing.T) {
	h := testHandler(t, nil)
	get := do(h, httptest.NewRequest("GET", "/healthz", nil))
	if get.Code != 503 || get.Body.String() != "fail" { // no pool: the probe says fail
		t.Errorf("GET /healthz: %d %q", get.Code, get.Body)
	}
	head := do(h, httptest.NewRequest("HEAD", "/healthz", nil))
	if head.Code != 503 { // net/http drops the body of a HEAD answer itself
		t.Errorf("HEAD /healthz: %d", head.Code)
	}
	for _, tc := range []struct{ method, path string }{
		{"POST", "/healthz"}, {"GET", "/healthz/x"}, {"GET", "/healthz/"}, {"DELETE", "/healthz"},
	} {
		w := do(h, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != 404 || w.Body.String() != "Not found" {
			t.Errorf("%s %s: %d %q, want the plain 404", tc.method, tc.path, w.Code, w.Body)
		}
	}
}

// compat: TestPlatformProbes (decided ready-live-probes). /livez answers without a database,
// /readyz asks it (no pool here: fail) and says fail while draining; only GET and HEAD of the
// exact paths are the probes.
func TestProbesAreGetOnly(t *testing.T) {
	var draining drain
	cfg := testConfig()
	h := handler(cfg, discardLogger(), kernel.NoTracer, nil, t.TempDir(), nil, nil, &draining, modulePaths{})
	for _, tc := range []struct {
		method, path string
		code         int
		body         string
	}{
		{"GET", "/livez", 200, "ok"},
		{"HEAD", "/livez", 200, "ok"}, // net/http drops the body of a HEAD answer itself
		{"GET", "/readyz", 503, "fail"},
		{"HEAD", "/readyz", 503, "fail"},
		{"POST", "/livez", 404, "Not found"},
		{"POST", "/readyz", 404, "Not found"},
		{"GET", "/livez/x", 404, "Not found"},
		{"GET", "/readyz/", 404, "Not found"},
	} {
		w := do(h, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.code || w.Body.String() != tc.body {
			t.Errorf("%s %s: %d %q, want %d %q", tc.method, tc.path, w.Code, w.Body, tc.code, tc.body)
		}
		if tc.code != 404 && (w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Header().Get("X-Request-Id") == "" || w.Header().Get("Content-Security-Policy") == "") {
			t.Errorf("%s %s: headers %v", tc.method, tc.path, w.Header())
		}
	}
	draining.begun.Store(true)
	if w := do(h, httptest.NewRequest("GET", "/livez", nil)); w.Code != 200 {
		t.Errorf("livez while draining: %d", w.Code)
	}
}

// The probes and their subpaths are never the web UI's shell, whatever the Accept header says.
func TestProbesAreNotTheSPAShell(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<shell>"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := handler(testConfig(), discardLogger(), kernel.NoTracer, nil, root, nil, nil, nil, modulePaths{})
	for _, tc := range []struct {
		path string
		code int
		body string
	}{
		{"/livez", 200, "ok"},
		{"/readyz", 503, "fail"},
		{"/livez/x", 404, "Not found"},
		{"/readyz/x", 404, "Not found"},
		{"/catalog", 200, "<shell>"}, // control
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		r.Header.Set("Accept", "text/html")
		if w := do(h, r); w.Code != tc.code || w.Body.String() != tc.body {
			t.Errorf("%s: %d %q, want %d %q", tc.path, w.Code, w.Body, tc.code, tc.body)
		}
	}
}

// Behind a load balancer the server must not close an idle connection before the balancer does:
// 75 s is above the 60 s idle timeout of the common balancers (AWS ALB, nginx's keepalive_timeout).
func TestServerTimeouts(t *testing.T) {
	srv := newHTTPServer(http.NotFoundHandler(), &drain{}, discardLogger())
	if srv.IdleTimeout != 75*time.Second || srv.ReadHeaderTimeout != 10*time.Second || srv.MaxHeaderBytes != 16<<10 {
		t.Fatalf("idle %v, read header %v, max header bytes %d", srv.IdleTimeout, srv.ReadHeaderTimeout, srv.MaxHeaderBytes)
	}
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 || !srv.DisableGeneralOptionsHandler || srv.ErrorLog == nil {
		t.Fatalf("read %v, write %v, options handler disabled %v", srv.ReadTimeout, srv.WriteTimeout, srv.DisableGeneralOptionsHandler)
	}
}

// Go's ServeMux would redirect these; the TypeScript server answers its not-found.
func TestNonCleanPathsAreNotRedirected(t *testing.T) {
	h := testHandler(t, nil)
	for _, p := range []string{"//healthz", "/x/../healthz", "/healthz/.", "//"} {
		r := httptest.NewRequest("GET", "/x", nil)
		r.URL.Path = p
		w := do(h, r)
		if w.Code != 404 || w.Body.String() != "Not found" || w.Header().Get("Location") != "" {
			t.Errorf("%s: %d %q Location=%q", p, w.Code, w.Body, w.Header().Get("Location"))
		}
	}
}

func TestEveryResponseCarriesTheChainsHeaders(t *testing.T) {
	h := testHandler(t, nil)
	w := do(h, httptest.NewRequest("GET", "/nope", nil))
	if w.Header().Get("X-Request-Id") == "" || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("headers: %v", w.Header())
	}
	if w.Header().Get("Server") != "" || w.Header().Get("X-Powered-By") != "" {
		t.Fatalf("Server or X-Powered-By present: %v", w.Header())
	}
	// CSRF is in the chain: a mutating /api request without an Origin is refused.
	if c := do(h, httptest.NewRequest("POST", "/api/anything", nil)); c.Code != 403 {
		t.Fatalf("POST /api/anything without Origin: %d", c.Code)
	}
}

func TestSignalName(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(Signal("SIGINT"))
	if got := signalName(ctx); got != "SIGINT" {
		t.Fatalf("signalName = %q", got)
	}
	plain, cancelPlain := context.WithCancel(context.Background())
	cancelPlain()
	if got := signalName(plain); got != "SIGTERM" {
		t.Fatalf("signalName for a plain cancel = %q", got)
	}
}

// chainRecord returns the access record of the request that got id.
func chainRecord(t *testing.T, logs *bytes.Buffer, id string) map[string]any {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if rec["msg"] == "request" && rec["reqId"] == id {
			return rec
		}
	}
	t.Fatalf("no access record for %s in:\n%s", id, logs)
	return nil
}

var securityHeaderNames = []string{
	"Content-Security-Policy", "Cross-Origin-Opener-Policy", "Cross-Origin-Resource-Policy",
	"Referrer-Policy", "Strict-Transport-Security", "X-Content-Type-Options", "X-Frame-Options",
}

// The order of the chain is behaviour: the request id and the access log are outermost, the
// security headers come before anything that can refuse, the body limit comes before the origin
// check, and the client address is resolved before the routes. A reordered or dropped link
// changes one of the answers below.
func TestChainOrderAndClientAddress(t *testing.T) {
	const (
		peer      = "192.0.2.7"
		forwarded = "198.51.100.4" // the hop one from the right of the header below
		header    = "203.0.113.9, " + forwarded
		own       = "http://localhost:3000"
	)
	for _, trust := range []bool{true, false} {
		var logs bytes.Buffer
		cfg := config.Config{PublicURL: own, TrustProxy: trust, TrustProxyHops: 1, MCPMaxBodyBytes: testMCPLimit}
		h := handler(cfg, logging.New("info", &logs), kernel.NoTracer, nil, t.TempDir(), []httpx.Route{
			{Method: "GET", Path: "/api/stub/ip", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Seen-Ip", httpx.ClientIPOf(r))
			})},
			{Method: "POST", Path: "/api/stub/post", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })},
		}, nil, nil, modulePaths{})
		wantIP := peer
		if trust {
			wantIP = forwarded
		}
		over := strings.Repeat("a", restBodyLimit+1)

		for _, tc := range []struct {
			name, method, path, origin, body string
			chunked                          bool
			wantStatus                       int
			wantSeenIP                       string
			refusedByLength                  bool // the limit refuses before the client address is resolved
		}{
			{name: "oversized declared length from a foreign origin: 413, not 403", method: "POST", path: "/api/stub/post", origin: "https://evil.example", body: over, wantStatus: 413, refusedByLength: true},
			{name: "oversized without a length from a foreign origin: 413, not 403", method: "POST", path: "/api/stub/post", origin: "https://evil.example", body: over, chunked: true, wantStatus: 413, refusedByLength: true},
			{name: "oversized to an unknown route: 413, not 404", method: "POST", path: "/api/no-such", origin: own, body: over, wantStatus: 413, refusedByLength: true},
			{name: "a foreign origin within the limit is the CSRF 403", method: "POST", path: "/api/stub/post", origin: "https://evil.example", body: "{}", wantStatus: 403},
			{name: "the stub route sees the resolved client address", method: "GET", path: "/api/stub/ip", wantStatus: 200, wantSeenIP: wantIP},
		} {
			t.Run(tc.name+" trust="+strconv.FormatBool(trust), func(t *testing.T) {
				var body io.Reader
				if tc.body != "" {
					body = strings.NewReader(tc.body)
					if tc.chunked {
						body = io.NopCloser(body)
					}
				}
				r := httptest.NewRequest(tc.method, tc.path, body)
				if tc.chunked {
					r.ContentLength = -1
				}
				r.RemoteAddr = peer + ":4321"
				r.Header.Set("X-Forwarded-For", header)
				if tc.origin != "" {
					r.Header.Set("Origin", tc.origin)
				}
				w := do(h, r)
				if w.Code != tc.wantStatus {
					t.Fatalf("status %d (%s), want %d", w.Code, w.Body, tc.wantStatus)
				}
				if got := w.Header().Get("X-Seen-Ip"); tc.wantSeenIP != "" && got != tc.wantSeenIP {
					t.Fatalf("the route saw the client address %q, want %q", got, tc.wantSeenIP)
				}
				id := w.Header().Get("X-Request-Id")
				if id == "" {
					t.Fatal("no X-Request-Id")
				}
				for _, name := range securityHeaderNames {
					if w.Header().Get(name) == "" {
						t.Errorf("no %s on a %d answer", name, w.Code)
					}
				}
				rec := chainRecord(t, &logs, id)
				// The body limit refuses before the client address is resolved, so such a request is
				// recorded with the socket peer; every other one with the resolved address.
				wantRecordIP := wantIP
				if tc.refusedByLength {
					wantRecordIP = peer
				}
				if int(rec["status"].(float64)) != tc.wantStatus || rec["ip"] != wantRecordIP {
					t.Fatalf("access record %v, want status %d and ip %s", rec, tc.wantStatus, wantRecordIP)
				}
			})
		}
	}
}

// FirstStart and BeforeServing hooks run with the audit context's Via set to system.
func TestStartHooksRunWithTheSystemAuditVia(t *testing.T) {
	var got []string
	hook := func(ctx context.Context) { got = append(got, kernel.AuditContextOf(ctx).Via) }
	runFirstStart(context.Background(), slog.New(slog.DiscardHandler), []func(context.Context){hook})
	runHooks(context.Background(), slog.New(slog.DiscardHandler), []func(context.Context){hook}, msgBeforeServingPanicked)
	if len(got) != 2 || got[0] != kernel.AuditViaSystem || got[1] != kernel.AuditViaSystem {
		t.Fatalf("via = %v", got)
	}
}

// The first record of every start names the edition (owner decision 4 of 2.5.0): the binary
// passes it, empty is the core. Here the database is unreachable, so Run stops after it.
func TestTheStartingRecordNamesTheEdition(t *testing.T) {
	for _, tc := range []struct{ edition, want string }{{"", "core"}, {"core", "core"}, {"ee", "ee"}} {
		t.Run("edition="+tc.edition, func(t *testing.T) {
			var logs bytes.Buffer
			cfg := testConfig()
			cfg.DatabaseURL = config.NewSecret("postgres://u@127.0.0.1:1/db")
			if code := Run(context.Background(), Options{Config: cfg, Version: "v", Edition: tc.edition, Logger: logging.New("info", &logs)}); code != 1 {
				t.Fatalf("exit %d with the database unreachable", code)
			}
			first, _, _ := bytes.Cut(logs.Bytes(), []byte("\n"))
			var rec map[string]any
			if err := json.Unmarshal(first, &rec); err != nil {
				t.Fatal(err)
			}
			if rec["msg"] != "starting" || rec["version"] != "v" || rec["edition"] != tc.want {
				t.Fatalf("first record %v, want starting with edition %q", rec, tc.want)
			}
		})
	}
}

// The artifact API takes uploads of up to 10 MiB of files: /api/artifacts/** has the 11 MiB cap
// (and the long read deadline), every other /api route keeps 1 MiB. The cap is judged on the path
// in both its forms, so a dot segment cannot carry a large body to another route.
func TestUploadPrefixGetsTheLargeLimit(t *testing.T) {
	e := newWiringEnv(t)
	for _, c := range []struct {
		path string
		size int
		want int
	}{
		// Passing the limiter, the request meets the route guard (no credentials).
		{"/api/artifacts/skill", artifactUploadLimit, http.StatusUnauthorized},
		{"/api/artifacts/skill/deploy", artifactUploadLimit, http.StatusUnauthorized},
		{"/api/artifacts/skill", artifactUploadLimit + 1, http.StatusRequestEntityTooLarge},
		{"/api/servers", 2 << 20, http.StatusRequestEntityTooLarge},
		{"/api/folders", restBodyLimit + 1, http.StatusRequestEntityTooLarge},
		{"/api/artifactsx", restBodyLimit + 1, http.StatusRequestEntityTooLarge},
		{"/api/artifacts/../servers", restBodyLimit + 1, http.StatusRequestEntityTooLarge},
		{"/api/artifacts/%2E%2E/servers", restBodyLimit + 1, http.StatusRequestEntityTooLarge},
	} {
		r := httptest.NewRequest("POST", "http://gateway.example"+c.path, bytes.NewReader(make([]byte, c.size)))
		r.Header.Set("Origin", wiringOrigin)
		r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		if w := do(e.h, r); w.Code != c.want {
			t.Errorf("POST %s, %d bytes: %d %s, want %d", c.path, c.size, w.Code, w.Body, c.want)
		}
	}
	if artifactUploadLimit != 11534336 {
		t.Fatalf("artifactUploadLimit = %d", artifactUploadLimit)
	}
}

// An upload prefix that is not a clean absolute path, or is "/", would widen the large cap past
// the routes it names: bodyLimits refuses it at construction, as httpx.CSRF refuses its prefixes.
func TestBodyLimitsRefusesAnUncleanUploadPrefix(t *testing.T) {
	for _, prefix := range []string{"", "/", "api/artifacts", "/api/artifacts/", "/api/../artifacts", "/api//artifacts"} {
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "invalid upload prefix") {
					t.Errorf("prefix %q: panic %v", prefix, r)
				}
			}()
			bodyLimits(1<<20, []string{"/api/ok", prefix})
		}()
	}
	bodyLimits(1<<20, []string{"/api/artifacts"}) // a clean one is fine
}

// The artifact prefixes reach CSRF as token prefixes: a Bearer sk_ request without Origin and
// without a cookie passes to the route guard there (which refuses the unknown token), and only
// there; a session cookie keeps the Origin check.
func TestTokenPrefixesReachCSRF(t *testing.T) {
	e := newWiringEnv(t)
	send := func(path string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://gateway.example"+path, strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		return do(e.h, r)
	}
	bearer := []string{"Authorization", "Bearer sk_unknown"}
	for _, path := range []string{"/api/artifacts/skill", "/api/folders", "/api/reviews", "/api/skill-set/subscribe", "/api/baselines/x"} {
		if w := send(path, bearer...); w.Code != http.StatusUnauthorized {
			t.Errorf("token POST %s without Origin: %d %s, want the guard's 401", path, w.Code, w.Body)
		}
		if w := send(path, "Cookie", sessionCookie+"="+memberCookie); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"csrf"`) {
			t.Errorf("session POST %s without Origin: %d %s, want 403 csrf", path, w.Code, w.Body)
		}
	}
	if w := send("/api/servers", bearer...); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"csrf"`) {
		t.Errorf("token POST /api/servers without Origin: %d %s, want 403 csrf", w.Code, w.Body)
	}
	// With Origin the guard answers: tokens do not open the rest of the web API.
	if w := send("/api/servers", append(bearer, "Origin", wiringOrigin)...); w.Code != http.StatusUnauthorized {
		t.Errorf("token POST /api/servers with Origin: %d %s, want 401", w.Code, w.Body)
	}
}
