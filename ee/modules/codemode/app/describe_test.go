// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
)

func describe(t *testing.T, x *execFixture, refs ...string) Described {
	t.Helper()
	got, err := DescribeFunctions(context.Background(), x.d, member, refs)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestDescribeReasons(t *testing.T) {
	x := newExec(t)
	// stale: a tool enabled for an input schema that changed since.
	x.cat.tools["docs"] = append(x.cat.tools["docs"], catalog.ToolView{
		Server: "docs", Name: "get", Ref: "docs.get", InputSchema: json.RawMessage(plainInput),
		OutputSchema: json.RawMessage(reposOutput), Annotations: catalog.ToolAnnotations{ReadOnlyHint: boolPtr(true)},
	})
	enableAs(t, x.fixture, "docs", "get", `"none"`, false)
	x.cat.tools["docs"][1].InputSchema = json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)
	// violated
	for i := 0; i < domain.ViolationsToBlock; i++ {
		_ = x.reg.AddViolation(context.Background(), "docs", "search", now)
	}
	// ready: list_repos is not enabled
	delete(x.reg.enabled, "git.list_repos")
	x.cat.hidden["git.secret"] = true
	x.cat.tools["git"] = append(x.cat.tools["git"], catalog.ToolView{Server: "git", Name: "secret", Ref: "git.secret", InputSchema: json.RawMessage(plainInput)})

	got := describe(t, x, "git.get_repo", "git.odd_output", "git.list_repos", "docs.get", "docs.search",
		"git.nope", "git.secret", "nodot", "git.get_repo")
	want := []Unavailable{
		{Tool: "git.odd_output", Reason: ReasonNoContract},
		{Tool: "git.list_repos", Reason: ReasonNotEnabled},
		{Tool: "docs.get", Reason: ReasonStale},
		{Tool: "docs.search", Reason: ReasonViolated},
		{Tool: "git.nope", Reason: ReasonNotFound},
		{Tool: "git.secret", Reason: ReasonNotFound},
		{Tool: "nodot", Reason: ReasonNotFound},
	}
	if !reflect.DeepEqual(got.Unavailable, want) {
		t.Errorf("unavailable = %+v\nwant %+v", got.Unavailable, want)
	}
	if !strings.Contains(got.Stubs, "def git_get_repo(") || strings.Contains(got.Stubs, "list_repos") {
		t.Errorf("stubs:\n%s", got.Stubs)
	}
}

func TestDescribeHeaderIsTheAdminStubsRule(t *testing.T) {
	x := newExec(t)
	got := describe(t, x, "git.get_repo", "git.list_repos")
	if len(got.Unavailable) != 0 {
		t.Fatalf("unavailable = %+v", got.Unavailable)
	}
	admin, err := Stubs(context.Background(), x.d, admin, "git")
	if err != nil {
		t.Fatal(err)
	}
	if got.Stubs != admin {
		t.Errorf("describe stubs differ from the admin's stubs of the same tools:\n%s\n---\n%s", got.Stubs, admin)
	}
}

func TestDescribeLeavesCollidingToolsOutAsNotEnabled(t *testing.T) {
	x := newExec(t)
	addCollision(t, x.fixture)
	got := describe(t, x, "a-b.c", "a.b_c", "git.get_repo")
	want := []Unavailable{{Tool: "a-b.c", Reason: ReasonNotEnabled}, {Tool: "a.b_c", Reason: ReasonNotEnabled}}
	if !reflect.DeepEqual(got.Unavailable, want) {
		t.Errorf("unavailable = %+v", got.Unavailable)
	}
	if strings.Contains(got.Stubs, "a_b_c") {
		t.Error("a colliding tool has stubs")
	}
}

func TestDescribePassesStoreErrors(t *testing.T) {
	cases := map[string]func(x *execFixture){
		"catalog":   func(x *execFixture) { x.cat.err = errStore },
		"contracts": func(x *execFixture) { x.reg.errContracts = errStore },
		"enabled":   func(x *execFixture) { x.reg.errEnabled = errStore },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			x := newExec(t)
			change(x)
			if _, err := DescribeFunctions(context.Background(), x.d, member, []string{"git.get_repo"}); err == nil {
				t.Error("want the error")
			}
		})
	}
}
