package app

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// The input relay (design Part C; MCP 2026-07-28 "Multi Round-Trip Requests"): an upstream's
// InputRequiredResult is handed to the agent with a requestState of the gateway's own (a sealed
// domain.InputState), and the agent's retry of call_tool brings the person's answers back.

// ErrInvalidRequestState covers every refusal of a retry's requestState (or of inputResponses
// without one): unreadable, sealed for another purpose, another person, token or call, expired, or
// past the last round. The reason is never told apart; nothing was called, logged or spent.
var ErrInvalidRequestState = errors.New("invalid requestState")

// CallToolAnswer is the answer of one call_tool: the result, or (InputRequired set) the upstream's
// request for the person's input, to be answered by a retry.
type CallToolAnswer struct {
	Result        domain.ToolResult
	InputRequired *InputAnswer
	// Task is set when the upstream created a task (outcome task): the Task the agent gets as the
	// result, under the gateway's taskId.
	Task *TaskAnswer
}

// InputAnswer is an InputRequiredResult for the agent: the upstream's inputRequests as it sent
// them (nil when absent) and the gateway's requestState.
type InputAnswer struct {
	InputRequests json.RawMessage
	RequestState  kernel.Secret
}

// exchange is what a call knows of its input exchange: the state it came with (nil on a first
// round) and the binding of a state it may issue.
type exchange struct {
	prev   *domain.InputState
	bind   domain.InputState
	digest bool      // the binding has a digest (the arguments are canonicalizable)
	now    time.Time // the call's start: a first round's exchange starts then
}

// openExchange judges a retry's state before anything else is done.
func openExchange(d Deps, c CallToolCommand, args json.RawMessage, now time.Time) (exchange, error) {
	bind := domain.InputState{UserID: c.Principal.UserID, Via: string(c.Principal.Via), TokenID: c.Principal.TokenID, Ref: c.Ref}
	digest, ok := argsDigest(d, c.Ref, args)
	bind.ArgsDigest = digest
	x := exchange{bind: bind, digest: ok, now: now}
	if !c.RequestState.IsSet() {
		if c.InputResponses != nil {
			return exchange{}, ErrInvalidRequestState
		}
		return x, nil
	}
	if d.Envelopes == nil || !ok {
		return exchange{}, ErrInvalidRequestState
	}
	payload, opened := d.Envelopes.Open(domain.PurposeInput, c.RequestState)
	if !opened {
		return exchange{}, ErrInvalidRequestState
	}
	prev, err := domain.DecodeInputState(payload)
	if err != nil || !prev.Accepts(now, bind.UserID, bind.Via, bind.TokenID, bind.Ref, bind.ArgsDigest) {
		return exchange{}, ErrInvalidRequestState
	}
	x.prev = &prev
	return x, nil
}

// argsDigest binds a state to the call: the digest of the arguments' canonical JSON (RFC 8785),
// a line feed (which canonical JSON never holds) and the ref.
func argsDigest(d Deps, ref string, args json.RawMessage) (string, bool) {
	if d.Envelopes == nil {
		return "", false
	}
	canon, err := domain.CanonicalJSON(args)
	if err != nil {
		return "", false
	}
	return d.Envelopes.Digest(append(append(canon, '\n'), ref...)), true
}

// upstreamOptions are the fields of a tools/call beyond the tool and its arguments: the
// capabilities the agent declared (only what the gateway relays) and a retry's answers and
// upstream state. A classic agent declares nothing.
func upstreamOptions(c CallToolCommand, x exchange) kernel.UpstreamCall {
	var opts kernel.UpstreamCall
	if c.ClientCapabilities != nil {
		opts.ClientCapabilities = domain.UpstreamCapabilities(c.ClientCapabilities)
	}
	if x.prev != nil {
		opts.InputResponses = c.InputResponses
		opts.RequestState = x.prev.UpstreamState
	}
	return opts
}

// onInputRequired answers an upstream's input_required result.
func onInputRequired(d Deps, c CallToolCommand, x exchange, name string, raw json.RawMessage, modern bool) (ended, error) {
	refuse := func(text string) (ended, error) { return failed(domain.OutcomeUpstreamError, text), nil }
	if c.ClientCapabilities == nil {
		return refuse(domain.TextInputLegacyAgent(name))
	}
	ir, ok := domain.ParseInputRequired(raw)
	if !modern || !ok || !domain.InputRequestsAllowed(ir.InputRequests, c.ClientCapabilities) || d.Envelopes == nil || !x.digest {
		return refuse(domain.TextInputUnsupported(name))
	}
	if domain.RoundOf(x.prev) >= domain.MaxInputRounds {
		return refuse(domain.TextInputKeptAsking(name))
	}
	next := domain.NextInputState(x.prev, x.now, x.bind, ir.UpstreamState)
	env, err := d.Envelopes.Seal(domain.PurposeInput, next.Encode())
	if err != nil {
		return ended{}, err
	}
	return ended{outcome: domain.OutcomeInputRequired, input: &InputAnswer{InputRequests: ir.InputRequests, RequestState: env}}, nil
}
