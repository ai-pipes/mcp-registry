// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"log/slog"
	"sort"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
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
	err   error
	calls int
}

func (c *fakeCatalog) GetToolFor(context.Context, Principal, string) (catalog.ToolView, error) {
	return catalog.ToolView{}, errors.New("not used")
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
	t.Violations = nil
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

func (r *fakeRegistry) AddViolation(_ context.Context, server, tool string, at time.Time) error {
	t, ok := r.enabled[server+"."+tool]
	if ok {
		t.Violations = domain.AddViolation(t.Violations, at)
		r.enabled[server+"."+tool] = t
	}
	return nil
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
	}}
}

// codeOf is the code of a DomainError, "" for any other error or none.
func codeOf(err error) string {
	if de, ok := kernel.AsDomainError(err); ok {
		return de.Code
	}
	return ""
}
