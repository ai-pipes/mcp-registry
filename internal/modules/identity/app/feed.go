package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	// FeedPagesPerRun bounds the pages of the events feed one poll reads; the rest waits for the next.
	FeedPagesPerRun = 10
	// FeedStaleAfter is how long the feed may go unread before it is an error.
	FeedStaleAfter = 60 * time.Second
	// feedWarnEvery throttles the warning of a feed that cannot be read.
	feedWarnEvery = time.Minute
)

// The outcomes of a poll, the values of its metric's label.
const (
	feedOK          = "ok"
	feedUnavailable = "unavailable"
	feedRefused     = "refused"
	feedResynced    = "resynced"
)

// FeedMetrics counts the polls of the events feed; outcome is one of ok, unavailable, refused and
// resynced.
type FeedMetrics interface {
	Poll(outcome string)
	Success(at time.Time)
}

// FeedLogger takes the operator-facing records of the feed. *slog.Logger satisfies it.
type FeedLogger interface {
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
	Error(msg string, args ...any)
}

// FeedWatch is what one process remembers between polls, so that a failing feed is reported once a
// minute and a stale one once per episode. Nothing of it is state of the link.
type FeedWatch struct {
	mu                  sync.Mutex
	started, ok, warned time.Time
	stale               bool
}

// NewFeedWatch starts the clock a feed that was never read is stale against.
func NewFeedWatch(now time.Time) *FeedWatch { return &FeedWatch{started: now} }

// feedRun is one poll of a standing link.
type feedRun struct {
	deps  Deps
	watch *FeedWatch
	link  EcosystemLink
	as    ResourceCredentials
}

// PollEcosystemFeed reads what the agents registry's events feed holds after the stored cursor and
// applies it. It reads nothing without a standing link and a resource key; feedWithoutKey tells when
// a missing key leaves a feed unread. A feed that cannot be read leaves the last known state; a
// refused resource refuses every call token until a poll succeeds again. A write another replica or
// a new link has overtaken ends the poll. The error is of the gateway's own store only.
func PollEcosystemFeed(ctx context.Context, deps Deps) error {
	if deps.Trust == nil || deps.Links == nil || deps.Registry == nil {
		return nil
	}
	watch := deps.FeedWatch
	if watch == nil {
		watch = NewFeedWatch(deps.Clock.Now())
	}
	snap, err := deps.Trust.Current(ctx)
	if err != nil {
		return feedStoreFailed(ctx, deps, watch, nil, err)
	}
	if snap.ConfigurationMismatch {
		feedMismatch(deps, watch)
		return nil
	}
	if snap.Resource == nil {
		return feedWithoutKey(ctx, deps, watch)
	}
	row, err := deps.Links.Get(ctx)
	if err != nil {
		return feedStoreFailed(ctx, deps, watch, nil, err)
	}
	if row == nil || row.State != domain.LinkLinked && row.State != domain.LinkRefused {
		return nil
	}
	// What is read with these credentials is written to this row: a process whose configuration
	// names another registry or resource (stale CALL_TOKEN_* variables, a snapshot from before a
	// new link) must not write it.
	if row.Issuer != snap.Resource.Issuer || row.ResourceID != snap.Resource.ID ||
		row.Endpoints.Events != snap.Resource.Endpoints.Events {
		feedMismatch(deps, watch)
		return nil
	}
	run := feedRun{deps: deps, watch: watch, link: *row, as: *snap.Resource}
	// The snapshot may be a moment older than the row: a link is read with the row's own key.
	if row.Source == EcosystemSourceLink {
		c, ok := deps.Trust.CredentialsOf(*row)
		if !ok {
			return nil // the snapshot reports it
		}
		run.as = c
	}
	if err := run.pages(ctx); err != nil {
		return feedStoreFailed(ctx, deps, watch, row.FeedOKAt, err)
	}
	return nil
}

func (r *feedRun) pages(ctx context.Context) error {
	cursor := r.link.FeedCursor
	// Without a cursor nothing says what happened before the head (polls may have failed for
	// long): taking the head is a resync. A refused link stays refused until a later poll.
	if cursor == nil {
		return r.resync(ctx)
	}
	applied, caughtUp := false, false
	for range FeedPagesPerRun {
		page, err := r.deps.Registry.Events(ctx, r.as, cursor)
		if err != nil {
			// Pages applied before the failure were read and stored, so they count as a success of
			// the feed: it is not stale, though this poll is counted by its failure.
			if applied {
				r.succeeded()
			}
			if errors.Is(err, ErrFeedCursor) {
				return r.resync(ctx)
			}
			return r.failed(ctx, err)
		}
		changes := domain.PlanFeedChanges(page.Events, r.deps.Clock.Now())
		if (changes.Skipped > 0 || changes.Anomalies > 0) && r.deps.FeedLogger != nil {
			r.deps.FeedLogger.Warn("ecosystem feed events not fully usable",
				"skipped", changes.Skipped, "anomalies", changes.Anomalies)
		}
		ok, err := r.deps.Links.ApplyFeed(ctx, r.link.Generation, cursor, page.Cursor, changes, nil)
		if err != nil {
			return err
		}
		if !ok {
			return nil // another writer was first, or the link changed
		}
		applied = true
		if !changes.LinkNotBefore.IsZero() {
			r.deps.Trust.Invalidate()
		}
		if !page.More {
			caughtUp = true
			break
		}
		cursor = &page.Cursor
	}
	// The refusal is lifted only with the whole backlog, and so every revocation in it, applied.
	if caughtUp && r.link.State == domain.LinkRefused {
		changed, err := r.deps.Links.SetState(ctx, r.link.Generation, domain.LinkLinked, r.audit(domain.EcosystemLinkRestoredFact))
		if err != nil {
			return err
		}
		if changed {
			r.deps.Trust.Invalidate()
			if r.deps.FeedLogger != nil {
				r.deps.FeedLogger.Info("ecosystem link restored")
			}
		}
	}
	r.count(feedOK)
	r.succeeded()
	return nil
}

// resync starts again from the head of the feed: what lay between is unknown, so every token issued
// before now is refused.
func (r *feedRun) resync(ctx context.Context) error {
	head, err := r.deps.Registry.Events(ctx, r.as, nil)
	if err != nil {
		return r.failed(ctx, err)
	}
	changed, err := r.deps.Links.Resync(ctx, r.link.Generation, head.Cursor, r.audit(domain.EcosystemFeedResyncedFact))
	if err != nil || !changed {
		return err
	}
	r.deps.Trust.Invalidate()
	r.count(feedResynced)
	r.succeeded()
	return nil
}

// failed handles a poll the registry did not answer as wanted.
func (r *feedRun) failed(ctx context.Context, cause error) error {
	if err := ctx.Err(); err != nil {
		return nil //nolint:nilerr // the job is stopping: nothing was learnt about the registry
	}
	if errors.Is(cause, ErrFeedRefused) {
		changed, err := r.deps.Links.SetState(ctx, r.link.Generation, domain.LinkRefused, r.audit(domain.EcosystemLinkRefusedFact))
		if err != nil {
			return err
		}
		if changed {
			r.deps.Trust.Invalidate()
			if r.deps.FeedLogger != nil {
				r.deps.FeedLogger.Error("ecosystem link refused by the registry")
			}
		}
		r.count(feedRefused)
	} else {
		r.count(feedUnavailable)
		reason := "unknown"
		var re *RegistryError
		if errors.As(cause, &re) {
			reason = re.Reason
		}
		r.watch.unavailable(r.deps, reason)
	}
	r.watch.staleness(r.deps, r.link.FeedOKAt)
	return nil
}

func (r *feedRun) succeeded() {
	now := r.deps.Clock.Now()
	r.watch.succeeded(now)
	if r.deps.FeedMetrics != nil {
		r.deps.FeedMetrics.Success(now)
	}
}

func (r *feedRun) count(outcome string) {
	if r.deps.FeedMetrics != nil {
		r.deps.FeedMetrics.Poll(outcome)
	}
}

// audit is the record of a change of the link by the feed; nobody is its actor.
func (r *feedRun) audit(fact func(issuer, resourceID string) domain.AuditFact) []kernel.AuditEntry {
	f := fact(r.link.Issuer, r.link.ResourceID)
	return []kernel.AuditEntry{{Action: f.Action, Meta: f.Meta}}
}

// feedMismatch is a poll skipped because the stored link is not this process's configuration: the
// feed goes unread. The stored success is not looked at, since a process of the other configuration
// may keep it fresh.
func feedMismatch(deps Deps, watch *FeedWatch) {
	if deps.FeedMetrics != nil {
		deps.FeedMetrics.Poll(feedUnavailable)
	}
	watch.unavailable(deps, "configuration_mismatch")
	watch.staleness(deps, nil)
}

// feedWithoutKey is a poll of a process that has the CALL_TOKEN_* variables and no resource key.
// Silent unless the feed of their row has been read or refused: then another replica has the key,
// and while this one leads, nobody reads the feed (nor lifts the refusal).
func feedWithoutKey(ctx context.Context, deps Deps, watch *FeedWatch) error {
	if !deps.EnvTrust {
		return nil
	}
	row, err := deps.Links.Get(ctx)
	if err != nil {
		return feedStoreFailed(ctx, deps, watch, nil, err)
	}
	if row == nil || row.Source != EcosystemSourceEnv || row.FeedOKAt == nil && row.State != domain.LinkRefused {
		return nil
	}
	if deps.FeedMetrics != nil {
		deps.FeedMetrics.Poll(feedUnavailable)
	}
	watch.unavailable(deps, "no_resource_key")
	watch.staleness(deps, row.FeedOKAt)
	return nil
}

// feedStoreFailed is a poll the gateway's own store stopped: the feed goes unread all the same.
func feedStoreFailed(ctx context.Context, deps Deps, watch *FeedWatch, feedOKAt *time.Time, cause error) error {
	if ctx.Err() == nil {
		if deps.FeedMetrics != nil {
			deps.FeedMetrics.Poll(feedUnavailable)
		}
		watch.staleness(deps, feedOKAt)
	}
	return cause
}

func (w *FeedWatch) succeeded(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ok, w.stale = now, false
}

func (w *FeedWatch) unavailable(deps Deps, reason string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := deps.Clock.Now()
	if deps.FeedLogger == nil || !w.warned.IsZero() && now.Sub(w.warned) < feedWarnEvery {
		return
	}
	w.warned = now
	deps.FeedLogger.Warn("ecosystem feed unavailable", "reason", reason)
}

// staleness reports once per episode that the feed has not been read for FeedStaleAfter: since the
// stored success or this process's, or since the process started when there is neither.
func (w *FeedWatch) staleness(deps Deps, feedOKAt *time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	last := w.ok
	if feedOKAt != nil && feedOKAt.After(last) {
		last = *feedOKAt
	}
	if last.IsZero() {
		last = w.started
	}
	if w.stale || deps.FeedLogger == nil || deps.Clock.Now().Sub(last) < FeedStaleAfter {
		return
	}
	w.stale = true
	deps.FeedLogger.Error("ecosystem feed stale")
}
