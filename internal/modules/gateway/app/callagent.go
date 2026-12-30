package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// call_tool of an a2a server: the person's token for the agent from identity, then A2A
// SendMessage and, while the task runs, GetTask. Nothing of MCP is ever sent there.

// tokenMargin is how long a token must still live for a poll to be sent with it.
const tokenMargin = 5 * time.Second

// pollDelays are the waits before each GetTask; the last repeats.
var pollDelays = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second}

// bridgeLog is what the call log keeps of a call to an agent beyond every call's fields. txn is
// empty while the call has not got to the agent branch.
type bridgeLog struct {
	txn, parentTraceID, jti, delegationID, clientID, clientName string
}

// into overrides who and which trace with the call's own: no actor (the person calls), and never
// the MCP client's trace as txn.
func (b bridgeLog) into(e *CallLogEntry) {
	if b.txn == "" {
		return
	}
	e.ActorID, e.ActorChain = "", nil
	e.Txn, e.ParentTraceID, e.JTI, e.DelegationID = b.txn, b.parentTraceID, b.jti, b.delegationID
	e.MCPClientID, e.MCPClientName = b.clientID, b.clientName
}

// agentCall is one call_tool to an agent. Its methods answer a nil *ended to go on.
type agentCall struct {
	d           Deps
	server      *catalog.ServerCallTarget
	log         *bridgeLog
	request     identity.AgentTokenRequest
	token       identity.AgentTokenResult
	dialect     domain.A2ADialect
	deadline    time.Time
	reexchanged bool // the one retry after a 401 is spent
}

// callAgent runs the tool of an a2a server. The server's timeout, from start, bounds the whole
// call: the tokens, the requests and the waits between them.
func callAgent(ctx context.Context, d Deps, c CallToolCommand, server *catalog.ServerCallTarget, tool catalog.ToolView, args json.RawMessage, start time.Time, log *bridgeLog) (ended, error) {
	if d.Bridge == nil || d.Agents == nil || d.Tracing == nil {
		return failed(domain.OutcomeTransportError, domain.TextTransport(server.Name)), nil
	}
	txn, traceparent := d.Tracing.NewTrace()
	log.txn = txn
	if tc, ok := kernel.TraceContextOf(ctx); ok {
		log.parentTraceID = tc.TraceID()
	}
	if client := c.Principal.Client; client != nil {
		log.clientID, log.clientName = domain.BoundName(client.ID), domain.BoundName(client.Name)
	}
	a := &agentCall{
		d: d, server: server, log: log,
		request: identity.AgentTokenRequest{
			UserID: c.Principal.UserID, Server: server.Slug, AgentID: server.AgentID, Skill: tool.Name,
			Txn: txn, Traceparent: traceparent,
		},
		dialect:  domain.A2ADialectOf(server.Protocol),
		deadline: start.Add(time.Duration(server.TimeoutMs) * time.Millisecond),
	}
	// The validator is advisory: what cannot be sent is refused here too.
	body := sendBody(a.dialect, messageID(txn), args)
	if body == nil {
		return failed(domain.OutcomeDeniedInvalidArgs, domain.TextInvalidArguments(c.Ref, "/text", "a non-empty string is required")), nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(server.TimeoutMs)*time.Millisecond)
	defer cancel()
	// Over the limit the registry is not asked: no exchange, no token issued. The unit is counted
	// only once there is a token, so a refusal of the registry spends nothing.
	if end, err := quota(ctx, d, server, c.Principal.UserID, d.Quota.Fits); end != nil || err != nil {
		return deniedOr(end), err
	}
	if end, err := a.exchange(ctx); end != nil || err != nil {
		return deniedOr(end), err
	}
	if end, err := spendQuota(ctx, d, server, c.Principal.UserID); end != nil || err != nil {
		return deniedOr(end), err
	}
	reply, end, err := a.send(ctx, body)
	if end != nil || err != nil {
		return deniedOr(end), err
	}
	return a.await(ctx, reply)
}

// sendBody is the message of the arguments, nil when they hold no text.
func sendBody(dialect domain.A2ADialect, id string, args json.RawMessage) []byte {
	var fields map[string]json.RawMessage
	var text string
	if json.Unmarshal(args, &fields) != nil || json.Unmarshal(fields["text"], &text) != nil || text == "" {
		return nil
	}
	return domain.A2ASendBody(dialect, id, text, fields["data"])
}

// messageID is the call's trace id written as a UUID: one message per call, the same on a retry.
func messageID(txn string) string {
	if len(txn) != 32 {
		return txn
	}
	return txn[:8] + "-" + txn[8:12] + "-" + txn[12:16] + "-" + txn[16:20] + "-" + txn[20:]
}

// exchange gets a token of this call. The log keeps the first one's jti and delegation.
func (a *agentCall) exchange(ctx context.Context) (*ended, error) {
	token, err := a.d.Bridge.AgentToken(ctx, a.request)
	switch {
	case err != nil && ctx.Err() != nil:
		return a.cut(ctx), nil
	case err != nil:
		return nil, err
	case token.Refusal != "":
		end, err := a.refused(token)
		if err != nil {
			return nil, err
		}
		return &end, nil
	}
	a.token = token
	if a.log.jti == "" {
		a.log.jti, a.log.delegationID = token.JTI, token.DelegationID
	}
	return nil, nil
}

// refused is the answer for a token there is none of. An unknown kind is an error: never guess
// what a new one means to the person.
func (a *agentCall) refused(token identity.AgentTokenResult) (ended, error) {
	name, link := a.server.Name, publicURL(a.d)+"/delegate/"+a.server.Slug
	switch token.Refusal {
	case identity.RefusalNeedsDelegation, identity.RefusalForgetDelegation:
		return failed(domain.OutcomeDeniedNeedsDelegation, domain.TextNeedsDelegation(name, link)), nil
	case identity.RefusalConsentDenied:
		return failed(domain.OutcomeDeniedNeedsDelegation, domain.TextConsentDenied(name, link)), nil
	case identity.RefusalNeedsConfirmation:
		return failed(domain.OutcomeDeniedNeedsConfirmation, domain.TextNeedsConfirmation(name, token.ConfirmationURI)), nil
	case identity.RefusalCardPending:
		return failed(domain.OutcomeDeniedAgentRefused, domain.TextBridgeCardPending(name)), nil
	case identity.RefusalNoRegistryAccess:
		return failed(domain.OutcomeDeniedAgentRefused, domain.TextNoRegistryAccess(name)), nil
	case identity.RefusalAgentUnavailable:
		return failed(domain.OutcomeTransportError, domain.TextTransport(name)), nil
	case identity.RefusalTemporary:
		return failed(domain.OutcomeTransportError, domain.TextTemporarilyUnavailable(name)), nil
	}
	return ended{}, fmt.Errorf("gateway: unknown bridge refusal %q", string(token.Refusal))
}

// cut is the answer of a call whose context ended: its own deadline, else the shutdown.
func (a *agentCall) cut(ctx context.Context) *ended {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return a.timedOut()
	}
	e := failed(domain.OutcomeTransportError, domain.TextTransport(a.server.Name))
	return &e
}

func (a *agentCall) timedOut() *ended {
	e := failed(domain.OutcomeTimeout, domain.TextTimeout(a.server.Name, a.server.TimeoutMs))
	return &e
}

// send is one request to the address in effect (the target's, never one of a card read now), with
// the one retry of the call after a 401.
func (a *agentCall) send(ctx context.Context, body []byte) (domain.AgentReply, *ended, error) {
	var none domain.AgentReply
	for {
		remaining := a.deadline.Sub(a.d.Clock.Now())
		if remaining <= 0 {
			return none, a.timedOut(), nil
		}
		answer, err := a.d.Agents.Call(ctx, AgentCall{
			URL: a.server.URL, Dialect: a.dialect, Token: a.token.Token, Traceparent: a.request.Traceparent,
			Body: body, Timeout: remaining, MaxResponseBytes: a.d.MaxResponseBytes,
		})
		if err == nil {
			return a.parse(answer)
		}
		ue, isUpstream := kernel.AsUpstreamError(err)
		switch {
		case !isUpstream && ctx.Err() != nil:
			return none, a.cut(ctx), nil
		case !isUpstream:
			return none, nil, err
		}
		kernel.MetricsOr(a.d.Metrics).UpstreamError(a.server.Slug, string(ue.Kind))
		var end ended
		switch {
		case ue.Kind == kernel.UpstreamUnauthorized && !a.reexchanged:
			a.reexchanged = true
			if refused, err := a.exchange(ctx); refused != nil || err != nil {
				return none, refused, err
			}
			continue
		case ue.Kind == kernel.UpstreamUnauthorized:
			end = failed(domain.OutcomeTransportError, domain.TextAgentUnauthorized(a.server.Name))
		case ue.Kind == kernel.UpstreamRejected && (ue.Rejection == nil || ue.Rejection.Code == 0):
			// Never a JSON-RPC text for what the client did not get from the agent.
			end = failed(domain.OutcomeTransportError, domain.TextTransport(a.server.Name))
		case ue.Kind == kernel.UpstreamRejected:
			// An HTTP status, not a JSON-RPC code.
			end = failed(domain.OutcomeUpstreamError, domain.TextAgentRefused(a.server.Name, ue.Rejection.Code))
		default:
			end = upstreamFailure(a.d, a.server, ue)
		}
		return none, &end, nil
	}
}

func (a *agentCall) parse(answer []byte) (domain.AgentReply, *ended, error) {
	reply, err := domain.ParseA2AReply(a.dialect, answer)
	var end ended
	switch {
	case err != nil:
		end = failed(domain.OutcomeTransportError, domain.TextTransport(a.server.Name))
	case reply.RPCErrorCode != nil:
		// The agent's message is not passed on: ParseA2AReply reads the code only.
		end = failed(domain.OutcomeUpstreamError, domain.TextUpstreamRejected(a.server.Name, kernel.UpstreamRejection{Code: *reply.RPCErrorCode}))
	default:
		return reply, nil, nil
	}
	return domain.AgentReply{}, &end, nil
}

// await polls the task until it ends, asks for what nobody can give it here, takes a state that
// cannot be read, or the call's time is over. A token near its end is exchanged again under the same txn.
func (a *agentCall) await(ctx context.Context, reply domain.AgentReply) (ended, error) {
	taskID := reply.TaskID
	sleep := a.d.Sleep
	if sleep == nil {
		sleep = sleepTimer
	}
	for poll := 0; !reply.State.Terminal(); poll++ {
		if reply.State == domain.AgentTaskInputRequired || reply.State == domain.AgentTaskAuthRequired {
			return failed(domain.OutcomeUpstreamError, domain.TextAgentAsksInput(a.server.Name)), nil
		}
		// A state nobody can read never turns terminal for sure: do not hold the person's slot for it.
		if reply.State == domain.AgentTaskUnknown {
			return failed(domain.OutcomeTransportError, domain.TextTransport(a.server.Name)), nil
		}
		wait := min(pollDelays[min(poll, len(pollDelays)-1)], a.deadline.Sub(a.d.Clock.Now()))
		if err := sleep(ctx, wait); err != nil {
			return *a.cut(ctx), nil
		}
		now := a.d.Clock.Now()
		if !now.Before(a.deadline) {
			return *a.timedOut(), nil
		}
		if !a.token.ExpiresAt.After(now.Add(tokenMargin)) {
			if end, err := a.exchange(ctx); end != nil || err != nil {
				return deniedOr(end), err
			}
		}
		next, end, err := a.send(ctx, domain.A2AGetTaskBody(a.dialect, taskID))
		if end != nil || err != nil {
			return deniedOr(end), err
		}
		reply = next
	}
	result := domain.ProjectAgentReply(reply)
	return ended{outcome: domain.OutcomeOfResult(result.IsError), result: result}, nil
}

// sleepTimer waits d, or returns ctx's error when ctx ends first.
func sleepTimer(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
