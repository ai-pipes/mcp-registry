// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

var (
	errStore = errors.New("store failed")
	now      = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	admin    = Principal{UserID: "u-admin", Name: "Admin", Role: identity.RoleAdmin}
	member   = Principal{UserID: "u-member", Name: "Member", Role: identity.RoleMember}
)

// fakeDigest hashes the canonical JSON with FNV-128a, written twice: 64 lower-case hex characters,
// as a SHA-256 would be, without crypto in the app layer.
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

// digestOf is fakeDigest.DigestJSON of a JSON document the test wrote.
func digestOf(t *testing.T, raw string) string {
	t.Helper()
	d, err := fakeDigest{}.DigestJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// fakeCatalog serves the tools of each server; an unknown server is not_found as the catalog says it.
type fakeCatalog struct {
	tools map[string][]catalog.ToolView
	// hidden are the refs the person may not see: GetToolFor answers not_found for them.
	hidden map[string]bool
	err    error
	calls  int
}

func (c *fakeCatalog) GetToolFor(_ context.Context, _ Principal, ref string) (catalog.ToolView, error) {
	if c.err != nil {
		return catalog.ToolView{}, c.err
	}
	server, name, ok := strings.Cut(ref, ".")
	if !ok || server == "" || name == "" {
		return catalog.ToolView{}, kernel.NewDomainError("invalid_tool_ref", "bad ref")
	}
	for _, v := range c.tools[server] {
		if v.Name == name && !c.hidden[ref] {
			return v, nil
		}
	}
	return catalog.ToolView{}, kernel.NewDomainError("not_found", `tool "`+ref+`" not found`)
}

func (c *fakeCatalog) ListServerTools(_ context.Context, _ Principal, slug string) ([]catalog.ToolView, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	tools, ok := c.tools[slug]
	if !ok {
		return nil, kernel.NewDomainError("not_found", `server "`+slug+`" not found`)
	}
	return tools, nil
}

// fakeRegistry keeps contracts and enabled tools in memory and records every write's audit.
type fakeRegistry struct {
	contracts map[string][]StoredContract // by server
	enabled   map[string]EnabledTool      // by "<server>.<tool>"
	audit     []kernel.AuditEntry
	writes    int
	// enabledReads counts the reads of Enabled (the first step of a run's table build).
	enabledReads int
	// errContracts, errEnabled and errWrite fail the reads and every write.
	errContracts, errEnabled, errWrite error
}

func newRegistry() *fakeRegistry {
	return &fakeRegistry{contracts: map[string][]StoredContract{}, enabled: map[string]EnabledTool{}}
}

func (r *fakeRegistry) Contracts(_ context.Context, server string) ([]StoredContract, error) {
	if r.errContracts != nil {
		return nil, r.errContracts
	}
	return r.contracts[server], nil
}

func (r *fakeRegistry) Enabled(_ context.Context, server string) ([]EnabledTool, error) {
	r.enabledReads++
	if r.errEnabled != nil {
		return nil, r.errEnabled
	}
	out := []EnabledTool{}
	for _, t := range r.enabled {
		if server == "" || t.Server == server {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Server != out[j].Server {
			return out[i].Server < out[j].Server
		}
		return out[i].Tool < out[j].Tool
	})
	return out, nil
}

func (r *fakeRegistry) ReplaceContracts(_ context.Context, server string, rows []StoredContract, fx kernel.Effects) error {
	if r.errWrite != nil {
		return r.errWrite
	}
	r.writes++
	r.contracts[server] = rows
	r.audit = append(r.audit, fx.Audit...)
	return nil
}

func (r *fakeRegistry) Enable(_ context.Context, t EnabledTool, fx kernel.Effects) error {
	if r.errWrite != nil {
		return r.errWrite
	}
	r.writes++
	t.Violations, t.ViolatedAt = nil, nil
	r.enabled[t.Server+"."+t.Tool] = t
	r.audit = append(r.audit, fx.Audit...)
	return nil
}

func (r *fakeRegistry) Disable(_ context.Context, server, tool string, fx kernel.Effects) (bool, error) {
	if r.errWrite != nil {
		return false, r.errWrite
	}
	if _, ok := r.enabled[server+"."+tool]; !ok {
		return false, nil
	}
	r.writes++
	delete(r.enabled, server+"."+tool)
	r.audit = append(r.audit, fx.Audit...)
	return true, nil
}

func (r *fakeRegistry) AddViolation(_ context.Context, server, tool string, v domain.Violation) error {
	t, ok := r.enabled[server+"."+tool]
	if ok {
		var violated bool
		t.Violations, violated = domain.AddViolation(t.Violations, t.ViolatedAt != nil, v)
		if violated && t.ViolatedAt == nil {
			at := v.At
			t.ViolatedAt = &at
		}
		r.enabled[server+"."+tool] = t
	}
	return nil
}

// violateAll makes a tool violated as two people meeting its contract violations would.
func (r *fakeRegistry) violateAll(server, tool string) {
	for i := range domain.ViolationsToBlock {
		_ = r.AddViolation(context.Background(), server, tool, domain.Violation{At: now, Person: fmt.Sprintf("u-%d", i)})
	}
}

// The tools of the server "git".
const (
	reposInput  = `{"type":"object","properties":{"owner":{"type":"string"},"page":{"type":"integer"},"per_page":{"type":"integer"},"sort":{"type":"string"}},"required":["owner"]}`
	reposOutput = `{"type":"object","properties":{"items":{"type":"array","items":{"type":"string"}}},"required":["items"]}`
	repoInput   = `{"type":"object","properties":{"name":{"type":"string"},"method":{"type":"string","enum":["get","files"]}}}`
	badOutput   = `{"type":"object","allOf":[{"type":"object"}]}`
	plainInput  = `{"type":"object","properties":{}}`
)

func boolPtr(b bool) *bool { return &b }

func gitTools() []catalog.ToolView {
	return []catalog.ToolView{
		{
			Server: "git", Name: "get_repo", Ref: "git.get_repo", InputSchema: json.RawMessage(repoInput),
			Checks: catalog.ToolChecks{Findings: []catalog.ToolFinding{{}}, Warnings: 1},
		},
		{
			Server: "git", Name: "list_repos", Ref: "git.list_repos", InputSchema: json.RawMessage(reposInput),
			OutputSchema: json.RawMessage(reposOutput),
			Annotations:  catalog.ToolAnnotations{ReadOnlyHint: boolPtr(true)},
		},
		{
			Server: "git", Name: "odd_output", Ref: "git.odd_output", InputSchema: json.RawMessage(plainInput),
			OutputSchema: json.RawMessage(badOutput),
			Annotations:  catalog.ToolAnnotations{ReadOnlyHint: boolPtr(false)},
		},
	}
}

type fixture struct {
	cat *fakeCatalog
	reg *fakeRegistry
	d   Deps
}

func newFixture() *fixture {
	cat := &fakeCatalog{tools: map[string][]catalog.ToolView{"git": gitTools()}}
	reg := newRegistry()
	return &fixture{cat: cat, reg: reg, d: Deps{
		Catalog:  cat,
		Registry: reg,
		Digest:   fakeDigest{},
		Clock:    kernel.FixedClock{T: now},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Licensed: func() bool { return true },
		Settings: NewSettings(&fakeSettingsStore{}, kernel.FixedClock{T: now}, slog.New(slog.NewTextHandler(io.Discard, nil))),
	}}
}

// codeOf is the code of a DomainError, "" for any other error or none.
func codeOf(err error) string {
	if de, ok := kernel.AsDomainError(err); ok {
		return de.Code
	}
	return ""
}

// fakeGateway answers every CallTool with answer, recording the calls. While hold is set, a call
// waits for it to close before answering (and closes released when it has answered).
type fakeGateway struct {
	mu     sync.Mutex
	calls  []gateway.CallToolCommand
	answer func(c gateway.CallToolCommand, n int) (gateway.CallToolAnswer, error)
	hold   chan struct{}
	// started is signalled when a held call has begun; released when it has answered.
	started, released chan struct{}
}

func (g *fakeGateway) CallTool(_ context.Context, c gateway.CallToolCommand) (gateway.CallToolAnswer, error) {
	g.mu.Lock()
	g.calls = append(g.calls, c)
	n := len(g.calls)
	hold, answer := g.hold, g.answer
	g.mu.Unlock()
	if hold != nil {
		g.started <- struct{}{}
		<-hold
		defer close(g.released)
	}
	if answer == nil {
		return structured(`{}`), nil
	}
	return answer(c, n)
}

func (g *fakeGateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.calls)
}

func (g *fakeGateway) call(i int) gateway.CallToolCommand {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls[i]
}

// structured is an answer with the structured content s.
func structured(s string) gateway.CallToolAnswer {
	return gateway.CallToolAnswer{Result: gateway.ToolResult{Content: json.RawMessage(`[]`), StructuredContent: json.RawMessage(s)}}
}

// textAnswer is an answer of one text block.
func textAnswer(text string, isError bool) gateway.CallToolAnswer {
	block, _ := json.Marshal(map[string]string{"type": "text", "text": text})
	r := gateway.ToolResult{Content: json.RawMessage("[" + string(block) + "]")}
	if isError {
		r.IsError = &isError
	}
	return gateway.CallToolAnswer{Result: r}
}

// Markers fakeAnswers reacts to in a value.
const (
	markViolation = `"violate"`
	markBroken    = `"explode"`
)

// fakeAnswers decodes as design 7.2 says, without a schema validator: a value holding markViolation
// does not match its contract, one holding markBroken cannot be checked, one over
// maxBytes is too large.
type fakeAnswers struct{}

func (fakeAnswers) Decode(decode string, _ []byte, content, structured json.RawMessage, maxBytes int) (json.RawMessage, error) {
	if len(content)+len(structured) > maxBytes {
		return nil, ErrAnswerTooLarge
	}
	value := structured
	if decode == domain.DecodeJSONText {
		var blocks []struct{ Text string }
		if err := json.Unmarshal(content, &blocks); err != nil || len(blocks) != 1 {
			return nil, &AnswerViolation{Expected: "one text block"}
		}
		value = json.RawMessage(blocks[0].Text)
	}
	switch {
	case strings.Contains(string(value), markViolation):
		return nil, &AnswerViolation{Pointer: "/items/0", Expected: "string"}
	case strings.Contains(string(value), markBroken):
		return nil, errors.New("codemode: the schema cannot be compiled")
	}
	return value, nil
}

// fakeRunner starts one fakeRun, whose steps are steps: Start answers the first, each Resume the
// next.
type fakeRunner struct {
	steps     []Step
	startErr  error
	resumeErr error
	started   []StartRequest
	run       *fakeRun
}

func (r *fakeRunner) Start(_ context.Context, req StartRequest) (Run, Step, error) {
	r.started = append(r.started, req)
	if r.startErr != nil {
		return nil, Step{}, fmt.Errorf("%w: no free worker", ErrRunnerUnavailable)
	}
	r.run = &fakeRun{steps: r.steps[1:], resumeErr: r.resumeErr, cancelled: make(chan struct{})}
	return r.run, r.steps[0], nil
}

type fakeRun struct {
	mu        sync.Mutex
	steps     []Step
	replies   []Reply
	seqs      []int64
	resumeErr error
	cancels   int
	cancelled chan struct{}
}

func (r *fakeRun) Resume(_ context.Context, seq int64, reply Reply) (Step, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.replies = append(r.replies, reply)
	r.seqs = append(r.seqs, seq)
	if r.resumeErr != nil {
		return Step{}, r.resumeErr
	}
	if len(r.steps) == 0 {
		return Step{Type: StepDone, Result: json.RawMessage(`null`)}, nil
	}
	s := r.steps[0]
	r.steps = r.steps[1:]
	return s, nil
}

func (r *fakeRun) Cancel(context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancels++
	if r.cancels == 1 {
		close(r.cancelled)
	}
}

// waitCancelled waits for the run's Cancel, which runs in the background.
func (r *fakeRun) waitCancelled(t *testing.T) {
	t.Helper()
	select {
	case <-r.cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("the run was not cancelled")
	}
}

func (r *fakeRun) wasCancelled() bool {
	select {
	case <-r.cancelled:
		return true
	case <-time.After(50 * time.Millisecond):
		return false
	}
}

// fakeRunLog keeps slots and run rows in memory.
type fakeRunLog struct {
	mu       sync.Mutex
	slots    map[string]bool
	next     int
	released []string
	// refreshed are the slots refreshed, in order; errRefresh fails RefreshSlot.
	refreshed  []string
	errRefresh error
	rows       []RunRecord
	errSlot    error
	errWrite   error
	listed     []ListRunsQuery
	pruned     []time.Time
	// acquired are the cap and window of each AcquireSlot; prunedWindow the window of each Prune.
	acquired     []acquire
	prunedWindow []time.Duration
}

type acquire struct {
	limit  *int
	window time.Duration
}

func newRunLog() *fakeRunLog {
	return &fakeRunLog{slots: map[string]bool{}}
}

// AcquireSlot counts every slot as the person's: limit nil (off) never refuses.
func (l *fakeRunLog) AcquireSlot(_ context.Context, _ string, limit *int, window time.Duration) (string, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.acquired = append(l.acquired, acquire{limit, window})
	if l.errSlot != nil {
		return "", false, l.errSlot
	}
	if limit != nil && len(l.slots) >= *limit {
		return "", false, nil
	}
	l.next++
	id := fmt.Sprintf("run-%d", l.next)
	l.slots[id] = true
	return id, true, nil
}

func (l *fakeRunLog) RefreshSlot(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refreshed = append(l.refreshed, id)
	return l.errRefresh
}

func (l *fakeRunLog) ReleaseSlot(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.slots, id)
	l.released = append(l.released, id)
	return nil
}

func (l *fakeRunLog) Record(_ context.Context, r RunRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.errWrite != nil {
		return l.errWrite
	}
	l.rows = append(l.rows, r)
	return nil
}

func (l *fakeRunLog) List(_ context.Context, q ListRunsQuery) ([]RunRecord, error) {
	l.listed = append(l.listed, q)
	return l.rows, l.errWrite
}

func (l *fakeRunLog) Prune(_ context.Context, before time.Time, window time.Duration) (int64, error) {
	l.pruned = append(l.pruned, before)
	l.prunedWindow = append(l.prunedWindow, window)
	return 7, l.errWrite
}

func (l *fakeRunLog) inUse() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.slots)
}

func (l *fakeRunLog) only(t *testing.T) RunRecord {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.rows) != 1 {
		t.Fatalf("got %d run rows, want 1", len(l.rows))
	}
	return l.rows[0]
}

// logSink keeps what the use cases log.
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
