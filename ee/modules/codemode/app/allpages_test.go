// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
)

// pages answers the n-th call (from 1) with pages[n-1].
func pages(p ...string) func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
	return func(_ gateway.CallToolCommand, n int) (gateway.CallToolAnswer, error) {
		return structured(p[n-1]), nil
	}
}

func TestAllReadsToAnEmptyPage(t *testing.T) {
	x := newExec(t)
	x.gw.answer = pages(`{"items":["a","b"]}`, `{"items":["c"]}`, `{"items":[]}`)
	got := x.exec(t, "git_list_repos_all", callStep(t, 1, "git_list_repos_all", `{"owner":"o","sort":"name"}`), doneStep(`1`))
	if !got.OK || got.Calls != 3 {
		t.Fatalf("got %+v, want ok after 3 calls (one more than the pages)", got)
	}
	if r := x.replies(); !r[0].OK || string(r[0].Value) != `["a","b","c"]` {
		t.Errorf("replies = %+v, want every item", r)
	}
	for i := 0; i < 3; i++ {
		want := `{"owner":"o","page":` + strconv.Itoa(i+1) + `,"per_page":50,"sort":"name"}`
		if c := x.gw.call(i); c.Ref != "git.list_repos" || string(c.Arguments) != want {
			t.Errorf("call %d = %s %s, want %s", i, c.Ref, c.Arguments, want)
		}
	}
	if row := x.runs.only(t); row.Calls != 3 || len(row.Functions) != 1 || row.Functions[0] != "git_list_repos_all" {
		t.Errorf("row = %+v", row)
	}
}

func TestAllNullItemsIsAnEmptyPage(t *testing.T) {
	x := newExec(t)
	x.gw.answer = pages(`{"items":["a"]}`, `{"items":null}`)
	x.exec(t, "git_list_repos_all", callStep(t, 1, "git_list_repos_all", `{"owner":"o"}`), doneStep(`1`))
	if r := x.replies(); string(r[0].Value) != `["a"]` {
		t.Errorf("value = %s", r[0].Value)
	}
}

func TestAllOffsetStopsWhenHasMoreIsFalse(t *testing.T) {
	x := newExec(t)
	x.gw.answer = pages(`{"hits":["a"],"more":true,"next":1}`, `{"hits":["b"],"more":false,"next":null}`)
	got := x.exec(t, "docs_search_all", callStep(t, 1, "docs_search_all", `{"query":"q"}`), doneStep(`1`))
	if !got.OK || got.Calls != 2 {
		t.Fatalf("got %+v", got)
	}
	if r := x.replies(); string(r[0].Value) != `["a","b"]` {
		t.Errorf("value = %s", r[0].Value)
	}
	if a := string(x.gw.call(0).Arguments); a != `{"limit":100,"offset":0,"query":"q"}` {
		t.Errorf("first call %s", a)
	}
	if a := string(x.gw.call(1).Arguments); a != `{"limit":100,"offset":1,"query":"q"}` {
		t.Errorf("second call %s", a)
	}
}

func TestAllNullHasMoreEndsTheList(t *testing.T) {
	x := newExec(t)
	x.gw.answer = pages(`{"hits":["a"],"more":null}`)
	got := x.exec(t, "docs_search_all", callStep(t, 1, "docs_search_all", `{"query":"q"}`), doneStep(`1`))
	if !got.OK || got.Calls != 1 {
		t.Fatalf("got %+v", got)
	}
}

func TestAllNullNextOffsetIsAContractError(t *testing.T) {
	x := newExec(t)
	x.gw.answer = pages(`{"hits":["a"],"more":true,"next":null}`)
	got := x.exec(t, "docs_search_all", callStep(t, 1, "docs_search_all", `{"query":"q"}`), doneStep(`1`))
	wantError(t, got, domain.ScriptError{
		Kind: domain.ErrContract, Tool: "docs.search",
		Message: "docs.search said there are more items but gave no next offset.",
	})
	if v := x.reg.enabled["docs.search"].Violations; len(v) != 1 {
		t.Errorf("violations = %v, want one", v)
	}
	if len(x.replies()) != 0 {
		t.Error("the run is resumed")
	}
	x.rn.run.waitCancelled(t)
}

func TestAllNeverReturnsAPartialList(t *testing.T) {
	x := newExec(t)
	// The server never ends the list: every page has an item.
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
		return structured(`{"items":["r"]}`), nil
	}
	got := x.exec(t, "git_list_repos_all", callStep(t, 1, "git_list_repos_all", `{"owner":"o"}`), doneStep(`1`))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitCalls, Message: "The script made more than 1000 tool calls."})
	if got.Calls != 1000 || x.gw.count() != 1000 {
		t.Errorf("calls %d (gateway %d), want the limit and no 1001st", got.Calls, x.gw.count())
	}
	if len(x.replies()) != 0 {
		t.Error("a partial list reached the script")
	}
	x.rn.run.waitCancelled(t)
}

func TestAllSumOfItemsIsBounded(t *testing.T) {
	x := newExec(t)
	half := `{"items":["` + strings.Repeat("a", domain.AnswerBytesCeiling/2+1) + `"]}`
	x.gw.answer = pages(half, half, `{"items":[]}`)
	got := x.exec(t, "git_list_repos_all", callStep(t, 1, "git_list_repos_all", `{"owner":"o"}`), doneStep(`1`))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitAnswerSize, Message: "git.list_repos answered more than 2 MiB."})
	if len(x.replies()) != 0 {
		t.Error("a partial list reached the script")
	}
}

func TestAllPageFailureFailsTheWholeList(t *testing.T) {
	x := newExec(t)
	x.gw.answer = func(_ gateway.CallToolCommand, n int) (gateway.CallToolAnswer, error) {
		if n == 2 {
			return textAnswer("Upstream timed out.", true), nil
		}
		return structured(`{"items":["a"]}`), nil
	}
	got := x.exec(t, "git_list_repos_all", callStep(t, 1, "git_list_repos_all", `{"owner":"o"}`),
		failedStep("tool", "Upstream timed out.", 1, ""))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrTool, Message: "Upstream timed out.", Line: 1, Tool: "git.list_repos"})
	if r := x.replies(); len(r) != 1 || r[0].OK || r[0].Message != "Upstream timed out." {
		t.Errorf("replies = %+v", r)
	}
}

func TestAllPageViolationIsAContractError(t *testing.T) {
	x := newExec(t)
	x.gw.answer = pages(`{"items":["a"]}`, `{"items":["violate"]}`)
	got := x.exec(t, "git_list_repos_all", callStep(t, 1, "git_list_repos_all", `{"owner":"o"}`), doneStep(`1`))
	if got.Error == nil || got.Error.Kind != domain.ErrContract || got.Error.Tool != "git.list_repos" || got.Calls != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestAllOfAVariantWithoutPagingIsNoVariant(t *testing.T) {
	x := newExec(t)
	got := x.exec(t, "git_get_repo_all", callStep(t, 1, "git_get_repo_all", `{"method":"get"}`), doneStep(`1`))
	// get_repo has no paged variant, so it has no _all: the runner may not call it.
	wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgRunnerFault})
}
