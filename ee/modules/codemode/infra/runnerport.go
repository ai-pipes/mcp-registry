// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/infra/runner"
)

// cancelTimeout bounds a DELETE of a run, whatever the caller's context is.
const cancelTimeout = 10 * time.Second

// protocolVersion is the code runner protocol this gateway speaks.
const protocolVersion = 1

// portLimits are the runner's limits of a run with the snapshot l: its cpuMs, memoryBytes and
// resultBytes, and the idle time derived from its run timeout. For domain.DefaultLimits they are
// runner.DefaultLimits.
func portLimits(l domain.Limits) runner.Limits {
	return runner.Limits{
		CPUMs:       int64(l.CPUMs),
		MemoryBytes: int64(l.MemoryBytes),
		IdleMs:      int64(l.IdleMs()),
		ResultBytes: int64(l.ResultBytes),
	}
}

// runnerPort is the app.Runner over a runner.Client made on the first Start.
type runnerPort struct {
	make   func() (*runner.Client, error)
	mu     sync.Mutex
	client *runner.Client
}

// NewRunnerPort adapts the code runner client to app.Runner. The client is made by newClient on
// the first Start (the composition builds it only once the server serves), under a lock, so
// concurrent Starts make one. A construction that failed is not remembered: the next Start calls
// newClient again, so a runner configuration fixed or a dependency that was not ready yet is
// picked up without a restart. An error of newClient wraps app.ErrRunnerUnavailable.
func NewRunnerPort(newClient func() (*runner.Client, error)) app.Runner {
	return &runnerPort{make: newClient}
}

func (p *runnerPort) get() (*runner.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client != nil {
		return p.client, nil
	}
	c, err := p.make()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", app.ErrRunnerUnavailable, err)
	}
	if c == nil {
		return nil, fmt.Errorf("%w: no client", app.ErrRunnerUnavailable)
	}
	p.client = c
	return c, nil
}

func (p *runnerPort) Start(ctx context.Context, r app.StartRequest) (app.Run, app.Step, error) {
	c, err := p.get()
	if err != nil {
		return nil, app.Step{}, err
	}
	run, step, err := c.Start(ctx, runner.StartRun{
		Protocol:  protocolVersion,
		RunID:     r.RunID,
		Script:    r.Script,
		Stubs:     r.Stubs,
		Functions: r.Functions,
		Limits:    portLimits(r.Limits),
	})
	if err != nil {
		return nil, app.Step{}, wrapUnavailable(err)
	}
	return portRun{run: run}, convertStep(step), nil
}

// portRun is a started run.
type portRun struct{ run *runner.Run }

// Resume sends the reply once: whatever the runner answers, a failure is final.
func (r portRun) Resume(ctx context.Context, seq int64, reply app.Reply) (app.Step, error) {
	step, err := r.run.Resume(ctx, runner.Resume{
		Seq:     seq,
		Outcome: runner.Outcome{OK: reply.OK, Value: reply.Value, Message: reply.Message},
	})
	if err != nil {
		return app.Step{}, wrapUnavailable(err)
	}
	return convertStep(step), nil
}

// Cancel drops the run with a context of its own: the caller's is usually done by now.
func (r portRun) Cancel(context.Context) {
	ctx, cancel := context.WithTimeout(context.Background(), cancelTimeout)
	defer cancel()
	_ = r.run.Cancel(ctx) // best effort: the runner drops an abandoned run itself
}

// wrapUnavailable makes err an app.ErrRunnerUnavailable, keeping the client's error in the chain.
func wrapUnavailable(err error) error {
	if errors.Is(err, app.ErrRunnerUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %w", app.ErrRunnerUnavailable, err)
}

func convertStep(s runner.Step) app.Step {
	return app.Step{
		Type:      s.Type,
		Seq:       s.Seq,
		Function:  s.Function,
		Arguments: s.Arguments,
		Line:      int(s.Line),
		Result:    s.Result,
		Kind:      s.Kind,
		Message:   s.Message,
		Limit:     s.Limit,
	}
}
