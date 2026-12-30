package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

const agentRef = "extractor.extract-content"

// fakeBridge answers AgentToken: its steps in order, the last repeats; none means a token that
// lives a minute from the clock's now.
type fakeBridge struct {
	clock    *agentClock
	steps    []bridgeStep
	requests []identity.AgentTokenRequest
}

type bridgeStep struct {
	res  identity.AgentTokenResult
	err  error
	wait func(ctx context.Context) error
}

func (b *fakeBridge) AgentToken(ctx context.Context, r identity.AgentTokenRequest) (identity.AgentTokenResult, error) {
	b.requests = append(b.requests, r)
	n := len(b.requests)
	if len(b.steps) > 0 {
		s := b.steps[min(n-1, len(b.steps)-1)]
		if s.wait != nil {
			if err := s.wait(ctx); err != nil {
				return identity.AgentTokenResult{}, err
			}
		}
		if s.err != nil || s.res.Refusal != "" {
			return s.res, s.err
		}
	}
	suffix := strconv.Itoa(n)
	return identity.AgentTokenResult{
		Token: kernel.NewSecret("t1-" + suffix), JTI: "jti-" + suffix, DelegationID: "dlg-1",
		ExpiresAt: b.clock.Now().Add(time.Minute),
	}, nil
}

func refusal(kind identity.BridgeRefusalKind) bridgeStep {
	return bridgeStep{res: identity.AgentTokenResult{Refusal: kind}}
}

type agentStep struct {
	body string
	err  error
}

// fakeAgents answers Call: its steps in order, the last repeats.
type fakeAgents struct {
	steps []agentStep
	calls []app.AgentCall
}

func (a *fakeAgents) Call(_ context.Context, c app.AgentCall) ([]byte, error) {
	a.calls = append(a.calls, c)
	if len(a.steps) == 0 {
		return []byte(taskReply("TASK_STATE_COMPLETED", "done")), nil
	}
	s := a.steps[min(len(a.calls)-1, len(a.steps)-1)]
	return []byte(s.body), s.err
}

type fakeTracing struct{}

const (
	ownTxn      = "0af7651916cd43dd8448eb211c80319c"
	ownParent   = "00-" + ownTxn + "-b7ad6b7169203331-01"
	clientTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
)

func (fakeTracing) NewTrace() (string, string) { return ownTxn, ownParent }

// agentClock moves only when the fake Sleep (or a test) moves it.
type agentClock struct{ t time.Time }

func (c *agentClock) Now() time.Time { return c.t }

type agentHarness struct {
	*harness
	bridge *fakeBridge
	agents *fakeAgents
	time   *agentClock
	slept  []time.Duration
	server *catalog.ServerCallTarget
}

func newAgentHarness() *agentHarness {
	h := &agentHarness{harness: newHarness(), time: &agentClock{t: epoch}, agents: &fakeAgents{}}
	h.bridge = &fakeBridge{clock: h.time}
	h.server = h.addServer("extractor", "Extractor", catalog.AuthMode{Kind: catalog.AuthNone}, nil)
	h.server.URL, h.server.Kind, h.server.AgentID, h.server.Protocol = "https://agent.example.com/a2a", catalog.KindA2A, "agent-x", "1.0"
	h.addTool("extractor", "extract-content")
	h.clock = h.time
	h.rebuild()
	h.d.PublicURL = "https://gw.example/"
	h.d.Bridge, h.d.Agents, h.d.Tracing = h.bridge, h.agents, fakeTracing{}
	h.d.Sleep = func(_ context.Context, d time.Duration) error {
		h.slept = append(h.slept, d)
		h.time.t = h.time.t.Add(d)
		return nil
	}
	return h
}

func (h *agentHarness) ask(t *testing.T, args string) domain.ToolResult {
	t.Helper()
	res, err := h.call(context.Background(), agentRef, args)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func taskReply(state, text string) string {
	return `{"jsonrpc":"2.0","id":1,"result":{"task":{"id":"task-1","status":{"state":"` + state + `"},"artifacts":[{"parts":[{"text":"` + text + `"}]}]}}}`
}

func (h *agentHarness) nothingUpstream(t *testing.T) {
	t.Helper()
	if len(h.up.calls) != 0 || len(h.creds.calls) != 0 {
		t.Fatalf("an MCP request or a credential for an agent: %+v %+v", h.up.calls, h.creds.calls)
	}
}

func TestCallAgentNeedsDelegationLink(t *testing.T) {
	h := newAgentHarness()
	h.server.DailyLimit = ip(5)
	h.bridge.steps = []bridgeStep{refusal(identity.RefusalNeedsDelegation)}
	res := h.ask(t, `{"text":"hi"}`)
	wantText(t, res, domain.TextNeedsDelegation("Extractor", "https://gw.example/delegate/extractor"))
	e := h.wantOneRow(t, domain.OutcomeDeniedNeedsDelegation)
	if e.Txn != ownTxn || e.JTI != "" || len(h.quota.requests) != 0 || len(h.agents.calls) != 0 {
		t.Fatalf("entry %+v, quota %v, agent calls %d", e, h.quota.requests, len(h.agents.calls))
	}
	h.nothingUpstream(t)
}

func TestCallAgentRefusalTexts(t *testing.T) {
	link := "https://gw.example/delegate/extractor"
	confirm := "https://registry.example/confirm/1"
	cases := []struct {
		kind    identity.BridgeRefusalKind
		outcome domain.CallOutcome
		text    string
	}{
		{identity.RefusalNeedsDelegation, domain.OutcomeDeniedNeedsDelegation, domain.TextNeedsDelegation("Extractor", link)},
		{identity.RefusalForgetDelegation, domain.OutcomeDeniedNeedsDelegation, domain.TextNeedsDelegation("Extractor", link)},
		{identity.RefusalNeedsConfirmation, domain.OutcomeDeniedNeedsConfirmation, domain.TextNeedsConfirmation("Extractor", confirm)},
		{identity.RefusalConsentDenied, domain.OutcomeDeniedNeedsDelegation, domain.TextConsentDenied("Extractor", link)},
		{identity.RefusalCardPending, domain.OutcomeDeniedAgentRefused, domain.TextBridgeCardPending("Extractor")},
		{identity.RefusalNoRegistryAccess, domain.OutcomeDeniedAgentRefused, domain.TextNoRegistryAccess("Extractor")},
		{identity.RefusalAgentUnavailable, domain.OutcomeTransportError, domain.TextTransport("Extractor")},
		{identity.RefusalTemporary, domain.OutcomeTransportError, domain.TextTemporarilyUnavailable("Extractor")},
	}
	for _, c := range cases {
		t.Run(string(c.kind), func(t *testing.T) {
			h := newAgentHarness()
			h.server.DailyLimit = ip(5)
			step := refusal(c.kind)
			step.res.ConfirmationURI = confirm
			h.bridge.steps = []bridgeStep{step}
			wantText(t, h.ask(t, `{"text":"hi"}`), c.text)
			h.wantOneRow(t, c.outcome)
			if len(h.quota.requests) != 0 || len(h.agents.calls) != 0 {
				t.Fatal("a refusal spent quota or reached the agent")
			}
			h.nothingUpstream(t)
		})
	}
}

func TestCallAgentUnknownRefusalAndTokenFailureAreUnexpected(t *testing.T) {
	for name, step := range map[string]bridgeStep{
		"unknown refusal": refusal("something_new"),
		"store failure":   {err: errors.New("db down")},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAgentHarness()
			h.bridge.steps = []bridgeStep{step}
			if _, err := h.call(context.Background(), agentRef, `{"text":"hi"}`); err == nil {
				t.Fatal("want an error")
			}
			if e := h.wantOneRow(t, domain.OutcomeTransportError); e.Txn != ownTxn {
				t.Fatalf("entry %+v", e)
			}
		})
	}
}

func TestCallAgentSendsTextAndData(t *testing.T) {
	h := newAgentHarness()
	res := h.ask(t, `{"text":"read <this>","data":{"url":"https://a.example/x"}}`)
	if res.IsError != nil || string(res.Content) != `[{"type":"text","text":"done"}]` {
		t.Fatalf("answer %s", res.JSON())
	}
	wantReq := identity.AgentTokenRequest{UserID: "u-alice", Server: "extractor", AgentID: "agent-x", Skill: "extract-content", Txn: ownTxn, Traceparent: ownParent}
	if !reflect.DeepEqual(h.bridge.requests, []identity.AgentTokenRequest{wantReq}) {
		t.Fatalf("token requests %+v", h.bridge.requests)
	}
	c := h.agents.calls[0]
	messageID := "0af76519-16cd-43dd-8448-eb211c80319c"
	want := domain.A2ASendBody(domain.A2AV1, messageID, "read <this>", json.RawMessage(`{"url":"https://a.example/x"}`))
	if string(c.Body) != string(want) {
		t.Fatalf("body %s, want %s", c.Body, want)
	}
	if c.URL != "https://agent.example.com/a2a" || c.Dialect != domain.A2AV1 || c.Token.Reveal() != "t1-1" ||
		c.Traceparent != ownParent || c.Timeout != 30*time.Second || c.MaxResponseBytes != 20<<20 {
		t.Fatalf("call %+v", c)
	}
	h.wantOneRow(t, domain.OutcomeOK)
	h.nothingUpstream(t)
}

func TestCallAgentSpeaksTheCardsOldDialect(t *testing.T) {
	h := newAgentHarness()
	h.server.Protocol = "0.3"
	h.agents.steps = []agentStep{{body: `{"jsonrpc":"2.0","id":1,"result":{"kind":"message","parts":[{"kind":"text","text":"ok"}]}}`}}
	res := h.ask(t, `{"text":"hi"}`)
	if string(res.Content) != `[{"type":"text","text":"ok"}]` || h.agents.calls[0].Dialect != domain.A2AV03 ||
		!strings.Contains(string(h.agents.calls[0].Body), `"message/send"`) {
		t.Fatalf("answer %s, call %+v", res.JSON(), h.agents.calls[0])
	}
}

func TestCallAgentPollsUntilCompleted(t *testing.T) {
	h := newAgentHarness()
	h.agents.steps = []agentStep{
		{body: taskReply("TASK_STATE_SUBMITTED", "")},
		{body: taskReply("TASK_STATE_WORKING", "")},
		{body: taskReply("TASK_STATE_WORKING", "")},
		{body: taskReply("TASK_STATE_WORKING", "")},
		{body: taskReply("TASK_STATE_FAILED", "")},
	}
	res := h.ask(t, `{"text":"hi"}`)
	if res.IsError == nil || !*res.IsError {
		t.Fatalf("answer %s", res.JSON())
	}
	h.wantOneRow(t, domain.OutcomeUpstreamError)
	want := []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 5 * time.Second}
	if !reflect.DeepEqual(h.slept, want) || len(h.agents.calls) != 5 || len(h.bridge.requests) != 1 {
		t.Fatalf("slept %v, %d calls, %d tokens", h.slept, len(h.agents.calls), len(h.bridge.requests))
	}
	for _, c := range h.agents.calls[1:] {
		if string(c.Body) != string(domain.A2AGetTaskBody(domain.A2AV1, "task-1")) || c.URL != h.server.URL {
			t.Fatalf("poll %+v", c)
		}
	}
}

func TestCallAgentReexchangesExpiringToken(t *testing.T) {
	h := newAgentHarness()
	h.server.TimeoutMs = 120000
	h.agents.steps = []agentStep{{body: taskReply("TASK_STATE_WORKING", "")}}
	for range 14 {
		h.agents.steps = append(h.agents.steps, agentStep{body: taskReply("TASK_STATE_WORKING", "")})
	}
	h.agents.steps = append(h.agents.steps, agentStep{body: taskReply("TASK_STATE_COMPLETED", "done")})
	h.ask(t, `{"text":"hi"}`)
	e := h.wantOneRow(t, domain.OutcomeOK)
	if len(h.bridge.requests) != 2 || h.bridge.requests[0] != h.bridge.requests[1] {
		t.Fatalf("token requests %+v", h.bridge.requests)
	}
	first, last := h.agents.calls[0], h.agents.calls[len(h.agents.calls)-1]
	if first.Token.Reveal() != "t1-1" || last.Token.Reveal() != "t1-2" || e.JTI != "jti-1" {
		t.Fatalf("tokens %s then %s, jti %s", first.Token.Reveal(), last.Token.Reveal(), e.JTI)
	}
}

func TestCallAgentRefusedReexchangeEndsTheCall(t *testing.T) {
	h := newAgentHarness()
	h.server.TimeoutMs = 120000
	h.bridge.steps = []bridgeStep{{}, refusal(identity.RefusalNeedsDelegation)}
	h.agents.steps = []agentStep{{body: taskReply("TASK_STATE_WORKING", "")}}
	wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextNeedsDelegation("Extractor", "https://gw.example/delegate/extractor"))
	h.wantOneRow(t, domain.OutcomeDeniedNeedsDelegation)
}

func TestCallAgentRetriesOnce401(t *testing.T) {
	unauthorized := agentStep{err: kernel.NewUpstreamError(kernel.UpstreamUnauthorized)}
	t.Run("then answers", func(t *testing.T) {
		h := newAgentHarness()
		h.agents.steps = []agentStep{unauthorized, {body: taskReply("TASK_STATE_COMPLETED", "done")}}
		h.ask(t, `{"text":"hi"}`)
		h.wantOneRow(t, domain.OutcomeOK)
		if len(h.bridge.requests) != 2 || h.bridge.requests[0] != h.bridge.requests[1] || h.agents.calls[1].Token.Reveal() != "t1-2" ||
			string(h.agents.calls[0].Body) != string(h.agents.calls[1].Body) || h.agents.calls[1].URL != h.server.URL {
			t.Fatalf("tokens %+v, calls %+v", h.bridge.requests, h.agents.calls)
		}
	})
	t.Run("twice", func(t *testing.T) {
		h := newAgentHarness()
		h.agents.steps = []agentStep{unauthorized}
		// An agent has no server key: the credential is the person's token from the registry.
		wantText(t, h.ask(t, `{"text":"hi"}`), "Extractor did not accept the token mcp-registry got for you from the agents registry. Try again later or ask your administrator.")
		h.wantOneRow(t, domain.OutcomeTransportError)
		if len(h.agents.calls) != 2 || len(h.bridge.requests) != 2 {
			t.Fatalf("%d calls, %d tokens", len(h.agents.calls), len(h.bridge.requests))
		}
	})
	t.Run("no second token", func(t *testing.T) {
		h := newAgentHarness()
		h.bridge.steps = []bridgeStep{{}, refusal(identity.RefusalTemporary)}
		h.agents.steps = []agentStep{unauthorized}
		wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextTemporarilyUnavailable("Extractor"))
		if len(h.agents.calls) != 1 {
			t.Fatalf("%d calls", len(h.agents.calls))
		}
	})
}

func TestCallAgentFailures(t *testing.T) {
	status := func(code int) error {
		return &kernel.UpstreamError{Kind: kernel.UpstreamRejected, Rejection: &kernel.UpstreamRejection{Code: code}}
	}
	cases := []struct {
		name    string
		step    agentStep
		outcome domain.CallOutcome
		text    string
	}{
		{"403", agentStep{err: status(403)}, domain.OutcomeUpstreamError, "Extractor refused the call (HTTP 403)."},
		{"rejected without a status", agentStep{err: kernel.NewUpstreamError(kernel.UpstreamRejected)}, domain.OutcomeTransportError, domain.TextTransport("Extractor")},
		{"rejected with status zero", agentStep{err: status(0)}, domain.OutcomeTransportError, domain.TextTransport("Extractor")},
		// The client reports 429 and 5xx, 503 among them, and a refused address as transport.
		{"503", agentStep{err: kernel.NewUpstreamError(kernel.UpstreamTransport)}, domain.OutcomeTransportError, domain.TextTransport("Extractor")},
		{"timeout", agentStep{err: kernel.NewUpstreamError(kernel.UpstreamTimeout)}, domain.OutcomeTimeout, domain.TextTimeout("Extractor", 30000)},
		{"too large", agentStep{err: kernel.NewUpstreamError(kernel.UpstreamTooLarge)}, domain.OutcomeTransportError, domain.TextTooLarge("Extractor", 20<<20)},
		{"JSON-RPC error", agentStep{body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"secret detail"}}`}, domain.OutcomeUpstreamError, "Extractor rejected the call (JSON-RPC -32602)."},
		{"malformed", agentStep{body: `<html>`}, domain.OutcomeTransportError, domain.TextTransport("Extractor")},
		{"unknown task state", agentStep{body: taskReply("TASK_STATE_PAUSED", "")}, domain.OutcomeTransportError, domain.TextTransport("Extractor")},
		{"asks input", agentStep{body: taskReply("TASK_STATE_INPUT_REQUIRED", "")}, domain.OutcomeUpstreamError, domain.TextAgentAsksInput("Extractor")},
		{"asks auth", agentStep{body: taskReply("TASK_STATE_AUTH_REQUIRED", "")}, domain.OutcomeUpstreamError, domain.TextAgentAsksInput("Extractor")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newAgentHarness()
			h.agents.steps = []agentStep{c.step}
			wantText(t, h.ask(t, `{"text":"hi"}`), c.text)
			h.wantOneRow(t, c.outcome)
			if len(h.agents.calls) != 1 {
				t.Fatalf("%d calls", len(h.agents.calls))
			}
		})
	}
}

func TestCallAgentUnexpectedFailureIsAnError(t *testing.T) {
	h := newAgentHarness()
	h.agents.steps = []agentStep{{err: errors.New("bug")}}
	if _, err := h.call(context.Background(), agentRef, `{"text":"hi"}`); err == nil {
		t.Fatal("want an error")
	}
	h.wantOneRow(t, domain.OutcomeTransportError)
}

func TestCallAgentTimesOut(t *testing.T) {
	t.Run("a task that never ends", func(t *testing.T) {
		h := newAgentHarness()
		h.server.TimeoutMs = 10000
		h.agents.steps = []agentStep{{body: taskReply("TASK_STATE_WORKING", "")}}
		wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextTimeout("Extractor", 10000))
		h.wantOneRow(t, domain.OutcomeTimeout)
		want := []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 2 * time.Second}
		if !reflect.DeepEqual(h.slept, want) || h.agents.calls[1].Timeout != 9*time.Second {
			t.Fatalf("slept %v, second call %v", h.slept, h.agents.calls[1].Timeout)
		}
	})
	t.Run("the registry used the whole time", func(t *testing.T) {
		h := newAgentHarness()
		h.bridge.steps = []bridgeStep{{wait: func(context.Context) error { h.time.t = h.time.t.Add(time.Minute); return nil }}}
		wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextTimeout("Extractor", 30000))
		h.wantOneRow(t, domain.OutcomeTimeout)
		if len(h.agents.calls) != 0 {
			t.Fatal("the agent was called past the deadline")
		}
	})
	t.Run("the deadline cuts the token request", func(t *testing.T) {
		h := newAgentHarness()
		h.server.TimeoutMs = 1
		h.bridge.steps = []bridgeStep{{wait: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}}
		wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextTimeout("Extractor", 1))
		h.wantOneRow(t, domain.OutcomeTimeout)
	})
}

func TestCallAgentEndsOnShutdownWhileWaiting(t *testing.T) {
	h := newAgentHarness()
	base, stop := context.WithCancel(context.Background())
	h.d.BaseContext, h.d.Sleep = base, nil
	h.agents.steps = []agentStep{{body: taskReply("TASK_STATE_WORKING", "")}}
	h.bridge.steps = []bridgeStep{{wait: func(context.Context) error { stop(); return nil }}}
	wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextTransport("Extractor"))
	h.wantOneRow(t, domain.OutcomeTransportError)
}

func TestCallAgentLogRow(t *testing.T) {
	h := newAgentHarness()
	h.alice.Via, h.alice.TokenID = identity.ViaOAuth, "grant-1"
	h.alice.Client = &identity.MCPClient{ID: "https://client.example/app.json", Name: "Claude Code"}
	tc, ok := kernel.ParseTraceContext("00-"+clientTrace+"-00f067aa0ba902b7-01", "")
	if !ok {
		t.Fatal("bad traceparent")
	}
	ctx := kernel.WithTraceContext(context.Background(), tc)
	if _, err := h.call(ctx, agentRef, `{"text":"hi"}`); err != nil {
		t.Fatal(err)
	}
	want := app.CallLogEntry{
		UserID: "u-alice", Server: "extractor", Tool: "extract-content", StartedAt: epoch, Outcome: domain.OutcomeOK,
		Txn: ownTxn, ParentTraceID: clientTrace, JTI: "jti-1", DelegationID: "dlg-1",
		MCPClientID: "https://client.example/app.json", MCPClientName: "Claude Code",
	}
	if e := h.wantOneRow(t, domain.OutcomeOK); !reflect.DeepEqual(e, want) {
		t.Fatalf("entry %+v, want %+v", e, want)
	}
	if h.bridge.requests[0].Txn != ownTxn || h.bridge.requests[0].Traceparent != ownParent || h.agents.calls[0].Traceparent != ownParent {
		t.Fatal("the client's trace was used for the call")
	}
}

func TestCallAgentSharesThePersonsLimits(t *testing.T) {
	t.Run("daily limit", func(t *testing.T) {
		h := newAgentHarness()
		h.server.DailyLimit = ip(1)
		h.ask(t, `{"text":"hi"}`)
		res := h.ask(t, `{"text":"hi"}`)
		if text, ok := isErrText(res); !ok || !strings.HasPrefix(text, "Daily limit for Extractor reached.") {
			t.Fatalf("answer %s", res.JSON())
		}
		if len(h.agents.calls) != 1 || h.quota.requests[0].UserID != "u-alice" || h.log.entries[1].Outcome != domain.OutcomeDeniedQuota {
			t.Fatalf("calls %d, quota %+v", len(h.agents.calls), h.quota.requests)
		}
		// A call over the limit costs no exchange and issues no token.
		if len(h.bridge.requests) != 1 {
			t.Fatalf("%d token requests, want only the first call's", len(h.bridge.requests))
		}
	})
	t.Run("a store failure of the limit", func(t *testing.T) {
		h := newAgentHarness()
		h.server.DailyLimit = ip(1)
		h.quota.err = errors.New("db down")
		if _, err := h.call(context.Background(), agentRef, `{"text":"hi"}`); err == nil {
			t.Fatal("want an error")
		}
	})
	t.Run("calls in flight", func(t *testing.T) {
		h := newAgentHarness()
		h.d.Concurrency = &fakeLimiter{refuse: true, limit: 2}
		wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextTooManyCalls(2))
		if len(h.bridge.requests) != 0 {
			t.Fatal("the registry was asked")
		}
	})
}

// The catalog alone judges access; a refusal of it reaches neither the registry nor the agent. It
// covers an admin outside the server's groups and one outside the tool's own rule.
func TestCallAgentNotFoundForAdminOutsideGroups(t *testing.T) {
	h := newAgentHarness()
	h.alice.Role = identity.RoleAdmin
	h.cat.refuses = func(app.Principal, string) bool { return true }
	wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextNotFound(agentRef))
	h.wantOneRow(t, domain.OutcomeDeniedNotFound)
	if len(h.bridge.requests) != 0 || len(h.agents.calls) != 0 {
		t.Fatal("something was asked")
	}
}

func TestCallAgentInvalidArgs(t *testing.T) {
	t.Run("the schema", func(t *testing.T) {
		h := newAgentHarness()
		h.val.bad = &app.ArgsCheck{Path: "/", Message: "text is required"}
		h.ask(t, `{}`)
		h.wantOneRow(t, domain.OutcomeDeniedInvalidArgs)
		if len(h.bridge.requests) != 0 || len(h.agents.calls) != 0 {
			t.Fatal("something was sent")
		}
	})
	// The validator is advisory, so the branch refuses what it cannot send.
	for _, args := range []string{`{}`, `{"text":""}`, `{"text":5}`, `[1]`} {
		t.Run(args, func(t *testing.T) {
			h := newAgentHarness()
			res := h.ask(t, args)
			if text, ok := isErrText(res); !ok || !strings.HasPrefix(text, "Invalid arguments at /text") {
				t.Fatalf("answer %s", res.JSON())
			}
			h.wantOneRow(t, domain.OutcomeDeniedInvalidArgs)
			if len(h.bridge.requests) != 0 || len(h.agents.calls) != 0 {
				t.Fatal("something was sent")
			}
		})
	}
}

// Until the composition wires the bridge an agent gets nothing, above all no MCP request.
func TestCallAgentWithoutTheBridgeSendsNothing(t *testing.T) {
	for name, unset := range map[string]func(*app.Deps){
		"bridge":  func(d *app.Deps) { d.Bridge = nil },
		"agents":  func(d *app.Deps) { d.Agents = nil },
		"tracing": func(d *app.Deps) { d.Tracing = nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newAgentHarness()
			unset(&h.d)
			wantText(t, h.ask(t, `{"text":"hi"}`), domain.TextTransport("Extractor"))
			h.wantOneRow(t, domain.OutcomeTransportError)
			h.nothingUpstream(t)
		})
	}
}

// No task of an agent is ever issued; a taskId that names one reaches nothing.
func TestTaskOfAnAgentServerIsNotFound(t *testing.T) {
	h := newAgentHarness()
	env := &fakeEnvelopes{}
	h.d.Envelopes = env
	handle := domain.TaskHandle{UserID: "u-alice", Server: "extractor", Tool: "extract-content", UpstreamTaskID: kernel.NewSecret("x"), ExpiresAt: epoch.Add(time.Hour)}
	id, err := env.Seal(domain.PurposeTask, handle.Encode())
	if err != nil {
		t.Fatal(err)
	}
	reply := h.task(t, app.TaskGet, app.TaskCommand{Principal: h.alice, TaskID: id})
	if reply.Failure == nil || !reply.Failure.NotFound || len(h.up.tasks) != 0 {
		t.Fatalf("reply %+v, upstream %+v", reply, h.up.tasks)
	}
}
