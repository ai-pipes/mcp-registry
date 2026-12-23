// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

var (
	now    = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	admin  = identity.Principal{UserID: "u-admin", Name: "Admin", Role: identity.RoleAdmin}
	member = identity.Principal{UserID: "u-member", Name: "Member", Role: identity.RoleMember}
)

// fakeDigest is FNV-128a written twice: 64 hex characters, without crypto.
type fakeDigest struct{}

func fnvHex(b []byte) string {
	h := fnv.New128a()
	_, _ = h.Write(b)
	s := hex.EncodeToString(h.Sum(nil))
	return s + s
}

func (fakeDigest) DigestJSON(raw []byte) (string, error) {
	c, err := domain.Canonical(raw)
	if err != nil {
		return "", err
	}
	return fnvHex(c), nil
}

func (fakeDigest) DigestBytes(b []byte) string { return fnvHex(b) }

// fakeCatalog serves the tools of each server; err fails every read.
type fakeCatalog struct {
	tools map[string][]app.ToolView
	err   error
}

func (c *fakeCatalog) GetToolFor(_ context.Context, _ identity.Principal, ref string) (app.ToolView, error) {
	if c.err != nil {
		return app.ToolView{}, c.err
	}
	server, name, _ := strings.Cut(ref, ".")
	for _, v := range c.tools[server] {
		if v.Name == name {
			return v, nil
		}
	}
	return app.ToolView{}, kernel.NewDomainError("not_found", "tool not found")
}

func (c *fakeCatalog) ListServerTools(_ context.Context, _ identity.Principal, slug string) ([]app.ToolView, error) {
	if c.err != nil {
		return nil, c.err
	}
	tools, ok := c.tools[slug]
	if !ok {
		return nil, kernel.NewDomainError("not_found", "server not found")
	}
	return tools, nil
}

// fakeRegistry keeps contracts and enabled tools in memory.
type fakeRegistry struct {
	mu        sync.Mutex
	contracts map[string][]app.StoredContract
	enabled   map[string]app.EnabledTool
	// err fails Enabled.
	err error
}

func newRegistry() *fakeRegistry {
	return &fakeRegistry{contracts: map[string][]app.StoredContract{}, enabled: map[string]app.EnabledTool{}}
}

func (r *fakeRegistry) Contracts(_ context.Context, server string) ([]app.StoredContract, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.contracts[server], nil
}

func (r *fakeRegistry) Enabled(_ context.Context, server string) ([]app.EnabledTool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	out := []app.EnabledTool{}
	for _, t := range r.enabled {
		if server == "" || t.Server == server {
			out = append(out, t)
		}
	}
	return out, nil
}

func (r *fakeRegistry) ReplaceContracts(_ context.Context, server string, rows []app.StoredContract, _ kernel.Effects) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.contracts[server] = rows
	return nil
}

func (r *fakeRegistry) Enable(_ context.Context, t app.EnabledTool, _ kernel.Effects) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.enabled[t.Server+"."+t.Tool] = t
	return nil
}

func (r *fakeRegistry) Disable(_ context.Context, server, tool string, _ kernel.Effects) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.enabled[server+"."+tool]; !ok {
		return false, nil
	}
	delete(r.enabled, server+"."+tool)
	return true, nil
}

func (r *fakeRegistry) AddViolation(context.Context, string, string, domain.Violation) error {
	return nil
}

// fakeRunLog keeps slots and run rows in memory.
type fakeRunLog struct {
	mu     sync.Mutex
	slots  int
	rows   []app.RunRecord
	listed []app.ListRunsQuery
	page   []app.RunRecord
}

func (l *fakeRunLog) AcquireSlot(context.Context, string, *int, time.Duration) (string, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.slots++
	return "11111111-1111-4111-8111-111111111111", true, nil
}

func (l *fakeRunLog) ReleaseSlot(context.Context, string) error { return nil }

func (l *fakeRunLog) Record(_ context.Context, r app.RunRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = append(l.rows, r)
	return nil
}

func (l *fakeRunLog) List(_ context.Context, q app.ListRunsQuery) ([]app.RunRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listed = append(l.listed, q)
	return l.page, nil
}

func (l *fakeRunLog) Prune(context.Context, time.Time, time.Duration) (int64, error) { return 0, nil }

// fakeSettings keeps the stored limits in memory (nil: no row) and the audit of each save.
type fakeSettings struct {
	mu      sync.Mutex
	stored  *domain.Limits
	audit   []kernel.AuditEntry
	errLoad error
}

func (s *fakeSettings) Load(context.Context) (domain.Limits, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.errLoad != nil {
		return domain.Limits{}, false, s.errLoad
	}
	if s.stored == nil {
		return domain.Limits{}, false, nil
	}
	return *s.stored, true, nil
}

// saved is how many saves were made.
func (s *fakeSettings) saved() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.audit)
}

func (s *fakeSettings) Save(_ context.Context, l domain.Limits, _ string, audit func(domain.Limits) kernel.Effects) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := domain.DefaultLimits()
	if s.stored != nil {
		old = *s.stored
	}
	fx := audit(old)
	s.stored = &l
	s.audit = append(s.audit, fx.Audit...)
	return nil
}

func (l *fakeRunLog) RefreshSlot(context.Context, string) error { return nil }

func (l *fakeRunLog) recorded() []app.RunRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]app.RunRecord{}, l.rows...)
}

// fakeRunner answers Start with step; with block, it waits for the run's context to end instead
// and fails.
type fakeRunner struct {
	mu      sync.Mutex
	step    app.Step
	block   bool
	started int
}

func (r *fakeRunner) Start(ctx context.Context, _ app.StartRequest) (app.Run, app.Step, error) {
	r.mu.Lock()
	r.started++
	block := r.block
	r.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, app.Step{}, app.ErrRunnerUnavailable
	}
	return fakeRun{}, r.step, nil
}

func (r *fakeRunner) starts() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started
}

type fakeRun struct{}

func (fakeRun) Resume(context.Context, int64, app.Reply) (app.Step, error) {
	return app.Step{Type: app.StepDone, Result: json.RawMessage(`null`)}, nil
}

func (fakeRun) Cancel(context.Context) {}

// logSink keeps what is logged.
type logSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *logSink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// The tools of the server "git".
const (
	reposInput  = `{"type":"object","properties":{"owner":{"type":"string"},"page":{"type":"integer"}},"required":["owner"]}`
	reposOutput = `{"type":"object","properties":{"items":{"type":"array","items":{"type":"string"}}},"required":["items"]}`
	plainInput  = `{"type":"object","properties":{}}`
)

func boolPtr(b bool) *bool { return &b }

func gitTools() []app.ToolView {
	repo := app.ToolView{Server: "git", Name: "get_repo", Ref: "git.get_repo", InputSchema: json.RawMessage(plainInput)}
	// One content check finding (the catalog's types are not imported here).
	repo.Checks.Findings = slices.Grow(repo.Checks.Findings, 1)[:1]
	repo.Checks.Findings[0].Rule, repo.Checks.Findings[0].Severity = "hidden-text", "warning"
	repo.Checks.Findings[0].Field, repo.Checks.Findings[0].Description = "description", "hidden text"
	repo.Checks.Warnings = 1
	list := app.ToolView{
		Server: "git", Name: "list_repos", Ref: "git.list_repos", InputSchema: json.RawMessage(reposInput),
		OutputSchema: json.RawMessage(reposOutput),
	}
	list.Annotations.ReadOnlyHint = boolPtr(true)
	return []app.ToolView{repo, list}
}

// fixture is app.Deps over the fakes.
type fixture struct {
	cat      *fakeCatalog
	reg      *fakeRegistry
	runs     *fakeRunLog
	runner   *fakeRunner
	settings *fakeSettings
	logs     *logSink
	lic      bool
	d        app.Deps
}

// withLimits stores l as the settings, through a fresh cache.
func (f *fixture) withLimits(l domain.Limits) {
	f.settings.stored = &l
	f.d.Settings = app.NewSettings(f.settings, f.d.Clock, f.d.Logger)
}

func newFixture() *fixture {
	f := &fixture{
		cat:      &fakeCatalog{tools: map[string][]app.ToolView{"git": gitTools()}},
		reg:      newRegistry(),
		runs:     &fakeRunLog{},
		runner:   &fakeRunner{step: app.Step{Type: app.StepDone, Result: json.RawMessage(`{"n": 1}`)}},
		settings: &fakeSettings{},
		logs:     &logSink{},
		lic:      true,
	}
	f.d = app.Deps{
		Catalog: f.cat, Registry: f.reg, Runs: f.runs, Runner: f.runner,
		Digest: fakeDigest{}, Clock: kernel.FixedClock{T: now},
		Logger:   slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Licensed: func() bool { return f.lic },
	}
	f.d.Settings = app.NewSettings(f.settings, f.d.Clock, f.d.Logger)
	return f
}
