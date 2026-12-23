// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	cmapp "github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	cmhttp "github.com/ai-pipes/mcp-registry/ee/modules/codemode/http"
	cminfra "github.com/ai-pipes/mcp-registry/ee/modules/codemode/infra"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/infra/runner"
	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
)

// codeModeFeature is the licence feature code mode needs.
const codeModeFeature = "code_mode"

// The module's records (exact texts: stable for operators' alerts).
const (
	msgCodeModeNotLicensed  = "code mode: the licence does not include code_mode; describe_functions and execute_code are off"
	msgCodeModeClientFailed = "code mode: the code runner client did not start; execute_code answers unavailable"
)

// msgCodeModeForbidden answers a request to /api/codemode once the licence stops allowing
// code_mode (403 forbidden).
const msgCodeModeForbidden = "The licence does not include code_mode."

// The refusals of the settings; none quotes a value.
const (
	msgCodeModeShape        = "must be on or off"
	msgRunnerURLRequired    = "is required with CODE_MODE=on"
	msgRunnerURLShape       = "must be http or https URLs, comma-separated, without credentials, query or fragment"
	msgRunnerTokenRequired  = "is required with CODE_MODE=on"
	msgRunnerTokenTooShort  = "must be at least 32 bytes"
	minRunnerTokenBytes     = 32
	codeModePrefix          = "/api/codemode"
	jobCodeModeRetention    = "codemode-retention"
	codeModeRetentionEvery  = 24 * time.Hour
	codeRunnerStartDeadline = 60 * time.Second // runner.Config.StartTimeout: a constant, as the limits of design 9
)

// codeModeSettings are CODE_MODE (on or off, default off), CODE_RUNNER_URL (split on ",") and
// CODE_RUNNER_TOKEN (or CODE_RUNNER_TOKEN_FILE). runTimeout is set by tests only (0 = the run's
// runTimeoutMs); no variable reads it: the limits of design 9 are the administrator's settings
// (ee_codemode.settings, PUT /api/codemode/settings), not environment variables.
type codeModeSettings struct {
	on         bool
	urls       []string
	token      kernel.Secret
	runTimeout time.Duration
}

// codeModeSettingsOf reads the settings; with code mode off nothing else is read. A refusal is a
// config.Issue naming the variable (CODE_RUNNER_TOKEN_FILE for the file's token), never a value: an
// address may carry a password.
func codeModeSettingsOf(env map[string]string) (codeModeSettings, error) {
	switch env["CODE_MODE"] {
	case "", "off":
		return codeModeSettings{}, nil
	case "on":
	default:
		return codeModeSettings{}, config.Issue{Name: "CODE_MODE", Message: msgCodeModeShape}
	}
	raw := env["CODE_RUNNER_URL"]
	if strings.TrimSpace(raw) == "" {
		return codeModeSettings{}, config.Issue{Name: "CODE_RUNNER_URL", Message: msgRunnerURLRequired}
	}
	urls := strings.Split(raw, ",")
	for i, u := range urls {
		urls[i] = strings.TrimSpace(u)
	}
	if runner.CheckURLs(urls) != nil {
		return codeModeSettings{}, config.Issue{Name: "CODE_RUNNER_URL", Message: msgRunnerURLShape}
	}
	token, err := config.SecretVar(env, "CODE_RUNNER_TOKEN", readTextFile)
	if err != nil {
		return codeModeSettings{}, err
	}
	if !token.IsSet() || token.Reveal() == "" {
		return codeModeSettings{}, config.Issue{Name: "CODE_RUNNER_TOKEN", Message: msgRunnerTokenRequired}
	}
	if len(token.Reveal()) < minRunnerTokenBytes {
		name := "CODE_RUNNER_TOKEN"
		if env[name] == "" {
			name += "_FILE"
		}
		return codeModeSettings{}, config.Issue{Name: name, Message: msgRunnerTokenTooShort}
	}
	return codeModeSettings{on: true, urls: urls, token: token}, nil
}

var _ gwhttp.MCPExtension = (*cmhttp.MCP)(nil)

// codeModeExtension is the code mode module (design 7, 8, 11). With CODE_MODE off it is empty.
// With CODE_MODE=on, whether lic allows code_mode is judged once, while the modules are built (the
// start, and every CLI run):
//
//   - not allowed: one warn record before serving; no tool, route or job (as SCIM).
//   - allowed: describe_functions and execute_code on /mcp; the admin API under /api/codemode behind
//     the session guard, the admin guard and the licence (judged on rt.Clock per request: 403
//     forbidden once it stops allowing code_mode); the job codemode-retention, daily, which deletes
//     the runs older than CALL_LOG_RETENTION_DAYS and the run slots older than their window (a dead
//     replica's). The use cases judge the licence per run as well.
//
// BeforeServing warms the settings' cache (a failed read is a warn record, never a failed start). The
// runner client (lookups and load polls: I/O and goroutines) is made in BeforeServing too, so the
// CLI never makes one, with key, the licence key, sent on every start; until then, or when it could
// not be made (one warn record), execute_code answers unavailable. Stopping is the core's
// CallsContext: on shutdown the listener closes at once, the runs in flight keep going for the
// core's calls grace, and then end themselves and DELETE their runs. The closer waits for those
// DELETEs (bounded by the shutdown's limit) and closes the client; it is safe when none was made.
func codeModeExtension(s codeModeSettings, lic *license.License, key kernel.Secret) app.Extension {
	return func(rt app.Runtime, core app.Core) app.Module {
		if !s.on {
			return app.Module{}
		}
		logger, clock := rt.Logger, rt.Clock
		if !lic.Allows(codeModeFeature, clock.Now()) {
			return app.Module{BeforeServing: func(context.Context) { logger.Warn(msgCodeModeNotLicensed) }}
		}
		client := newCodeRunner(s, key, logger)
		d := codeModeDeps(rt, core, lic, s, client.port)
		retentionDays := rt.Config.CallLogRetentionDays
		return app.Module{
			MCPExtensions: []gwhttp.MCPExtension{cmhttp.NewMCP(d, logger)},
			Routes:        cmhttp.Routes(d),
			Prefixes: []httpx.Prefix{{Path: codeModePrefix, Middleware: []httpx.Middleware{
				core.Identity.RequireSession(), identity.RequireAdmin(), requireCodeMode(d.Licensed),
			}}},
			Jobs: []scheduler.Job{{Name: jobCodeModeRetention, Every: codeModeRetentionEvery, Run: func(ctx context.Context) error {
				_, err := cmapp.PruneRuns(ctx, d, retentionDays)
				return err
			}}},
			BeforeServing: func(ctx context.Context) {
				// The limits are read before the replica takes traffic; a failure is a warn record
				// and the defaults apply until a read succeeds.
				d.Settings.Warm(ctx)
				client.beforeServing(ctx)
			},
			Closers: []func(context.Context) error{client.close},
		}
	}
}

// codeModeDeps are the use cases' dependencies over the runtime and the core's services. Licensed
// judges lic on rt.Clock at each call; Stopping is the calls context's Done (nil for the CLI, whose
// context is nil).
func codeModeDeps(rt app.Runtime, core app.Core, lic *license.License, s codeModeSettings, port cmapp.Runner) cmapp.Deps {
	clock := rt.Clock
	d := cmapp.Deps{
		Catalog: core.Catalog, Gateway: core.Gateway,
		Registry: cminfra.NewPgRegistry(rt.Pool), Runs: cminfra.NewPgRunLog(rt.Pool),
		Runner: port, Answers: cminfra.NewAnswers(cminfra.NewAnswerValidator()), Digest: cminfra.Digests{},
		Settings: cmapp.NewSettings(cminfra.NewPgSettings(rt.Pool), clock, rt.Logger),
		Clock:    clock, Logger: rt.Logger,
		Licensed:   func() bool { return lic.Allows(codeModeFeature, clock.Now()) },
		RunTimeout: s.runTimeout,
	}
	if rt.CallsContext != nil {
		d.Stopping = rt.CallsContext.Done()
	}
	return d
}

// requireCodeMode is the licence's gate on the admin API, judged per request.
func requireCodeMode(allowed func() bool) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !allowed() {
				httpx.WriteError(w, "forbidden", msgCodeModeForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// errNoRunnerClient is the port's answer while there is no runner client (before serving, or
// after it could not be made); the port wraps it in cmapp.ErrRunnerUnavailable.
var errNoRunnerClient = errors.New("codemode: no code runner client")

// codeRunner holds the runner client the server makes before serving, and the port over it.
type codeRunner struct {
	cfg    runner.Config
	logger *slog.Logger
	// mu guards client. (Not an atomic.Pointer: the client holds the runner token, a kernel.Secret,
	// and the secrets check refuses one passed through a type parameter.)
	mu     sync.RWMutex
	client *runner.Client
	runs   *openRuns
	port   cmapp.Runner
}

func newCodeRunner(s codeModeSettings, key kernel.Secret, logger *slog.Logger) *codeRunner {
	h := &codeRunner{
		cfg: runner.Config{
			URLs: s.urls, Token: s.token, Licence: key.Reveal, Logger: logger, StartTimeout: codeRunnerStartDeadline,
		},
		logger: logger,
		runs:   &openRuns{},
	}
	h.port = trackRuns(cminfra.NewRunnerPort(func() (*runner.Client, error) {
		if c := h.current(); c != nil {
			return c, nil
		}
		return nil, errNoRunnerClient
	}), h.runs)
	return h
}

// current is the client, nil before BeforeServing or when it could not be made.
func (h *codeRunner) current() *runner.Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.client
}

// beforeServing makes the client. Its error is not logged: it may name an address, which may hold
// a password.
func (h *codeRunner) beforeServing(context.Context) {
	c, err := runner.New(h.cfg)
	if err != nil {
		h.logger.Warn(msgCodeModeClientFailed)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.client = c
}

// close waits for the runs the runners still hold to be cancelled (the shutdown's DELETEs; when ctx
// ends first, a runner drops them after its idle limit), then closes the client if one was made.
func (h *codeRunner) close(ctx context.Context) error {
	_ = h.runs.wait(ctx)
	if c := h.current(); c != nil {
		c.Close()
	}
	return nil
}

// openRuns counts the runs a runner still holds: started at a call and neither ended by a final
// step nor cancelled. The zero value is ready.
type openRuns struct {
	mu   sync.Mutex
	n    int
	none chan struct{} // closed when n drops to 0; nil while nobody waits
}

func (o *openRuns) add() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.n++
}

func (o *openRuns) done() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.n--
	if o.n == 0 && o.none != nil {
		close(o.none)
		o.none = nil
	}
}

// wait returns when no run is held, or with ctx's error when ctx ends first.
func (o *openRuns) wait(ctx context.Context) error {
	o.mu.Lock()
	if o.n == 0 {
		o.mu.Unlock()
		return nil
	}
	if o.none == nil {
		o.none = make(chan struct{})
	}
	none := o.none
	o.mu.Unlock()
	select {
	case <-none:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// trackingRunner counts the runs of a runner in runs.
type trackingRunner struct {
	next cmapp.Runner
	runs *openRuns
}

func trackRuns(next cmapp.Runner, runs *openRuns) cmapp.Runner {
	return &trackingRunner{next: next, runs: runs}
}

func (t *trackingRunner) Start(ctx context.Context, r cmapp.StartRequest) (cmapp.Run, cmapp.Step, error) {
	run, step, err := t.next.Start(ctx, r)
	if err != nil || run == nil || final(step) {
		return run, step, err
	}
	t.runs.add()
	return &trackedRun{Run: run, runs: t.runs}, step, nil
}

// final reports whether a step ends the run on its runner.
func final(s cmapp.Step) bool { return s.Type == cmapp.StepDone || s.Type == cmapp.StepFailed }

// trackedRun is a held run: a final step or a cancel releases it, once.
type trackedRun struct {
	cmapp.Run
	runs *openRuns
	once sync.Once
}

func (r *trackedRun) release() { r.once.Do(r.runs.done) }

func (r *trackedRun) Resume(ctx context.Context, seq int64, reply cmapp.Reply) (cmapp.Step, error) {
	step, err := r.Run.Resume(ctx, seq, reply)
	if err == nil && final(step) {
		r.release()
	}
	return step, err
}

func (r *trackedRun) Cancel(ctx context.Context) {
	defer r.release()
	r.Run.Cancel(ctx)
}
