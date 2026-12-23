package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/modules/search"
	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/crypto"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CLIIO is what a command reads and writes: stdin (a pipe, or what the operator types), the
// two output streams, and the process environment (for `--secret-env`).
type CLIIO struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Env            map[string]string
	// Terminal is set when Stdin is a terminal: a secret is then typed without echo. Nil for a
	// pipe, a file or a test.
	Terminal Terminal
}

// KeyGuard says what the CLI does before a command when the stored key check is not opened by the
// configured keys (a "mismatch").
type KeyGuard int

const (
	// GuardWarn (the default) prints one `warning:` line to stderr and runs the command.
	GuardWarn KeyGuard = iota
	// GuardRefuse refuses the command with exit 1: it seals a new secret with SECRETS_KEY
	// (create-server).
	GuardRefuse
	// GuardNone skips the check: the command handles the key itself (rotate-secrets-key,
	// reset-key-check).
	GuardNone
)

// CLICommand is one operator command of `mcp-registry <name> ...`. Run gets the arguments after
// the command name. What it returns is mapped in one place (see exitFor): nil is exit 0;
// UsageError is `error: <msg>` and the usage text, exit 2; CommandError is `error: <msg>`, exit 1;
// a kernel.DomainError is `error: <code>: <message>`, exit 1; any other error is
// `error: unexpected failure` (its text is never printed), exit 1. Usage is this command's entry
// in the usage text.
type CLICommand struct {
	Name  string
	Usage string
	Guard KeyGuard
	Run   func(ctx context.Context, io CLIIO, args []string) error
}

// Module is what a module's wiring hands the composition: everything the server and the CLI need
// from it. The composition merges the modules of modules() in order. The CLI uses Commands only;
// it never starts the HTTP server, the outbox worker, the scheduler or FirstStart.
type Module struct {
	Routes   []httpx.Route
	Prefixes []httpx.Prefix
	// Reserved are path prefixes that are never the web UI (the shell answers none of them): an
	// extension that registers routes under one lists it here, like /oauth with MCP_OAUTH. A path
	// listed by two modules is a start-up error.
	Reserved []string
	// TokenPrefixes are paths where a request with an `sk_` token and without a cookie needs no
	// Origin (httpx.CSRF's exemption; the module's guard there accepts the token). Merged in order.
	TokenPrefixes []string
	// UploadPrefixes are paths whose requests may carry an artifact upload: the chain gives them
	// httpx.LargeBodyLimit(artifactUploadLimit) instead of the 1 MiB cap. Merged in order.
	UploadPrefixes []string
	Jobs           []scheduler.Job
	// Handlers maps an outbox event type to its subscriber. Two modules registering one type is a
	// start-up error; the worker starts only when the merged table is not empty.
	Handlers map[string]outbox.Handler
	// EventKey names the aggregate an event of one of Handlers' types belongs to: the worker
	// delivers the events of one key one after another in id order and up to EMBED_INDEX_CONCURRENCY
	// keys at once. Nil (or "") puts the module's events in the shared empty key, delivered one
	// after another.
	EventKey func(typ string, payload map[string]any) string
	// Emits lists the outbox event types this module writes. Once any module registers a handler
	// (the table is not empty and the worker starts), every listed type must have one: the worker
	// marks an event of an unhandled type as processed, so a partial table loses events for good.
	// An incomplete table is a start-up error naming the missing types. With an empty table
	// nothing is checked (the worker is off and events wait). The module's wiring passes its
	// module's own list (the catalog: catalog.EventTypes()), so the outbox package knows no module.
	Emits []string
	// Sweeps are periodic repair jobs run by the outbox worker's loop (see outbox.Sweep): after a
	// pass's deliveries, so never concurrently with one, first on the first pass and then at most
	// once per Every; an error or panic is logged and the loop goes on. The sweeps of all modules
	// are composed (outbox.ComposeSweeps), each keeping its own period. They run only while the
	// worker runs, i.e. when some module has a handler. The search module's
	// indexMissingEmbeddings plugs in here.
	Sweeps []outbox.Sweep
	// FirstStart runs after the secrets key check and before the listener accepts connections. It
	// has no error: the module's wiring logs its own records (with the operator-facing texts). The
	// composition only recovers a panic (an error record with the call frames, never the value) and
	// the start goes on.
	FirstStart func(ctx context.Context)
	// BeforeServing runs after FirstStart and before the outbox worker starts and the listener
	// accepts connections: slow preparation a module wants finished before the first request (the
	// search module loads its embedding model here, so the first search equals the settled one and
	// /healthz never waits for it). It has no error: a failure must not stop the start, so the
	// module logs its own record. A panic is recovered like FirstStart's. The server only; the CLI
	// never runs it.
	BeforeServing func(ctx context.Context)
	// Closers release what the module holds (the embedder's native session). The server runs them
	// at the very end of the shutdown, one after another, only after the HTTP server, the outbox
	// worker and the scheduler have stopped (all of them may still use what a closer releases),
	// and only when those stopped within the limit; the CLI runs them when the command returned.
	// They must be safe to call on something that never loaded.
	Closers  []func(ctx context.Context) error
	Commands []CLICommand
	// AuditRetention is an extension's per-action-prefix retention of the audit log (at most one
	// across all modules: a second is the start-up error `audit retention policy is registered
	// twice`). The platform's audit-retention job is built after the merge, so it sees it.
	AuditRetention *AuditRetentionPolicy
	// MCPExtensions are what the module adds to /mcp (tools, methods, capabilities), merged after the
	// core's own (the artifacts extension) in module order. The /mcp routes are built once every
	// module is known.
	MCPExtensions []gwhttp.MCPExtension

	// auditJobs, set by the platform module, builds the audit-retention job from the merged policy.
	auditJobs func(policy *AuditRetentionPolicy) []scheduler.Job
	// mcpRoutes, set by the gateway's wiring only, builds its routes and prefixes with the
	// extensions of all modules; assemble merges them at the module's place.
	mcpRoutes func(extra []gwhttp.MCPExtension) ([]httpx.Route, []httpx.Prefix)
}

// Runtime is what the per-module wiring inside internal/platform/app reads plain values from
// (one file per module, e.g. identity.go, which builds the module's infra, app and http pieces and
// returns its Module). The modules themselves never see it: their layers may not import the
// composition. Command bodies live in the same wiring files. The server and the CLI build the
// module list from the same Runtime, and the CLI builds every module for every command, so a
// constructor must stay cheap: no I/O, no goroutines.
type Runtime struct {
	Config  config.Config
	Pool    *pgxpool.Pool
	Logger  *slog.Logger
	Clock   kernel.Clock
	Audit   kernel.AuditLog // the Postgres audit log (platform.audit_log)
	Box     kernel.SecretBox
	Version string
	// Metrics is what the modules count for `/metrics` (METRICS_PORT); kernel.NoMetrics when the
	// port is not set and for the CLI.
	Metrics kernel.Metrics
	// CallsContext is cancelled when the server starts to shut down: the gateway's calls in
	// flight end then (and write their `transport_error` row, which needs the pool, so the pool
	// is closed only after the requests have drained). Nil for the CLI, which runs no calls.
	CallsContext context.Context
}

// newRuntime builds the Runtime for cfg over an open pool. The box seals with SECRETS_KEY and
// also opens with SECRETS_KEY_OLD when it is set.
func newRuntime(cfg config.Config, logger *slog.Logger, pool *pgxpool.Pool, version string) (Runtime, error) {
	var previous []byte
	if cfg.SecretsKeyOld.IsSet() {
		previous = cfg.SecretsKeyOld.Reveal()
	}
	box, err := crypto.NewAESGCMBox(cfg.SecretsKey.Reveal(), previous)
	if err != nil {
		return Runtime{}, fmt.Errorf("secret box: %w", err)
	}
	return Runtime{
		Config: cfg, Pool: pool, Logger: logger, Clock: kernel.SystemClock{},
		Audit: audit.NewPgAuditLog(pool), Box: box, Version: version, Metrics: kernel.NoMetrics,
	}, nil
}

// modules is the list of modules, in the order their routes, prefixes and jobs are merged. The
// server and the CLI build it from the same Runtime. Identity is first; the platform's own routes
// (audit, version) follow, since they use identity's session guards; then the catalog, then search
// (it reads the catalog through the catalog's public API), then connections (the catalog's
// synchronisation reads personal credentials through it: the catalog is built first and bound to
// the connections service afterwards), then the gateway (the call log, `/mcp`; it needs all of
// them), then the key commands, then artifacts (its events are handled by search, which is built
// over it), then the extensions. Tests pick modules by name or position from the end of the list: append, never insert.
func modules(rt Runtime, ext ...Extension) []Module {
	mods, _ := buildModules(rt, ext)
	return mods
}

// Core is the services of the six core modules, the very pointers the core's own wiring holds,
// handed to an Extension so that it can use what the modules publish (identity's session guards,
// the catalog, ...). It carries no more than the modules' public surface.
type Core struct {
	Identity    *identity.Service
	Catalog     *catalog.Service
	Connections *connections.Service
	Search      *search.Service
	Gateway     *gateway.Service
	Artifacts   *artifacts.Service
}

// Extension builds one more module on top of the core: a second edition's code, linked into the
// binary by its own entry point. It gets the same Runtime as the core modules (so it must stay as
// cheap: no I/O, no goroutines) and the core's services. Its module is merged after the core's
// (after the key commands), in the order the extensions are passed, and it may not register a
// command, a route or a prefix a module before it already holds (assemble refuses a repeat).
type Extension func(rt Runtime, core Core) Module

// Edition is what a binary adds to the core (cmd/internal/entry runs it as entry.Edition, an alias):
// its name, the modules it adds and its migration sets. The core binary passes {Name: "core"};
// the enterprise edition's composition (ee/platform/eeapp) builds its own. It lives here, in the
// composition, because ee/ may import the composition but not cmd/internal (Go's internal rule).
type Edition struct {
	// Name is "core" or "ee"; the `starting` record carries it as `edition` (Options.Edition).
	Name string
	// Version is the build's version (each binary's -X main.version), set by its main.
	Version string
	// Extensions returns the modules the edition adds, read from the environment once the
	// configuration loaded; nil means none. An error is reported as a configuration error.
	Extensions func(env map[string]string) ([]Extension, error)
	// MigrationSets are applied after the core's, in this order (Options.MigrationSets).
	MigrationSets []migrate.Set
}

// wirings are the core modules' wirings of one Runtime.
type wirings struct {
	id   identityWiring
	cat  catalogWiring
	con  connectionsWiring
	srch searchWiring
	gw   gatewayWiring
	keys keysWiring
	art  artifactsWiring
}

func newWirings(rt Runtime) wirings {
	id := newIdentityWiring(rt)
	cat := newCatalogWiring(rt, id)
	con := newConnectionsWiring(rt, id, cat)
	art := newArtifactsWiring(rt, id)
	srch := newSearchWiring(rt, cat, art)
	art.bindSearch(srch)
	gw := newGatewayWiring(rt, id, cat, con, srch, art)
	keys := newKeysWiring(rt, cat, con)
	return wirings{id: id, cat: cat, con: con, srch: srch, gw: gw, keys: keys, art: art}
}

func (w wirings) core() Core {
	return Core{
		Identity: w.id.service, Catalog: w.cat.service, Connections: w.con.service, Search: w.srch.service,
		Gateway: w.gw.service, Artifacts: w.art.service,
	}
}

// buildModules is modules with the wirings it built, for the tests that compare pointers.
func buildModules(rt Runtime, ext []Extension) ([]Module, wirings) {
	w := newWirings(rt)
	mods := []Module{w.id.module(), platformModule(rt, w.id), w.cat.module(), w.srch.module(), w.con.module(), w.gw.module(), w.keys.module(), w.art.module()}
	return appendExtensions(mods, rt, w.core(), ext), w
}

func appendExtensions(mods []Module, rt Runtime, core Core, ext []Extension) []Module {
	for _, e := range ext {
		mods = append(mods, e(rt, core))
	}
	return mods
}

// platformModule is the platform's own REST routes, guarded with identity's session checks:
// `GET /api/version` for any signed-in person and `GET /api/audit` for admins. Like identity's
// token and user routes, the guards are prefix middleware: every path and method under the prefix
// is answered by the guard first.
func platformModule(rt Runtime, id identityWiring) Module {
	session := id.service.RequireSession()
	return Module{
		Routes: []httpx.Route{
			{Method: http.MethodGet, Path: "/api/version", Handler: versionHandler(rt.Version)},
			{Method: http.MethodGet, Path: "/api/audit", Handler: auditHandler(rt.Pool)},
		},
		Prefixes: []httpx.Prefix{
			{Path: "/api/version", Middleware: []httpx.Middleware{session}},
			{Path: "/api/audit", Middleware: []httpx.Middleware{session, identity.RequireAdmin()}},
		},
		Jobs:      platformJobs(rt),
		auditJobs: func(p *AuditRetentionPolicy) []scheduler.Job { return auditRetentionJobs(rt, p) },
	}
}

const (
	// outboxRetention is how long a delivered outbox event is kept (pending ones never expire).
	outboxRetention = 7 * 24 * time.Hour
	retentionEvery  = 24 * time.Hour
)

// platformJobs are the daily prunings of the platform's own tables: delivered outbox events. The
// audit log's job (AUDIT_RETENTION_DAYS or an extension's policy; otherwise it is kept for good)
// is built by auditRetentionJobs once the modules are merged.
func platformJobs(rt Runtime) []scheduler.Job {
	jobs := []scheduler.Job{{
		Name: "outbox-retention", Every: retentionEvery,
		Run: pruneJob(rt, "outbox retention", func(ctx context.Context, now time.Time) (int64, error) {
			return outbox.Prune(ctx, rt.Pool, now.Add(-outboxRetention))
		}),
	}}
	return jobs
}

// pruneJob logs the number of deleted rows, or the failure without its text; a failure does not
// stop the schedule (one caused by the shutdown is left to the scheduler, which does not log it).
func pruneJob(rt Runtime, what string, prune func(ctx context.Context, now time.Time) (int64, error)) func(context.Context) error {
	return func(ctx context.Context) error {
		n, err := prune(ctx, rt.Clock.Now())
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			rt.Logger.Error(what+": run failed", logging.ErrAttr(err))
			return nil
		}
		rt.Logger.Info(what+": done", "deleted", n)
		return nil
	}
}

// modulesOf is the module list for rt: the default, or the test seam, then the extensions. With the
// seam the extensions get the Core of the real wirings, which are built beside the seam's list.
func modulesOf(seam func(Runtime) []Module, rt Runtime, ext []Extension) []Module {
	if seam == nil {
		return modules(rt, ext...)
	}
	mods := seam(rt)
	if len(ext) == 0 {
		return mods
	}
	return appendExtensions(mods, rt, newWirings(rt).core(), ext)
}

// assembled is the merge of the modules.
type assembled struct {
	routes   []httpx.Route
	prefixes []httpx.Prefix
	reserved []string
	// tokenPrefixes and uploadPrefixes: see Module.
	tokenPrefixes  []string
	uploadPrefixes []string
	jobs           []scheduler.Job
	handlers       map[string]outbox.Handler
	eventKeys      map[string]func(typ string, payload map[string]any) string // by event type: the handling module's EventKey
	sweep          *outbox.Sweep
	firstStart     []func(ctx context.Context)
	// beforeServing and closers: see Module.
	beforeServing []func(ctx context.Context)
	closers       []func(ctx context.Context) error
	commands      map[string]CLICommand
	commandOrder  []string // the names in registration order (the usage text of extensions)
}

// eventKey is the outbox worker's Key: the EventKey of the module that handles typ, "" when that
// module has none or nobody handles typ.
func (a assembled) eventKey(typ string, payload map[string]any) string {
	if key := a.eventKeys[typ]; key != nil {
		return key(typ, payload)
	}
	return ""
}

// paths are the merged path lists the HTTP chain needs.
func (a assembled) paths() modulePaths {
	return modulePaths{reserved: a.reserved, tokenPrefixes: a.tokenPrefixes, uploadPrefixes: a.uploadPrefixes}
}

// assemble merges the modules in order. A second registration of an outbox event type or of a
// command name is an error naming it (they are names, never data). The gateway's routes are built
// first, with the MCP extensions of every module (see withMCPRoutes).
func assemble(mods []Module) (assembled, error) {
	mods, err := withMCPRoutes(mods)
	if err != nil {
		return assembled{}, err
	}
	a := assembled{handlers: map[string]outbox.Handler{}, eventKeys: map[string]func(string, map[string]any) string{}, commands: map[string]CLICommand{}}
	var emitted []string
	var sweeps []outbox.Sweep
	var policy *AuditRetentionPolicy
	var auditJobs func(*AuditRetentionPolicy) []scheduler.Job
	seenRoutes, seenPrefixes, seenReserved := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, m := range mods {
		for _, r := range m.Routes {
			key := r.Method + " " + r.Path
			if seenRoutes[key] {
				return assembled{}, fmt.Errorf("route %s is registered twice", key)
			}
			seenRoutes[key] = true
		}
		for _, p := range m.Prefixes {
			if seenPrefixes[p.Path] {
				return assembled{}, fmt.Errorf("prefix %s is registered twice", p.Path)
			}
			seenPrefixes[p.Path] = true
		}
		for _, p := range m.Reserved {
			if seenReserved[p] {
				return assembled{}, fmt.Errorf("reserved path %s is registered twice", p)
			}
			seenReserved[p] = true
			a.reserved = append(a.reserved, p)
		}
		if m.AuditRetention != nil {
			if policy != nil {
				return assembled{}, errors.New("audit retention policy is registered twice")
			}
			policy = m.AuditRetention
		}
		if m.auditJobs != nil {
			auditJobs = m.auditJobs
		}
		a.tokenPrefixes = append(a.tokenPrefixes, m.TokenPrefixes...)
		a.uploadPrefixes = append(a.uploadPrefixes, m.UploadPrefixes...)
		emitted = append(emitted, m.Emits...)
		sweeps = append(sweeps, m.Sweeps...)
		a.routes = append(a.routes, m.Routes...)
		a.prefixes = append(a.prefixes, m.Prefixes...)
		a.jobs = append(a.jobs, m.Jobs...)
		for _, typ := range sortedKeys(m.Handlers) {
			if _, dup := a.handlers[typ]; dup {
				return assembled{}, fmt.Errorf("outbox event type %q has handlers in two modules", typ)
			}
			a.handlers[typ] = m.Handlers[typ]
			if m.EventKey != nil {
				a.eventKeys[typ] = m.EventKey
			}
		}
		if m.FirstStart != nil {
			a.firstStart = append(a.firstStart, m.FirstStart)
		}
		if m.BeforeServing != nil {
			a.beforeServing = append(a.beforeServing, m.BeforeServing)
		}
		a.closers = append(a.closers, m.Closers...)
		for _, c := range m.Commands {
			if _, dup := a.commands[c.Name]; dup {
				return assembled{}, fmt.Errorf("command %q is registered twice", c.Name)
			}
			a.commands[c.Name] = c
			a.commandOrder = append(a.commandOrder, c.Name)
		}
	}
	if err := checkHandlerTable(a.handlers, emitted); err != nil {
		return assembled{}, err
	}
	if auditJobs != nil {
		a.jobs = append(a.jobs, auditJobs(policy)...)
	}
	a.sweep = outbox.ComposeSweeps(sweeps...)
	return a, nil
}

// withMCPRoutes collects the MCP extensions of all modules in order and builds the routes and
// prefixes of the module that has mcpRoutes (the gateway) with them, appended to its own. The list
// is a copy; the modules passed are not changed. Extensions without such a module are an error.
func withMCPRoutes(mods []Module) ([]Module, error) {
	var extra []gwhttp.MCPExtension
	for _, m := range mods {
		extra = append(extra, m.MCPExtensions...)
	}
	out := slices.Clone(mods)
	built := false
	for i, m := range out {
		if m.mcpRoutes == nil {
			continue
		}
		routes, prefixes := m.mcpRoutes(extra)
		out[i].Routes = append(slices.Clip(m.Routes), routes...)
		out[i].Prefixes = append(slices.Clip(m.Prefixes), prefixes...)
		built = true
	}
	if len(extra) > 0 && !built {
		return nil, errors.New("MCP extensions need the gateway module")
	}
	return out, nil
}

// checkHandlerTable refuses a non-empty table that lacks a handler for an emitted event type. The
// text names types (names, never data).
func checkHandlerTable(handlers map[string]outbox.Handler, emitted []string) error {
	if len(handlers) == 0 {
		return nil
	}
	var missing []string
	for _, typ := range emitted {
		if _, ok := handlers[typ]; !ok && !slices.Contains(missing, typ) {
			missing = append(missing, typ)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	return fmt.Errorf("outbox handler table is incomplete: no handler for %s (the worker would mark those events processed and lose them)", strings.Join(missing, ", "))
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
