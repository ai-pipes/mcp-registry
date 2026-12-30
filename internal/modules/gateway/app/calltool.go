package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// logWriteBound is how long the call-log write may take after the call itself.
const logWriteBound = 10 * time.Second

// CallToolCommand is one call_tool: who, which tool, and the arguments exactly as the agent sent
// them (raw JSON object; nil or empty means none).
type CallToolCommand struct {
	Principal Principal
	Ref       string
	Arguments json.RawMessage
	// ClientCapabilities is the agent's io.modelcontextprotocol/clientCapabilities object of a
	// 2026-07-28 request, as sent; nil for a classic request. The input relay and the tasks relay
	// read it (design Parts C and D); nothing else does.
	ClientCapabilities json.RawMessage
	// InputResponses and RequestState are a 2026-07-28 retry's answers to the input requests of
	// the previous round and the requestState that round was answered with (both empty on a first
	// round; nil and unset for a classic request).
	InputResponses json.RawMessage
	RequestState   kernel.Secret
}

// ended is how a call ended: the outcome the log gets and the answer the agent gets.
type ended struct {
	outcome domain.CallOutcome
	result  domain.ToolResult
	text    string       // the failure's text (failed), for answers that are no tool result
	input   *InputAnswer // the upstream asked for input (outcome input_required)
	task    *TaskAnswer  // the upstream created a task (outcome task), or a task request's answer
	// notFound is a task request whose task the upstream does not know (a JSON-RPC -32602).
	notFound bool
	// terminal is a tasks/get that found the task ended: it writes one row with outcome.
	terminal bool
}

func failed(outcome domain.CallOutcome, text string) ended {
	return ended{outcome: outcome, result: domain.FailureResult(text), text: text}
}

// CallTool runs one tool of an upstream for a person. Order: the tool is usable by the person now
// -> the arguments against the input schema -> the person's calls in flight (Deps.Concurrency) ->
// credentials -> the daily limit -> the upstream call.
// Nothing before the limit spends quota; everything after has spent one unit, never refunded; the
// retry after a 401 does not spend a second one.
//
// The answer is the upstream's result (content, an object structuredContent, isError) or an
// isError result with the short text of the failure. The error is for unexpected failures only (a
// store, a key, a bug); the call is logged transport_error then and the caller answers "Internal
// error.".
//
// The call and its log row do not depend on the client leaving: both run on a context detached
// from ctx (ended only by Deps.BaseContext). The log write never changes the answer.
//
// A retry (RequestState set) is judged first: a refused one is ErrInvalidRequestState, with no
// row, no quota and no upstream call. Every round is otherwise a call of its own (one row, one
// unit of quota); a round the upstream answers by asking for input is an InputRequired answer.
func CallTool(ctx context.Context, d Deps, c CallToolCommand) (CallToolAnswer, error) {
	now := d.Clock.Now()
	x, err := openExchange(d, c, argsOrEmpty(c.Arguments), now)
	if err != nil {
		return CallToolAnswer{}, err
	}
	startedAt := now.Truncate(time.Millisecond)
	call, cancel := detach(ctx, d.BaseContext)
	defer cancel()

	server, tool := "", c.Ref
	if s, t, err := catalog.ParseToolRef(c.Ref); err == nil {
		server, tool = s, t
	}
	outcome := domain.OutcomeTransportError
	// reached is the slug of the catalog server the call got to: the metrics' server label is never
	// a name the agent typed (an unknown server would add a series per name).
	var reached string
	var agent bridgeLog
	res, err := guarded(call, d, c, x, &reached, &agent)
	if err == nil {
		outcome = res.outcome
	}
	elapsed := max(0, d.Clock.Now().Truncate(time.Millisecond).Sub(startedAt))
	actorID, delegationID, txn, chain := callActor(c.Principal)
	entry := CallLogEntry{
		UserID:     c.Principal.UserID,
		TokenID:    loggedTokenID(c.Principal),
		Server:     domain.BoundName(server),
		Tool:       domain.BoundName(tool),
		StartedAt:  startedAt,
		DurationMs: elapsed.Milliseconds(),
		Outcome:    outcome,
		RequestID:  kernel.AuditContextOf(ctx).RequestID,

		ActorID:      actorID,
		DelegationID: delegationID,
		Txn:          txn,
		ActorChain:   chain,
	}
	agent.into(&entry)
	kernel.MetricsOr(d.Metrics).CallFinished(reached, string(outcome), elapsed)
	record(call, d, entry)
	if err != nil {
		return CallToolAnswer{}, err
	}
	return CallToolAnswer{Result: res.result, InputRequired: res.input, Task: res.task}, nil
}

// argsOrEmpty is the arguments as sent, {} when none.
func argsOrEmpty(args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return json.RawMessage("{}")
	}
	return args
}

// loggedTokenID is the call log's token_id: the sk_ token's id, empty (NULL) for a session and for
// an OAuth access token, whose principal carries its chain's id, not a token of identity.tokens.
func loggedTokenID(p Principal) string {
	if p.Via != identity.ViaToken {
		return ""
	}
	return p.TokenID
}

// callActor is what the call log keeps about who acted: the agent, the delegation and the earlier
// agents of a call on behalf of a person (all empty otherwise), and the call token's txn.
func callActor(p Principal) (actorID, delegationID, txn string, chain []string) {
	if o := p.OnBehalf; o != nil {
		actorID, delegationID, chain = o.AgentAccountID, o.Delegation, o.Chain
	}
	return actorID, delegationID, p.Txn, chain
}

// detach is a context that outlives the request's but ends with base.
func detach(req, base context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(req))
	if base == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(base, cancel)
	if base.Err() != nil {
		// AfterFunc would cancel from its own goroutine, a moment after the call has started.
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

// record writes the log row. The write gets a fresh bounded context even when the process is
// shutting down; a failure is logged (no message text) and swallowed.
func record(call context.Context, d Deps, e CallLogEntry) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(call), logWriteBound)
	defer cancel()
	if err := d.CallLog.Record(wctx, e); err != nil {
		kernel.MetricsOr(d.Metrics).CallLogWriteFailed()
		args := []any{"err", kernel.ErrorLabel(err), "server", e.Server, "tool", e.Tool, "outcome", string(e.Outcome)}
		if tc, ok := kernel.TraceContextOf(call); ok {
			args = append(args, "traceId", tc.TraceID())
		}
		d.Logger.Error("gateway: call log record failed", args...)
	}
}

// errCallPanicked is the error of a call that panicked: the panic value is never kept (it could
// quote the arguments or a result), only this fixed text and its type's name reach the log.
type errCallPanicked struct{}

func (errCallPanicked) Error() string { return "gateway: call_tool panicked" }

// guarded is run with a panic turned into errCallPanicked, so that the row is written as the
// reference's finally writes it (transport_error) and the caller answers Internal error.
func guarded(ctx context.Context, d Deps, c CallToolCommand, x exchange, reached *string, agent *bridgeLog) (res ended, err error) {
	defer func() {
		if recover() != nil {
			res, err = ended{}, errCallPanicked{}
		}
	}()
	return run(ctx, d, c, x, reached, agent)
}

// run sets *reached to the slug of the catalog server once the tool and its server are found, and
// fills agent for a call to an agent.
func run(ctx context.Context, d Deps, c CallToolCommand, x exchange, reached *string, agent *bridgeLog) (ended, error) {
	tool, ok, err := d.Catalog.ToolFor(ctx, c.Principal, c.Ref)
	if err != nil {
		return ended{}, err
	}
	if !ok {
		return failed(domain.OutcomeDeniedNotFound, domain.TextNotFound(c.Ref)), nil
	}
	// The server may have been disabled since the tool was read.
	server, err := d.Catalog.ServerFor(ctx, tool.Server)
	if err != nil {
		return ended{}, err
	}
	if server == nil {
		return failed(domain.OutcomeDeniedNotFound, domain.TextNotFound(c.Ref)), nil
	}
	*reached = server.Slug
	args := argsOrEmpty(c.Arguments)
	if check := d.Validator.Validate(c.Ref, tool.InputSchema, args); !check.OK {
		return failed(domain.OutcomeDeniedInvalidArgs, domain.TextInvalidArguments(c.Ref, check.Path, check.Message)), nil
	}
	// The cap on calls in flight comes before credentials and the daily limit: a refused call
	// touches no provider and spends no quota. The slot is given back however run ends (a panic
	// included: this defer runs before guarded recovers).
	if d.Concurrency != nil {
		release, ok := d.Concurrency.Acquire(c.Principal.UserID)
		if !ok {
			kernel.MetricsOr(d.Metrics).LimiterHit(kernel.LimiterConcurrency)
			return failed(domain.OutcomeDeniedQuota, domain.TextTooManyCalls(d.Concurrency.Limit())), nil
		}
		defer release()
	}
	// An agent is no MCP upstream: nothing below this line may reach it.
	if server.Kind == catalog.KindA2A {
		return callAgent(ctx, d, c, server, tool, args, x.now, agent)
	}
	secret, denied, err := secretFor(ctx, d, server, c.Principal.UserID, false)
	if err != nil || denied != nil {
		return deniedOr(denied), err
	}
	if end, err := spendQuota(ctx, d, server, c.Principal.UserID); end != nil || err != nil {
		return deniedOr(end), err
	}
	up := upstreamOptions(c, x)
	up.Name, up.InputSchema, up.Arguments = tool.Name, tool.InputSchema, args
	op := func(ctx context.Context, target kernel.UpstreamTarget) (ended, bool, error) {
		answer, err := d.Upstream.CallTool(ctx, target, up)
		if err != nil {
			return upstreamFailed(ctx, d, server, err)
		}
		raw := answer.Result
		// resultType means something only in the 2026-07-28 era: a classic upstream's result is
		// projected as 2.4.0 did, whatever members it carries.
		switch {
		case !answer.Modern:
		case domain.IsInputRequired(raw):
			res, err := onInputRequired(d, c, x, server.Name, raw)
			return res, false, err
		case domain.ResultTypeOf(raw) == domain.ResultTypeTask:
			res, err := onTaskCreated(d, c, x, server, tool.Name, raw)
			return res, false, err
		}
		projected, perr := domain.ProjectUpstreamResult(raw)
		if perr != nil {
			// Not a CallToolResult: as a client that cannot parse it, a transport failure.
			return failed(domain.OutcomeTransportError, domain.TextTransport(server.Name)), false, nil
		}
		return ended{outcome: domain.OutcomeOfResult(projected.IsError), result: projected}, false, nil
	}
	return send(ctx, d, server, c.Principal.UserID, op, secret)
}

// spendQuota takes one unit of the person's daily limit for the server; a nil answer is that it
// fits (or there is no limit).
func spendQuota(ctx context.Context, d Deps, server *catalog.ServerCallTarget, userID string) (*ended, error) {
	return quota(ctx, d, server, userID, d.Quota.TryConsume)
}

// quota is the refusal of a call that check says is over the limit; a nil answer is that it fits
// (or there is no limit).
func quota(ctx context.Context, d Deps, server *catalog.ServerCallTarget, userID string, check func(context.Context, QuotaRequest) (bool, error)) (*ended, error) {
	if server.DailyLimit == nil {
		return nil, nil
	}
	day, resetAt := domain.QuotaDayOf(d.Clock.Now())
	fits, err := check(ctx, QuotaRequest{UserID: userID, Server: server.Slug, Day: day, Limit: *server.DailyLimit})
	if err != nil {
		return nil, err
	}
	if !fits {
		kernel.MetricsOr(d.Metrics).LimiterHit(kernel.LimiterQuota)
		e := failed(domain.OutcomeDeniedQuota, domain.TextQuota(server.Name, resetAt))
		return &e, nil
	}
	return nil, nil
}

// upstreamOp is one request to the upstream with the target given (its headers carry the secret
// of the attempt): the answer, or unauthorized when the upstream answered 401; any other upstream
// failure is an answer (upstreamFailed); the error is for unexpected failures.
type upstreamOp func(ctx context.Context, target kernel.UpstreamTarget) (res ended, unauthorized bool, err error)

func deniedOr(e *ended) ended {
	if e == nil {
		return ended{}
	}
	return *e
}

// secretFor is the secret to send to the server: none for a server without authentication, the
// server's own for shared_secret, the person's for oauth_user and pat_user. A refusal is an
// answer (denied); the error is for unexpected failures.
func secretFor(ctx context.Context, d Deps, server *catalog.ServerCallTarget, userID string, forceRefresh bool) (kernel.Secret, *ended, error) {
	switch server.Auth.CredentialSource() {
	case catalog.SourceNone:
		return kernel.Secret{}, nil, nil
	case catalog.SourceServerSecret:
		// The secret comes with the configuration it belongs to: one that was moved (another URL or
		// auth kind) after the target was read is never sent to the target's URL.
		secret, found, err := d.Catalog.ServerSecret(ctx, *server)
		if err != nil {
			return kernel.Secret{}, nil, err
		}
		switch found {
		case catalog.SecretFound:
			return secret, nil, nil
		case catalog.SecretNotSet:
			e := failed(domain.OutcomeTransportError, domain.TextRejected(server.Name))
			return kernel.Secret{}, &e, nil
		case catalog.SecretMoved:
			// Lost the configuration race, as a personal credential does (unavailable).
			e := failed(domain.OutcomeTransportError, domain.TextTransport(server.Name))
			return kernel.Secret{}, &e, nil
		default:
			return kernel.Secret{}, nil, fmt.Errorf("gateway: unknown secret lookup %q", string(found))
		}
	}
	r, err := d.Credentials.ResolveForSending(ctx, userID, *server, forceRefresh)
	if err != nil {
		return kernel.Secret{}, nil, err
	}
	if r.Ok() {
		return r.Secret, nil, nil
	}
	e, err := credentialFailure(d, server, domain.CredentialFailure(r.Failure))
	return kernel.Secret{}, &e, err
}

// credentialFailure is the answer for a credential that could not be had. An unknown failure is
// an error: never guess what a new one means to the agent.
func credentialFailure(d Deps, server *catalog.ServerCallTarget, f domain.CredentialFailure) (ended, error) {
	var text string
	switch f {
	case domain.CredentialNeedsConnection:
		text = domain.TextNeedsConnection(server.Name, publicURL(d))
	case domain.CredentialExpired:
		text = domain.TextExpired(server.Name, publicURL(d))
	case domain.CredentialUnavailable:
		text = domain.TextTransport(server.Name)
	default:
		return ended{}, fmt.Errorf("gateway: unknown credential failure %q", string(f))
	}
	return failed(domain.OutcomeOfCredentialFailure(f), text), nil
}

func publicURL(d Deps) string { return strings.TrimRight(d.PublicURL, "/") }

// attempt runs op once with the secret given.
func attempt(ctx context.Context, d Deps, server *catalog.ServerCallTarget, op upstreamOp, secret kernel.Secret) (ended, bool, error) {
	return op(ctx, kernel.UpstreamTarget{
		URL:              server.URL,
		Headers:          catalog.HeaderFor(server.Auth, secret),
		Timeout:          time.Duration(server.TimeoutMs) * time.Millisecond,
		MaxResponseBytes: d.MaxResponseBytes,
		Protocol:         server.Protocol,
	})
}

// upstreamFailed is the answer to a failed upstream request: unauthorized for a 401, the failure's
// text for any other upstream failure and for a request cut by the shutdown; any other error is
// unexpected.
func upstreamFailed(ctx context.Context, d Deps, server *catalog.ServerCallTarget, err error) (ended, bool, error) {
	ue, isUpstream := kernel.AsUpstreamError(err)
	if !isUpstream {
		if ctx.Err() != nil {
			// The call's context is detached from the client's: only the shutdown ends it (its
			// grace is over). The server did not answer in time: its transport text.
			return failed(domain.OutcomeTransportError, domain.TextTransport(server.Name)), false, nil
		}
		return ended{}, false, err
	}
	kernel.MetricsOr(d.Metrics).UpstreamError(server.Slug, string(ue.Kind))
	if ue.Kind == kernel.UpstreamUnauthorized {
		return ended{}, true, nil
	}
	return upstreamFailure(d, server, ue), false, nil
}

func upstreamFailure(d Deps, server *catalog.ServerCallTarget, ue *kernel.UpstreamError) ended {
	outcome := domain.OutcomeOfUpstreamFailure(ue.Kind)
	switch ue.Kind {
	case kernel.UpstreamRejected:
		rej := kernel.UpstreamRejection{}
		if ue.Rejection != nil {
			rej = *ue.Rejection
		}
		return failed(outcome, domain.TextUpstreamRejected(server.Name, rej))
	case kernel.UpstreamTimeout:
		return failed(outcome, domain.TextTimeout(server.Name, server.TimeoutMs))
	case kernel.UpstreamTooLarge:
		return failed(outcome, domain.TextTooLarge(server.Name, d.MaxResponseBytes))
	default:
		// Includes the client's own limits (a server that keeps asking requests of us, a malformed
		// answer): nothing an agent can act on, no internal detail.
		return failed(outcome, domain.TextTransport(server.Name))
	}
}

// send is the upstream request and what follows a 401. The server is the target read before the
// call: the retry uses it too, never a fresh read.
func send(ctx context.Context, d Deps, server *catalog.ServerCallTarget, userID string, op upstreamOp, secret kernel.Secret) (ended, error) {
	first, unauthorized, err := attempt(ctx, d, server, op, secret)
	if err != nil || !unauthorized {
		return first, err
	}
	switch domain.OnUpstreamUnauthorized(domain.AuthKind(server.Auth.Kind)) {
	case domain.Reject:
		return failed(domain.OutcomeTransportError, domain.TextRejected(server.Name)), nil
	case domain.RefreshAndRetry:
		return refreshAndRetry(ctx, d, server, userID, op, secret)
	default:
		return expire(ctx, d, server, userID)
	}
}

func expire(ctx context.Context, d Deps, server *catalog.ServerCallTarget, userID string) (ended, error) {
	if err := d.Credentials.MarkExpired(ctx, connections.MarkExpiredCommand{UserID: userID, Server: server.Slug}); err != nil {
		return ended{}, err
	}
	return failed(domain.OutcomeDeniedExpired, domain.TextExpired(server.Name, publicURL(d))), nil
}

// refreshAndRetry forces one refresh. The forced resolve returning the secret upstream just
// rejected (see domain.RefreshedSecretSame) is answered as unavailable: nothing is expired and
// upstream is not asked again. A different secret is tried once; a second 401 expires the
// connection.
func refreshAndRetry(ctx context.Context, d Deps, server *catalog.ServerCallTarget, userID string, op upstreamOp, rejected kernel.Secret) (ended, error) {
	fresh, denied, err := secretFor(ctx, d, server, userID, true)
	if err != nil {
		return ended{}, err
	}
	result := domain.RefreshedSecretChanged
	switch {
	case denied != nil:
		result = domain.RefreshFailed
	case d.Secrets.Equal(fresh, rejected):
		result = domain.RefreshedSecretSame
	}
	switch domain.AfterForcedRefresh(result) {
	case domain.ReportRefreshFailure:
		return *denied, nil
	case domain.ReportUnavailable:
		return failed(domain.OutcomeTransportError, domain.TextTransport(server.Name)), nil
	}
	second, unauthorized, err := attempt(ctx, d, server, op, fresh)
	if err != nil || !unauthorized {
		return second, err
	}
	return expire(ctx, d, server, userID)
}
