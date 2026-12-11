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
// round) and the binding of a state it may issue. The binding's digest is computed only when a
// state is opened or issued (digested), never for a call that needs neither.
type exchange struct {
	prev     *domain.InputState
	bind     domain.InputState
	args     json.RawMessage
	digested bool      // bind.ArgsDigest is set (the arguments are canonicalizable)
	now      time.Time // the call's start: a first round's exchange starts then
}

// withDigest is the exchange with the binding's digest computed; ok false when the arguments
// cannot be canonicalized (or no envelopes are configured).
func (x exchange) withDigest(d Deps) (exchange, bool) {
	if x.digested {
		return x, true
	}
	digest, ok := argsDigest(d, x.bind.Ref, x.args)
	x.bind.ArgsDigest, x.digested = digest, ok
	return x, ok
}

// openExchange judges a retry's state before anything else is done.
func openExchange(d Deps, c CallToolCommand, args json.RawMessage, now time.Time) (exchange, error) {
	bind := domain.InputState{UserID: c.Principal.UserID, Via: string(c.Principal.Via), TokenID: c.Principal.TokenID, Ref: c.Ref}
	x := exchange{bind: bind, args: args, now: now}
	if !c.RequestState.IsSet() {
		if c.InputResponses != nil {
			return exchange{}, ErrInvalidRequestState
		}
		return x, nil
	}
	x, ok := x.withDigest(d)
	if d.Envelopes == nil || !ok {
		return exchange{}, ErrInvalidRequestState
	}
	payload, opened := d.Envelopes.Open(domain.PurposeInput, c.RequestState)
	if !opened {
		return exchange{}, ErrInvalidRequestState
	}
	prev, err := domain.DecodeInputState(payload)
	if b := x.bind; err != nil || !prev.Accepts(now, b.UserID, b.Via, b.TokenID, b.Ref, b.ArgsDigest) {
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
func onInputRequired(d Deps, c CallToolCommand, x exchange, name string, raw json.RawMessage) (ended, error) {
	refuse := func(text string) (ended, error) { return failed(domain.OutcomeUpstreamError, text), nil }
	if c.ClientCapabilities == nil {
		return refuse(domain.TextInputLegacyAgent(name))
	}
	ir, ok := domain.ParseInputRequired(raw)
	if !ok || !domain.InputRequestsAllowed(ir.InputRequests, c.ClientCapabilities) || d.Envelopes == nil {
		return refuse(domain.TextInputUnsupported(name))
	}
	// At most MaxInputRounds answers are relayed; the round after the last is stopped.
	if domain.RoundOf(x.prev) > domain.MaxInputRounds {
		return refuse(domain.TextInputKeptAsking(name))
	}
	x, ok = x.withDigest(d)
	if !ok {
		// arguments RFC 8785 cannot canonicalize (a lone surrogate, a number past a double): no
		// state can bind them
		return refuse(domain.TextInputUnsupported(name))
	}
	next := domain.NextInputState(x.prev, x.now, x.bind, ir.UpstreamState)
	env, err := d.Envelopes.Seal(domain.PurposeInput, next.Encode())
	if err != nil {
		return ended{}, err
	}
	if len(env.Reveal()) > domain.MaxEnvelopeChars {
		// The upstream's state is bounded raw; its JSON escaping and the base64 can still pass the
		// bound a retry is refused at: answer as for an oversized state, not with a dead envelope.
		return refuse(domain.TextInputUnsupported(name))
	}
	return ended{outcome: domain.OutcomeInputRequired, input: &InputAnswer{InputRequests: ir.InputRequests, RequestState: env}}, nil
}
