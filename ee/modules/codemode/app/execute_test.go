// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// The tools of the server "docs": search pages by offset; its argument "class" is a Python keyword.
const (
	searchInput  = `{"type":"object","properties":{"query":{"type":"string"},"class":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}},"required":["query"]}`
	searchOutput = `{"type":"object","properties":{"hits":{"type":"array","items":{"type":"string"}},"more":{"type":["boolean","null"]},"next":{"type":["integer","null"]}}}`
	searchPaging = `{"kind":"offset","offsetParam":"offset","sizeParam":"limit","maxSize":100,"items":"/hits","hasMore":"/more","nextOffset":"/next"}`
)

func docsTools() []catalog.ToolView {
	return []catalog.ToolView{{
		Server: "docs", Name: "search", Ref: "docs.search", InputSchema: json.RawMessage(searchInput),
		OutputSchema: json.RawMessage(searchOutput),
	}}
}

// getRepoVariants is a pinned contract of get_repo with a variant for each method.
func getRepoVariants(t *testing.T) string {
	return `{"tool":"get_repo","inputSchemaSha256":"` + digestOf(t, repoInput) + `","decode":"json-text","variants":[` +
		`{"when":{"method":"get"},"output":{"type":"object","properties":{"name":{"type":"string"}}}},` +
		`{"when":{"method":"files"},"output":{"type":"object","properties":{"files":{"type":"array","items":{"type":"string"}}}}}]}`
}

type execFixture struct {
	*fixture
	gw   *fakeGateway
	rn   *fakeRunner
	runs *fakeRunLog
	logs *logSink
}

// newExec has git.get_repo (pinned, by method), git.list_repos (upstream, page paging) and
// docs.search (upstream, offset paging) enabled; git.odd_output has no contract.
func newExec(t *testing.T) *execFixture {
	t.Helper()
	f := newFixture()
	f.cat.tools["docs"] = docsTools()
	f.cat.hidden = map[string]bool{}
	x := &execFixture{fixture: f, gw: &fakeGateway{answer: fitting}, rn: &fakeRunner{}, runs: newRunLog(), logs: &logSink{}}
	f.d.Gateway, f.d.Runner, f.d.Runs, f.d.Answers = x.gw, x.rn, x.runs, fakeAnswers{}
	f.d.Logger = slog.New(slog.NewTextHandler(x.logs, nil))
	importPack(t, f, pack(getRepoVariants(t)))
	enableAs(t, f, "git", "get_repo", "", true)
	enableAs(t, f, "git", "list_repos", pageOfRepos, true)
	enableAs(t, f, "docs", "search", searchPaging, true)
	return x
}

// fitting answers each tool with a value its contract takes.
func fitting(c gateway.CallToolCommand, _ int) (gateway.CallToolAnswer, error) {
	if c.Ref == "git.get_repo" {
		return textAnswer(`{"name":"x"}`, false), nil
	}
	return structured(`{}`), nil
}

// enableAs enables a tool against what the admin list shows now.
func enableAs(t *testing.T, f *fixture, server, tool, paging string, confirm bool) {
	t.Helper()
	list, err := ListTools(context.Background(), f.d, admin, server)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := byTool(t, list)[tool]
	if !ok || st.ContractSHA256 == nil {
		t.Fatalf("%s.%s has no contract: %+v", server, tool, st)
	}
	c := EnableCommand{
		Server: server, Tool: tool, ContractSHA256: *st.ContractSHA256, InputSchemaSHA256: st.InputSHA256,
		ConfirmReadsOnly: confirm,
	}
	if paging != "" {
		c.Paging = json.RawMessage(paging)
	}
	enable(t, f, c)
}

func args(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func callStep(t *testing.T, seq int64, fn, arguments string) Step {
	return Step{Type: StepCall, Seq: seq, Function: fn, Arguments: args(t, arguments), Line: int(seq) + 1}
}

func doneStep(result string) Step { return Step{Type: StepDone, Result: json.RawMessage(result)} }

func failedStep(kind, message string, line int, limit string) Step {
	return Step{Type: StepFailed, Kind: kind, Message: message, Line: line, Limit: limit}
}

func (x *execFixture) exec(t *testing.T, script string, steps ...Step) Executed {
	t.Helper()
	x.rn.steps = steps
	got, err := ExecuteCode(context.Background(), x.d, member, script)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// replies are the replies the run got.
func (x *execFixture) replies() []Reply {
	x.rn.run.mu.Lock()
	defer x.rn.run.mu.Unlock()
	return append([]Reply{}, x.rn.run.replies...)
}

func wantError(t *testing.T, got Executed, want domain.ScriptError) {
	t.Helper()
	if got.OK || got.Error == nil {
		t.Fatalf("got %+v, want error %+v", got, want)
	}
	if *got.Error != want {
		t.Errorf("error = %+v, want %+v", *got.Error, want)
	}
}

const getRepoScript = `r = git_get_repo(method="get", name="x")
result = {"n": 1}`

func TestExecuteOK(t *testing.T) {
	x := newExec(t)
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
		return textAnswer(`{"name":"x"}`, false), nil
	}
	got := x.exec(t, getRepoScript,
		callStep(t, 1, "git_get_repo", `{"method":"get","name":"x"}`),
		doneStep(`{ "n" : 1 }`))

	if !got.OK || string(got.Result) != `{"n":1}` || got.Calls != 1 || got.Error != nil {
		t.Fatalf("got %+v (result %s), want ok with the compact result and 1 call", got, got.Result)
	}
	c := x.gw.call(0)
	if c.Ref != "git.get_repo" || string(c.Arguments) != `{"method":"get","name":"x"}` ||
		!reflect.DeepEqual(c.Principal, member) || c.ClientCapabilities != nil {
		t.Errorf("call = %+v (args %s), want the person's call_tool of git.get_repo", c, c.Arguments)
	}
	if r := x.replies(); len(r) != 1 || !r[0].OK || string(r[0].Value) != `{"name":"x"}` {
		t.Errorf("replies = %+v, want the decoded value", r)
	}
	if x.rn.run.seqs[0] != 1 {
		t.Errorf("resumed seq %d, want 1", x.rn.run.seqs[0])
	}
	req := x.rn.started[0]
	if req.RunID != "run-1" || req.Script != getRepoScript ||
		!reflect.DeepEqual(req.Functions, []string{"git_get_repo"}) ||
		!strings.Contains(req.Stubs, "def git_get_repo(") {
		t.Errorf("start = %+v, want the slot's run id, the script and git_get_repo's stubs", req)
	}
	if x.runs.inUse() != 0 || !reflect.DeepEqual(x.runs.released, []string{"run-1"}) {
		t.Errorf("slots in use %d, released %v: the slot is released", x.runs.inUse(), x.runs.released)
	}
	row := x.runs.only(t)
	if row.ID != "run-1" || row.Outcome != domain.OutcomeOK || row.Calls != 1 ||
		!reflect.DeepEqual(row.Functions, []string{"git_get_repo"}) || row.UserID != member.UserID {
		t.Errorf("row = %+v", row)
	}
	if x.rn.run.wasCancelled() {
		t.Error("a run that ended by itself is not cancelled")
	}
}

func TestArgumentsAreMappedToTheUpstreamNames(t *testing.T) {
	x := newExec(t)
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
		return structured(`{"hits":["a"]}`), nil
	}
	got := x.exec(t, `result = docs_search(query="q", class_="c")`,
		callStep(t, 1, "docs_search", `{"query":"q","class_":"c"}`), doneStep(`1`))
	if !got.OK {
		t.Fatalf("got %+v", got)
	}
	if a := string(x.gw.call(0).Arguments); a != `{"class":"c","query":"q"}` {
		t.Errorf("arguments = %s, want the upstream names", a)
	}
}

func TestSyntaxAndTypeMakeNoCall(t *testing.T) {
	for _, kind := range []string{"syntax", "type"} {
		t.Run(kind, func(t *testing.T) {
			x := newExec(t)
			got := x.exec(t, getRepoScript, failedStep(kind, "bad "+kind, 3, ""))
			wantError(t, got, domain.ScriptError{Kind: domain.ErrorKind(kind), Message: "bad " + kind, Line: 3})
			if x.gw.count() != 0 || got.Calls != 0 {
				t.Errorf("calls %d, want none", x.gw.count())
			}
			if row := x.runs.only(t); row.Outcome != domain.Outcome(kind) || row.Functions == nil || len(row.Functions) != 0 {
				t.Errorf("row = %+v, want outcome %s and no functions", row, kind)
			}
		})
	}
}

func TestRuntimeAndToolKinds(t *testing.T) {
	x := newExec(t)
	got := x.exec(t, "x = 1/0", failedStep("runtime", "ZeroDivisionError: division by zero", 1, ""))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrRuntime, Message: "ZeroDivisionError: division by zero", Line: 1})

	x = newExec(t)
	got = x.exec(t, "x", failedStep("limit", "The script ran longer than 10 seconds.", 0, "cpu_time"))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Message: "The script ran longer than 10 seconds.", Limit: domain.LimitCPUTime})

	// An empty message from the runner gets a text of the gateway's.
	x = newExec(t)
	got = x.exec(t, "x", failedStep("runtime", "", 2, ""))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrRuntime, Message: msgScriptFailed, Line: 2})
}

func TestToolKindNamesTheLastFailedTool(t *testing.T) {
	x := newExec(t)
	x.gw.answer = func(c gateway.CallToolCommand, _ int) (gateway.CallToolAnswer, error) {
		if c.Ref == "git.get_repo" {
			return textAnswer("Not found.", true), nil
		}
		return structured(`{"hits":[]}`), nil
	}
	got := x.exec(t, "git_get_repo docs_search",
		callStep(t, 1, "git_get_repo", `{"method":"get"}`),
		callStep(t, 2, "docs_search", `{"query":"q"}`),
		failedStep("tool", "Not found.", 1, ""))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrTool, Message: "Not found.", Line: 1, Tool: "git.get_repo"})
	if row := x.runs.only(t); row.Outcome != domain.OutcomeTool || row.Calls != 2 ||
		!reflect.DeepEqual(row.Functions, []string{"docs_search", "git_get_repo"}) {
		t.Errorf("row = %+v", row)
	}
}

func TestToolErrorIsARuntimeErrorForTheScript(t *testing.T) {
	yes := true
	cases := map[string]struct {
		answer gateway.CallToolAnswer
		err    error
		want   string
	}{
		"isError text":    {answer: textAnswer("Rate limited.", true), want: "Rate limited."},
		"isError no text": {answer: gateway.CallToolAnswer{Result: gateway.ToolResult{Content: json.RawMessage(`[{"type":"image","data":"x"}]`), IsError: &yes}}, want: "git.get_repo failed."},
		"input required":  {answer: gateway.CallToolAnswer{InputRequired: &gateway.InputAnswer{}}, want: "git.get_repo asked for input, which a script cannot give."},
		"task":            {answer: gateway.CallToolAnswer{Task: &gateway.TaskAnswer{}}, want: "git.get_repo started a long-running task, which a script cannot wait for."},
		"CallTool error":  {err: fmt.Errorf("db down"), want: "Internal error."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			x := newExec(t)
			x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) { return c.answer, c.err }
			got := x.exec(t, getRepoScript, callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`"caught"`))
			if !got.OK || got.Calls != 1 {
				t.Fatalf("got %+v, want the script to go on (it caught the error)", got)
			}
			if r := x.replies(); len(r) != 1 || r[0].OK || r[0].Message != c.want || r[0].Value != nil {
				t.Errorf("replies = %+v, want a failure %q", r, c.want)
			}
		})
	}
}

func TestTwoTextBlocksAreJoined(t *testing.T) {
	x := newExec(t)
	yes := true
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
		return gateway.CallToolAnswer{Result: gateway.ToolResult{
			Content: json.RawMessage(`[{"type":"text","text":"one"},{"type":"image"},{"type":"text","text":"two"}]`), IsError: &yes,
		}}, nil
	}
	x.exec(t, getRepoScript, callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`1`))
	if r := x.replies(); r[0].Message != "one\ntwo" {
		t.Errorf("message = %q", r[0].Message)
	}
}

func TestNoVariantIsARuntimeError(t *testing.T) {
	x := newExec(t)
	got := x.exec(t, getRepoScript, callStep(t, 1, "git_get_repo", `{"method":"zip"}`), doneStep(`1`))
	if !got.OK || x.gw.count() != 0 || got.Calls != 0 {
		t.Fatalf("got %+v, calls %d: no variant makes no call", got, x.gw.count())
	}
	if r := x.replies(); r[0].OK || r[0].Message != "git.get_repo cannot be called with this value of method." {
		t.Errorf("replies = %+v", r)
	}
}

func TestContractViolationEndsTheRunAndIsCounted(t *testing.T) {
	x := newExec(t)
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
		return textAnswer(`{"name":"s3cret","x":"violate"}`, false), nil
	}
	got := x.exec(t, getRepoScript, callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`1`))
	wantError(t, got, domain.ScriptError{
		Kind: domain.ErrContract, Tool: "git.get_repo",
		Message: "git.get_repo answered a value that does not match its contract at /items/0: expected string.",
	})
	if strings.Contains(got.Error.Message, "s3cret") {
		t.Error("the message holds the value")
	}
	if len(x.replies()) != 0 {
		t.Error("a contract error is not resumed")
	}
	x.rn.run.waitCancelled(t)
	if v := x.reg.enabled["git.get_repo"].Violations; len(v) != 1 || !v[0].At.Equal(now) || v[0].Person != member.UserID {
		t.Errorf("violations = %v, want one now by the member", v)
	}
	if row := x.runs.only(t); row.Outcome != domain.OutcomeContract || row.Calls != 1 {
		t.Errorf("row = %+v", row)
	}
}

// One person's violations never switch a tool off for everyone; three within 24 hours from two
// people do, and it stays so.
func TestViolationsNeedTwoPeopleToViolateATool(t *testing.T) {
	x := newExec(t)
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
		return textAnswer(`{"x":"violate"}`, false), nil
	}
	runAs := func(p Principal) Executed {
		t.Helper()
		x.rn.steps = []Step{callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`1`)}
		got, err := ExecuteCode(context.Background(), x.d, p, getRepoScript)
		if err != nil {
			t.Fatal(err)
		}
		x.rn.run.waitCancelled(t)
		return got
	}
	status := func() domain.ToolStatus {
		t.Helper()
		return byTool(t, mustList(t, x.fixture))["get_repo"].Status
	}
	for range 5 {
		if got := runAs(member); got.Error == nil || got.Error.Kind != domain.ErrContract {
			t.Fatalf("got %+v", got)
		}
	}
	if s := status(); s != domain.StatusEnabled {
		t.Fatalf("after 5 violations of one person: %s, want enabled", s)
	}
	other := Principal{UserID: "u-other", Name: "Other", Role: identity.RoleMember}
	runAs(other)
	if s := status(); s != domain.StatusViolated {
		t.Fatalf("after a second person's violation: %s, want violated", s)
	}
	if got := runAs(member); got.Error == nil || got.Error.Kind == domain.ErrContract {
		t.Errorf("a violated tool was called: %+v", got)
	}
}

func TestAnswerSizeIsALimitNotAViolation(t *testing.T) {
	x := newExec(t)
	big := `{"items":["` + strings.Repeat("a", domain.AnswerBytesCeiling) + `"]}`
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) { return structured(big), nil }
	got := x.exec(t, "git_list_repos", callStep(t, 1, "git_list_repos", `{"owner":"o"}`), doneStep(`1`))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitAnswerSize, Message: "git.list_repos answered more than 2 MiB."})
	if v := x.reg.enabled["git.list_repos"].Violations; len(v) != 0 {
		t.Errorf("violations = %v, want none", v)
	}
	x.rn.run.waitCancelled(t)
}

// F6: a Decode error that is neither a violation nor a size ends the run unavailable (fail closed).
func TestAnAnswerThatCannotBeCheckedIsUnavailable(t *testing.T) {
	x := newExec(t)
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
		return structured(`{"items":["explode"]}`), nil
	}
	got := x.exec(t, "git_list_repos", callStep(t, 1, "git_list_repos", `{"owner":"o"}`), doneStep(`1`))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgInternal})
	if v := x.reg.enabled["git.list_repos"].Violations; len(v) != 0 {
		t.Errorf("violations = %v, want none", v)
	}
	if len(x.replies()) != 0 {
		t.Error("the run is not resumed")
	}
	x.rn.run.waitCancelled(t)
}

func TestCallsLimitCountsPages(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.MaxCalls = 200 }))
	x.gw.answer = func(c gateway.CallToolCommand, n int) (gateway.CallToolAnswer, error) {
		if c.Ref == "git.list_repos" && n == 3 {
			return structured(`{"items":[]}`), nil
		}
		return structured(`{"items":["r"]}`), nil
	}
	steps := []Step{callStep(t, 1, "git_list_repos_all", `{"owner":"o"}`)} // 3 calls: 2 pages and the empty one
	for seq := int64(2); seq <= 198; seq++ {
		steps = append(steps, callStep(t, seq, "git_list_repos", `{"owner":"o"}`))
	}
	steps = append(steps, callStep(t, 199, "git_list_repos", `{"owner":"o"}`), doneStep(`1`))
	got := x.exec(t, "git_list_repos_all git_list_repos", steps...)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitCalls, Message: "The script made more than 200 tool calls."})
	if got.Calls != 200 || x.gw.count() != 200 {
		t.Errorf("calls %d (gateway %d), want 200", got.Calls, x.gw.count())
	}
	x.rn.run.waitCancelled(t)
	if row := x.runs.only(t); row.Calls != 200 || row.Outcome != domain.OutcomeLimit {
		t.Errorf("row = %+v", row)
	}
}

func TestRunsInProgressLimit(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.RunsPerPerson = intPtr(1) }))
	x.runs.slots["held"] = true
	x.reg.enabledReads, x.cat.calls = 0, 0
	got := x.exec(t, getRepoScript)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitRunsInProgress, Message: "You have 1 run in progress. Wait for one to end."})
	if len(x.rn.started) != 0 {
		t.Error("the runner was asked")
	}
	// The slot comes first: a person at the cap costs no table build.
	if x.reg.enabledReads != 0 || x.cat.calls != 0 {
		t.Errorf("table built at the cap: %d registry reads, %d catalog lists", x.reg.enabledReads, x.cat.calls)
	}
	if row := x.runs.only(t); row.Outcome != domain.OutcomeLimit || row.Calls != 0 || row.ID != "" {
		t.Errorf("row = %+v", row)
	}
}

// refreshCheckingRunner records, at Start, the slots refreshed so far.
type refreshCheckingRunner struct {
	*fakeRunner
	runs          *fakeRunLog
	refreshedThen []string
}

func (r *refreshCheckingRunner) Start(ctx context.Context, req StartRequest) (Run, Step, error) {
	r.runs.mu.Lock()
	r.refreshedThen = append([]string{}, r.runs.refreshed...)
	r.runs.mu.Unlock()
	return r.fakeRunner.Start(ctx, req)
}

// The slot is taken before the table is built and its time restarted just before the runner starts,
// so the build does not eat into the slot window.
func TestTheSlotIsRefreshedBeforeTheRunnerStarts(t *testing.T) {
	x := newExec(t)
	rn := &refreshCheckingRunner{fakeRunner: x.rn, runs: x.runs}
	x.d.Runner = rn
	x.exec(t, getRepoScript, doneStep(`1`))
	id := x.rn.started[0].RunID
	if len(rn.refreshedThen) != 1 || rn.refreshedThen[0] != id {
		t.Errorf("refreshed at start %v, want [%s]", rn.refreshedThen, id)
	}
	// A refresh that fails is logged and the run goes on.
	x = newExec(t)
	x.runs.errRefresh = errStore
	if got := x.exec(t, getRepoScript, doneStep(`1`)); !got.OK {
		t.Errorf("got %+v", got)
	}
	if !strings.Contains(x.logs.String(), "codemode: run slot not refreshed") {
		t.Errorf("logs = %s", x.logs.String())
	}
}

// The run deadline bounds the table build: a build that outlasts it ends the run run_time.
func TestTheRunDeadlineBoundsTheTableBuild(t *testing.T) {
	x := newExec(t)
	x.d.RunTimeout = 20 * time.Millisecond
	x.d.Catalog = slowCatalog{Catalog: x.cat}
	got := x.exec(t, getRepoScript, doneStep(`1`))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitRunTime, Message: "The run took longer than 120 seconds."})
	if len(x.rn.started) != 0 || x.runs.inUse() != 0 {
		t.Errorf("started %d, slots held %d", len(x.rn.started), x.runs.inUse())
	}
}

// slowCatalog answers GetToolFor only when the context ends, with its error.
type slowCatalog struct{ Catalog }

func (slowCatalog) GetToolFor(ctx context.Context, _ Principal, _ string) (catalog.ToolView, error) {
	<-ctx.Done()
	return catalog.ToolView{}, ctx.Err()
}

func TestASlotErrorIsAnError(t *testing.T) {
	x := newExec(t)
	x.runs.errSlot = errStore
	if _, err := ExecuteCode(context.Background(), x.d, member, getRepoScript); err == nil {
		t.Fatal("want the store's error")
	}
}

func TestRunTimeEndsTheRunWhileACallIsInFlight(t *testing.T) {
	x := newExec(t)
	x.d.RunTimeout = 50 * time.Millisecond
	x.gw.hold, x.gw.started, x.gw.released = make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	start := time.Now()
	got := x.exec(t, getRepoScript, callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`1`))
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Errorf("answered after %v, want at once at the limit", took)
	}
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitRunTime, Message: "The run took longer than 120 seconds."})
	x.rn.run.waitCancelled(t)
	if x.runs.inUse() != 0 {
		t.Error("the slot is still held")
	}
	if row := x.runs.only(t); row.Outcome != domain.OutcomeLimit || row.Calls != 1 {
		t.Errorf("row = %+v", row)
	}
	// The call goes on in the background and ends.
	close(x.gw.hold)
	select {
	case <-x.gw.released:
	case <-time.After(2 * time.Second):
		t.Fatal("the call did not finish")
	}
}

func TestARunnerCallOutsideTheTableIsARunnerFault(t *testing.T) {
	cases := map[string]Step{
		"unknown function":       callStep(t, 1, "os_system", `{"cmd":"ls"}`),
		"enabled, not in script": callStep(t, 1, "docs_search", `{"query":"q"}`),
		"extra argument":         callStep(t, 1, "git_get_repo", `{"method":"get","evil":1}`),
		"paging argument of all": callStep(t, 1, "git_list_repos_all", `{"owner":"o","page":3}`),
	}
	for name, step := range cases {
		t.Run(name, func(t *testing.T) {
			x := newExec(t)
			got := x.exec(t, "git_get_repo git_list_repos_all", step, doneStep(`1`))
			wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgRunnerFault})
			if x.gw.count() != 0 {
				t.Errorf("%d upstream calls, want none", x.gw.count())
			}
			x.rn.run.waitCancelled(t)
			logs := x.logs.String()
			if !strings.Contains(logs, "codemode: runner fault") || !strings.Contains(logs, "function="+step.Function) {
				t.Errorf("logs = %s", logs)
			}
			if strings.Contains(logs, "cmd") || strings.Contains(logs, "evil") {
				t.Error("the log holds an argument")
			}
		})
	}
}

// A function name over 128 bytes, which only a runner that broke the protocol sends, is logged by
// its length: it could carry a person's data, or flood the log.
func TestALongRunnerFunctionNameIsLoggedByItsLength(t *testing.T) {
	x := newExec(t)
	long := "f" + strings.Repeat("x", 10<<10)
	got := x.exec(t, "git_get_repo", Step{Type: StepCall, Seq: 1, Function: long}, doneStep(`1`))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgRunnerFault})
	x.rn.run.waitCancelled(t)
	logs := x.logs.String()
	if strings.Contains(logs, long[:maxLoggedFunction+1]) {
		t.Fatal("the log holds the long name")
	}
	if !strings.Contains(logs, "codemode: runner fault") || !strings.Contains(logs, fmt.Sprintf("function_len=%d", len(long))) {
		t.Errorf("logs = %.300s", logs)
	}
	// A name of exactly the bound is still logged.
	x = newExec(t)
	edge := strings.Repeat("y", maxLoggedFunction)
	x.exec(t, "git_get_repo", Step{Type: StepCall, Seq: 1, Function: edge}, doneStep(`1`))
	x.rn.run.waitCancelled(t)
	if !strings.Contains(x.logs.String(), "function="+edge) {
		t.Errorf("logs = %s", x.logs.String())
	}
}

// panickingAnswers panics on every answer, as a bug in the gateway would.
type panickingAnswers struct{}

func (panickingAnswers) Decode(string, []byte, json.RawMessage, json.RawMessage, int) (json.RawMessage, error) {
	panic("decoder bug")
}

// A run handler that panics still drops the run it started and frees its slot, then panics on.
func TestAPanicCancelsTheRunAndFreesTheSlot(t *testing.T) {
	x := newExec(t)
	x.d.Answers = panickingAnswers{}
	x.rn.steps = []Step{callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`1`)}
	func() {
		defer func() {
			if r := recover(); r != "decoder bug" {
				t.Errorf("recovered %v, want the panic passed on", r)
			}
		}()
		_, _ = ExecuteCode(context.Background(), x.d, member, getRepoScript)
	}()
	if !x.rn.run.wasCancelled() {
		t.Error("the run was not cancelled")
	}
	if x.runs.inUse() != 0 {
		t.Error("the slot is still held")
	}
}

func TestOtherRunnerFaults(t *testing.T) {
	cases := map[string]Step{
		"unknown step":         {Type: "think"},
		"unknown kind":         failedStep("boom", "x", 0, ""),
		"unknown limit":        failedStep("limit", "x", 0, "disk"),
		"result not JSON":      {Type: StepDone, Result: json.RawMessage(`{`)},
		"contract from run":    failedStep("contract", "x", 0, ""),
		"tool, no call failed": failedStep("tool", "x", 0, ""),
	}
	for name, step := range cases {
		t.Run(name, func(t *testing.T) {
			x := newExec(t)
			got := x.exec(t, "x", step)
			wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgRunnerFault})
			x.rn.run.waitCancelled(t)
		})
	}
}

func TestAMissingResultIsNone(t *testing.T) {
	x := newExec(t)
	got := x.exec(t, "x", Step{Type: StepDone})
	if !got.OK || string(got.Result) != "null" {
		t.Errorf("got %+v (%s)", got, got.Result)
	}
}

func TestResume409IsFinal(t *testing.T) {
	x := newExec(t)
	x.rn.resumeErr = fmt.Errorf("%w: 409", ErrRunnerUnavailable)
	got := x.exec(t, getRepoScript, callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`1`))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgRunnerDown})
	if n := len(x.replies()); n != 1 {
		t.Errorf("%d resumes, want exactly one", n)
	}
	if row := x.runs.only(t); row.Outcome != domain.OutcomeUnavailable {
		t.Errorf("row = %+v", row)
	}
}

func TestARunnerThatCannotStartIsUnavailable(t *testing.T) {
	x := newExec(t)
	x.rn.startErr = ErrRunnerUnavailable
	got := x.exec(t, getRepoScript)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgRunnerDown})
	if x.runs.inUse() != 0 {
		t.Error("the slot is still held")
	}
	if row := x.runs.only(t); row.Outcome != domain.OutcomeUnavailable || row.ID != "run-1" {
		t.Errorf("row = %+v", row)
	}
}

func TestStoppingCancelsTheRun(t *testing.T) {
	x := newExec(t)
	stopping := make(chan struct{})
	x.d.Stopping = stopping
	x.gw.hold, x.gw.started, x.gw.released = make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	go func() {
		<-x.gw.started
		close(stopping)
	}()
	got := x.exec(t, getRepoScript, callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`1`))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgShuttingDown})
	x.rn.run.waitCancelled(t)
	if row := x.runs.only(t); row.Outcome != domain.OutcomeUnavailable {
		t.Errorf("row = %+v", row)
	}
	close(x.gw.hold)
	<-x.gw.released
}

func TestAStoppingGatewayStartsNoRun(t *testing.T) {
	x := newExec(t)
	stopping := make(chan struct{})
	close(stopping)
	x.d.Stopping = stopping
	got := x.exec(t, getRepoScript)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrUnavailable, Message: msgShuttingDown})
	if len(x.rn.started) != 0 || x.runs.next != 0 {
		t.Error("a run was started")
	}
	if row := x.runs.only(t); row.Outcome != domain.OutcomeUnavailable || row.ID != "" {
		t.Errorf("row = %+v", row)
	}
}

func TestAClientThatLeftIsRecordedAsCancelled(t *testing.T) {
	x := newExec(t)
	ctx, cancel := context.WithCancel(context.Background())
	x.gw.hold, x.gw.started, x.gw.released = make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	go func() {
		<-x.gw.started
		cancel()
	}()
	x.rn.steps = []Step{callStep(t, 1, "git_get_repo", `{"method":"get"}`), doneStep(`1`)}
	got, err := ExecuteCode(ctx, x.d, member, getRepoScript)
	if !errors.Is(err, context.Canceled) || got.OK || got.Error != nil {
		t.Fatalf("got %+v, %v: nobody gets the answer, the context's error says so", got, err)
	}
	x.rn.run.waitCancelled(t)
	if row := x.runs.only(t); row.Outcome != domain.OutcomeCancelled {
		t.Errorf("row = %+v, want cancelled", row)
	}
	close(x.gw.hold)
	<-x.gw.released
}

func TestARunnerErrorAfterTheRunTimeIsTheLimit(t *testing.T) {
	x := newExec(t)
	x.d.RunTimeout = time.Nanosecond
	x.rn.startErr = ErrRunnerUnavailable
	got := x.exec(t, getRepoScript)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitRunTime, Message: "The run took longer than 120 seconds."})
}

func TestResultSizeIsCheckedAgain(t *testing.T) {
	x := newExec(t)
	over := `"` + strings.Repeat("x", 24000-1) + `"` // 24001 bytes
	got := x.exec(t, "x", doneStep(over))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitResultSize, Message: "The result is larger than 24000 bytes of JSON."})

	x = newExec(t)
	at := `"` + strings.Repeat("x", 24000-2) + `"` // 24000 bytes
	if got := x.exec(t, "x", doneStep(at)); !got.OK {
		t.Errorf("a result of exactly the limit: %+v", got.Error)
	}

	// The compact JSON counts, not the runner's spacing.
	x = newExec(t)
	if got := x.exec(t, "x", doneStep(`[ `+at+` ]`)); got.OK {
		t.Error("over the limit once compacted")
	}
}

func TestOnlyFunctionsNamedInTheScriptGetStubs(t *testing.T) {
	x := newExec(t)
	x.exec(t, "rows = git_list_repos_all(owner='o')", doneStep(`1`))
	req := x.rn.started[0]
	if !reflect.DeepEqual(req.Functions, []string{"git_list_repos", "git_list_repos_all"}) {
		t.Errorf("functions = %v", req.Functions)
	}
	if strings.Contains(req.Stubs, "git_get_repo") || strings.Contains(req.Stubs, "docs_search") {
		t.Errorf("stubs name a tool the script does not:\n%s", req.Stubs)
	}
}

func TestAnInvisibleToolGetsNoStub(t *testing.T) {
	x := newExec(t)
	x.cat.hidden["git.get_repo"] = true
	x.exec(t, getRepoScript+"\ndocs_search", doneStep(`1`))
	req := x.rn.started[0]
	if !reflect.DeepEqual(req.Functions, []string{"docs_search", "docs_search_all"}) {
		t.Errorf("functions = %v", req.Functions)
	}
	if strings.Contains(x.logs.String(), "get_repo") {
		t.Errorf("an invisible tool leaves a trace: %s", x.logs.String())
	}
}

func TestStaleOrViolatedToolGetsNoStub(t *testing.T) {
	cases := map[string]func(x *execFixture){
		"violated": func(x *execFixture) {
			x.reg.violateAll("git", "get_repo")
		},
		"stale input": func(x *execFixture) {
			x.cat.tools["git"][0].InputSchema = json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"method":{"type":"string","enum":["get","files"]},"x":{"type":"string"}}}`)
		},
		"pinned contract does not fit": func(x *execFixture) {
			x.cat.tools["git"][0].InputSchema = json.RawMessage(plainInput)
		},
		"hint withdrawn": func(x *execFixture) {
			enableAs(t, x.fixture, "git", "list_repos", pageOfRepos, false)
			x.cat.tools["git"][1].Annotations.ReadOnlyHint = boolPtr(false)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			x := newExec(t)
			change(x)
			x.exec(t, getRepoScript+"\ngit_list_repos", doneStep(`1`))
			fns := x.rn.started[0].Functions
			want := []string{"git_list_repos", "git_list_repos_all"}
			if name == "hint withdrawn" {
				want = []string{"git_get_repo"}
			}
			if !reflect.DeepEqual(fns, want) {
				t.Errorf("functions = %v, want %v", fns, want)
			}
		})
	}
}

func TestStoredPagingOfAnotherContractIsNotUsed(t *testing.T) {
	x := newExec(t)
	// The upstream output schema changed: list_repos is ready again, not enabled, so no stub.
	x.cat.tools["git"][1].OutputSchema = json.RawMessage(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"integer"}}}}`)
	x.exec(t, "git_list_repos", doneStep(`1`))
	if fns := x.rn.started[0].Functions; len(fns) != 0 {
		t.Errorf("functions = %v, want none", fns)
	}
}

func TestTheRunRowHasTheHashNotTheCode(t *testing.T) {
	x := newExec(t)
	ctx := kernel.WithAuditContext(context.Background(), kernel.AuditContext{RequestID: "req-1"})
	p := member
	p.Via, p.TokenID = identity.ViaToken, "tok-1"
	x.rn.steps = []Step{
		callStep(t, 1, "git_get_repo", `{"method":"get"}`),
		callStep(t, 2, "docs_search", `{"query":"q"}`),
		callStep(t, 3, "git_get_repo", `{"method":"get"}`),
		doneStep(`1`),
	}
	script := getRepoScript + "\ndocs_search"
	if _, err := ExecuteCode(ctx, x.d, p, script); err != nil {
		t.Fatal(err)
	}
	row := x.runs.only(t)
	want := RunRecord{
		ID: "run-1", UserID: member.UserID, TokenID: "tok-1", RequestID: "req-1", StartedAt: now,
		CodeSHA256: fnvHex([]byte(script)), CodeBytes: len(script),
		Functions: []string{"docs_search", "git_get_repo"}, Calls: 3, Outcome: domain.OutcomeOK,
	}
	if !reflect.DeepEqual(row, want) {
		t.Errorf("row = %+v, want %+v", row, want)
	}

	// A session or an OAuth token logs no token id, as the call log.
	for _, via := range []identity.Via{identity.ViaSession, identity.ViaOAuth} {
		x := newExec(t)
		p := member
		p.Via, p.TokenID = via, "chain-1"
		x.rn.steps = []Step{doneStep(`1`)}
		if _, err := ExecuteCode(context.Background(), x.d, p, "x"); err != nil {
			t.Fatal(err)
		}
		if row := x.runs.only(t); row.TokenID != "" || row.RequestID != "" {
			t.Errorf("%s: row = %+v, want no token or request id", via, row)
		}
	}
}

func TestARunLogFailureDoesNotChangeTheAnswer(t *testing.T) {
	x := newExec(t)
	x.runs.errWrite = errStore
	got := x.exec(t, "x", doneStep(`1`))
	if !got.OK {
		t.Errorf("got %+v", got)
	}
	if !strings.Contains(x.logs.String(), "codemode: run log record failed") {
		t.Errorf("logs = %s", x.logs.String())
	}
}

func TestATableErrorIsAnError(t *testing.T) {
	cases := map[string]func(x *execFixture){
		"enabled":   func(x *execFixture) { x.reg.errEnabled = errStore },
		"catalog":   func(x *execFixture) { x.cat.err = errStore },
		"contracts": func(x *execFixture) { x.reg.errContracts = errStore },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			x := newExec(t)
			change(x)
			x.rn.steps = []Step{doneStep(`1`)}
			if _, err := ExecuteCode(context.Background(), x.d, member, getRepoScript); err == nil {
				t.Fatal("want the error")
			}
			// The slot taken before the build is released; the runner never starts.
			if x.runs.inUse() != 0 || len(x.runs.released) != 1 || len(x.rn.started) != 0 {
				t.Errorf("slots held %d, released %v, started %d", x.runs.inUse(), x.runs.released, len(x.rn.started))
			}
			if row := x.runs.only(t); row.Outcome != domain.OutcomeUnavailable {
				t.Errorf("row = %+v", row)
			}
		})
	}
}

func TestCollidingToolsAreLeftOutWithAWarning(t *testing.T) {
	x := newExec(t)
	addCollision(t, x.fixture)
	x.exec(t, "a_b_c", doneStep(`1`))
	if fns := x.rn.started[0].Functions; len(fns) != 0 {
		t.Errorf("functions = %v, want none", fns)
	}
	logs := x.logs.String()
	if !strings.Contains(logs, "codemode: tool left out of the stubs") || !strings.Contains(logs, "a-b.c") {
		t.Errorf("logs = %s", logs)
	}
}

// addCollision enables a-b.c and a.b_c, whose functions are both a_b_c (EnableTool would refuse the
// second, so the rows are written as a replica that raced would have).
func addCollision(t *testing.T, f *fixture) {
	t.Helper()
	out := `{"type":"object","properties":{"v":{"type":"string"}}}`
	for _, st := range [][2]string{{"a-b", "c"}, {"a", "b_c"}} {
		f.cat.tools[st[0]] = []catalog.ToolView{{
			Server: st[0], Name: st[1], Ref: st[0] + "." + st[1], InputSchema: json.RawMessage(plainInput),
			OutputSchema: json.RawMessage(out), Annotations: catalog.ToolAnnotations{ReadOnlyHint: boolPtr(true)},
		}}
		f.reg.enabled[st[0]+"."+st[1]] = EnabledTool{
			Server: st[0], Tool: st[1], ContractSHA256: digestOf(t, out), InputSHA256: digestOf(t, plainInput),
			Paging: json.RawMessage(`"none"`),
		}
	}
}

func TestNotLicensed(t *testing.T) {
	x := newExec(t)
	x.d.Licensed = func() bool { return false }
	if _, err := ExecuteCode(context.Background(), x.d, member, "x"); !errors.Is(err, ErrNotLicensed) {
		t.Errorf("execute: err = %v", err)
	}
	if len(x.runs.rows) != 0 || x.runs.next != 0 {
		t.Error("an unlicensed run leaves a row or a slot")
	}
	if _, err := DescribeFunctions(context.Background(), x.d, member, []string{"git.get_repo"}); !errors.Is(err, ErrNotLicensed) {
		t.Errorf("describe: err = %v", err)
	}
}

// addTool enables a tool with an upstream contract of output out, without paging.
func addTool(t *testing.T, f *fixture, server, tool, input, out string) {
	t.Helper()
	f.cat.tools[server] = append(f.cat.tools[server], catalog.ToolView{
		Server: server, Name: tool, Ref: server + "." + tool, InputSchema: json.RawMessage(input),
		OutputSchema: json.RawMessage(out), Annotations: catalog.ToolAnnotations{ReadOnlyHint: boolPtr(true)},
	})
	enableAs(t, f, server, tool, `"none"`, false)
}

func TestAFunctionWithKwargsTakesOtherArguments(t *testing.T) {
	x := newExec(t)
	addTool(t, x.fixture, "kv", "put", `{"type":"object","additionalProperties":{"type":"string"}}`, `{"type":"object"}`)
	got := x.exec(t, "kv_put", callStep(t, 1, "kv_put", `{"any-key":"v"}`), doneStep(`1`))
	if !got.OK || string(x.gw.call(0).Arguments) != `{"any-key":"v"}` {
		t.Errorf("got %+v, arguments %s", got, x.gw.call(0).Arguments)
	}
	if !strings.Contains(x.rn.started[0].Stubs, "**kwargs") {
		t.Errorf("the stubs take no **kwargs:\n%s", x.rn.started[0].Stubs)
	}
}

func TestAnswerViolationNamesTheRoot(t *testing.T) {
	e := &AnswerViolation{Expected: "object"}
	if e.Error() != "codemode: the answer does not match its contract at (root): expected object" {
		t.Errorf("%q", e.Error())
	}
}

func TestAReservedFunctionNameIsNotEnabled(t *testing.T) {
	x := newExec(t)
	addTool(t, x.fixture, "_", "_x__", plainInput, `{"type":"object"}`)
	got := describe(t, x, "_._x__")
	if !reflect.DeepEqual(got.Unavailable, []Unavailable{{Tool: "_._x__", Reason: ReasonNotEnabled}}) {
		t.Errorf("unavailable = %+v", got.Unavailable)
	}
	if !strings.Contains(x.logs.String(), "codemode: tool left out of the stubs") {
		t.Errorf("logs = %s", x.logs.String())
	}
}

// F5: CallTool's own error is call_tool's "Internal error." for the script: a RuntimeError, the
// call counted, the tool remembered, only the error's label logged.
func TestACallToolErrorIsARuntimeError(t *testing.T) {
	x := newExec(t)
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) {
		return gateway.CallToolAnswer{}, fmt.Errorf("token hunter2 refused")
	}
	got := x.exec(t, getRepoScript, callStep(t, 1, "git_get_repo", `{"method":"get"}`),
		failedStep("tool", "Internal error.", 1, ""))
	wantError(t, got, domain.ScriptError{Kind: domain.ErrTool, Message: "Internal error.", Line: 1, Tool: "git.get_repo"})
	if r := x.replies(); len(r) != 1 || r[0].OK || r[0].Message != "Internal error." {
		t.Errorf("replies = %+v", r)
	}
	if got.Calls != 1 {
		t.Errorf("calls = %d", got.Calls)
	}
	logs := x.logs.String()
	if !strings.Contains(logs, "codemode: tool call failed") || strings.Contains(logs, "hunter2") {
		t.Errorf("logs = %s", logs)
	}
}
