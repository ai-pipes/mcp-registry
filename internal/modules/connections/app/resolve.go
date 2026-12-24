package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
)

// CredentialFailure is why there is no usable personal secret.
type CredentialFailure string

// The failures of ResolveForSending.
const (
	// FailureNeedsConnection: never connected, or the server is gone (or disabled).
	FailureNeedsConnection CredentialFailure = "needs_connection"
	// FailureExpired: connected but expired; the person connects again.
	FailureExpired CredentialFailure = "expired"
	// FailureUnavailable: the OAuth provider could not be reached to refresh; try later.
	FailureUnavailable CredentialFailure = "unavailable"
)

// CredentialResult is the person's upstream secret for a server (the OAuth access token or the
// PAT, raw) or the reason there is none (Failure set, Secret unset). It prints redacted, and the
// secret is a kernel.Secret, so it prints nothing however the result is held.
type CredentialResult struct {
	Secret  kernel.Secret
	Failure CredentialFailure
}

// Ok reports whether there is a secret.
func (r CredentialResult) Ok() bool { return r.Failure == "" }

func (r CredentialResult) text() string {
	if r.Failure != "" {
		return "CredentialResult{failure:" + string(r.Failure) + "}"
	}
	return "CredentialResult{secret:" + redacted + "}"
}

// String prints the failure, or "[redacted]" in place of the secret.
func (r CredentialResult) String() string { return r.text() }

// GoString is String.
func (r CredentialResult) GoString() string { return r.text() }

// Format prints String for every verb.
func (r CredentialResult) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, r.text()) }

// MarshalJSON writes the text form: the failure, or "[redacted]" in place of the secret.
func (r CredentialResult) MarshalJSON() ([]byte, error) { return json.Marshal(r.text()) }

// MarshalText writes the text form.
func (r CredentialResult) MarshalText() ([]byte, error) { return []byte(r.text()), nil }

// LogValue is the slog form.
func (r CredentialResult) LogValue() slog.Value { return slog.StringValue(r.text()) }

func ok(secret kernel.Secret) CredentialResult { return CredentialResult{Secret: secret} }

func failed(f CredentialFailure) CredentialResult { return CredentialResult{Failure: f} }

// errOpen is returned when a stored token cannot be opened (no key opens it). The cause is not
// kept: it is the box's text about a token.
var errOpen = errors.New("connections: a stored token cannot be opened with the configured key")

func openToken(box kernel.SecretBox, sealed domain.Sealed) (kernel.Secret, error) {
	plain, err := box.Open(sealed.Bytes())
	if err != nil {
		return kernel.Secret{}, errOpen
	}
	return kernel.NewSecret(plain), nil
}

// ResolveQuery names a person's secret for a server. ForceRefresh is set when upstream rejected
// the access token just handed out. It carries no expectation of the server's configuration: that
// is the separate argument of ResolveForSending, so that a caller about to send the secret
// somewhere cannot leave it out.
type ResolveQuery struct {
	UserID       string
	Server       string
	ForceRefresh bool
}

// errNoDestination answers ResolveForSending called with the zero ServerConfig: a programming error
// in the caller, refused before anything is read.
var errNoDestination = errors.New("connections: ResolveForSending needs the configuration of the server the secret is sent to")

// ResolveForSending is the person's upstream secret for the server, to be SENT to the server whose
// configuration `to` is (read from the catalog earlier: ServerConfigOf of the target). The
// configuration is a required argument, so a call that hands a secret out cannot be written
// without it. When its fingerprint differs from the configuration this call loads, the caller's
// view is stale and the answer is `unavailable` (retry later): nothing is opened, stored, expired,
// sent or audited. The server is to.Slug (q.Server is ignored).
//
// The rest is as resolve below.
func ResolveForSending(ctx context.Context, d Deps, q ResolveQuery, to ServerConfig) (CredentialResult, error) {
	if to.Slug == "" {
		return CredentialResult{}, errNoDestination
	}
	q.Server = to.Slug
	return resolve(ctx, d, q, to)
}

// resolve is the person's upstream secret for the server: the OAuth access token or the
// PAT, raw. It refreshes ahead of expiry or when ForceRefresh. One refresh per (person, server)
// at a time in this process (the single flight). Across processes the decision is taken again on
// the locked row before asking and the answer is judged on the locked row again afterwards, so
// another process's fresh token is reused (even for a forced refresh) and wins over this one's;
// two processes may both ask the provider at once (see renewUnderLock). A secret issued for another
// server configuration (URL, auth kind, OAuth provider) is never handed out: the connection expires
// instead.
//
// Order: connection, server config (outside any lock) -> plan -> `use` and `expired` answer at
// once -> otherwise the shared renewal: client secret (before any lock), a short lock that decides,
// the provider call with no lock held, a short lock that writes; an expiry's audit record goes in
// the transaction of the lock that writes the expiry.
//
// The error is for unexpected failures (a store, a stored token no key opens, the audit insert); the
// answers a caller acts on are CredentialFailure values with a nil error. A caller whose ctx ends
// while it waits for a renewal returns ctx.Err() and the renewal goes on without it.
func resolve(ctx context.Context, d Deps, q ResolveQuery, expect ServerConfig) (CredentialResult, error) {
	seen, err := d.Connections.Get(ctx, q.UserID, q.Server)
	if err != nil {
		return CredentialResult{}, err
	}
	if seen == nil {
		return failed(FailureNeedsConnection), nil
	}
	cfg, err := d.Servers.Config(ctx, q.Server)
	if err != nil {
		return CredentialResult{}, err
	}
	if cfg == nil {
		return failed(FailureNeedsConnection), nil
	}
	fp := fingerprint(*cfg)
	// Before any secret is opened or any renewal starts, and per caller (not inside the shared
	// work): a caller that read another configuration never receives a secret meant for this one.
	if fingerprint(expect) != fp {
		return failed(FailureUnavailable), nil
	}
	switch plan := seen.CredentialPlan(d.Clock.Now(), domain.PlanOptions{ForceRefresh: q.ForceRefresh, Config: fp}); plan.Action {
	case domain.PlanUse:
		secret, err := openToken(d.Box, seen.AccessToken())
		if err != nil {
			return CredentialResult{}, err
		}
		return ok(secret), nil
	case domain.PlanExpired:
		return failed(FailureExpired), nil
	case domain.PlanRefresh, domain.PlanExpire:
	}
	in := renewal{seen: seen, cfg: *cfg, config: fp, forceRefresh: q.ForceRefresh}
	return renewShared(ctx, d, q.UserID+"\x00"+q.Server+"\x00"+fp, in)
}

// renewShared joins the renewal of key or runs it, in a span of the caller's own trace: every waiting
// caller sees the wait, while the work's spans are in the trace of the caller that started it.
func renewShared(ctx context.Context, d Deps, key string, in renewal) (CredentialResult, error) {
	ctx, span := kernel.TracerOr(d.Tracer).Start(ctx, "credentials.renewal", kernel.SpanInternal)
	defer span.End()
	// Atomic: a caller that leaves early reads it while the flight's goroutine may still set it.
	var ran atomic.Bool
	res, err := d.Flights.Do(ctx, key, func(fctx context.Context) (CredentialResult, error) {
		ran.Store(true)
		return renewUnderLock(fctx, d, in)
	})
	// A caller whose context ended may have left before its own function started: it cannot tell.
	if left := ctx.Err() != nil && errors.Is(err, ctx.Err()); !left {
		span.Set(kernel.AttrBool("mcp_registry.shared", !ran.Load()))
	}
	switch {
	case err != nil:
		span.Fail(kernel.ErrorLabel(err))
	case !res.Ok():
		span.Fail(string(res.Failure))
	}
	return res, err
}

type renewal struct {
	seen         *domain.Connection
	cfg          ServerConfig
	config       string
	forceRefresh bool
}

// locked is what a lock callback decided; an expiry (expired set) writes its audit record in the
// lock's transaction with the expired row (expiryAudit).
type locked struct {
	result  CredentialResult
	expired domain.ExpiryReason
}

// lockEnv is everything the lock callbacks and the provider request may use besides the row: the
// secret box, the clock, the provider and the tracer. It holds no catalog, audit or other store, so
// the callbacks cannot reach them.
type lockEnv struct {
	box     kernel.SecretBox
	clock   kernel.Clock
	oauth   OAuthClient
	secret  ClientSecret
	secrets SecretComparer
	tracer  kernel.Tracer
}

// settleBound limits the second lock of a renewal (taking the row again, the write and the
// commit). It runs on a context detached from the flight's own bound: once the provider has
// answered, a rotated one-time refresh token must get its chance to be stored.
const settleBound = 10 * time.Second

// asking is what the first lock decided when the provider has to be asked: the row as it was
// under that lock (to tell later whether another process changed it), whether the refresh is
// forced, and the sealed refresh token to send.
type asking struct {
	seen    *domain.Connection
	force   bool
	refresh domain.Sealed
}

// answer is what came of asking the provider: sealed tokens, or the error (no answer, or a
// *TokenEndpointError).
type answer struct {
	tokens TokenSet
	sealed domain.SealedTokens
	err    error
}

// renewUnderLock renews `seen` in three steps, so that no database connection is held while the
// provider is asked (a hung provider would otherwise hold one pooled connection per renewal for up
// to its timeout and starve the pool):
//
//  1. decide under a short row lock: the plan on the locked row; use, expired and expire end here;
//  2. ask the provider with no lock held (in this process the single flight still makes it one
//     request per person, server and configuration; two replicas may now both ask);
//  3. settle under a second short lock: a row another process changed since step 1
//     (ChangedSince: a renewal, an expiry, a reconnect; a SECRETS_KEY re-seal keeps updatedAt and
//     is no change) wins over this answer, which is dropped, and is judged again (a refusal never
//     expires it), except that a changed row issued for another configuration is `unavailable`
//     with nothing written, and an expired row still holding the refresh token this renewal
//     redeemed is revived with a successful answer (the losing replica of a one-time token
//     expired it first); a row that is gone stores nothing; otherwise the answer is written, a
//     refusal expires the row, and no answer uses the row's token while it is valid.
//
// The client secret is read before step 1. An expiry decided in step 1 or step 3 writes its
// connection.expired record in that step's transaction, on the lock's own database connection
// (never a second pooled one), so the record commits or rolls back with the expiry.
func renewUnderLock(ctx context.Context, d Deps, in renewal) (CredentialResult, error) {
	var secret ClientSecret
	if in.cfg.OAuth != nil {
		// One read of the server judges both the secret and whether it still goes where this
		// configuration sends it: a server moved since is unavailable, nothing is stored or sent.
		var moved bool
		var err error
		if secret, moved, err = d.Servers.ClientSecretFor(ctx, in.cfg); err != nil {
			return CredentialResult{}, fmt.Errorf("connections: read the OAuth client secret of %q: %w", in.cfg.Slug, err)
		}
		if moved {
			return failed(FailureUnavailable), nil
		}
	}
	env := lockEnv{box: d.Box, clock: d.Clock, oauth: d.OAuth, secret: secret, secrets: d.Secrets, tracer: kernel.TracerOr(d.Tracer)}
	user, server := in.seen.UserID(), in.seen.Server()

	// Step 1.
	var out locked
	var ask *asking
	err := d.Connections.WithLock(ctx, user, server, func(_ context.Context, current *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
		var write *domain.Connection
		var err error
		out, ask, write, err = decideRenewal(env, in, current)
		return write, expiryAudit(user, server, out.expired), err
	})
	if err != nil {
		return CredentialResult{}, err
	}

	if ask != nil {
		// Step 2: no lock, no database connection.
		got, err := askProvider(ctx, env, in.cfg, ask.refresh)
		if err != nil {
			return CredentialResult{}, err
		}
		// Step 3.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleBound)
		defer cancel()
		err = d.Connections.WithLock(sctx, user, server, func(_ context.Context, current *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
			var write *domain.Connection
			var err error
			out, write, err = settleRenewal(env, in, *ask, got, current)
			return write, expiryAudit(user, server, out.expired), err
		})
		if err != nil {
			return CredentialResult{}, err
		}
	}
	return out.result, nil
}

func failureOf(err error) *domain.RefreshFailure {
	var te *TokenEndpointError
	if errors.As(err, &te) {
		return &domain.RefreshFailure{Status: te.Status, Error: te.Code}
	}
	return nil
}

// expireNow expires the row and reports it.
func expireNow(env lockEnv, current *domain.Connection, reason domain.ExpiryReason) (locked, *domain.Connection) {
	current.Expire(env.clock.Now())
	return locked{result: failed(FailureExpired), expired: reason}, current
}

// decideRenewal (step 1) takes the decision again on the locked row. It returns what to report and
// the connection to write (nil: nothing), or, when the provider has to be asked, what to ask with
// (the report is then empty).
func decideRenewal(env lockEnv, in renewal, current *domain.Connection) (locked, *asking, *domain.Connection, error) {
	if current == nil {
		return locked{result: failed(FailureNeedsConnection)}, nil, nil, nil
	}
	// A forced caller that lost the race to another process takes the new token.
	force := in.forceRefresh && !current.ChangedSince(in.seen)
	plan := current.CredentialPlan(env.clock.Now(), domain.PlanOptions{ForceRefresh: force, Config: in.config})
	switch plan.Action {
	case domain.PlanUse:
		out, err := useToken(env, current)
		return out, nil, nil, err
	case domain.PlanExpired:
		return locked{result: failed(FailureExpired)}, nil, nil, nil
	case domain.PlanExpire:
		out, write := expireNow(env, current, plan.Reason)
		return out, nil, write, nil
	case domain.PlanRefresh:
	}
	// An OAuth connection bound to this config, yet the config has no OAuth client: an
	// inconsistent catalog; leave the connection alone.
	if in.cfg.OAuth == nil {
		return locked{result: failed(FailureNeedsConnection)}, nil, nil, nil
	}
	return locked{}, &asking{seen: current, force: force, refresh: plan.RefreshToken}, nil, nil
}

// useToken reports the row's access token (errOpen when no key opens it).
func useToken(env lockEnv, current *domain.Connection) (locked, error) {
	secret, err := openToken(env.box, current.AccessToken())
	if err != nil {
		return locked{}, err
	}
	return locked{result: ok(secret)}, nil
}

// askProvider (step 2) asks the provider and seals what it answered. The only error is a token
// the box cannot seal; the provider's own outcome is in the answer.
func askProvider(ctx context.Context, env lockEnv, cfg ServerConfig, refresh domain.Sealed) (answer, error) {
	tokens, err := refreshTokens(ctx, env, cfg, refresh)
	if err != nil {
		return answer{err: err}, nil
	}
	access, err := env.box.Seal(tokens.AccessToken.Reveal())
	if err != nil {
		return answer{}, errSeal
	}
	sealed := domain.SealedTokens{Access: domain.NewSealed(access), ExpiresAt: tokens.ExpiresAt}
	if tokens.RefreshToken.Reveal() != "" {
		rt, err := env.box.Seal(tokens.RefreshToken.Reveal())
		if err != nil {
			return answer{}, errSeal
		}
		sealed.Refresh = domain.NewSealed(rt)
	}
	return answer{tokens: tokens, sealed: sealed}, nil
}

// settleRenewal (step 3) judges the provider's answer against the row as it is now.
func settleRenewal(env lockEnv, in renewal, ask asking, got answer, current *domain.Connection) (locked, *domain.Connection, error) {
	if current == nil { // disconnected meanwhile: nothing is stored
		return locked{result: failed(FailureNeedsConnection)}, nil, nil
	}
	if current.ChangedSince(ask.seen) {
		// Issued for another configuration than the one this renewal read: either view may be the
		// stale one, so nothing is decided here; the next resolve does.
		if !current.IssuedFor(in.config) {
			return locked{result: failed(FailureUnavailable)}, nil, nil
		}
		// Two replicas redeemed one refresh token at a provider whose refresh tokens are one-time:
		// this one won, the other got invalid_grant, settled first and expired the row. The row
		// still holds the token this renewal redeemed, so this answer is the only valid grant: it
		// revives the row (written as a normal renewal; the other's expiry record stays).
		if got.err == nil && current.RevivableFor(in.config) && sameToken(env, current.RefreshToken(), ask.refresh) {
			current.Refreshed(got.sealed, env.clock.Now())
			return locked{result: ok(got.tokens.AccessToken)}, current, nil
		}
		// Another process renewed, expired or reconnected it meanwhile: its row wins and this answer
		// (a token, a refusal of a refresh token it may have used first, or none) is dropped.
		plan := current.CredentialPlan(env.clock.Now(), domain.PlanOptions{Config: in.config})
		switch plan.Action {
		case domain.PlanUse:
			out, err := useToken(env, current)
			return out, nil, err
		case domain.PlanExpired:
			return locked{result: failed(FailureExpired)}, nil, nil
		case domain.PlanExpire:
			out, write := expireNow(env, current, plan.Reason)
			return out, write, nil
		case domain.PlanRefresh:
		}
		// Due again already: no second request in this renewal; its token serves while valid.
		return providerDown(env, current, false)
	}
	if got.err != nil {
		if domain.IsRefreshRejected(failureOf(got.err)) {
			out, write := expireNow(env, current, domain.ReasonRefreshRejected)
			return out, write, nil
		}
		// No answer is not a "no": the grant may be fine, so nothing is saved, and a token that has
		// not run out yet still serves.
		return providerDown(env, current, ask.force)
	}
	// Unchanged (a re-seal included): the answer is written over the row as it is now, so a refresh
	// token the provider did not replace keeps its current sealing.
	current.Refreshed(got.sealed, env.clock.Now())
	return locked{result: ok(got.tokens.AccessToken)}, current, nil
}

// sameToken reports whether two sealed tokens open to the same plain text, compared in constant
// time; one that does not open is never the same. Neither value leaves this function.
func sameToken(env lockEnv, a, b domain.Sealed) bool {
	pa, err := openToken(env.box, a)
	if err != nil {
		return false
	}
	pb, err := openToken(env.box, b)
	if err != nil {
		return false
	}
	return env.secrets.Equal(pa, pb)
}

func providerDown(env lockEnv, current *domain.Connection, force bool) (locked, *domain.Connection, error) {
	if current.UsableWhileProviderDown(env.clock.Now(), domain.ProviderDownOptions{ForceRefresh: force}) {
		out, err := useToken(env, current)
		return out, nil, err
	}
	return locked{result: failed(FailureUnavailable)}, nil, nil
}

// errSeal is returned when the secret box cannot seal a token; its text is not kept.
var errSeal = errors.New("connections: a token cannot be sealed with the configured key")

// errNoAnswer stands for a refresh that produced no usable answer.
var errNoAnswer = errors.New("connections: the OAuth provider gave no usable answer")

// refreshTokens asks the provider. A refresh token no key opens, and an answer without an access
// token, count as no answer (an error that is not a *TokenEndpointError).
func refreshTokens(ctx context.Context, env lockEnv, cfg ServerConfig, sealedRefresh domain.Sealed) (TokenSet, error) {
	refresh, err := openToken(env.box, sealedRefresh)
	if err != nil {
		return TokenSet{}, errNoAnswer
	}
	return requestRefresh(ctx, env, cfg, refresh)
}

// requestRefresh is the request itself, in a span. Its error.type is the answer's HTTP status or
// no_answer (a panic included), never the provider's error code: that is the provider's text.
func requestRefresh(ctx context.Context, env lockEnv, cfg ServerConfig, refresh kernel.Secret) (TokenSet, error) {
	ctx, span := env.tracer.Start(ctx, "oauth.refresh", kernel.SpanClient)
	errorType := "no_answer"
	defer func() {
		if errorType != "" {
			span.Fail(errorType)
		}
		span.End()
	}()
	tokens, err := env.oauth.Refresh(ctx, *cfg.OAuth, env.secret, refresh)
	if err != nil {
		if f := failureOf(err); f != nil {
			errorType = "http_" + strconv.Itoa(f.Status)
		}
		return TokenSet{}, err
	}
	if tokens.AccessToken.Reveal() == "" {
		return TokenSet{}, errNoAnswer
	}
	errorType = ""
	return tokens, nil
}

// expiryAudit is the audit record of an expiry, written with it: connection.expired by the person,
// meta.reason. No reason, no record.
func expiryAudit(userID, server string, reason domain.ExpiryReason) []kernel.AuditEntry {
	if reason == "" {
		return nil
	}
	return []kernel.AuditEntry{auditOf(by(userID), "connection.expired", server, map[string]any{"reason": string(reason)})}
}

// MarkExpiredCommand names a connection upstream rejected.
type MarkExpiredCommand struct {
	UserID string
	Server string
}

// MarkExpired turns a ready connection expired because upstream rejected its credential: a PAT at
// once, an OAuth token whose just-refreshed replacement was rejected too (the gateway decides
// which: this use case only records the fact). An unknown or already expired connection is left
// alone and writes nothing. Audit: connection.expired, reason rejected_upstream, in the expiry's
// transaction.
func MarkExpired(ctx context.Context, d Deps, c MarkExpiredCommand) error {
	clock := d.Clock
	return d.Connections.WithLock(ctx, c.UserID, c.Server, func(_ context.Context, current *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
		if current == nil || current.Status() == domain.StatusExpired {
			return nil, nil, nil
		}
		current.Expire(clock.Now())
		return current, expiryAudit(c.UserID, c.Server, domain.ReasonRejectedUpstream), nil
	})
}
