// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain/typegen"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// The texts the agent gets (design 7 and 9).
const (
	msgNotLicensed    = "Code mode is unavailable: the licence does not include it."
	msgRunnerDown     = "The code runner is unavailable. Try again later."
	msgRunnerFault    = "The code runner broke the protocol; the run was stopped."
	msgShuttingDown   = "The gateway is shutting down. Try again."
	msgRunTime        = "The run took longer than %s seconds."
	msgCalls          = "The script made more than %d tool calls."
	msgAnswerSize     = "%s answered more than %s."
	msgResultSize     = "The result is larger than %d bytes of JSON."
	msgRunsInProgress = "You have %d runs in progress. Wait for one to end."
	msgRunInProgress  = "You have 1 run in progress. Wait for one to end."
	msgContract       = "%s answered a value that does not match its contract at %s: expected %s."
	msgPagingBroken   = "%s said there are more items but gave no next offset."
	msgInputRequired  = "%s asked for input, which a script cannot give."
	msgTask           = "%s started a long-running task, which a script cannot wait for."
	msgToolFailed     = "%s failed."
	msgNoVariant      = "%s cannot be called with this value of %s."
	// msgInternal is call_tool's text for a call that failed inside the gateway.
	msgInternal = "Internal error."
	// msgScriptFailed stands for a message the runner left empty.
	msgScriptFailed = "The script failed."
)

// MessageNotLicensed is the text an unlicensed gateway answers describe_functions and
// execute_code with.
const MessageNotLicensed = msgNotLicensed

// Executed is how a run ended: its result, or the error that ended it, and the tool calls it made.
type Executed struct {
	OK     bool
	Result json.RawMessage
	Error  *domain.ScriptError
	Calls  int
}

// The causes that end a run's context, besides the agent leaving.
var (
	errRunTime  = errors.New("codemode: the run time is over")
	errStopping = errors.New("codemode: the gateway is shutting down")
)

const (
	// cancelBound bounds the DELETE of a run that the gateway ends.
	cancelBound = 5 * time.Second
	// writeBound bounds the run log's writes, made after the request may have ended.
	writeBound = 5 * time.Second
)

// The kinds a failed step may carry (design 8): contract and unavailable are the gateway's.
var runnerKinds = map[string]domain.ErrorKind{
	"syntax": domain.ErrSyntax, "type": domain.ErrType, "runtime": domain.ErrRuntime,
	"tool": domain.ErrTool, "limit": domain.ErrLimit,
}

// The limits a failed step may name (design 9).
var limitNames = map[string]domain.LimitName{
	string(domain.LimitRunTime): domain.LimitRunTime, string(domain.LimitCPUTime): domain.LimitCPUTime,
	string(domain.LimitMemory): domain.LimitMemory, string(domain.LimitCalls): domain.LimitCalls,
	string(domain.LimitAnswerSize): domain.LimitAnswerSize, string(domain.LimitResultSize): domain.LimitResultSize,
	string(domain.LimitRunsInProgress): domain.LimitRunsInProgress,
}

// ExecuteCode runs a script on the code runner (design 7.2). Each tool call the script makes goes
// through the gateway's CallTool as the person, against the table of functions built for this run.
// The run is logged without its code. An unlicensed gateway is ErrNotLicensed; an agent that left
// gets the context's error (the run is logged as cancelled).
func ExecuteCode(ctx context.Context, d Deps, p Principal, script string) (Executed, error) {
	if !d.Licensed() {
		return Executed{}, ErrNotLicensed
	}
	if d.Settings == nil {
		return Executed{}, ErrSettingsNotWired
	}
	// The run's limits, once: a setting changed meanwhile never affects it.
	x := &execution{d: d, p: p, lim: d.Settings.Limits(ctx), called: map[string]bool{}}
	row := RunRecord{
		UserID: p.UserID, TokenID: loggedTokenID(p), RequestID: kernel.AuditContextOf(ctx).RequestID,
		StartedAt: d.Clock.Now(), CodeSHA256: d.Digest.DigestBytes([]byte(script)), CodeBytes: len(script),
	}
	var (
		res Executed
		err error
	)
	switch {
	case closed(d.Stopping):
		res = x.failure(ending(domain.ErrUnavailable, msgShuttingDown))
	default:
		// The slot first: a person at the cap costs no table build.
		runID, ok, slotErr := d.Runs.AcquireSlot(ctx, p.UserID, x.lim.RunsPerPerson, x.lim.SlotWindow())
		if slotErr != nil {
			return Executed{}, slotErr
		}
		if !ok {
			n, _ := x.lim.RunCap()
			res = x.failure(limitEnding(domain.LimitRunsInProgress, runsInProgressText(n)))
			break
		}
		row.ID, x.runID = runID, runID
		defer x.releaseSlot(ctx)
		res, err = x.run(ctx, script)
	}
	row.Calls, row.Functions = x.calls, x.functions()
	row.Outcome = x.outcome
	row.Duration = d.Clock.Now().Sub(row.StartedAt)
	x.record(ctx, row)
	return res, err
}

// runsInProgressText is the refusal of a person at the cap of n runs.
func runsInProgressText(n int) string {
	if n == 1 {
		return msgRunInProgress
	}
	return fmt.Sprintf(msgRunsInProgress, n)
}

// sizeText is a byte count as the agent reads it: in MiB or KiB when it is a whole number of them.
func sizeText(n int) string {
	switch {
	case n%(1<<20) == 0:
		return strconv.Itoa(n>>20) + " MiB"
	case n%(1<<10) == 0:
		return strconv.Itoa(n>>10) + " KiB"
	}
	return strconv.Itoa(n) + " bytes"
}

// loggedTokenID is the run log's token id: the sk_ token's, none for a session or an OAuth token
// (as the gateway's call log).
func loggedTokenID(p Principal) string {
	if p.Via != identity.ViaToken {
		return ""
	}
	return p.TokenID
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// entry is one function of a run's table: what the script may call, and the tool behind it.
type entry struct {
	fn typegen.Function
	// ref is the tool, "<server>.<tool>".
	ref      string
	contract domain.Contract
	// extra is true when the function takes **kwargs (the input schema is not a plain record):
	// arguments beyond fn.Args pass under their own names.
	extra bool
}

// execution is one run in progress.
type execution struct {
	d Deps
	p Principal
	// lim is the run's snapshot of the limits, taken at its start.
	lim   domain.Limits
	runID string
	table map[string]entry
	calls int
	// called are the functions of the table the script called.
	called map[string]bool
	// lastFailed is the tool of the last call that failed, for a tool error.
	lastFailed string
	outcome    domain.Outcome
}

// runEnd is why the gateway ends a run: a ScriptError, or the agent leaving (cancelled).
type runEnd struct {
	err       domain.ScriptError
	cancelled bool
}

func ending(kind domain.ErrorKind, message string) *runEnd {
	return &runEnd{err: domain.NewScriptError(kind, message)}
}

func limitEnding(l domain.LimitName, message string) *runEnd {
	e := ending(domain.ErrLimit, message)
	e.err.Limit = l
	return e
}

// failure is the answer for a run that e ended, and its outcome.
func (x *execution) failure(e *runEnd) Executed {
	se := e.err
	x.outcome = domain.OutcomeOf(&se)
	return Executed{Error: &se, Calls: x.calls}
}

func (x *execution) functions() []string {
	out := make([]string, 0, len(x.called))
	for n := range x.called {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// run builds the table, starts the run and answers its calls until it ends. The run deadline
// bounds the table build too.
func (x *execution) run(ctx context.Context, script string) (Executed, error) {
	timeout := x.d.RunTimeout
	if timeout == 0 {
		timeout = x.lim.RunTimeout()
	}
	base, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	runCtx, cancel := context.WithTimeoutCause(base, timeout, errRunTime)
	defer cancel()
	if x.d.Stopping != nil {
		go func() {
			select {
			case <-x.d.Stopping:
				stop(errStopping)
			case <-base.Done():
			}
		}()
	}

	stubs, err := x.buildTable(runCtx, script)
	if err != nil {
		if e := x.contextEnd(runCtx); e != nil {
			return x.ended(ctx, e)
		}
		x.outcome = domain.OutcomeUnavailable
		return Executed{}, err
	}
	x.refreshSlot(ctx)

	names := make([]string, 0, len(x.table))
	for n := range x.table {
		names = append(names, n)
	}
	sort.Strings(names)
	run, step, err := x.d.Runner.Start(runCtx, StartRequest{RunID: x.runID, Script: script, Stubs: stubs, Functions: names, Limits: x.lim})
	if err != nil {
		if e := x.contextEnd(runCtx); e != nil {
			return x.ended(ctx, e)
		}
		x.d.Logger.Warn("codemode: runner unavailable", "run", x.runID, "err", kernel.ErrorLabel(err))
		return x.failure(ending(domain.ErrUnavailable, msgRunnerDown)), nil
	}
	defer x.cancelOnPanic(ctx, run)
	for {
		switch step.Type {
		case StepDone:
			res, e := x.done(step)
			if e != nil {
				return x.stop(ctx, run, e)
			}
			return res, nil
		case StepFailed:
			se, ok := x.scriptError(step)
			if !ok {
				return x.stop(ctx, run, x.fault(step.Function, "failed step"))
			}
			return x.failure(&runEnd{err: se}), nil
		case StepCall:
			reply, e := x.call(runCtx, step)
			if e != nil {
				return x.stop(ctx, run, e)
			}
			if step, err = run.Resume(runCtx, step.Seq, reply); err != nil {
				if e := x.contextEnd(runCtx); e != nil {
					return x.stop(ctx, run, e)
				}
				x.d.Logger.Warn("codemode: runner unavailable", "run", x.runID, "err", kernel.ErrorLabel(err))
				return x.stop(ctx, run, ending(domain.ErrUnavailable, msgRunnerDown))
			}
		default:
			return x.stop(ctx, run, x.fault("", "unknown step"))
		}
	}
}

// cancelOnPanic drops a run the runner still holds when the gateway panics while answering it, then
// panics on: the runner's worker, and the gateway's count of open runs that shutdown waits on, are
// not left held.
func (x *execution) cancelOnPanic(ctx context.Context, run Run) {
	r := recover()
	if r == nil {
		return
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelBound)
	defer cancel()
	run.Cancel(cctx)
	panic(r)
}

// stop ends a run the runner still holds: it is dropped in the background.
func (x *execution) stop(ctx context.Context, run Run, e *runEnd) (Executed, error) {
	go func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelBound)
		defer cancel()
		run.Cancel(cctx)
	}()
	return x.ended(ctx, e)
}

// ended is the answer for e: the agent that left gets the context's error.
func (x *execution) ended(ctx context.Context, e *runEnd) (Executed, error) {
	if e.cancelled {
		x.outcome = domain.OutcomeCancelled
		return Executed{Calls: x.calls}, context.Cause(ctx)
	}
	return x.failure(e), nil
}

// contextEnd is why the run's context ended, nil while it has not.
func (x *execution) contextEnd(runCtx context.Context) *runEnd {
	if runCtx.Err() == nil {
		return nil
	}
	switch context.Cause(runCtx) {
	case errRunTime:
		secs := strconv.FormatFloat(float64(x.lim.RunTimeoutMs)/1000, 'f', -1, 64)
		return limitEnding(domain.LimitRunTime, fmt.Sprintf(msgRunTime, secs))
	case errStopping:
		return ending(domain.ErrUnavailable, msgShuttingDown)
	}
	return &runEnd{cancelled: true}
}

// maxLoggedFunction bounds a function name the runner sent that a log record may hold.
const maxLoggedFunction = 128

// fault ends a run whose runner broke the protocol. Only the function's name is logged: the
// protocol makes it an identifier, never a value. A name over maxLoggedFunction bytes is logged by
// its length only: a runner that broke the protocol could otherwise write a person's data, or
// megabytes, into the log as a name.
func (x *execution) fault(function, what string) *runEnd {
	if len(function) > maxLoggedFunction {
		x.d.Logger.Error("codemode: runner fault", "run", x.runID, "function_len", len(function), "what", what)
	} else {
		x.d.Logger.Error("codemode: runner fault", "run", x.runID, "function", function, "what", what)
	}
	return ending(domain.ErrUnavailable, msgRunnerFault)
}

// done is the run's result, refused when its compact JSON is over the run's resultBytes.
func (x *execution) done(step Step) (Executed, *runEnd) {
	raw := step.Result
	if raw == nil {
		raw = json.RawMessage("null")
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return Executed{}, x.fault("", "result is not JSON")
	}
	if b.Len() > x.lim.ResultBytes {
		return Executed{}, limitEnding(domain.LimitResultSize, fmt.Sprintf(msgResultSize, x.lim.ResultBytes))
	}
	x.outcome = domain.OutcomeOK
	return Executed{OK: true, Result: b.Bytes(), Calls: x.calls}, nil
}

// scriptError is the ScriptError of a failed step; false when the step is not one the runner may
// send.
func (x *execution) scriptError(step Step) (domain.ScriptError, bool) {
	kind, ok := runnerKinds[step.Kind]
	if !ok {
		return domain.ScriptError{}, false
	}
	message := step.Message
	if message == "" {
		message = msgScriptFailed
	}
	se := domain.NewScriptError(kind, message)
	se.Line = max(step.Line, 0)
	if kind == domain.ErrLimit && step.Limit != "" {
		l, ok := limitNames[step.Limit]
		if !ok {
			return domain.ScriptError{}, false
		}
		se.Limit = l
	}
	if kind == domain.ErrTool {
		// A tool error is a failed call the script left uncaught: without one, the runner made it up.
		if x.lastFailed == "" {
			return domain.ScriptError{}, false
		}
		se.Tool = x.lastFailed
	}
	return se, true
}

// buildTable is the run's table (design 7.2 step 2): the enabled tools whose function the script
// names, that the person may call now, with the stubs written for exactly these.
func (x *execution) buildTable(ctx context.Context, script string) (string, error) {
	named := map[string]bool{}
	for _, n := range domain.ScriptNames(script) {
		named[n] = true
	}
	rows, err := x.d.Registry.Enabled(ctx, "")
	if err != nil {
		return "", err
	}
	reg := newRegistryView(x.d)
	reg.setEnabled(rows)
	now := x.d.Clock.Now()
	var tools []resolvedTool
	for _, row := range rows {
		fn := typegen.FunctionName(x.d.Digest.DigestBytes, row.Server, row.Tool)
		if !named[fn] && !named[typegen.AllFunctionName(x.d.Digest.DigestBytes, fn)] {
			continue
		}
		view, ok, err := visibleTool(ctx, x.d, x.p, row.Server+"."+row.Tool)
		if err != nil {
			return "", err
		}
		if !ok {
			continue // a tool the person may not see leaves no trace
		}
		t, err := reg.resolve(ctx, view, now)
		if err != nil {
			return "", err
		}
		if t.status.Status == domain.StatusEnabled {
			tools = append(tools, t)
		}
	}
	gen, _, err := generate(x.d, tools)
	if err != nil {
		return "", err
	}
	byRef := make(map[string]resolvedTool, len(tools))
	for _, t := range tools {
		byRef[t.view.Server+"."+t.view.Name] = t
	}
	x.table = make(map[string]entry, len(gen.Functions))
	for _, fn := range gen.Functions {
		ref := fn.Server + "." + fn.Tool
		t := byRef[ref]
		c, err := t.callContract()
		if err != nil {
			return "", err
		}
		x.table[fn.Name] = entry{fn: fn, ref: ref, contract: c, extra: takesExtra(t.view.InputSchema)}
	}
	return gen.Stubs, nil
}

// takesExtra is true when the stubs give a tool's functions **kwargs: its input schema is not a
// record the generator could read.
func takesExtra(inputSchema []byte) bool {
	in, issues := domain.ParseSchema(inputSchema, domain.ModeInput)
	return len(issues) > 0 || in.Kind != domain.KindRecord
}

// upstreamArgs are the arguments of a call under their upstream names; false when one is not an
// argument of the function. (A function with **kwargs has no declared arguments, so an extra one
// cannot meet a mapped one.)
func (e entry) upstreamArgs(args map[string]json.RawMessage) (map[string]json.RawMessage, bool) {
	out := make(map[string]json.RawMessage, len(args))
	for py, v := range args {
		name, ok := e.fn.Args[py]
		if !ok {
			if !e.extra {
				return nil, false
			}
			name = py
		}
		out[name] = v
	}
	return out, true
}

// whenName is the argument that selects the contract's variants.
func whenName(c domain.Contract) string {
	for _, v := range c.Variants {
		if v.When != nil {
			return v.When.Name
		}
	}
	return "its arguments"
}

// call answers one call step: the reply to resume the script with, or why the run ends.
func (x *execution) call(ctx context.Context, step Step) (Reply, *runEnd) {
	if x.calls >= x.lim.MaxCalls {
		return Reply{}, x.callsEnding()
	}
	e, ok := x.table[step.Function]
	if !ok {
		return Reply{}, x.fault(step.Function, "function outside the table")
	}
	args, ok := e.upstreamArgs(step.Arguments)
	if !ok {
		return Reply{}, x.fault(step.Function, "argument outside the function")
	}
	x.called[step.Function] = true
	v, ok := e.contract.VariantFor(args)
	if !ok || (e.fn.All && v.Paging == nil) {
		return x.failReply(e, fmt.Sprintf(msgNoVariant, e.ref, whenName(e.contract))), nil
	}
	if e.fn.All {
		return x.readAll(ctx, e, v, args)
	}
	value, reply, stop := x.callOnce(ctx, e, v, args)
	if stop != nil || reply != nil {
		return deref(reply), stop
	}
	return Reply{OK: true, Value: value}, nil
}

// callsEnding ends a run past its maxCalls.
func (x *execution) callsEnding() *runEnd {
	return limitEnding(domain.LimitCalls, fmt.Sprintf(msgCalls, x.lim.MaxCalls))
}

// answerEnding ends a run whose call of e's tool answered more than its answerBytes.
func (x *execution) answerEnding(e entry) *runEnd {
	return limitEnding(domain.LimitAnswerSize, fmt.Sprintf(msgAnswerSize, e.ref, sizeText(x.lim.AnswerBytes)))
}

func deref(r *Reply) Reply {
	if r == nil {
		return Reply{}
	}
	return *r
}

// failReply is a failure reply: the script gets a RuntimeError with message, and a tool error it
// leaves uncaught names e's tool.
func (x *execution) failReply(e entry, message string) Reply {
	x.lastFailed = e.ref
	return Reply{Message: message}
}

// answer is what one CallTool gave.
type answer struct {
	a   gateway.CallToolAnswer
	err error
}

// callOnce calls e's tool once with args and decodes the value of variant v. It returns the value,
// or a failure reply for the script, or why the run ends.
func (x *execution) callOnce(ctx context.Context, e entry, v domain.Variant, args map[string]json.RawMessage) (json.RawMessage, *Reply, *runEnd) {
	if x.calls >= x.lim.MaxCalls {
		return nil, nil, x.callsEnding()
	}
	x.calls++
	raw, err := encodeArgs(args)
	if err != nil { // a call step's arguments are JSON values, so this cannot happen
		return nil, nil, x.fault(e.fn.Name, "arguments not JSON")
	}
	// The call runs on its own: when the run ends first it finishes in the background and is
	// logged, as call_tool's of an agent that left.
	done := make(chan answer, 1)
	go func() {
		a, err := x.d.Gateway.CallTool(ctx, gateway.CallToolCommand{Principal: x.p, Ref: e.ref, Arguments: raw})
		done <- answer{a, err}
	}()
	var got answer
	select {
	case got = <-done:
	case <-ctx.Done():
		return nil, nil, x.contextEnd(ctx)
	}
	switch {
	case got.err != nil:
		x.d.Logger.Error("codemode: tool call failed", "run", x.runID, "tool", e.ref, "err", kernel.ErrorLabel(got.err))
		return x.fail(e, msgInternal)
	case got.a.InputRequired != nil:
		return x.fail(e, fmt.Sprintf(msgInputRequired, e.ref))
	case got.a.Task != nil:
		return x.fail(e, fmt.Sprintf(msgTask, e.ref))
	case got.a.Result.IsError != nil && *got.a.Result.IsError:
		text := blocksText(got.a.Result.Content)
		if text == "" {
			text = fmt.Sprintf(msgToolFailed, e.ref)
		}
		return x.fail(e, text)
	}
	value, err := x.d.Answers.Decode(e.contract.Decode, v.Output, got.a.Result.Content, got.a.Result.StructuredContent, x.lim.AnswerBytes)
	var violation *AnswerViolation
	switch {
	case err == nil:
		return value, nil, nil
	case errors.Is(err, ErrAnswerTooLarge):
		return nil, nil, x.answerEnding(e)
	case errors.As(err, &violation):
		return nil, nil, x.violation(e, fmt.Sprintf(msgContract, e.ref, pointerText(violation.Pointer), violation.Expected))
	}
	// An answer that cannot be checked is not let through, nor counted against the tool.
	x.d.Logger.Error("codemode: answer not checked", "run", x.runID, "tool", e.ref, "err", kernel.ErrorLabel(err))
	return nil, nil, ending(domain.ErrUnavailable, msgInternal)
}

func (x *execution) fail(e entry, message string) (json.RawMessage, *Reply, *runEnd) {
	r := x.failReply(e, message)
	return nil, &r, nil
}

// violation records a contract violation of e's tool, by the person of the run, and ends the run
// with kind contract.
func (x *execution) violation(e entry, message string) *runEnd {
	wctx, cancel := context.WithTimeout(context.Background(), writeBound)
	defer cancel()
	v := domain.Violation{At: x.d.Clock.Now(), Person: x.p.UserID}
	if err := x.d.Registry.AddViolation(wctx, e.fn.Server, e.fn.Tool, v); err != nil {
		x.d.Logger.Error("codemode: violation not recorded", "tool", e.ref, "err", kernel.ErrorLabel(err))
	}
	out := ending(domain.ErrContract, message)
	out.err.Tool = e.ref
	return out
}

// encodeArgs is the call's arguments as one JSON object, without HTML escaping.
func encodeArgs(args map[string]json.RawMessage) (json.RawMessage, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(args); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// blocksText is the text of a result's text blocks, one per line.
func blocksText(content json.RawMessage) string {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var texts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// refreshSlot restarts the slot's time just before the runner starts, so the table build does not
// eat into the slot window. A failure is logged: the slot then counts from when it was taken,
// which only shortens how long it blocks.
func (x *execution) refreshSlot(ctx context.Context) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeBound)
	defer cancel()
	if err := x.d.Runs.RefreshSlot(wctx, x.runID); err != nil {
		x.d.Logger.Error("codemode: run slot not refreshed", "run", x.runID, "err", kernel.ErrorLabel(err))
	}
}

// releaseSlot frees the run's slot, even after the agent left.
func (x *execution) releaseSlot(ctx context.Context) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeBound)
	defer cancel()
	if err := x.d.Runs.ReleaseSlot(wctx, x.runID); err != nil {
		x.d.Logger.Error("codemode: run slot not released", "run", x.runID, "err", kernel.ErrorLabel(err))
	}
}

// record writes the run's row. A failure is logged; the agent's answer stays as it is.
func (x *execution) record(ctx context.Context, row RunRecord) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeBound)
	defer cancel()
	if err := x.d.Runs.Record(wctx, row); err != nil {
		x.d.Logger.Error("codemode: run log record failed", "run", row.ID, "outcome", string(row.Outcome), "err", kernel.ErrorLabel(err))
	}
}
