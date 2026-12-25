package app

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

const (
	// maxConcurrentChecks is how many versions an instance checks at a time: the checks of one large
	// version take a CPU for up to seconds, and the rest of the registry needs the others.
	maxConcurrentChecks = 2
	// maxRememberedChecks is how many reports an instance remembers. A report is small (at most
	// twenty findings of each rule), and a version never changes.
	maxRememberedChecks = 256
)

// CheckRuns bounds what the content checks cost an instance: the report of a content is remembered,
// callers who ask for the same content at the same time share one run, and few runs go on at a
// time. It knows nothing about permissions: a use case decides first whether the principal may see
// the version. One per process, shared by every use case.
type CheckRuns struct {
	slots chan struct{}

	mu      sync.Mutex
	reports map[string]*list.Element // of checkedContent, by key
	recent  *list.List               // the most recently used first
	running map[string]*checkRun
}

type checkedContent struct {
	digest string // contentKey
	report domain.CheckReport
}

// checkRun is a run in progress. It goes on while somebody waits for it.
type checkRun struct {
	waiters int // guarded by CheckRuns.mu
	cancel  context.CancelFunc
	done    chan struct{}
	report  domain.CheckReport // set before done closes, as err
	err     error
}

// NewCheckRuns makes the bound of one instance.
func NewCheckRuns() *CheckRuns {
	return &CheckRuns{
		slots:   make(chan struct{}, maxConcurrentChecks),
		reports: map[string]*list.Element{}, recent: list.New(), running: map[string]*checkRun{},
	}
}

// do is the report of the content the key identifies: a remembered one, the one of a run in
// progress, or a new run's. The run has its own context, with ctx's values: it ends early only when
// every caller has gone. A failed run is not remembered. Every caller that waits has a span in its own
// trace, around the wait for a slot and the run; what the run reads is in the trace of the caller that
// started it.
func (c *CheckRuns) do(ctx context.Context, tracer kernel.Tracer, key string, check func(context.Context) (domain.CheckReport, error)) (report domain.CheckReport, err error) {
	if err := ctx.Err(); err != nil {
		return domain.CheckReport{}, err
	}
	c.mu.Lock()
	if e, ok := c.reports[key]; ok {
		c.recent.MoveToFront(e)
		report := e.Value.(checkedContent).report
		c.mu.Unlock()
		return ownReport(report), nil
	}
	run := c.running[key]
	ctx, span := kernel.TracerOr(tracer).Start(ctx, "artifact.checks", kernel.SpanInternal, kernel.AttrBool("mcp_registry.shared", run != nil))
	defer func() {
		if err != nil {
			span.Fail(kernel.ErrorLabel(err))
		}
		span.End()
	}()
	if run == nil {
		runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		run = &checkRun{cancel: cancel, done: make(chan struct{})}
		c.running[key] = run
		go c.run(runCtx, key, run, check)
	}
	run.waiters++
	c.mu.Unlock()

	select {
	case <-run.done:
		return ownReport(run.report), run.err
	case <-ctx.Done():
		c.mu.Lock()
		defer c.mu.Unlock()
		if run.waiters--; run.waiters == 0 {
			run.cancel()
			c.forget(key, run) // nobody may join a run that is being stopped
		}
		return domain.CheckReport{}, ctx.Err()
	}
}

func (c *CheckRuns) run(ctx context.Context, key string, run *checkRun, check func(context.Context) (domain.CheckReport, error)) {
	defer run.cancel()
	run.report, run.err = c.inSlot(ctx, check)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forget(key, run)
	if run.err == nil {
		c.remember(key, run.report)
	}
	close(run.done)
}

// inSlot waits for a free slot and runs the checks in it. A panic becomes an error: this is not
// the goroutine of a request, so nothing else would recover it.
func (c *CheckRuns) inSlot(ctx context.Context, check func(context.Context) (domain.CheckReport, error)) (report domain.CheckReport, err error) {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return domain.CheckReport{}, ctx.Err()
	}
	defer func() {
		<-c.slots
		if p := recover(); p != nil {
			report, err = domain.CheckReport{}, errors.New("the content checks panicked: "+fmt.Sprint(p))
		}
	}()
	return check(ctx)
}

// forget takes the run off the ones in progress, unless another took its place. Under mu.
func (c *CheckRuns) forget(key string, run *checkRun) {
	if c.running[key] == run {
		delete(c.running, key)
	}
}

// remember keeps a report and drops the least recently used one over the limit. Under mu.
func (c *CheckRuns) remember(key string, report domain.CheckReport) {
	if _, ok := c.reports[key]; ok {
		return // a run that was given up finished after its successor
	}
	c.reports[key] = c.recent.PushFront(checkedContent{digest: key, report: report})
	if c.recent.Len() > maxRememberedChecks {
		oldest := c.recent.Remove(c.recent.Back()).(checkedContent)
		delete(c.reports, oldest.digest)
	}
}

// ownReport is a copy the caller may change.
func ownReport(r domain.CheckReport) domain.CheckReport {
	r.Findings = slices.Clone(r.Findings)
	return r
}
