package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

const created = `{"resultType":"task","taskId":"up-7","status":"working","createdAt":"c","lastUpdatedAt":"l","ttlMs":60000,"pollIntervalMs":200,"_meta":{"x":1}}`

func taskCaps() json.RawMessage {
	return json.RawMessage(`{"elicitation":{},"extensions":{"io.modelcontextprotocol/tasks":{}}}`)
}

func taskState(status, extra string) upstreamStep {
	return upstreamStep{result: json.RawMessage(`{"taskId":"up-7","status":"` + status + `","createdAt":"c","lastUpdatedAt":"l2","ttlMs":60000` + extra + `,"resultType":"complete"}`)}
}

// startTask runs a call the upstream answers with a task and returns the agent's taskId.
func startTask(t *testing.T) (*harness, *fakeEnvelopes, kernel.Secret) {
	t.Helper()
	h, env := inputHarness()
	h.up.steps = []upstreamStep{modernStep(created)}
	a, err := h.round(app.CallToolCommand{ClientCapabilities: taskCaps()})
	if err != nil || a.Task == nil {
		t.Fatalf("creation: %+v %v", a, err)
	}
	var task struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(a.Task.JSON, &task); err != nil {
		t.Fatal(err)
	}
	return h, env, kernel.NewSecret(task.TaskID)
}

func (h *harness) task(t *testing.T, fn func(context.Context, app.Deps, app.TaskCommand) (app.TaskReply, error), c app.TaskCommand) app.TaskReply {
	t.Helper()
	if c.Principal.UserID == "" {
		c.Principal = h.alice
	}
	if c.ClientCapabilities == nil {
		c.ClientCapabilities = taskCaps()
	}
	r, err := fn(context.Background(), h.d, c)
	if err != nil {
		t.Fatalf("task request: %v", err)
	}
	return r
}

func wantNotFound(t *testing.T, r app.TaskReply) {
	t.Helper()
	if r.Failure == nil || !r.Failure.NotFound || r.JSON != nil {
		t.Fatalf("reply %+v, want not found", r)
	}
}

func wantFailure(t *testing.T, r app.TaskReply, text string) {
	t.Helper()
	if r.Failure == nil || r.Failure.NotFound || r.Failure.Text != text {
		t.Fatalf("reply %+v, want the failure %q", r, text)
	}
}

func TestTaskCreationIsRelayed(t *testing.T) {
	h, env, id := startTask(t)
	h.wantOneRow(t, domain.OutcomeTask)
	if len(h.quota.requests) != 1 {
		t.Fatalf("quota %d", len(h.quota.requests))
	}
	payload, ok := env.Open(domain.PurposeTask, id)
	if !ok {
		t.Fatal("the taskId is no task envelope")
	}
	handle, err := domain.DecodeTaskHandle(payload)
	if err != nil || handle.UserID != "u-alice" || handle.Server != "gitea" || handle.Tool != "create_issue" ||
		handle.UpstreamTaskID.Reveal() != "up-7" || !handle.ExpiresAt.Equal(epoch.Add(time.Minute)) {
		t.Fatalf("handle %+v %v", handle, err)
	}
	if got := string(h.up.calls[0].call.ClientCapabilities); got != `{"elicitation":{},"extensions":{"io.modelcontextprotocol/tasks":{}}}` {
		t.Fatalf("upstream capabilities %s", got)
	}
	a, _ := h.round(app.CallToolCommand{ClientCapabilities: taskCaps()})
	if got := string(a.Task.JSON); got != `{"taskId":"env-2","status":"working","createdAt":"c","lastUpdatedAt":"l","ttlMs":60000,"pollIntervalMs":1000}` {
		t.Fatalf("the agent's task %s", got)
	}
}

func TestTaskWithoutTheDeclaredExtensionIsATransportFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		caps json.RawMessage
		step upstreamStep
		envs bool
	}{
		"not declared":   {modernCaps(), modernStep(created), true},
		"malformed":      {taskCaps(), modernStep(`{"resultType":"task","taskId":"","status":"working","createdAt":"c","lastUpdatedAt":"l"}`), true},
		"no envelopes":   {taskCaps(), modernStep(created), false},
		"classic client": {nil, modernStep(created), true},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := inputHarness()
			if !tc.envs {
				h.d.Envelopes = nil
			}
			h.up.steps = []upstreamStep{tc.step}
			cmd := app.CallToolCommand{Principal: h.alice, Ref: "gitea.create_issue", ClientCapabilities: tc.caps}
			a, err := app.CallTool(context.Background(), h.d, cmd)
			if err != nil || a.Task != nil {
				t.Fatalf("%+v %v", a, err)
			}
			wantText(t, a.Result, "Gitea is unavailable.")
			h.wantOneRow(t, domain.OutcomeTransportError)
		})
	}
}

func TestTaskCreationSealFailureIsAnError(t *testing.T) {
	h, env := inputHarness()
	env.sealErr = errors.New("box")
	h.up.steps = []upstreamStep{modernStep(created)}
	if _, err := h.round(app.CallToolCommand{ClientCapabilities: taskCaps()}); err == nil {
		t.Fatal("no error")
	}
	h.wantOneRow(t, domain.OutcomeTransportError)
}

func TestTaskGetSwapsTheTaskID(t *testing.T) {
	h, _, id := startTask(t)
	h.up.taskSteps = []upstreamStep{taskState("working", `,"statusMessage":"queued <1>"`)}
	r := h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	want := `{"taskId":"env-1","status":"working","statusMessage":"queued <1>","createdAt":"c","lastUpdatedAt":"l2","ttlMs":60000,"pollIntervalMs":1000}`
	if r.Failure != nil || string(r.JSON) != want {
		t.Fatalf("reply %+v\n got %s\nwant %s", r.Failure, r.JSON, want)
	}
	req := h.up.tasks[0]
	if req.method != "tasks/get" || req.params != `{"taskId":"up-7"}` || req.caps != `{"elicitation":{},"extensions":{"io.modelcontextprotocol/tasks":{}}}` ||
		req.target.URL != "https://gitea.example.com/mcp" {
		t.Fatalf("upstream request %+v", req)
	}
	// a running task writes no row and no request spends quota
	if len(h.log.entries) != 1 || len(h.quota.requests) != 1 {
		t.Fatalf("rows %d, quota %d", len(h.log.entries), len(h.quota.requests))
	}
}

func TestTaskGetCompletedIsProjected(t *testing.T) {
	h, _, id := startTask(t)
	h.up.taskSteps = []upstreamStep{taskState("completed", `,"result":{"content":[{"type":"text","text":"hi"}], "_meta":{"a":1},"isError":false}`)}
	r := h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	want := `{"taskId":"env-1","status":"completed","createdAt":"c","lastUpdatedAt":"l2","ttlMs":60000,"pollIntervalMs":1000,"result":{"content":[{"type":"text","text":"hi"}],"isError":false}}`
	if string(r.JSON) != want {
		t.Fatalf("\n got %s\nwant %s", r.JSON, want)
	}
	_ = h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	if got := h.outcomes(t); !slices.Equal(got, []domain.CallOutcome{domain.OutcomeTask, domain.OutcomeOK, domain.OutcomeOK}) {
		t.Fatalf("rows %v", got)
	}
	last := h.log.entries[2]
	if last.Server != "gitea" || last.Tool != "create_issue" || last.UserID != "u-alice" || last.TokenID != "t-1" {
		t.Fatalf("row %+v", last)
	}
	// a completed result that is no CallToolResult is the server unavailable, logged as nothing
	h.up.taskSteps = []upstreamStep{taskState("completed", `,"result":{"content":{}}`)}
	wantFailure(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: id}), "Gitea is unavailable.")
	if len(h.log.entries) != 3 {
		t.Fatalf("rows %d", len(h.log.entries))
	}
}

func TestTaskFetchLogsTheActor(t *testing.T) {
	h, _, id := startTask(t)
	h.up.taskSteps = []upstreamStep{taskState("completed", `,"result":{"content":[]}`)}
	_ = h.task(t, app.TaskGet, app.TaskCommand{TaskID: id, Principal: onBehalf(h.alice)})
	if len(h.log.entries) != 2 {
		t.Fatalf("rows %+v", h.log.entries)
	}
	e := h.log.entries[1]
	if e.UserID != "u-alice" || e.ActorID != "acc-agent" || e.DelegationID != "dlg-1" ||
		e.Txn != "0123456789abcdef0123456789abcdef" || !slices.Equal(e.ActorChain, []string{"agent-0"}) {
		t.Fatalf("row %+v", e)
	}
}

func TestTaskGetFailedAndCancelled(t *testing.T) {
	h, _, id := startTask(t)
	h.up.taskSteps = []upstreamStep{taskState("failed", `,"error":{"code":-32000,"message":"disk full","data":{"secret":1}}`)}
	r := h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	if !strings.HasSuffix(string(r.JSON), `,"error":{"code":-32000,"message":"Gitea rejected the call (JSON-RPC -32000): disk full"}}`) {
		t.Fatalf("failed: %s", r.JSON)
	}
	h.up.taskSteps = []upstreamStep{taskState("cancelled", "")}
	r = h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	if !strings.Contains(string(r.JSON), `"status":"cancelled"`) {
		t.Fatalf("cancelled: %s", r.JSON)
	}
	if got := h.outcomes(t); !slices.Equal(got, []domain.CallOutcome{domain.OutcomeTask, domain.OutcomeUpstreamError, domain.OutcomeCancelled}) {
		t.Fatalf("rows %v", got)
	}
}

func TestTaskGetInputRequired(t *testing.T) {
	h, _, id := startTask(t)
	h.up.taskSteps = []upstreamStep{taskState("input_required", `,"inputRequests":{"q":{"method":"elicitation/create","params":{"message":"Which?"}}}`)}
	r := h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	if !strings.HasSuffix(string(r.JSON), `"pollIntervalMs":1000,"inputRequests":{"q":{"method":"elicitation/create","params":{"message":"Which?"}}}}`) {
		t.Fatalf("declared: %s", r.JSON)
	}
	// coordinator ruling 5: an input request the agent did not declare is the call's text
	undeclared := h.task(t, app.TaskGet, app.TaskCommand{TaskID: id, ClientCapabilities: json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`)})
	wantFailure(t, undeclared, "Gitea asked for input your client cannot provide.")
	if len(h.log.entries) != 1 {
		t.Fatalf("rows %d", len(h.log.entries))
	}
}

func TestTaskUpdateAndCancelAreRelayed(t *testing.T) {
	h, _, id := startTask(t)
	r := h.task(t, app.TaskUpdate, app.TaskCommand{TaskID: id, InputResponses: json.RawMessage(`{"q":{"action":"accept"}}`)})
	if r.Failure != nil || string(r.JSON) != `{}` {
		t.Fatalf("update %+v %s", r.Failure, r.JSON)
	}
	r = h.task(t, app.TaskCancel, app.TaskCommand{TaskID: id})
	if r.Failure != nil || string(r.JSON) != `{}` {
		t.Fatalf("cancel %+v %s", r.Failure, r.JSON)
	}
	if u, c := h.up.tasks[0], h.up.tasks[1]; u.method != "tasks/update" || u.params != `{"taskId":"up-7","inputResponses":{"q":{"action":"accept"}}}` ||
		c.method != "tasks/cancel" || c.params != `{"taskId":"up-7"}` {
		t.Fatalf("upstream requests %+v", h.up.tasks)
	}
	if len(h.log.entries) != 1 {
		t.Fatalf("rows %d", len(h.log.entries))
	}
}

func TestTaskOfAToolNoLongerUsableIsNotFound(t *testing.T) {
	h, _, id := startTask(t)
	delete(h.cat.tools, "gitea.create_issue")
	wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: id}))
	h.addTool("gitea", "create_issue")
	delete(h.cat.servers, "gitea")
	wantNotFound(t, h.task(t, app.TaskCancel, app.TaskCommand{TaskID: id}))
	if len(h.up.tasks) != 0 {
		t.Fatalf("upstream asked %d times", len(h.up.tasks))
	}
}

// tasks/* asks the catalog about the caller of this request, so an agent's task of a server outside
// its token's scope is not found, though the task is its account's.
func TestTaskOfAServerOutsideTheCallTokensScopeIsNotFound(t *testing.T) {
	h, _, id := startTask(t)
	h.cat.refuses = func(p app.Principal, ref string) bool {
		server, _, _ := strings.Cut(ref, ".")
		return p.Via == identity.ViaCallToken && !slices.Contains(p.Sections, server)
	}
	agent := identity.Principal{UserID: "u-alice", Role: identity.RoleMember, Via: identity.ViaCallToken, TokenID: "jkt", Sections: []string{"jira"}}
	for _, fn := range []func(context.Context, app.Deps, app.TaskCommand) (app.TaskReply, error){app.TaskGet, app.TaskUpdate, app.TaskCancel} {
		wantNotFound(t, h.task(t, fn, app.TaskCommand{Principal: agent, TaskID: id}))
	}
	if len(h.up.tasks) != 0 {
		t.Fatalf("upstream asked %d times", len(h.up.tasks))
	}
	agent.Sections = []string{"gitea"}
	if r := h.task(t, app.TaskCancel, app.TaskCommand{Principal: agent, TaskID: id}); r.Failure != nil {
		t.Fatalf("in scope: %+v", r.Failure)
	}
}

func TestForeignOrExpiredTaskIsNotFound(t *testing.T) {
	h, env, id := startTask(t)
	bob := identity.Principal{UserID: "u-bob", Role: identity.RoleMember, Via: identity.ViaToken, TokenID: "t-2"}
	wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{Principal: bob, TaskID: id}))
	wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: kernel.NewSecret("env-99")}))
	wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{}))
	inputEnv, _ := env.Seal(domain.PurposeInput, domain.InputState{UserID: "u-alice"}.Encode())
	wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: inputEnv}))
	wrongShape, _ := env.Seal(domain.PurposeTask, []byte(`{"v":1}`))
	wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: wrongShape}))
	h.d.Clock = kernel.FixedClock{T: epoch.Add(time.Minute)}
	wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: id}))
	h.d.Clock = kernel.FixedClock{T: epoch}
	h.d.Envelopes = nil
	wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: id}))
	if len(h.up.tasks) != 0 {
		t.Fatalf("upstream asked %d times", len(h.up.tasks))
	}
}

func TestTaskUpstreamFailures(t *testing.T) {
	cases := map[string]struct {
		step upstreamStep
		want string
	}{
		"rejected":   {upstreamStep{err: kernel.RejectedUpstreamError(-32000, "busy")}, "Gitea rejected the call (JSON-RPC -32000): busy"},
		"timeout":    {upstreamStep{err: kernel.NewUpstreamError(kernel.UpstreamTimeout)}, domain.TextTimeout("Gitea", 30000)},
		"malformed":  {upstreamStep{result: json.RawMessage(`{"status":"working"}`)}, "Gitea is unavailable."},
		"shared 401": {unauthorized(), domain.TextRejected("Gitea")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h, _, id := startTask(t)
			h.up.taskSteps = []upstreamStep{tc.step}
			if name == "shared 401" {
				h.cat.servers["gitea"].Auth = catalog.AuthMode{Kind: catalog.AuthSharedSecret, Header: "X-Key", Template: "{secret}"}
				h.cat.secrets["gitea"] = "k"
			}
			wantFailure(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: id}), tc.want)
		})
	}
	t.Run("task not found upstream", func(t *testing.T) {
		h, _, id := startTask(t)
		h.up.taskSteps = []upstreamStep{{err: kernel.RejectedUpstreamError(-32602, "Failed to retrieve task: Task not found")}}
		wantNotFound(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: id}))
	})
	t.Run("transport", func(t *testing.T) {
		h, _, id := startTask(t)
		h.up.taskSteps = []upstreamStep{{err: errors.New("bug")}}
		if _, err := app.TaskGet(context.Background(), h.d, app.TaskCommand{Principal: h.alice, TaskID: id}); err == nil {
			t.Fatal("an unexpected failure is an error")
		}
	})
	t.Run("shutdown", func(t *testing.T) {
		h, _, id := startTask(t)
		base, stop := context.WithCancel(context.Background())
		stop()
		h.d.BaseContext = base
		h.up.taskSteps = []upstreamStep{{wait: func(ctx context.Context) error { return ctx.Err() }}}
		wantFailure(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: id}), "Gitea is unavailable.")
	})
}

func TestTaskRequestCountsAgainstTheCallsInFlight(t *testing.T) {
	h, _, id := startTask(t)
	lim := &fakeLimiter{limit: 3, refuse: true}
	h.d.Concurrency = lim
	wantFailure(t, h.task(t, app.TaskGet, app.TaskCommand{TaskID: id}), domain.TextTooManyCalls(3))
	lim.refuse = false
	h.up.taskSteps = []upstreamStep{taskState("working", "")}
	_ = h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	if _, acquired, released := lim.counts(); acquired != 1 || released != 1 {
		t.Fatalf("slots %d/%d", acquired, released)
	}
}

func TestTaskCredentialsAndTheirFailures(t *testing.T) {
	h, _, id := startTask(t)
	h.cat.servers["gitea"].Auth = oauthAuth
	h.creds.results = []connections.CredentialResult{{Failure: connections.FailureNeedsConnection}}
	r := h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	if r.Failure == nil || !strings.Contains(r.Failure.Text, "https://mcp.example.com/connections") {
		t.Fatalf("%+v", r)
	}
	h.creds.err = errors.New("store")
	if _, err := app.TaskGet(context.Background(), h.d, app.TaskCommand{Principal: h.alice, TaskID: id}); err == nil {
		t.Fatal("a store error is an error")
	}
}

func TestTaskUpstream401RefreshesOnce(t *testing.T) {
	h, _, id := startTask(t)
	h.cat.servers["gitea"].Auth = oauthAuth
	h.creds.results = []connections.CredentialResult{{Secret: kernel.NewSecret("old")}, {Secret: kernel.NewSecret("new")}}
	h.up.taskSteps = []upstreamStep{unauthorized(), taskState("working", "")}
	r := h.task(t, app.TaskGet, app.TaskCommand{TaskID: id})
	if r.Failure != nil {
		t.Fatalf("%+v", r.Failure)
	}
	if len(h.up.tasks) != 2 || h.up.tasks[1].target.Headers["Authorization"].Reveal() != "Bearer new" || !h.creds.calls[len(h.creds.calls)-1].force {
		t.Fatalf("requests %+v", h.up.tasks)
	}
}

func TestTaskRequestErrorsOfTheCatalog(t *testing.T) {
	h, _, id := startTask(t)
	h.cat.toolErr = errors.New("db")
	if _, err := app.TaskGet(context.Background(), h.d, app.TaskCommand{Principal: h.alice, TaskID: id}); err == nil {
		t.Fatal("tool lookup")
	}
	h.cat.toolErr = nil
	h.cat.serverErr = errors.New("db")
	if _, err := app.TaskGet(context.Background(), h.d, app.TaskCommand{Principal: h.alice, TaskID: id}); err == nil {
		t.Fatal("server lookup")
	}
	h.cat.serverErr = nil
	h.cat.onServerFor = func() { panic("boom") }
	if _, err := app.TaskGet(context.Background(), h.d, app.TaskCommand{Principal: h.alice, TaskID: id}); err == nil || strings.Contains(err.Error(), "boom") {
		t.Fatalf("panic: %v", err)
	}
}
