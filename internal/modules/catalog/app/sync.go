package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// SyncCounts is what a successful synchronisation changed: the tools that were new (or came back),
// the ones whose content changed, and the ones upstream no longer offers.
type SyncCounts struct {
	Added   int
	Changed int
	Removed int
}

// SyncCommand synchronises one server. Principal is the admin who pressed the button; nil is the
// scheduler (or a CLI run without --as): no admin check, and an audit record without an actor
// (meta via "scheduler") only when the run failed with a failure text other than the server's
// last_sync_error (domain.ScheduledFailureIsNew), changed tools, skipped one (over-long or invalid
// x-mcp-header) or found another protocol version than the stored one.
//
// Via names, for a run without Principal, what started it in the catalog sync log record
// (ViaListChanged for the watcher; empty: nothing); the audit record says "scheduler" anyway.
type SyncCommand struct {
	Principal *Principal
	Slug      string
	Via       string
}

// CodeInternal is the code of a synchronisation that failed unexpectedly (see
// SyncServerRecordingFailure); its message is the stored internal failure text.
const CodeInternal = "internal"

// SyncOutcome is the result of one server in SyncAllServers: OK, or the code of the error
// (needs_connection, sync_failed, internal...).
type SyncOutcome struct {
	Slug string
	OK   bool
	Code string
}

// SyncServer fetches the upstream tools/list and stores it as the server's tool snapshot.
//
// Order of steps: the attempt's start time is read first (before the admin check; a slower, older
// attempt never overwrites a newer one); admin check; the server must exist and be active
// (not_found `active server "<slug>" not found`, nothing recorded); credentials; tools/list;
// on failure: the sync state with the failure text and its audit record (one transaction), then
// the error; on success: a second clock reading, the tool snapshot (tools and their events, one
// transaction), then the sync state (start time, error cleared, the admin remembered as the sync
// owner) with the audit record (one transaction). On any failure the tools are untouched and
// last_sync_error says why.
//
// The error is a kernel.DomainError for what is expected: forbidden, not_found, needs_connection
// (the admin must connect the server; HTTP 400) and sync_failed (message: the failure text;
// HTTP 502). Anything else (the database, a secret no key opens) is returned as it is and not
// recorded; SyncServerRecordingFailure records it.
func SyncServer(ctx context.Context, deps Deps, cmd SyncCommand) (SyncCounts, error) {
	counts, refusal, err := syncServer(ctx, deps, cmd)
	if err != nil {
		return SyncCounts{}, err
	}
	if refusal != nil {
		return SyncCounts{}, refusal
	}
	return counts, nil
}

// syncServer separates what is expected (a refusal: the answer to the caller) from what is not.
func syncServer(ctx context.Context, deps Deps, cmd SyncCommand) (SyncCounts, *kernel.DomainError, error) {
	startedAt := deps.Clock.Now()
	if cmd.Principal != nil {
		if err := requireAdmin(*cmd.Principal); err != nil {
			return refused(err)
		}
	}
	server, err := deps.Servers.FindBySlug(ctx, cmd.Slug)
	if err != nil {
		return SyncCounts{}, nil, err
	}
	if server == nil || server.Status() != domain.StatusActive {
		return refused(kernel.NewDomainError(domain.CodeNotFound, `active server "`+cmd.Slug+`" not found`))
	}
	var startedBy *string
	if cmd.Principal != nil {
		id := cmd.Principal.UserID
		startedBy = &id
	}
	scheduler := cmd.Principal == nil
	auditAs := func(action string, meta map[string]any) []kernel.AuditEntry {
		if scheduler {
			meta["via"] = viaScheduler
			slug := server.Slug()
			return []kernel.AuditEntry{{Action: action, Target: &slug, Meta: meta}}
		}
		return []kernel.AuditEntry{auditOf(*cmd.Principal, action, server.Slug(), meta)}
	}
	syncAudit := func(meta map[string]any) []kernel.AuditEntry { return auditAs("server.sync", meta) }
	// saveState writes the sync state with its audit records in one transaction.
	saveState := func(ctx context.Context, rec domain.SyncRecord, audit []kernel.AuditEntry) error {
		err := deps.Servers.SaveSyncState(ctx, server.Slug(), rec, audit)
		if _, refusal := kernel.AsDomainError(err); err == nil || refusal || !scheduler || len(audit) == 0 {
			return err
		}
		// Nobody is waiting for a scheduled run: its result stands without the record, whose miss
		// is logged (by label, never the error text).
		logError(deps, "scheduled sync audit not written", "server", server.Slug(), "err", kernel.ErrorLabel(err))
		return deps.Servers.SaveSyncState(ctx, server.Slug(), rec, nil)
	}
	previousError := server.LastSyncError()
	storedProtocol := server.ProtocolVersion()
	fail := func(ctx context.Context, problem domain.SyncProblem) (SyncCounts, *kernel.DomainError, error) {
		var audit []kernel.AuditEntry
		// A scheduled run repeating the failure already on record tells nobody anything new.
		if !scheduler || domain.ScheduledFailureIsNew(previousError, problem) {
			audit = syncAudit(map[string]any{"error": string(problem.Failure)})
		}
		if err := saveState(ctx, domain.SyncFailureRecord(problem, startedAt), audit); err != nil {
			return SyncCounts{}, nil, err
		}
		code := domain.CodeSyncFailed
		if problem.Failure == domain.FailureNeedsConnection {
			code = domain.CodeNeedsConnection
		}
		return SyncCounts{}, kernel.NewDomainError(code, problem.Text()), nil
	}

	// An a2a server is synchronised from its agent's card, every other from its upstream.
	source := upstreamTools
	if server.Kind() == domain.KindA2A {
		source = agentTools
	}
	found, problem, err := source(ctx, deps, server, startedBy, auditAs)
	if err != nil {
		return SyncCounts{}, nil, err
	}
	// The source has answered: what follows is written whole, so tools are never updated while the
	// sync state and the audit record are lost to a cancelled caller.
	if problem != nil {
		return fail(context.WithoutCancel(ctx), *problem)
	}
	ctx = context.WithoutCancel(ctx)
	kept, skipped, failure := domain.LimitSnapshots(found.snapshots, deps.MaxTools)
	if failure != "" {
		return fail(ctx, domain.Problem(failure))
	}
	// A tool the client dropped for an invalid x-mcp-header is skipped like an over-long one:
	// a stored live version stays, a new one is not added.
	skipped = domain.MergeSkipped(skipped, found.dropped)
	for _, d := range found.dropped {
		logWarn(deps, "upstream tool dropped: invalid x-mcp-header", "server", server.Slug(), "tool", d.Name, "reason", d.Reason)
	}
	protocolChanged := domain.ProtocolChanged(storedProtocol, found.protocol)
	if len(skipped) > 0 {
		if kept, err = keepStoredVersions(ctx, deps, server.Slug(), kept, skipped); err != nil {
			return SyncCounts{}, nil, err
		}
	}
	applied, err := deps.Tools.ApplySnapshot(ctx, server.Slug(), kept, deps.Clock.Now())
	if err != nil {
		return SyncCounts{}, nil, err
	}
	changedOnly := withoutRefs(applied.ChangedRefs, applied.AddedRefs)
	counts := SyncCounts{Added: len(applied.AddedRefs), Changed: len(changedOnly), Removed: len(applied.RemovedRefs)}
	if scheduler && counts == (SyncCounts{}) && len(skipped) == 0 && !protocolChanged {
		// Nothing to tell: a scheduled run that changed nothing leaves no trace beyond its state.
		if err := saveState(ctx, domain.SyncSuccess(startedBy, startedAt, found.protocol).WithListChanged(found.listChanged), nil); err != nil {
			return SyncCounts{}, nil, err
		}
		return counts, nil, nil
	}
	meta := map[string]any{"added": counts.Added, "changed": counts.Changed, "removed": counts.Removed}
	if scheduler {
		meta["tools"] = map[string]any{
			"added":   domain.SyncAuditNames(applied.AddedRefs, domain.SyncAuditNameLimit),
			"changed": domain.SyncAuditNames(changedOnly, domain.SyncAuditNameLimit),
			"removed": domain.SyncAuditNames(applied.RemovedRefs, domain.SyncAuditNameLimit),
		}
	}
	if len(skipped) > 0 {
		meta["skipped"] = skipped[:min(len(skipped), domain.SyncAuditNameLimit)]
	}
	flagged, err := flaggedTools(ctx, deps, kept, append(slices.Clone(applied.AddedRefs), changedOnly...))
	if err != nil {
		return SyncCounts{}, nil, err
	}
	if len(flagged) > 0 {
		meta["flagged"] = flagged[:min(len(flagged), domain.SyncAuditNameLimit)]
		logWarn(deps, "content checks found something in upstream tools", "server", server.Slug(), "tools", len(flagged))
	}
	if protocolChanged {
		meta["protocol"] = map[string]any{"from": *storedProtocol, "to": found.protocol}
	}
	if err := saveState(ctx, domain.SyncSuccess(startedBy, startedAt, found.protocol).WithListChanged(found.listChanged), syncAudit(meta)); err != nil {
		return SyncCounts{}, nil, err
	}
	if protocolChanged && deps.Logger != nil {
		deps.Logger.Info("upstream protocol changed", "server", server.Slug(), "from", *storedProtocol, "to", found.protocol)
	}
	if scheduler && deps.Logger != nil {
		args := []any{"server", server.Slug(), "added", counts.Added, "changed", counts.Changed, "removed", counts.Removed}
		if len(skipped) > 0 {
			args = append(args, "skipped", len(skipped))
		}
		if cmd.Via != "" {
			args = append(args, "via", cmd.Via)
		}
		deps.Logger.Info("catalog sync", args...)
	}
	return counts, nil, nil
}

// foundTools is what the source of a server's tools answered.
type foundTools struct {
	snapshots []domain.ToolSnapshot
	// protocol is the MCP version of an upstream ("" = not known), and always "" for an agent: the
	// version of its address is written with the address, never by the sync state.
	protocol    string
	listChanged bool
	dropped     []kernel.UpstreamDroppedTool
}

// auditFunc makes the audit record of an action of this synchronisation.
type auditFunc = func(action string, meta map[string]any) []kernel.AuditEntry

// toolSource reads the tools of a server: what it found, or the problem to record, or an
// unexpected error.
type toolSource = func(ctx context.Context, deps Deps, server *domain.Server, startedBy *string, audit auditFunc) (foundTools, *domain.SyncProblem, error)

func upstreamTools(ctx context.Context, deps Deps, server *domain.Server, startedBy *string, _ auditFunc) (foundTools, *domain.SyncProblem, error) {
	headers, failure, err := headersFor(ctx, deps, server, startedBy)
	if err != nil {
		return foundTools{}, nil, err
	}
	if failure != "" {
		return problemOf(domain.Problem(failure))
	}
	listed, err := deps.Upstream.ListTools(ctx, kernel.UpstreamTarget{
		URL: server.URL(), Headers: headers, Timeout: time.Duration(server.TimeoutMs()) * time.Millisecond,
		MaxResponseBytes: deps.MaxResponseBytes,
	})
	if err != nil {
		// A cancellation before or during tools/list comes back as a non-upstream error (the client
		// never turns the caller's cancellation into an upstream failure) and records nothing.
		if ue, ok := kernel.AsUpstreamError(err); ok {
			return problemOf(domain.SyncProblemOfUpstream(ue))
		}
		return foundTools{}, nil, err
	}
	snapshots := make([]domain.ToolSnapshot, len(listed.Tools))
	for i, u := range listed.Tools {
		snapshots[i] = domain.SnapshotFromUpstream(u)
	}
	return foundTools{snapshots: snapshots, protocol: listed.Protocol, listChanged: listed.ToolsListChanged, dropped: listed.Dropped}, nil, nil
}

func problemOf(p domain.SyncProblem) (foundTools, *domain.SyncProblem, error) {
	return foundTools{}, &p, nil
}

// agentTools reads the card of the server's agent, takes its address by the domain's rules (saved
// at once with its audit record, also when it only waits for review) and makes a tool of each
// skill. While an address waits, the tools of that card are not taken either.
func agentTools(ctx context.Context, deps Deps, server *domain.Server, _ *string, audit auditFunc) (foundTools, *domain.SyncProblem, error) {
	if deps.Agents == nil {
		return problemOf(domain.Problem(domain.FailureBridgeNotReady))
	}
	doc, err := deps.Agents.AgentCard(ctx, server.AgentID())
	switch {
	case err != nil && ctx.Err() != nil:
		return foundTools{}, nil, err
	case errors.Is(err, ErrBridgeNotReady):
		return problemOf(domain.Problem(domain.FailureBridgeNotReady))
	case errors.Is(err, ErrAgentCardUnavailable):
		return problemOf(domain.Problem(domain.FailureAgentCardUnread))
	case err != nil:
		return foundTools{}, nil, err
	case !doc.AcceptsDelegated:
		return problemOf(domain.Problem(domain.FailureAgentNoDelegation))
	}
	card, err := domain.ParseAgentCard(doc.Card)
	if err != nil {
		return problemOf(domain.SyncProblemOfCard(err))
	}
	if err := server.ApplyAgentCard(card.URL, card.Protocol, doc.CardURL, deps.AgentHosts, deps.Clock.Now()); err != nil {
		return problemOf(domain.SyncProblemOfCard(err))
	}
	if events := server.PullEvents(); len(events) > 0 {
		eff := kernel.Effects{Events: events, Audit: audit("server.agent_address", map[string]any{"held": server.NeedsReview()})}
		if err := deps.Servers.Save(context.WithoutCancel(ctx), server, eff); err != nil {
			return foundTools{}, nil, err
		}
	}
	if server.NeedsReview() {
		return problemOf(domain.Problem(domain.FailureAgentAddressReview))
	}
	snapshots, skipped := domain.ToolsFromAgentCard(card)
	if len(skipped) > 0 {
		logWarn(deps, "agent skills that cannot name a tool were skipped", "server", server.Slug(), "count", len(skipped))
	}
	return foundTools{snapshots: snapshots}, nil, nil
}

// viaScheduler is the audit meta "via" of a synchronisation nobody started by hand.
const viaScheduler = "scheduler"

// keepStoredVersions adds to kept the stored snapshot of every skipped tool the catalog still
// offers, so a description over the limit leaves the previous version in place instead of
// removing it. A skipped tool that is new (or removed before) is simply not added.
func keepStoredVersions(ctx context.Context, deps Deps, slug string, kept []domain.ToolSnapshot, skipped []string) ([]domain.ToolSnapshot, error) {
	stored, err := deps.Tools.ListByServer(ctx, slug)
	if err != nil {
		return nil, err
	}
	live := make(map[string]*domain.Tool, len(stored))
	for _, t := range stored {
		if !t.IsRemoved() {
			live[t.Name()] = t
		}
	}
	for _, name := range skipped {
		if t, ok := live[name]; ok {
			kept = append(kept, t.Snapshot())
			delete(live, name) // a name listed twice is kept once
		}
	}
	return kept, nil
}

// flaggedTools is the names of the new and changed tools (refs) the content checks found something
// in, in the order of refs. They are stored and served all the same: the audit record and the
// server's page tell the administrator, who can hide them.
func flaggedTools(ctx context.Context, deps Deps, kept []domain.ToolSnapshot, refs []string) ([]string, error) {
	out := []string{}
	if deps.Checker == nil || len(refs) == 0 {
		return out, nil
	}
	byName := make(map[string]domain.ToolSnapshot, len(kept))
	for _, s := range kept {
		if _, ok := byName[s.Name]; !ok { // the first of a name is the stored one (ReconcileTools)
			byName[s.Name] = s
		}
	}
	for _, name := range domain.SyncAuditNames(refs, len(refs)) {
		checks, err := deps.Checker.CheckTool(ctx, byName[name].Texts())
		if err != nil {
			return nil, err
		}
		if checks.Found() {
			out = append(out, name)
		}
	}
	return out, nil
}

// withoutRefs is refs without those in drop, in order.
func withoutRefs(refs, drop []string) []string {
	gone := make(map[string]bool, len(drop))
	for _, r := range drop {
		gone[r] = true
	}
	out := []string{}
	for _, r := range refs {
		if !gone[r] {
			out = append(out, r)
		}
	}
	return out
}

func refused(err error) (SyncCounts, *kernel.DomainError, error) {
	if de, ok := kernel.AsDomainError(err); ok {
		return SyncCounts{}, de, nil
	}
	return SyncCounts{}, nil, err
}

// headersFor builds the upstream headers for synchronising this server, or says why there are
// none: a failure to record (never both). An error is unexpected.
func headersFor(ctx context.Context, deps Deps, server *domain.Server, startedBy *string) (kernel.UpstreamHeaders, domain.SyncFailure, error) {
	switch server.Auth().CredentialSource() {
	case domain.SourceNone:
		return domain.HeaderFor(server.Auth(), kernel.Secret{}), "", nil
	case domain.SourcePersonal:
		owner := server.SyncCredentialsOwner(startedBy)
		active := false
		if owner != nil {
			var err error
			if active, err = deps.Credentials.IsActiveAdmin(ctx, *owner); err != nil {
				return nil, "", err
			}
		}
		if !domain.MayLend(owner, active) {
			return nil, domain.FailureNeedsConnection, nil
		}
		credential, err := deps.Credentials.PersonalSecret(ctx, toServerCallTarget(server), *owner)
		if err != nil {
			return nil, "", err
		}
		if credential.Failure != "" {
			return nil, domain.FailureOfCredential(credential.Failure), nil
		}
		return domain.HeaderFor(server.Auth(), credential.Secret), "", nil
	default:
		sealed := server.SealedSecret()
		if sealed == nil {
			return nil, domain.FailureNoSecret, nil
		}
		secret, err := deps.Box.Open(sealed)
		if err != nil {
			return nil, "", err
		}
		return domain.HeaderFor(server.Auth(), kernel.NewSecret(secret)), "", nil
	}
}

// SyncServerRecordingFailure is SyncServer that absorbs an unexpected error (a database blip, a
// secret no key opens): it is logged without its message and recorded as the server's internal
// sync failure, and the answer is a DomainError with code "internal" and the stored text. Expected
// refusals pass through unchanged. A cancelled context (shutdown) is returned as it is and
// recorded as nothing.
func SyncServerRecordingFailure(ctx context.Context, deps Deps, cmd SyncCommand) (SyncCounts, error) {
	startedAt := deps.Clock.Now()
	counts, refusal, err := guardedSync(ctx, deps, cmd)
	if err == nil {
		if refusal != nil {
			return SyncCounts{}, refusal
		}
		return counts, nil
	}
	if ctx.Err() != nil {
		return SyncCounts{}, err
	}
	logError(deps, "catalog sync failed", "server", cmd.Slug, "err", kernel.ErrorLabel(err))
	if stateErr := deps.Servers.SaveSyncState(ctx, cmd.Slug, domain.SyncFailureRecord(domain.Problem(domain.FailureInternal), startedAt), nil); stateErr != nil {
		logError(deps, "sync state not saved", "server", cmd.Slug, "err", kernel.ErrorLabel(stateErr))
	}
	return SyncCounts{}, kernel.NewDomainError(CodeInternal, domain.SyncFailureText(domain.FailureInternal))
}

// errPanicked stands for a recovered panic; its value is never kept (it may quote secrets).
type errPanicked struct{}

func (errPanicked) Error() string { return "panic during sync" }

// Code is the content-free label ErrorLabel logs.
func (errPanicked) Code() string { return "panic" }

// guardedSync is syncServer with a panic turned into an unexpected error.
func guardedSync(ctx context.Context, deps Deps, cmd SyncCommand) (counts SyncCounts, refusal *kernel.DomainError, err error) {
	defer func() {
		if recover() != nil {
			counts, refusal, err = SyncCounts{}, nil, errPanicked{}
		}
	}()
	return syncServer(ctx, deps, cmd)
}

func logWarn(deps Deps, msg string, args ...any) {
	if deps.Logger != nil {
		deps.Logger.Warn(msg, args...)
	}
}

func logError(deps Deps, msg string, args ...any) {
	if deps.Logger != nil {
		deps.Logger.Error(msg, args...)
	}
}

// SyncAllServers is the scheduler's run: every active server in turn (sequential: a few
// upstreams, and no burst against them every interval) as the scheduler (no admin; audited
// without an actor only when a run fails differently from the last one, changes tools or skips one).
// One failure does not stop the others, not even an unexpected one (recorded as internal). The
// outcomes are in slug order. A cancelled context ends the run early and is returned with the
// outcomes so far.
func SyncAllServers(ctx context.Context, deps Deps) ([]SyncOutcome, error) {
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []SyncOutcome{}
	for _, l := range listing {
		if l.Server.Status() != domain.StatusActive {
			continue
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		slug := l.Server.Slug()
		_, err := SyncServerRecordingFailure(ctx, deps, SyncCommand{Slug: slug})
		switch {
		case err == nil:
			out = append(out, SyncOutcome{Slug: slug, OK: true})
		case ctx.Err() != nil:
			return out, ctx.Err()
		default:
			code := CodeInternal
			if de, ok := kernel.AsDomainError(err); ok {
				code = de.Code
			}
			out = append(out, SyncOutcome{Slug: slug, Code: code})
		}
	}
	return out, nil
}

// RegisterServer creates a server and, as the creating admin, synchronises it at once. A failed
// synchronisation (needs_connection, upstream down, an unexpected error...) does not undo the
// creation and is not an error of the registration: it is recorded as the server's
// last_sync_error, which the returned view carries (the REST route answers created with that
// view; the CLI prints "sync failed: <LastSyncError>" and exits 1). The view is read after the
// sync, so LastSyncAt, LastSyncError and ToolCount are current. A context that ends while the
// sync waits on the upstream is the one exception: the view of the created server comes back with
// ErrFirstSyncInterrupted.
func RegisterServer(ctx context.Context, deps Deps, cmd CreateServerCommand) (ServerView, error) {
	// The creation (the row, its events, its audit records) is written whole: a cancelled caller
	// does not decide, half-way, whether the server exists.
	created, err := CreateServer(context.WithoutCancel(ctx), deps, cmd)
	if err != nil {
		return ServerView{}, err
	}
	// The server exists: whatever the sync answers, the creation stands.
	_, syncErr := SyncServerRecordingFailure(ctx, deps, SyncCommand{Principal: &cmd.Principal, Slug: created.Slug})
	_, answered := kernel.AsDomainError(syncErr)
	interrupted := syncErr != nil && !answered && ctx.Err() != nil
	view := created
	listing, err := deps.Servers.List(context.WithoutCancel(ctx))
	if err != nil {
		return ServerView{}, err
	}
	for _, l := range listing {
		if l.Server.Slug() == created.Slug {
			view = toServerView(l.Server, l.ToolCount)
			break
		}
	}
	if interrupted {
		return view, ErrFirstSyncInterrupted
	}
	return view, nil
}

// ErrFirstSyncInterrupted is what RegisterServer returns, together with the view of the server
// that was created, when the caller's context ended while the first synchronisation waited on the
// upstream: nothing about that attempt is recorded.
var ErrFirstSyncInterrupted = errors.New("first sync interrupted")
