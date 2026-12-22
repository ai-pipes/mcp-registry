// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
)

func byTool(t *testing.T, list []ToolStatus) map[string]ToolStatus {
	t.Helper()
	out := map[string]ToolStatus{}
	for _, s := range list {
		out[s.Tool] = s
	}
	return out
}

func strPtr(s string) *string { return &s }

func TestListToolsShowsEachToolsSourceAndStatus(t *testing.T) {
	f := newFixture()
	got, err := ListTools(context.Background(), f.d, admin, "git")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d tools, want 3", len(got))
	}
	m := byTool(t, got)

	repos := m["list_repos"]
	want := ToolStatus{
		Server: "git", Tool: "list_repos", Function: "git_list_repos",
		Source: domain.SourceUpstream, Status: domain.StatusReady,
		ReadOnlyHint:   boolPtr(true),
		ContractSHA256: strPtr(digestOf(t, reposOutput)),
		InputSHA256:    digestOf(t, reposInput),
	}
	if !reflect.DeepEqual(repos, want) {
		t.Errorf("list_repos = %+v, want %+v", repos, want)
	}

	repo := m["get_repo"]
	if repo.Source != domain.SourceNone || repo.Status != domain.StatusNoContract || repo.ContractSHA256 != nil {
		t.Errorf("get_repo = %+v, want no_contract without a source", repo)
	}
	if repo.Reason != "the tool has no contract" {
		t.Errorf("get_repo reason = %q", repo.Reason)
	}
	if repo.ReadOnlyHint != nil {
		t.Errorf("get_repo readOnlyHint = %v, want nil as the server sent none", *repo.ReadOnlyHint)
	}
	if !reflect.DeepEqual(repo.Checks, gitTools()[0].Checks) {
		t.Errorf("get_repo checks = %+v, want the catalog's as they are", repo.Checks)
	}

	odd := m["odd_output"]
	if odd.Status != domain.StatusNoContract || odd.Source != domain.SourceNone {
		t.Errorf("odd_output = %+v, want no_contract", odd)
	}
	if !strings.Contains(odd.Reason, `unsupported keyword "allOf"`) {
		t.Errorf("odd_output reason = %q, want the output schema's issue", odd.Reason)
	}
	if odd.ReadOnlyHint == nil || *odd.ReadOnlyHint {
		t.Errorf("odd_output readOnlyHint = %v, want false as the server claims", odd.ReadOnlyHint)
	}
}

func TestListToolsPassesTheCatalogsNotFound(t *testing.T) {
	f := newFixture()
	_, err := ListTools(context.Background(), f.d, admin, "nope")
	if codeOf(err) != "not_found" {
		t.Fatalf("err = %v, want not_found", err)
	}
}

func TestListToolsFailsWhenAPortFails(t *testing.T) {
	for name, set := range map[string]func(f *fixture){
		"catalog":   func(f *fixture) { f.cat.err = errStore },
		"contracts": func(f *fixture) { f.reg.errContracts = errStore },
		"enabled":   func(f *fixture) { f.reg.errEnabled = errStore },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			set(f)
			if _, err := ListTools(context.Background(), f.d, admin, "git"); !errors.Is(err, errStore) {
				t.Fatalf("err = %v, want the store's", err)
			}
		})
	}
}

func TestListToolsRefusesAnInputSchemaThatIsNotJSON(t *testing.T) {
	f := newFixture()
	f.cat.tools["git"][0].InputSchema = json.RawMessage(`{`)
	if _, err := ListTools(context.Background(), f.d, admin, "git"); err == nil {
		t.Fatal("want an error")
	}
}

func TestListToolsRefusesAStoredContractThatCannotBeRead(t *testing.T) {
	f := newFixture()
	f.reg.contracts["git"] = []StoredContract{{Server: "git", Tool: "get_repo", Contract: json.RawMessage(`{"tool":1}`), SHA256: "x"}}
	if _, err := ListTools(context.Background(), f.d, admin, "git"); err == nil || !strings.Contains(err.Error(), "get_repo") {
		t.Fatalf("err = %v, want one naming the tool", err)
	}
}

func TestListToolsPinnedWinsOverUpstream(t *testing.T) {
	f := newFixture()
	importPack(t, f, pack(getRepoContract(t, `{}`), listReposContract(t)))
	m := byTool(t, mustList(t, f))
	repos := m["list_repos"]
	if repos.Source != domain.SourcePinned || repos.Status != domain.StatusReady {
		t.Errorf("list_repos = %+v, want pinned and ready", repos)
	}
	if *repos.ContractSHA256 != digestOf(t, listReposContract(t)) {
		t.Errorf("contract sha = %s, want the stored one", *repos.ContractSHA256)
	}
}

func TestListToolsUsesTheStoredHashNotARehash(t *testing.T) {
	f := newFixture()
	importPack(t, f, pack(getRepoContract(t, `{}`)))
	f.reg.contracts["git"][0].SHA256 = strings.Repeat("ab", 32)
	if got := byTool(t, mustList(t, f))["get_repo"]; *got.ContractSHA256 != strings.Repeat("ab", 32) {
		t.Fatalf("contract sha = %s, want the stored column", *got.ContractSHA256)
	}
}

func TestListToolsStatusFollowsTheEnablement(t *testing.T) {
	f := newFixture()
	inputSHA := digestOf(t, reposInput)
	contractSHA := digestOf(t, reposOutput)
	for _, tc := range []struct {
		name       string
		row        EnabledTool
		want       domain.ToolStatus
		wantReason string
	}{
		{"enabled", EnabledTool{ContractSHA256: contractSHA, InputSHA256: inputSHA}, domain.StatusEnabled, ""},
		{"schema changed", EnabledTool{ContractSHA256: contractSHA, InputSHA256: "old"}, domain.StatusStale, "the input schema changed"},
		{"violated", EnabledTool{
			ContractSHA256: contractSHA, InputSHA256: inputSHA,
			Violations: []time.Time{now.Add(-3 * time.Hour), now.Add(-2 * time.Hour), now.Add(-time.Hour)},
		}, domain.StatusViolated, "3 violations in 24 hours"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := tc.row
			row.Server, row.Tool, row.Paging = "git", "list_repos", json.RawMessage(`"none"`)
			f.reg.enabled["git.list_repos"] = row
			got := byTool(t, mustList(t, f))["list_repos"]
			if got.Status != tc.want || got.Reason != tc.wantReason {
				t.Fatalf("got %s %q, want %s %q", got.Status, got.Reason, tc.want, tc.wantReason)
			}
		})
	}
}

func mustList(t *testing.T, f *fixture) []ToolStatus {
	t.Helper()
	got, err := ListTools(context.Background(), f.d, admin, "git")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestStubsHoldEnabledAndReadyToolsOnly(t *testing.T) {
	f := newFixture()
	// get_repo: pinned and ready; list_repos: upstream, enabled with page paging;
	// a stale pinned tool is left out.
	f.cat.tools["git"] = append(f.cat.tools["git"], catalog.ToolView{
		Server: "git", Name: "stale_tool", InputSchema: json.RawMessage(plainInput),
	})
	importPack(t, f, pack(getRepoContract(t, `{}`), staleToolContract()))
	enable(t, f, EnableCommand{
		Server: "git", Tool: "list_repos",
		ContractSHA256: digestOf(t, reposOutput), InputSchemaSHA256: digestOf(t, reposInput),
		Paging: json.RawMessage(pageOfRepos),
	})

	stubs, err := Stubs(context.Background(), f.d, admin, "git")
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"def git_get_repo(", "def git_list_repos(", "def git_list_repos_all("} {
		if !strings.Contains(stubs, fn) {
			t.Errorf("stubs lack %q:\n%s", fn, stubs)
		}
	}
	for _, fn := range []string{"git_stale_tool", "git_odd_output"} {
		if strings.Contains(stubs, fn) {
			t.Errorf("stubs hold %q, which is neither enabled nor ready", fn)
		}
	}

	keys := []string{
		"git.get_repo:" + digestOf(t, getRepoContract(t, `{}`)),
		"git.list_repos:" + digestOf(t, reposOutput),
	}
	sort.Strings(keys)
	raw, _ := json.Marshal(keys)
	want := "# codemode-stubs v1 sha256:" + digestOf(t, string(raw)) + "\n"
	if !strings.HasPrefix(stubs, want) {
		t.Errorf("stubs start %q, want %q", strings.SplitN(stubs, "\n", 2)[0], want)
	}
}

func TestStubsDigestIgnoresOrder(t *testing.T) {
	a, err := stubsDigest(fakeDigest{}, []string{"b.x:1", "a.y:2"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := stubsDigest(fakeDigest{}, []string{"a.y:2", "b.x:1"})
	if a != b || a != digestOf(t, `["a.y:2","b.x:1"]`) {
		t.Fatalf("digests %s and %s, want both of the sorted array", a, b)
	}
}

func TestStubsOfAServerWithoutContractsHaveOnlyTheHeader(t *testing.T) {
	f := newFixture()
	f.cat.tools["git"] = gitTools()[:1]
	stubs, err := Stubs(context.Background(), f.d, admin, "git")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stubs, "def ") || !strings.HasPrefix(stubs, "# codemode-stubs v1 sha256:"+digestOf(t, `[]`)) {
		t.Fatalf("stubs = %q", stubs)
	}
}

func TestStubsFailWhenAPortFails(t *testing.T) {
	f := newFixture()
	f.reg.errEnabled = errStore
	if _, err := Stubs(context.Background(), f.d, admin, "git"); !errors.Is(err, errStore) {
		t.Fatalf("err = %v", err)
	}
}

func TestStubsRefuseAStoredPagingThatCannotBeRead(t *testing.T) {
	f := newFixture()
	f.reg.enabled["git.list_repos"] = EnabledTool{
		Server: "git", Tool: "list_repos", ContractSHA256: digestOf(t, reposOutput),
		InputSHA256: digestOf(t, reposInput), Paging: json.RawMessage(`{"kind":"nope"}`),
	}
	if _, err := Stubs(context.Background(), f.d, admin, "git"); err == nil {
		t.Fatal("want an error")
	}
}

func TestStubsReadAnUpstreamToolWithoutStoredPagingAsNotPaged(t *testing.T) {
	f := newFixture()
	f.reg.enabled["git.list_repos"] = EnabledTool{
		Server: "git", Tool: "list_repos", ContractSHA256: digestOf(t, reposOutput),
		InputSHA256: digestOf(t, reposInput),
	}
	stubs, err := Stubs(context.Background(), f.d, admin, "git")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stubs, "def git_list_repos(") || strings.Contains(stubs, "git_list_repos_all") {
		t.Fatalf("stubs = %s", stubs)
	}
}

func TestStubsIgnoreThePagingOfAnotherUpstreamContract(t *testing.T) {
	f := newFixture()
	enable(t, f, reposCommand(t, pageOfRepos))
	// The server changes the output schema: /items no longer exists, the stored paging was stated
	// for the old contract and must not be applied to the new one.
	newOutput := `{"type":"object","properties":{"repos":{"type":"array","items":{"type":"string"}}}}`
	f.cat.tools["git"][1].OutputSchema = json.RawMessage(newOutput)
	if s := byTool(t, mustList(t, f))["list_repos"]; s.Status != domain.StatusReady {
		t.Fatalf("status = %s, want ready", s.Status)
	}
	stubs, err := Stubs(context.Background(), f.d, admin, "git")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stubs, "def git_list_repos(") || strings.Contains(stubs, "git_list_repos_all") {
		t.Fatalf("stubs = %s", stubs)
	}
}
