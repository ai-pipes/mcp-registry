// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	cmapp "github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// runnerToken is a CODE_RUNNER_TOKEN of 32 bytes.
const runnerToken = "runner-token-0123456789abcdefghi"

// codeModeOn is CODE_MODE=on with a good runner address and token.
func codeModeOn() map[string]string {
	return map[string]string{"CODE_MODE": "on", "CODE_RUNNER_URL": "http://127.0.0.1:9", "CODE_RUNNER_TOKEN": runnerToken}
}

// CODE_MODE, CODE_RUNNER_URL and CODE_RUNNER_TOKEN (or its _FILE twin) are read exactly; a refusal
// is a configuration error naming the variable, never its value. With code mode off nothing else is
// read.
func TestCodeModeSettings(t *testing.T) {
	for _, env := range []map[string]string{nil, {"CODE_MODE": ""}, {"CODE_MODE": "off", "CODE_RUNNER_URL": "ftp://x", "CODE_RUNNER_TOKEN": "short"}} {
		s, err := codeModeSettingsOf(env)
		if err != nil || s.on || s.urls != nil || s.token.IsSet() || s.runTimeout != 0 {
			t.Errorf("%v: %+v (%v)", env, s, err)
		}
	}
	env := codeModeOn()
	env["CODE_RUNNER_URL"] = "http://127.0.0.1:9, https://runner.example.com"
	s, err := codeModeSettingsOf(env)
	if err != nil || !s.on || !slices.Equal(s.urls, []string{"http://127.0.0.1:9", "https://runner.example.com"}) ||
		s.token.Reveal() != runnerToken || s.runTimeout != 0 {
		t.Fatalf("on: %+v (%v)", s, err)
	}

	const (
		secret   = "s3cr3t-password"
		urlShape = "CODE_RUNNER_URL: must be http or https URLs, comma-separated, without credentials, query or fragment"
	)
	for name, tc := range map[string]struct {
		set  map[string]string
		want string
	}{
		"mode case":        {map[string]string{"CODE_MODE": "On"}, "CODE_MODE: must be on or off"},
		"mode true":        {map[string]string{"CODE_MODE": "true"}, "CODE_MODE: must be on or off"},
		"no url":           {map[string]string{"CODE_RUNNER_URL": ""}, "CODE_RUNNER_URL: is required with CODE_MODE=on"},
		"blank url":        {map[string]string{"CODE_RUNNER_URL": " "}, "CODE_RUNNER_URL: is required with CODE_MODE=on"},
		"scheme":           {map[string]string{"CODE_RUNNER_URL": "ftp://127.0.0.1:9"}, urlShape},
		"credentials":      {map[string]string{"CODE_RUNNER_URL": "http://admin:" + secret + "@127.0.0.1:9"}, urlShape},
		"second bad":       {map[string]string{"CODE_RUNNER_URL": "http://127.0.0.1:9,https://h.example.com/?k=" + secret}, urlShape},
		"empty entry":      {map[string]string{"CODE_RUNNER_URL": "http://127.0.0.1:9,"}, urlShape},
		"no token":         {map[string]string{"CODE_RUNNER_TOKEN": ""}, "CODE_RUNNER_TOKEN: is required with CODE_MODE=on"},
		"short token":      {map[string]string{"CODE_RUNNER_TOKEN": secret}, "CODE_RUNNER_TOKEN: must be at least 32 bytes"},
		"31 bytes":         {map[string]string{"CODE_RUNNER_TOKEN": runnerToken[1:]}, "CODE_RUNNER_TOKEN: must be at least 32 bytes"},
		"token and twin":   {map[string]string{"CODE_RUNNER_TOKEN_FILE": "/run/secrets/token"}, "CODE_RUNNER_TOKEN_FILE: CODE_RUNNER_TOKEN and CODE_RUNNER_TOKEN_FILE are mutually exclusive; set only one (the file /run/secrets/token)"},
		"bad mode first":   {map[string]string{"CODE_MODE": "yes", "CODE_RUNNER_URL": ""}, "CODE_MODE: must be on or off"},
		"url before token": {map[string]string{"CODE_RUNNER_URL": "", "CODE_RUNNER_TOKEN": ""}, "CODE_RUNNER_URL: is required with CODE_MODE=on"},
	} {
		e := codeModeOn()
		for k, v := range tc.set {
			e[k] = v
		}
		var issue config.Issue
		_, err := codeModeSettingsOf(e)
		if !errors.As(err, &issue) || err.Error() != tc.want {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), runnerToken) {
			t.Errorf("%s: the value is in %q", name, err)
		}
		if _, err := Edition().Extensions(e); err == nil || err.Error() != tc.want {
			t.Errorf("Extensions %s: %v", name, err)
		}
	}
}

// CODE_RUNNER_TOKEN_FILE follows the rule of SECRETS_KEY_FILE: read and trimmed; a short token
// from the file names the file's variable.
func TestCodeModeRunnerTokenFromAFile(t *testing.T) {
	dir := t.TempDir()
	good, short := filepath.Join(dir, "token"), filepath.Join(dir, "short")
	if err := os.WriteFile(good, []byte(runnerToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(short, []byte("short-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := codeModeOn()
	delete(env, "CODE_RUNNER_TOKEN")
	env["CODE_RUNNER_TOKEN_FILE"] = good
	if s, err := codeModeSettingsOf(env); err != nil || s.token.Reveal() != runnerToken {
		t.Fatalf("file: %v", err)
	}
	env["CODE_RUNNER_TOKEN_FILE"] = short
	if _, err := codeModeSettingsOf(env); err == nil || err.Error() != "CODE_RUNNER_TOKEN_FILE: must be at least 32 bytes" {
		t.Errorf("short file: %v", err)
	}
	env["CODE_RUNNER_TOKEN_FILE"] = filepath.Join(dir, "missing")
	if _, err := codeModeSettingsOf(env); err == nil || err.Error() != "CODE_RUNNER_TOKEN_FILE: cannot read the file "+filepath.Join(dir, "missing") {
		t.Errorf("missing file: %v", err)
	}
}

// codeModeBuild is the code mode module of env with the licence key, clock and calls context, over a
// fresh identity service; logs takes its records.
type codeModeBuild struct {
	env   map[string]string
	key   string
	clock kernel.Clock
	calls context.Context
	logs  io.Writer
}

func (b codeModeBuild) module(t *testing.T) app.Module {
	t.Helper()
	env := b.env
	if env == nil {
		env = codeModeOn()
	}
	if b.key != "" {
		env["LICENSE_KEY"] = b.key
	}
	ext, err := extensionsWith(env, testKeys(t))
	if err != nil || len(ext) != 4 {
		t.Fatalf("%d (%v)", len(ext), err)
	}
	clock, logs := b.clock, b.logs
	if clock == nil {
		clock = kernel.SystemClock{}
	}
	if logs == nil {
		logs = io.Discard
	}
	rt := app.Runtime{
		Config: config.Config{CallLogRetentionDays: 90}, Clock: clock, Metrics: kernel.NoMetrics,
		Logger: slog.New(slog.NewJSONHandler(logs, nil)), CallsContext: b.calls,
	}
	id := identity.New(idapp.Deps{}, identity.Options{})
	return ext[3](rt, app.Core{Identity: id})
}

func licensedKey(t *testing.T) string {
	return testLicence(t, time.Now().Add(time.Hour), false, "code_mode")
}

// isEmpty reports whether m adds nothing at all.
func isEmpty(m app.Module) bool {
	return len(m.Routes) == 0 && len(m.Prefixes) == 0 && len(m.Reserved) == 0 && len(m.Jobs) == 0 && len(m.Commands) == 0 &&
		len(m.Closers) == 0 && len(m.MCPExtensions) == 0 && m.BeforeServing == nil && m.FirstStart == nil &&
		m.AuditRetention == nil && len(m.TokenPrefixes) == 0 && len(m.UploadPrefixes) == 0
}

// The code mode module is the edition's fourth; with CODE_MODE off (or unset) it is empty, whatever
// the licence says, and logs nothing.
func TestCodeModeOffIsAnEmptyModule(t *testing.T) {
	for _, env := range []map[string]string{{}, {"CODE_MODE": "off"}} {
		var logs bytes.Buffer
		m := codeModeBuild{env: env, key: licensedKey(t), logs: &logs}.module(t)
		if !isEmpty(m) || logs.Len() != 0 {
			t.Errorf("%v: %+v %s", env, m, logs.String())
		}
	}
}

// CODE_MODE=on without the feature at the start (no key, a licence without code_mode, one past its
// grace): no tool, route or job; one warn record before serving, as SCIM's.
func TestCodeModeWithoutTheFeature(t *testing.T) {
	for name, key := range map[string]string{
		"no key":        "",
		"other feature": testLicence(t, time.Now().Add(time.Hour), false, "scim"),
		"expired":       testLicence(t, time.Now().Add(-time.Hour), true, "code_mode"),
	} {
		var logs bytes.Buffer
		m := codeModeBuild{key: key, logs: &logs}.module(t)
		before := m.BeforeServing
		m.BeforeServing = nil
		if !isEmpty(m) || before == nil {
			t.Fatalf("%s: %+v", name, m)
		}
		before(context.Background())
		if got := logs.String(); strings.Count(got, `"level":"WARN"`) != 1 ||
			!strings.Contains(got, `"msg":"code mode: the licence does not include code_mode; describe_functions and execute_code are off"`) ||
			strings.Contains(got, runnerToken) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// With the feature: describe_functions and execute_code on /mcp, the eight admin routes under
// /api/codemode behind the session, admin and licence guards, the daily retention job, and one
// closer, safe before the runner client was made. Nothing is opened while building.
func TestCodeModeWithTheFeature(t *testing.T) {
	var logs bytes.Buffer
	m := codeModeBuild{key: licensedKey(t), logs: &logs}.module(t)
	if logs.Len() != 0 {
		t.Errorf("records while building: %s", logs.String())
	}
	if len(m.MCPExtensions) != 1 {
		t.Fatalf("extensions %d", len(m.MCPExtensions))
	}
	var names []string
	for _, raw := range m.MCPExtensions[0].MCPTools() {
		var tool struct{ Name string }
		if err := json.Unmarshal(raw, &tool); err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"describe_functions", "execute_code"}) {
		t.Errorf("tools %v", names)
	}
	// Listing the tools reads no settings (the definitions are constant): nothing is logged,
	// although this module has no database.
	if logs.Len() != 0 {
		t.Errorf("records after listing: %s", logs.String())
	}
	if len(m.Routes) != 8 || len(m.Prefixes) != 1 || m.Prefixes[0].Path != "/api/codemode" || len(m.Prefixes[0].Middleware) != 3 {
		t.Errorf("routes %d prefixes %+v", len(m.Routes), m.Prefixes)
	}
	for _, r := range m.Routes {
		if !strings.HasPrefix(r.Path, "/api/codemode/") || r.Unguarded {
			t.Errorf("route %s %s unguarded %v", r.Method, r.Path, r.Unguarded)
		}
	}
	if got := jobNames(m); !slices.Equal(got, []string{"codemode-retention/24h0m0s"}) {
		t.Errorf("jobs %v", got)
	}
	if len(m.Commands) != 0 || len(m.Reserved) != 0 || m.FirstStart != nil || m.BeforeServing == nil || len(m.Closers) != 1 {
		t.Fatalf("module %+v", m)
	}
	if err := m.Closers[0](context.Background()); err != nil {
		t.Errorf("closing before the client was made: %v", err)
	}
	if logs.Len() != 0 {
		t.Errorf("records: %s", logs.String())
	}
}

// BeforeServing warms the settings' cache, so a replica reads its limits before it takes traffic.
// A failed warm-up (no database here) is a warn record and does not stop the start.
func TestCodeModeBeforeServingWarmsTheSettings(t *testing.T) {
	var logs bytes.Buffer
	m := codeModeBuild{key: licensedKey(t), logs: &logs}.module(t)
	m.BeforeServing(context.Background())
	t.Cleanup(func() { _ = m.Closers[0](context.Background()) })
	got := logs.String()
	if !strings.Contains(got, "codemode: settings not read") || !strings.Contains(strings.ToLower(got), "warn") {
		t.Fatalf("records: %s", got)
	}
}

// The licence's gate on /api/codemode is judged per request: once the licence stops allowing
// code_mode, 403 forbidden with the exact text; while it allows it, the request goes on.
func TestCodeModeLicenceGate(t *testing.T) {
	allowed := true
	gate := requireCodeMode(func() bool { return allowed })
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := gate(next)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/codemode/runs", nil))
	if rec.Code != http.StatusTeapot {
		t.Errorf("allowed: %d", rec.Code)
	}
	allowed = false
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/codemode/runs", nil))
	if rec.Code != http.StatusForbidden || rec.Body.String() != `{"error":{"code":"forbidden","message":"The licence does not include code_mode."}}` {
		t.Errorf("refused: %d %s", rec.Code, rec.Body.String())
	}
}

// The admin routes answer nobody without a session: the session guard is the prefix's first.
func TestCodeModeRoutesNeedASession(t *testing.T) {
	m := codeModeBuild{key: licensedKey(t)}.module(t)
	router := httpx.NewRouter(m.Routes, m.Prefixes, http.NotFoundHandler())
	for _, r := range m.Routes {
		path := strings.NewReplacer("{server}", "gitea", "{tool}", "list").Replace(r.Path)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(r.Method, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d %s", r.Method, path, rec.Code, rec.Body.String())
		}
	}
}

// codeModeDeps' Licensed is judged on the runtime's clock per call: false once the clock is past
// the end of the grace. Stopping is the calls context's Done (nil for the CLI's nil context), and
// the run timeout is the settings' (0 = the domain's).
func TestCodeModeDeps(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	lic := license.Load(license.Config{Key: config.NewSecret(testLicence(t, exp, false, "code_mode"))}, testKeys(t))
	clock := &stepClock{t: time.Now()}
	calls, cancel := context.WithCancel(context.Background())
	rt := app.Runtime{Clock: clock, Logger: slog.New(slog.DiscardHandler), CallsContext: calls}
	d := codeModeDeps(rt, app.Core{}, lic, codeModeSettings{runTimeout: time.Second}, nil)
	if !d.Licensed() {
		t.Fatal("licensed at the start")
	}
	clock.set(exp.Add(license.GracePeriod - time.Minute))
	if !d.Licensed() {
		t.Error("licensed within the grace")
	}
	clock.set(exp.Add(license.GracePeriod + time.Minute))
	if d.Licensed() {
		t.Error("licensed past the grace")
	}
	if d.RunTimeout != time.Second || d.Stopping == nil {
		t.Fatalf("deps %+v", d)
	}
	// The settings are wired: a nil Settings is a wiring error, never "no limits".
	if d.Settings == nil {
		t.Fatal("codeModeDeps left Settings nil")
	}
	select {
	case <-d.Stopping:
		t.Fatal("stopping before the shutdown")
	default:
	}
	cancel()
	<-d.Stopping
	if d := codeModeDeps(app.Runtime{Clock: clock}, app.Core{}, lic, codeModeSettings{}, nil); d.Stopping != nil || d.RunTimeout != 0 {
		t.Errorf("CLI deps: %+v", d)
	}
}

// The runner client is made in BeforeServing, not while building: until then a start is
// unavailable. A client that cannot be made leaves one warn record without the token, and every
// start answers unavailable; the closer is still safe.
func TestCodeModeRunnerClient(t *testing.T) {
	ctx := context.Background()
	h := newCodeRunner(codeModeSettings{on: true, urls: []string{"http://127.0.0.1:9"}, token: config.NewSecret(runnerToken)},
		config.NewSecret("licence-key"), slog.New(slog.DiscardHandler))
	if _, _, err := h.port.Start(ctx, cmapp.StartRequest{}); !errors.Is(err, cmapp.ErrRunnerUnavailable) {
		t.Errorf("before serving: %v", err)
	}
	h.beforeServing(ctx)
	if h.current() == nil {
		t.Fatal("no client after BeforeServing")
	}
	if err := h.close(ctx); err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	bad := newCodeRunner(codeModeSettings{on: true, urls: []string{"ftp://x"}, token: config.NewSecret(runnerToken)},
		config.NewSecret("licence-key"), slog.New(slog.NewJSONHandler(&logs, nil)))
	bad.beforeServing(ctx)
	if bad.current() != nil {
		t.Fatal("a client from a bad address")
	}
	if _, _, err := bad.port.Start(ctx, cmapp.StartRequest{}); !errors.Is(err, cmapp.ErrRunnerUnavailable) {
		t.Errorf("after a failure: %v", err)
	}
	if got := logs.String(); strings.Count(got, `"level":"WARN"`) != 1 ||
		!strings.Contains(got, `"msg":"code mode: the code runner client did not start; execute_code answers unavailable"`) ||
		strings.Contains(got, runnerToken) || strings.Contains(got, "licence-key") || strings.Contains(got, "ftp") {
		t.Errorf("records: %s", got)
	}
	if err := bad.close(ctx); err != nil {
		t.Fatal(err)
	}
}

// fakeRunner starts runs that stop at a call (or end at once when first is done).
type fakeRunner struct{ first cmapp.Step }

func (f fakeRunner) Start(context.Context, cmapp.StartRequest) (cmapp.Run, cmapp.Step, error) {
	return &fakeRun{}, f.first, nil
}

type fakeRun struct {
	next      cmapp.Step
	cancelled chan struct{}
}

func (r *fakeRun) Resume(context.Context, int64, cmapp.Reply) (cmapp.Step, error) { return r.next, nil }

func (r *fakeRun) Cancel(context.Context) {
	if r.cancelled != nil {
		<-r.cancelled
	}
}

// openRuns counts the runs the runner still holds: started at a call and neither ended by a final
// step nor cancelled. The closer waits for them (the shutdown's DELETEs), bounded by its context.
func TestCodeModeCloserWaitsForTheCancels(t *testing.T) {
	ctx := context.Background()
	runs := &openRuns{}
	r := trackRuns(fakeRunner{first: cmapp.Step{Type: cmapp.StepCall, Seq: 1}}, runs)

	// A run that ends with a final step is not held.
	run, _, err := r.Start(ctx, cmapp.StartRequest{})
	if err != nil {
		t.Fatal(err)
	}
	run.(*trackedRun).Run.(*fakeRun).next = cmapp.Step{Type: cmapp.StepDone}
	if _, err := run.Resume(ctx, 1, cmapp.Reply{}); err != nil {
		t.Fatal(err)
	}
	run.Cancel(ctx) // a cancel after the end counts nothing twice
	if err := runs.wait(ctx); err != nil {
		t.Fatalf("held after done: %v", err)
	}

	// A run cancelled during the shutdown: the wait ends when its cancel returned.
	run, _, _ = r.Start(ctx, cmapp.StartRequest{})
	release := make(chan struct{})
	run.(*trackedRun).Run.(*fakeRun).cancelled = release
	waited := make(chan error, 1)
	go func() { waited <- runs.wait(ctx) }()
	cancelled := make(chan struct{})
	go func() { run.Cancel(ctx); close(cancelled) }()
	select {
	case err := <-waited:
		t.Fatalf("the wait ended before the cancel: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-cancelled
	if err := <-waited; err != nil {
		t.Fatal(err)
	}

	// A run never cancelled: the wait ends with its context.
	if _, _, err := r.Start(ctx, cmapp.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if err := runs.wait(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("leaked run: %v", err)
	}

	// A run that ends at its start is not held at all.
	ended := trackRuns(fakeRunner{first: cmapp.Step{Type: cmapp.StepFailed}}, &openRuns{})
	if run, _, err := ended.Start(ctx, cmapp.StartRequest{}); err != nil || run == nil {
		t.Fatal(err)
	}
	if err := ended.(*trackingRunner).runs.wait(short); err != nil {
		t.Errorf("held after a final first step: %v", err)
	}
}
