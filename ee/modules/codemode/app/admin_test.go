// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// deepInput is an input schema nested past what ParseSchema reads.
var deepInput = `{"type":"object","properties":{"a":` + strings.Repeat(`{"type":"array","items":`, 101) + `{}` + strings.Repeat(`}`, 101) + `}}`

const pageOfRepos = `{"kind":"page","pageParam":"page","sizeParam":"per_page","maxSize":50,"items":"/items"}`

// pack is a contract file of the server "git" with the given tool contracts (sorted by tool).
func pack(tools ...string) string {
	return `{"contractVersion":1,"name":"git-mcp","version":"1.2.3","tools":[` + strings.Join(tools, ",") + `]}`
}

// getRepoContract is a pinned contract of get_repo, written for its installed input schema, with
// one variant chosen by when.
func getRepoContract(t *testing.T, when string) string {
	return `{"tool":"get_repo","inputSchemaSha256":"` + digestOf(t, repoInput) + `","decode":"json-text",` +
		`"variants":[{"when":` + when + `,"output":{"type":"object","properties":{"name":{"type":"string"}}}}]}`
}

// listReposContract is a pinned contract of list_repos with page paging.
func listReposContract(t *testing.T) string {
	return `{"tool":"list_repos","inputSchemaSha256":"` + digestOf(t, reposInput) + `","decode":"structured",` +
		`"variants":[{"when":{},"output":` + reposOutput + `,"paging":` + pageOfRepos + `}]}`
}

// staleToolContract is written for another input schema than the installed one.
func staleToolContract() string {
	return `{"tool":"stale_tool","inputSchemaSha256":"` + strings.Repeat("0", 64) + `","decode":"json-text",` +
		`"variants":[{"when":{},"output":{"type":"string"}}]}`
}

func importPack(t *testing.T, f *fixture, file string) []ImportedTool {
	t.Helper()
	got, err := ImportContracts(context.Background(), f.d, admin, "git", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func enable(t *testing.T, f *fixture, c EnableCommand) ToolStatus {
	t.Helper()
	got, err := EnableTool(context.Background(), f.d, admin, c)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestEveryAdminUseCaseRefusesAMember(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	calls := map[string]func() error{
		"ListTools": func() error { _, err := ListTools(ctx, f.d, member, "git"); return err },
		"ImportContracts": func() error {
			_, err := ImportContracts(ctx, f.d, member, "git", []byte(pack(getRepoContract(t, `{}`))))
			return err
		},
		"EnableTool": func() error {
			_, err := EnableTool(ctx, f.d, member, EnableCommand{Server: "git", Tool: "list_repos"})
			return err
		},
		"DisableTool": func() error { return DisableTool(ctx, f.d, member, "git", "list_repos") },
		"Stubs":       func() error { _, err := Stubs(ctx, f.d, member, "git"); return err },
	}
	for name, call := range calls {
		if err := call(); codeOf(err) != CodeForbidden {
			t.Errorf("%s: err = %v, want forbidden", name, err)
		}
	}
	if f.cat.calls != 0 || f.reg.writes != 0 {
		t.Errorf("catalog calls %d, writes %d: a refused member reaches nothing", f.cat.calls, f.reg.writes)
	}
}

func TestImportContractsRefusesABadFileWithEveryIssueAndWritesNothing(t *testing.T) {
	f := newFixture()
	file := `{"contractVersion":2,"name":"","version":"1","tools":[]}`
	_, err := ImportContracts(context.Background(), f.d, admin, "git", []byte(file))
	var ci *ContractIssues
	if !errors.As(err, &ci) {
		t.Fatalf("err = %v, want ContractIssues", err)
	}
	want := []domain.Issue{
		{Pointer: "/contractVersion", Reason: "contractVersion must be 1"},
		{Pointer: "/name", Reason: "must not be empty"},
		{Pointer: "/tools", Reason: "at least one tool is required"},
	}
	if !reflect.DeepEqual(ci.Issues, want) {
		t.Errorf("issues = %+v, want %+v", ci.Issues, want)
	}
	if !strings.Contains(err.Error(), "3 issues") {
		t.Errorf("message = %q", err.Error())
	}
	if f.reg.writes != 0 || len(f.reg.audit) != 0 {
		t.Errorf("writes %d, audit %d: a refused file writes nothing", f.reg.writes, len(f.reg.audit))
	}
}

func TestImportContractsReportsReadyStaleAndNotFound(t *testing.T) {
	f := newFixture()
	wrongHash := `{"tool":"list_repos","inputSchemaSha256":"` + strings.Repeat("1", 64) + `","decode":"structured",` +
		`"variants":[{"when":{},"output":` + reposOutput + `}]}`
	ghost := `{"tool":"ghost","inputSchemaSha256":"` + strings.Repeat("2", 64) + `","decode":"json-text","variants":[{"when":{},"output":{"type":"string"}}]}`
	// Spacing and member order of the file are not what is stored: the canonical JSON is.
	repo := strings.Replace(getRepoContract(t, `{}`), `{"tool":"get_repo",`, `{ "tool" : "get_repo" , `, 1)
	got := importPack(t, f, pack(repo, ghost, wrongHash))

	want := []ImportedTool{{"get_repo", ImportReady}, {"ghost", ImportNotFound}, {"list_repos", ImportStale}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	rows := f.reg.contracts["git"]
	if len(rows) != 3 {
		t.Fatalf("stored %d rows, want 3 (a tool the server lacks is stored too)", len(rows))
	}
	canonical, _ := domain.Canonical([]byte(repo))
	wantRow := StoredContract{
		Server: "git", Tool: "get_repo", Contract: canonical, SHA256: digestOf(t, repo),
		PackName: "git-mcp", PackVersion: "1.2.3", ImportedBy: admin.UserID, ImportedAt: now,
	}
	if !reflect.DeepEqual(rows[0], wantRow) {
		t.Errorf("row = %+v\nwant %+v", rows[0], wantRow)
	}

	if len(f.reg.audit) != 1 {
		t.Fatalf("audit = %+v, want one record", f.reg.audit)
	}
	a := f.reg.audit[0]
	wantMeta := map[string]any{"server": "git", "pack": "git-mcp", "version": "1.2.3", "tools": 3, "stale": 1, "notFound": 1}
	if a.Action != "codemode.contract_import" || *a.ActorID != admin.UserID || *a.Target != "git" || !reflect.DeepEqual(a.Meta, wantMeta) {
		t.Errorf("audit = %+v (meta %v)", a, a.Meta)
	}
}

func TestImportContractsMarksAContractThatDoesNotFitTheInputSchemaStale(t *testing.T) {
	f := newFixture()
	got := importPack(t, f, pack(getRepoContract(t, `{"method":"nope"}`)))
	if got[0].Result != ImportStale {
		t.Fatalf("got %+v, want stale: the when value is not allowed by the input schema", got)
	}
	// The hash matches, but the contract cannot be called with this input schema: the list says
	// stale too, with the issues, and the tool cannot be enabled.
	s := byTool(t, mustList(t, f))["get_repo"]
	if s.Status != domain.StatusStale || !strings.Contains(s.Reason, "/variants/0/when/method") {
		t.Errorf("status = %s %q, want stale with the issue", s.Status, s.Reason)
	}
	_, err := EnableTool(context.Background(), f.d, admin, EnableCommand{
		Server: "git", Tool: "get_repo", ContractSHA256: digestOf(t, getRepoContract(t, `{"method":"nope"}`)),
		InputSchemaSHA256: digestOf(t, repoInput), ConfirmReadsOnly: true,
	})
	if codeOf(err) != CodeInvalidState || f.reg.writes != 1 {
		t.Errorf("enable: err = %v, writes %d: a contract that does not fit cannot be enabled", err, f.reg.writes)
	}
}

func TestImportOnANeighbouringServerVersionIsStale(t *testing.T) {
	f := newFixture()
	importPack(t, f, pack(getRepoContract(t, `{}`)))
	f.cat.tools["git"][0].InputSchema = json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"owner":{"type":"string"}}}`)
	got := importPack(t, f, pack(getRepoContract(t, `{}`)))
	if got[0].Result != ImportStale {
		t.Fatalf("got %+v, want stale", got)
	}
	if s := byTool(t, mustList(t, f))["get_repo"]; s.Status != domain.StatusStale || s.Source != domain.SourcePinned {
		t.Errorf("status = %+v, want pinned and stale", s)
	}
}

func TestImportingAnotherContractOfAnEnabledToolMakesItReady(t *testing.T) {
	f := newFixture()
	importPack(t, f, pack(getRepoContract(t, `{}`)))
	enable(t, f, EnableCommand{
		Server: "git", Tool: "get_repo", ContractSHA256: digestOf(t, getRepoContract(t, `{}`)),
		InputSchemaSHA256: digestOf(t, repoInput), ConfirmReadsOnly: true,
	})
	if s := byTool(t, mustList(t, f))["get_repo"]; s.Status != domain.StatusEnabled {
		t.Fatalf("status = %s, want enabled", s.Status)
	}
	other := strings.Replace(getRepoContract(t, `{}`), `"name":{"type":"string"}`, `"name":{"type":"string"},"id":{"type":"integer"}`, 1)
	importPack(t, f, pack(other))
	if s := byTool(t, mustList(t, f))["get_repo"]; s.Status != domain.StatusReady {
		t.Fatalf("status = %s, want ready: another contract has to be enabled again", s.Status)
	}
}

func TestImportContractsFailsWhenAPortFails(t *testing.T) {
	for name, set := range map[string]func(f *fixture){
		"catalog": func(f *fixture) { f.cat.err = errStore },
		"write":   func(f *fixture) { f.reg.errWrite = errStore },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			set(f)
			_, err := ImportContracts(context.Background(), f.d, admin, "git", []byte(pack(getRepoContract(t, `{}`))))
			if !errors.Is(err, errStore) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestImportContractsPassesTheCatalogsNotFound(t *testing.T) {
	f := newFixture()
	_, err := ImportContracts(context.Background(), f.d, admin, "nope", []byte(pack(getRepoContract(t, `{}`))))
	if codeOf(err) != "not_found" || f.reg.writes != 0 {
		t.Fatalf("err = %v, writes %d", err, f.reg.writes)
	}
}

func TestImportContractsRefusesAnInstalledInputSchemaThatIsNotJSON(t *testing.T) {
	f := newFixture()
	f.cat.tools["git"][0].InputSchema = json.RawMessage(`{`)
	if _, err := ImportContracts(context.Background(), f.d, admin, "git", []byte(pack(getRepoContract(t, `{}`)))); err == nil {
		t.Fatal("want an error")
	}
}

// reposCommand enables the upstream list_repos with the hashes the admin saw.
func reposCommand(t *testing.T, paging string) EnableCommand {
	c := EnableCommand{
		Server: "git", Tool: "list_repos",
		ContractSHA256: digestOf(t, reposOutput), InputSchemaSHA256: digestOf(t, reposInput),
	}
	if paging != "" {
		c.Paging = json.RawMessage(paging)
	}
	return c
}

func TestEnableToolRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *fixture)
		cmd   func(t *testing.T) EnableCommand
		code  string
		says  string
	}{
		{"an unknown tool", nil, func(_ *testing.T) EnableCommand {
			return EnableCommand{Server: "git", Tool: "ghost"}
		}, CodeNotFound, `"ghost"`},
		{"an unknown server", nil, func(_ *testing.T) EnableCommand {
			return EnableCommand{Server: "nope", Tool: "x"}
		}, "not_found", "nope"},
		{"a tool without a contract", nil, func(_ *testing.T) EnableCommand {
			return EnableCommand{Server: "git", Tool: "get_repo", ConfirmReadsOnly: true}
		}, CodeInvalidState, "no contract"},
		{"a tool whose output schema cannot be used", nil, func(_ *testing.T) EnableCommand {
			return EnableCommand{Server: "git", Tool: "odd_output", ConfirmReadsOnly: true}
		}, CodeInvalidState, "allOf"},
		{"a changed contract", nil, func(t *testing.T) EnableCommand {
			c := reposCommand(t, `"none"`)
			c.ContractSHA256 = strings.Repeat("a", 64)
			return c
		}, CodeVersionConflict, "changed"},
		{"a changed input schema", nil, func(t *testing.T) EnableCommand {
			c := reposCommand(t, `"none"`)
			c.InputSchemaSHA256 = strings.Repeat("a", 64)
			return c
		}, CodeVersionConflict, "changed"},
		{"an unconfirmed tool without readOnlyHint", func(t *testing.T, f *fixture) {
			importPack(t, f, pack(getRepoContract(t, `{}`)))
		}, func(_ *testing.T) EnableCommand {
			return EnableCommand{Server: "git", Tool: "get_repo", ContractSHA256: digestOf(t, getRepoContract(t, `{}`)), InputSchemaSHA256: digestOf(t, repoInput)}
		}, CodeInvalidConfirmation, "only reads"},
		{"an unconfirmed tool whose readOnlyHint is false", func(_ *testing.T, f *fixture) {
			f.cat.tools["git"][1].Annotations.ReadOnlyHint = boolPtr(false)
		}, func(t *testing.T) EnableCommand { return reposCommand(t, `"none"`) }, CodeInvalidConfirmation, "only reads"},
		{"an upstream contract without paging", nil, func(t *testing.T) EnableCommand {
			return reposCommand(t, "")
		}, CodeInvalidPaging, "needs its paging"},
		{"an upstream contract with null paging", nil, func(t *testing.T) EnableCommand {
			return reposCommand(t, `null`)
		}, CodeInvalidPaging, `"none"`},
		{"a malformed paging", nil, func(t *testing.T) EnableCommand {
			return reposCommand(t, `{"kind":"page","pageParam":"page","sizeParam":"per_page","maxSize":0,"items":"/items"}`)
		}, CodeInvalidPaging, "/maxSize: maxSize must be at least 1"},
		{"a paging pointer outside the output", nil, func(t *testing.T) EnableCommand {
			return reposCommand(t, `{"kind":"page","pageParam":"page","sizeParam":"per_page","maxSize":5,"items":"/nope"}`)
		}, CodeInvalidPaging, "/items"},
		{"a paging argument the input schema lacks", nil, func(t *testing.T) EnableCommand {
			return reposCommand(t, `{"kind":"page","pageParam":"pg","sizeParam":"per_page","maxSize":5,"items":"/items"}`)
		}, CodeInvalidPaging, `no argument "pg"`},
		{"a paging argument that is not a number", nil, func(t *testing.T) EnableCommand {
			return reposCommand(t, `{"kind":"page","pageParam":"sort","sizeParam":"per_page","maxSize":5,"items":"/items"}`)
		}, CodeInvalidPaging, `"sort" is not a number`},
		{"a paging with an input schema that cannot be read", func(_ *testing.T, f *fixture) {
			f.cat.tools["git"][1].InputSchema = json.RawMessage(deepInput)
		}, func(t *testing.T) EnableCommand {
			c := reposCommand(t, pageOfRepos)
			c.InputSchemaSHA256 = digestOf(t, deepInput)
			return c
		}, CodeInvalidPaging, "the tool's input schema"},
		{"paging for a pinned contract", func(t *testing.T, f *fixture) {
			importPack(t, f, pack(listReposContract(t)))
		}, func(t *testing.T) EnableCommand {
			c := reposCommand(t, `"none"`)
			c.ContractSHA256 = digestOf(t, listReposContract(t))
			return c
		}, CodeInvalidPaging, "omit paging"},
		{"null paging for a pinned contract", func(t *testing.T, f *fixture) {
			importPack(t, f, pack(listReposContract(t)))
		}, func(t *testing.T) EnableCommand {
			c := reposCommand(t, `null`)
			c.ContractSHA256 = digestOf(t, listReposContract(t))
			return c
		}, CodeInvalidPaging, "omit paging"},
		{"a function another enabled tool defines", func(_ *testing.T, f *fixture) {
			f.reg.enabled["git-list.repos"] = EnabledTool{Server: "git-list", Tool: "repos"}
		}, func(t *testing.T) EnableCommand { return reposCommand(t, `"none"`) }, CodeExists, "git-list.repos"},
		{"an _all another enabled tool defines", func(_ *testing.T, f *fixture) {
			f.reg.enabled["git.list_repos_all"] = EnabledTool{Server: "git", Tool: "list_repos_all"}
		}, func(t *testing.T) EnableCommand { return reposCommand(t, `"none"`) }, CodeExists, "git_list_repos_all"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			if tc.setup != nil {
				tc.setup(t, f)
			}
			writes := f.reg.writes
			_, err := EnableTool(context.Background(), f.d, admin, tc.cmd(t))
			if codeOf(err) != tc.code {
				t.Fatalf("err = %v (code %q), want %s", err, codeOf(err), tc.code)
			}
			if !strings.Contains(err.Error(), tc.says) {
				t.Errorf("message %q does not say %q", err.Error(), tc.says)
			}
			if f.reg.writes != writes {
				t.Errorf("a refused enable wrote")
			}
		})
	}
}

func TestEnableToolNamesBothToolsOfACollision(t *testing.T) {
	f := newFixture()
	f.reg.enabled["git-list.repos"] = EnabledTool{Server: "git-list", Tool: "repos"}
	_, err := EnableTool(context.Background(), f.d, admin, reposCommand(t, `"none"`))
	for _, name := range []string{"git.list_repos", "git-list.repos", "git_list_repos"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("err = %v, want it to name %s", err, name)
		}
	}
}

func TestEnableToolEnablesAnUpstreamTool(t *testing.T) {
	for _, tc := range []struct{ name, paging, stored string }{
		{"not paged", `"none"`, `"none"`},
		{"paged", " " + pageOfRepos, `{"items":"/items","kind":"page","maxSize":50,"pageParam":"page","sizeParam":"per_page"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			got := enable(t, f, reposCommand(t, tc.paging))
			want := ToolStatus{
				Server: "git", Tool: "list_repos", Function: "git_list_repos", Source: domain.SourceUpstream,
				Status: domain.StatusEnabled, ReadOnlyHint: boolPtr(true),
				ContractSHA256: strPtr(digestOf(t, reposOutput)), InputSHA256: digestOf(t, reposInput),
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v\nwant %+v", got, want)
			}
			row := f.reg.enabled["git.list_repos"]
			wantRow := EnabledTool{
				Server: "git", Tool: "list_repos", ContractSHA256: digestOf(t, reposOutput), InputSHA256: digestOf(t, reposInput),
				Paging: json.RawMessage(tc.stored), EnabledBy: admin.UserID, EnabledAt: now,
			}
			if !reflect.DeepEqual(row, wantRow) {
				t.Errorf("row = %+v\nwant %+v (paging %s)", row, wantRow, row.Paging)
			}
			if s := byTool(t, mustList(t, f))["list_repos"]; s.Status != domain.StatusEnabled {
				t.Errorf("listed as %s", s.Status)
			}
			wantAudit := []kernel.AuditEntry{{
				ActorID: strPtr(admin.UserID), Action: "codemode.tool_enable", Target: strPtr("git.list_repos"),
				Meta: map[string]any{
					"server": "git", "tool": "list_repos", "contractSha256": digestOf(t, reposOutput),
					"inputSha256": digestOf(t, reposInput), "previousState": "ready", "confirmedReadsOnly": false,
				},
			}}
			if !reflect.DeepEqual(f.reg.audit, wantAudit) {
				t.Errorf("audit = %+v", f.reg.audit)
			}
		})
	}
}

func TestEnableToolEnablesAPinnedToolWithConfirmation(t *testing.T) {
	f := newFixture()
	importPack(t, f, pack(getRepoContract(t, `{}`)))
	f.reg.audit = nil
	got := enable(t, f, EnableCommand{
		Server: "git", Tool: "get_repo", ContractSHA256: digestOf(t, getRepoContract(t, `{}`)),
		InputSchemaSHA256: digestOf(t, repoInput), ConfirmReadsOnly: true,
	})
	if got.Status != domain.StatusEnabled || got.Source != domain.SourcePinned {
		t.Fatalf("got %+v", got)
	}
	if row := f.reg.enabled["git.get_repo"]; row.Paging != nil {
		t.Errorf("paging = %s, want none stored for a pinned contract", row.Paging)
	}
}

func TestEnablingAViolatedToolMakesItEnabled(t *testing.T) {
	f := newFixture()
	f.reg.enabled["git.list_repos"] = EnabledTool{
		Server: "git", Tool: "list_repos", ContractSHA256: digestOf(t, reposOutput), InputSHA256: digestOf(t, reposInput),
		Paging:     json.RawMessage(`"none"`),
		Violations: []domain.Violation{{At: now.Add(-3 * time.Hour), Person: "u-a"}, {At: now.Add(-2 * time.Hour), Person: "u-b"}},
		ViolatedAt: &now,
	}
	got := enable(t, f, reposCommand(t, `"none"`))
	if got.Status != domain.StatusEnabled {
		t.Fatalf("status = %s", got.Status)
	}
	if f.reg.audit[0].Meta["previousState"] != "violated" {
		t.Errorf("meta = %v", f.reg.audit[0].Meta)
	}
	if s := byTool(t, mustList(t, f))["list_repos"]; s.Status != domain.StatusEnabled {
		t.Errorf("listed as %s", s.Status)
	}
	if row := f.reg.enabled["git.list_repos"]; row.ViolatedAt != nil || len(row.Violations) != 0 {
		t.Errorf("enabling again kept the violations: %+v", row)
	}
}

func TestEnablingAToolAgainDoesNotCollideWithItself(t *testing.T) {
	f := newFixture()
	enable(t, f, reposCommand(t, `"none"`))
	enable(t, f, reposCommand(t, pageOfRepos))
	if f.reg.audit[1].Meta["previousState"] != "enabled" {
		t.Errorf("meta = %v", f.reg.audit[1].Meta)
	}
}

func TestEnableToolFailsWhenAPortFails(t *testing.T) {
	for name, set := range map[string]func(f *fixture){
		"catalog": func(f *fixture) { f.cat.err = errStore },
		"write":   func(f *fixture) { f.reg.errWrite = errStore },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			set(f)
			if _, err := EnableTool(context.Background(), f.d, admin, reposCommand(t, `"none"`)); !errors.Is(err, errStore) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// failingEnabled fails Enabled for every server ("") only: the collision check's read.
type failingEnabled struct{ *fakeRegistry }

func (r failingEnabled) Enabled(ctx context.Context, server string) ([]EnabledTool, error) {
	if server == "" {
		return nil, errStore
	}
	return r.fakeRegistry.Enabled(ctx, server)
}

func TestEnableToolFailsWhenTheCollisionCheckCannotRead(t *testing.T) {
	f := newFixture()
	f.d.Registry = failingEnabled{f.reg}
	if _, err := EnableTool(context.Background(), f.d, admin, reposCommand(t, `"none"`)); !errors.Is(err, errStore) {
		t.Fatalf("err = %v", err)
	}
}

func TestDisableTool(t *testing.T) {
	f := newFixture()
	enable(t, f, reposCommand(t, `"none"`))
	f.reg.audit = nil
	if err := DisableTool(context.Background(), f.d, admin, "git", "list_repos"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.reg.enabled["git.list_repos"]; ok {
		t.Error("the tool is still enabled")
	}
	wantAudit := []kernel.AuditEntry{{
		ActorID: strPtr(admin.UserID), Action: "codemode.tool_disable", Target: strPtr("git.list_repos"),
		Meta: map[string]any{"server": "git", "tool": "list_repos"},
	}}
	if !reflect.DeepEqual(f.reg.audit, wantAudit) {
		t.Errorf("audit = %+v", f.reg.audit)
	}
	if s := byTool(t, mustList(t, f))["list_repos"]; s.Status != domain.StatusReady {
		t.Errorf("status after disable = %s, want ready", s.Status)
	}

	err := DisableTool(context.Background(), f.d, admin, "git", "list_repos")
	if codeOf(err) != CodeNotFound {
		t.Fatalf("second disable: err = %v, want not_found", err)
	}

	f.reg.errWrite = errStore
	if err := DisableTool(context.Background(), f.d, admin, "git", "list_repos"); !errors.Is(err, errStore) {
		t.Fatalf("err = %v", err)
	}
}

func TestAToolEnabledOnTheServersReadOnlyClaimGoesStaleWhenTheClaimGoes(t *testing.T) {
	f := newFixture()
	// readOnlyHint is true: no confirmation is asked, and none is stored.
	enable(t, f, reposCommand(t, `"none"`))
	if row := f.reg.enabled["git.list_repos"]; row.ConfirmedReadsOnly {
		t.Fatal("stored a confirmation nobody gave")
	}
	for _, hint := range []*bool{boolPtr(false), nil} {
		f.cat.tools["git"][1].Annotations.ReadOnlyHint = hint
		s := byTool(t, mustList(t, f))["list_repos"]
		if s.Status != domain.StatusStale || s.Reason != "the server no longer claims the tool only reads" {
			t.Fatalf("hint %v: status %s %q, want stale", hint, s.Status, s.Reason)
		}
		if _, err := EnableTool(context.Background(), f.d, admin, reposCommand(t, `"none"`)); codeOf(err) != CodeInvalidConfirmation {
			t.Fatalf("enabling again without confirmation: err = %v", err)
		}
	}
	c := reposCommand(t, `"none"`)
	c.ConfirmReadsOnly = true
	got := enable(t, f, c)
	if got.Status != domain.StatusEnabled || !f.reg.enabled["git.list_repos"].ConfirmedReadsOnly {
		t.Fatalf("got %s, row %+v", got.Status, f.reg.enabled["git.list_repos"])
	}
	last := f.reg.audit[len(f.reg.audit)-1].Meta
	if last["confirmedReadsOnly"] != true || last["previousState"] != "stale" {
		t.Errorf("meta = %v", last)
	}
	if s := byTool(t, mustList(t, f))["list_repos"]; s.Status != domain.StatusEnabled {
		t.Errorf("listed as %s, want enabled: the administrator confirmed", s.Status)
	}
}
