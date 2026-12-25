// Package app composes the server: start order, the secrets key check, the HTTP handler and the
// graceful shutdown. It holds no business logic; the modules plug into it in later milestones.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/metrics"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultWebRoot = "/app/web"
	// outboxInterval is the outbox poll period (OUTBOX_INTERVAL_MS in v1.0.1:apps/server/src/platform/main.ts).
	outboxInterval = time.Second
	// callsGrace is how long the gateway's calls in flight get to finish after a shutdown began
	// (the listeners are closed at once); then the remaining ones are cancelled and write their
	// `transport_error` row. Half of shutdownLimit, so the row write still fits inside it. The
	// TypeScript server lets calls shorter than its 10 s limit finish during a deploy. Not a
	// configuration variable.
	callsGrace = 5 * time.Second
	// shutdownLimit is the overall limit of a shutdown (SHUTDOWN_TIMEOUT_MS in v1.0.1:apps/server/src/platform/main.ts).
	shutdownLimit = 10 * time.Second
	// restBodyLimit caps request bodies of everything except /mcp and the upload prefixes.
	restBodyLimit = 1 << 20
	// artifactUploadLimit caps request bodies under Module.UploadPrefixes: an artifact's 10 MiB of
	// files and 1 MiB of multipart framing (TypeScript's UPLOAD_BODY_LIMITS.skill).
	artifactUploadLimit = 11 << 20
	// The TypeScript server sets neither; a Go server without them is open to slow clients. There
	// is no read or write timeout: /mcp carries large bodies and long responses. The idle timeout
	// is above the 60 s of the common load balancers (AWS ALB, nginx's keepalive_timeout): a
	// balancer must close an idle keep-alive connection before the server does, or a request it
	// sends on a connection the server is closing fails.
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 75 * time.Second
	// Node's default header limit; Go's default is 1 MiB.
	maxHeaderBytes = 16 << 10
	// connectTimeout is the Node client's default connect timeout.
	connectTimeout = 30 * time.Second
)

// Options configures Run.
type Options struct {
	Config  config.Config
	Version string
	// Edition is the binary's edition ("core" or "ee"), the `edition` of the `starting` record;
	// empty means "core".
	Edition string
	// WebRoot is the built UI; empty means /app/web.
	WebRoot string
	// Logger receives every record; nil means a JSON logger on stdout at Config.LogLevel.
	Logger *slog.Logger

	// Extensions are the modules a second edition adds to the core's: merged after the core's, in
	// this order. cmd/mcp-registry passes none.
	Extensions []Extension

	// MigrationSets are the migration sets applied after core's (another edition's `<name>_NNNN_*.sql`
	// files), in this order. cmd/mcp-registry passes none, so the core skips another edition's rows.
	MigrationSets []migrate.Set

	// Seams for tests in this package.
	listener        net.Listener           // used instead of listening on 0.0.0.0:Config.Port
	metricsListener net.Listener           // used instead of listening on 0.0.0.0:Config.MetricsPort
	modules         func(Runtime) []Module // replaces modules (a stub module); nil means modules
	shutdownTimeout time.Duration          // replaces shutdownLimit when > 0
	callsGrace      time.Duration          // replaces callsGrace when > 0
	// The leader lease's timings; zero means leader.TTL, leader.RenewEvery and leader.TrustFor.
	leaseTTL, leaseRenew, leaseTrust time.Duration
	// keepLease makes the shutdown keep the leader lease instead of giving it up, as a killed
	// process would: it lapses after its TTL.
	keepLease bool
}

// Signal is the cancellation cause of the context given to Run when the process got a signal; its
// text is the signal's name (SIGTERM or SIGINT) and goes into the `shutting down` record.
type Signal string

func (s Signal) Error() string { return "received " + string(s) }

// signalName is the name of the signal that cancelled ctx; SIGTERM when it was cancelled for
// another reason.
func signalName(ctx context.Context) string {
	var s Signal
	if errors.As(context.Cause(ctx), &s) {
		return string(s)
	}
	return string(Signal("SIGTERM"))
}

// handler assembles the HTTP handler: request id and access log, the span of a module's
// route (none for a probe, a static file or the shell), security headers, body limit
// (1 MiB, MCP_MAX_BODY_BYTES for /mcp and artifactUploadLimit under the upload prefixes), client
// address, CSRF (with the token prefixes' exemption); then the probes (/healthz,
// /readyz, /livez), the modules' routes (with their prefix middleware), the static files, the SPA
// shell and the not-found answer, in that order. A path under /api, /mcp or a probe never reaches
// the shell, nor one under /oauth or /.well-known while MCP_OAUTH is on. pool may be nil (then /healthz and /readyz answer 503); draining reports that the
// shutdown has begun (/readyz answers 503 from then on), nil is never draining. paths are the
// merged modules' path lists: the reserved paths (Module.Reserved) are kept from the shell like
// /oauth, the token prefixes go to httpx.CSRF and the upload prefixes get the upload cap.
func handler(cfg config.Config, logger *slog.Logger, tracer kernel.Tracer, pool *pgxpool.Pool, webRoot string, routes []httpx.Route, prefixes []httpx.Prefix, draining *drain, paths modulePaths) http.Handler {
	reserved := paths.reserved
	probes := map[string]http.Handler{
		"/healthz": httpx.Healthz(pool),
		"/readyz":  httpx.Readyz(pool, draining.started),
		"/livez":   httpx.Livez(),
	}
	extra := append(oauthReserved(cfg), reserved...)
	rest := httpx.Static(webRoot, httpx.SPAFallback(webRoot, httpx.NotFound(), extra...), extra...)
	// The router is not net/http's mux on purpose: that would answer 405 for another method on a
	// known path and redirect non-clean paths (//x, /a/../b), where the TypeScript server answers
	// its ordinary not-found. Whatever the router does not serve goes to the static files.
	modulesRouter := httpx.NewRouter(routes, prefixes, rest)
	// Only GET (and HEAD) of a probe's exact path is the probe.
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if probe, ok := probes[r.URL.Path]; ok && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			probe.ServeHTTP(w, r)
			return
		}
		modulesRouter.ServeHTTP(w, r)
	})
	return httpx.Chain(mux,
		draining.lastAnswer,
		httpx.RequestID(logger),
		httpx.Trace(tracer, modulesRouter.Pattern),
		httpx.SecurityHeaders(),
		bodyLimits(int64(cfg.MCPMaxBodyBytes), paths.uploadPrefixes),
		httpx.ClientIP(cfg.TrustProxy, cfg.TrustProxyHops),
		httpx.CSRF(cfg.PublicURL, paths.tokenPrefixes...),
	)
}

// modulePaths are the path lists of the merged modules the chain needs: Module.Reserved,
// Module.TokenPrefixes and Module.UploadPrefixes.
type modulePaths struct {
	reserved, tokenPrefixes, uploadPrefixes []string
}

// newHTTPServer is the main listener's server: the header and idle timeouts, Node's header limit,
// `OPTIONS *` through the chain and net/http's own messages as records of the platform logger.
func newHTTPServer(h http.Handler, draining *drain, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ConnState:         draining.count,
		// `OPTIONS *` goes through the chain like every request instead of net/http's bare 200
		// without the security headers and request id.
		DisableGeneralOptionsHandler: true,
		// net/http's own messages stay JSON lines of the platform logger.
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
}

// newMetricsServer is the METRICS_PORT listener's server: GET (and HEAD) of `/metrics` and nothing
// else (404), no authentication (the port must not be published beyond the scraper's network), the
// header timeout of the main listener.
func newMetricsServer(reg *metrics.Registry, logger *slog.Logger) *http.Server {
	scrape := reg.Handler()
	return &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/metrics" || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
				http.NotFound(w, r)
				return
			}
			scrape.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
}

// metricsListenerOf is the test seam, or a listener on 0.0.0.0:port.
func metricsListenerOf(o Options, port int) (net.Listener, error) {
	if o.metricsListener != nil {
		return o.metricsListener, nil
	}
	return net.Listen("tcp", "0.0.0.0:"+strconv.Itoa(port))
}

func isMCP(path string) bool { return path == "/mcp" || strings.HasPrefix(path, "/mcp/") }

// bodyLimits caps request bodies: mcpMax (MCP_MAX_BODY_BYTES, httpx.LargeBodyLimit: a longer read
// deadline, and a body without a declared length is cut while the handler reads it, so the guards
// of /mcp answer before it is read) for /mcp and /mcp/..., artifactUploadLimit (also
// httpx.LargeBodyLimit) at or under one of uploadPrefixes, the 1 MiB default with a read deadline
// for everything else. The limiter runs before routing, so an upload prefix covers every route
// under it (the router's whole-segment patterns cannot name the upload routes alone). A prefix
// that is not a clean absolute path, or is "/", panics at construction (as httpx.CSRF's).
func bodyLimits(mcpMax int64, uploadPrefixes []string) httpx.Middleware {
	for _, p := range uploadPrefixes {
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p || p == "/" {
			panic("bodyLimits: invalid upload prefix " + strconv.Quote(p))
		}
	}
	return func(next http.Handler) http.Handler {
		rest, mcp := httpx.BodyLimit(restBodyLimit)(next), httpx.LargeBodyLimit(mcpMax)(next)
		upload := httpx.LargeBodyLimit(artifactUploadLimit)(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case isMCP(r.URL.Path):
				mcp.ServeHTTP(w, r)
			case isUpload(r, uploadPrefixes):
				upload.ServeHTTP(w, r)
			default:
				rest.ServeHTTP(w, r)
			}
		})
	}
}

// isUpload reports whether r is at or under one of prefixes both decoded and as sent (each
// cleaned), so a dot segment or an encoded slash cannot take the larger cap to another route.
func isUpload(r *http.Request, prefixes []string) bool {
	decoded, sent := path.Clean("/"+r.URL.Path), path.Clean("/"+r.URL.EscapedPath())
	for _, p := range prefixes {
		if underPath(decoded, p) && underPath(sent, p) {
			return true
		}
	}
	return false
}

func underPath(p, prefix string) bool { return p == prefix || strings.HasPrefix(p, prefix+"/") }

func webRootOf(o Options) string {
	if o.WebRoot == "" {
		return defaultWebRoot
	}
	return o.WebRoot
}

func loggerOf(o Options) *slog.Logger {
	if o.Logger != nil {
		return o.Logger
	}
	return newStdoutLogger(o.Config.LogLevel)
}
