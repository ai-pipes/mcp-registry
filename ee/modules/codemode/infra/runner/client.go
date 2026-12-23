// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package runner is the gateway's side of the code runner protocol (design section 8): it spreads
// new runs over any number of runners and keeps each run on the runner that holds it.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const (
	// licenceHeader carries the gateway's licence key on every start.
	licenceHeader = "X-MCP-Registry-Licence"
	// maxStepBytes bounds a runner's answer.
	maxStepBytes = 4 << 20
	// defaultRefresh is how often the host names are looked up again.
	defaultRefresh = 10 * time.Second
	// defaultTimeout bounds one request when Config.HTTP is nil.
	defaultTimeout = 30 * time.Second
	// runnerReady is how long a runner may take to get a worker for a start before it answers 429
	// (READY in ee/code-runner/crates/service/src/procs.rs).
	runnerReady = 10 * time.Second
	// startMargin is what a start request is given on top of runnerReady and the script's CPU time.
	startMargin = 5 * time.Second
	// defaultStartTimeout bounds a whole Start when Config.StartTimeout is 0.
	defaultStartTimeout = 60 * time.Second
	// cancelTimeout bounds a DELETE sent in the background.
	cancelTimeout = 10 * time.Second
	// maxMessage is the longest failure message the protocol takes, in code points.
	maxMessage = 2000
	// stepSchemaID is the $id of the embedded protocol schema.
	stepSchemaID = "urn:mcp-registry:code-runner-protocol"
)

// ErrUnavailable is the error of every start, resume and cancel that failed: no runner took the
// run, the runner refused it or lost it, or its answer broke the protocol.
var ErrUnavailable = errors.New("code runner unavailable")

// errEmptyFailure refuses an outcome the runner would answer 400 to.
var errEmptyFailure = errors.New("codemode: a failed outcome needs a message")

// DefaultLimits are the limits of a run (design section 9).
var DefaultLimits = Limits{CPUMs: 10_000, MemoryBytes: 64 << 20, IdleMs: 130_000, ResultBytes: 24_000}

// Resolver looks up the addresses of a host name; *net.Resolver is one.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// Config configures a Client.
type Config struct {
	// URLs is CODE_RUNNER_URL split on ",": http or https, with no user information, query or
	// fragment. A host name counts as each of its addresses.
	URLs []string
	// Token is the bearer token the runners take (CODE_RUNNER_TOKEN).
	Token kernel.Secret
	// Licence is the gateway's licence key, read on every start (it may be replaced at run time)
	// and sent as X-MCP-Registry-Licence.
	Licence  func() string
	Resolver Resolver      // nil = net.DefaultResolver
	Refresh  time.Duration // how often host names are looked up again; 0 = 10 s
	// HTTP is the client requests go through; its Transport must be an *http.Transport (or nil).
	// Its Timeout bounds one resume or cancel. A start request is given at least the runner's
	// readyMs (10 s, the longest a runner takes to answer 429) plus the script's CPU limit plus 5 s,
	// so a slow 429 never counts as a start that may have begun. nil = a client with a 30 s
	// per-request timeout.
	HTTP *http.Client
	// StartTimeout bounds a whole Start, over every runner it tries; a start request still
	// unanswered then is cancelled on its runner. 0 = 60 s.
	StartTimeout time.Duration
	Logger       *slog.Logger
	// Rand returns a random int in [0, n); nil = math/rand/v2.
	Rand func(n int) int

	now func() time.Time // for tests; nil = time.Now
	// startGrace is what a start request is given on top of the script's CPU time; for tests,
	// 0 = runnerReady + startMargin.
	startGrace time.Duration
}

// Client starts runs on the runners of CODE_RUNNER_URL. It is safe for concurrent use.
type Client struct {
	token     kernel.Secret
	licence   func() string
	resolver  Resolver
	http      *http.Client
	startWait time.Duration // StartTimeout
	// startGrace is what a start request is given on top of the script's CPU time.
	startGrace time.Duration
	transport  *http.Transport
	log        *slog.Logger
	rand       func(int) int
	now        func() time.Time
	targets    []*target

	mu        sync.Mutex
	endpoints []*endpoint // sorted by label

	ctx       context.Context // ends at Close
	stop      context.CancelFunc
	kick      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// New checks cfg, looks the host names up once and starts looking them up again every
// cfg.Refresh. A failed first lookup leaves that name without runners until a later one finds them.
func New(cfg Config) (*Client, error) {
	targets, err := parseTargets(cfg.URLs)
	if err != nil {
		return nil, err
	}
	if cfg.Token.Reveal() == "" {
		return nil, errors.New("codemode: the code runner token is empty")
	}
	if cfg.Licence == nil {
		return nil, errors.New("codemode: the code runner client needs the licence key")
	}
	hc := cfg.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	tr, err := baseTransport(hc)
	if err != nil {
		return nil, err
	}
	c := &Client{
		token: cfg.Token, licence: cfg.Licence, resolver: cfg.Resolver, http: hc, transport: tr,
		log: cfg.Logger, rand: cfg.Rand, now: cfg.now, targets: targets, kick: make(chan struct{}, 1),
	}
	if c.resolver == nil {
		c.resolver = net.DefaultResolver
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	if c.rand == nil {
		c.rand = rand.IntN
	}
	if c.now == nil {
		c.now = time.Now
	}
	c.startWait = cfg.StartTimeout
	if c.startWait <= 0 {
		c.startWait = defaultStartTimeout
	}
	c.startGrace = cfg.startGrace
	if c.startGrace <= 0 {
		c.startGrace = runnerReady + startMargin
	}
	refresh := cfg.Refresh
	if refresh <= 0 {
		refresh = defaultRefresh
	}
	c.ctx, c.stop = context.WithCancel(context.Background())
	c.resolve(c.ctx)
	c.wg.Add(1)
	go c.refreshLoop(refresh)
	return c, nil
}

// Close stops the lookups and the load polls. Runs in progress may still be resumed and cancelled.
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		// Under c.mu: a poll is started under it, and only before the stop.
		c.mu.Lock()
		c.stop()
		c.mu.Unlock()
		c.wg.Wait()
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, e := range c.endpoints {
			e.transport.CloseIdleConnections()
		}
	})
}

// Run is a started run, bound to the runner that holds it.
type Run struct {
	c  *Client
	e  *endpoint
	id string
}

// Start starts m on a runner: the less busy of two picked at random. It goes on to another runner
// only after a 429 or a refused connection; any other failure is final, as the run may have
// started. It takes at most Config.StartTimeout. Every error wraps ErrUnavailable.
func (c *Client) Start(ctx context.Context, m StartRun) (*Run, Step, error) {
	body, err := encode(m)
	if err != nil {
		return nil, Step{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.startWait)
	defer cancel()
	perRequest := max(c.http.Timeout, c.startGrace+time.Duration(m.Limits.CPUMs)*time.Millisecond)
	tried := map[*endpoint]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, Step{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		e := c.pick(tried)
		if e == nil {
			if len(tried) == 0 {
				c.log.Warn("codemode: no code runner address is known", "run", m.RunID)
				c.kickRefresh()
			}
			return nil, Step{}, fmt.Errorf("%w: no runner took the run", ErrUnavailable)
		}
		tried[e] = true
		resp, err := c.send(ctx, e, http.MethodPost, "/v1/runs", body, c.licence(), perRequest)
		if err != nil {
			if ctx.Err() == nil && isDialError(err) {
				c.log.Warn("codemode: code runner unreachable", "runner", e.label, "run", m.RunID, "error", err)
				c.kickRefresh()
				continue
			}
			c.log.Warn("codemode: code runner request failed", "runner", e.label, "run", m.RunID, "error", err)
			c.cancelInBackground(e, m.RunID)
			return nil, Step{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		switch resp.StatusCode {
		case http.StatusOK:
			run := &Run{c: c, e: e, id: m.RunID}
			step, err := run.step(resp)
			if err != nil {
				return nil, Step{}, err
			}
			return run, step, nil
		case http.StatusTooManyRequests:
			discard(resp)
			c.log.Info("codemode: code runner busy", "runner", e.label, "status", resp.StatusCode, "run", m.RunID)
			continue
		case http.StatusForbidden:
			discard(resp)
			// Every runner checks the same key: another one would refuse it too.
			c.log.Error("codemode: runner refused the licence", "runner", e.label, "status", resp.StatusCode, "run", m.RunID)
		default:
			discard(resp)
			c.log.Warn("codemode: code runner refused the run", "runner", e.label, "status", resp.StatusCode, "run", m.RunID)
			if resp.StatusCode >= http.StatusInternalServerError {
				// The run may have started before the runner failed.
				c.cancelInBackground(e, m.RunID)
			}
		}
		return nil, Step{}, fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
}

// Resume sends the outcome of the call m.Seq to the runner that holds the run. A nil value on
// success is sent as null; a failure needs a message. Errors from the runner wrap ErrUnavailable.
func (r *Run) Resume(ctx context.Context, m Resume) (Step, error) {
	if m.Outcome.OK && len(m.Outcome.Value) == 0 {
		m.Outcome.Value = json.RawMessage("null")
	}
	if !m.Outcome.OK {
		if m.Outcome.Message == "" {
			return Step{}, errEmptyFailure
		}
		// A failure has no value: the runner would answer 400 to one.
		m.Outcome.Value = nil
	}
	m.Outcome.Message = truncate(m.Outcome.Message, maxMessage)
	body, err := encode(m)
	if err != nil {
		return Step{}, fmt.Errorf("codemode: the outcome is not JSON: %w", err)
	}
	// A resume that fails leaves a run nobody resumes: it is cancelled on its runner, which may
	// still hold it (a refused resume, or a failure after the request went out). After a dial
	// error the DELETE most likely fails too; the runner then drops the run after idleMs.
	resp, err := r.c.send(ctx, r.e, http.MethodPost, "/v1/runs/"+url.PathEscape(r.id)+"/resume", body, "", r.c.http.Timeout)
	if err != nil {
		r.c.log.Warn("codemode: code runner request failed", "runner", r.e.label, "run", r.id, "error", err)
		r.c.cancelInBackground(r.e, r.id)
		return Step{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		discard(resp)
		r.c.log.Warn("codemode: code runner refused the resume", "runner", r.e.label, "status", resp.StatusCode, "run", r.id)
		r.c.cancelInBackground(r.e, r.id)
		return Step{}, fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
	return r.step(resp)
}

// Cancel asks the runner to drop the run. It is best effort: the runner also drops a run left
// without a resume for idleMs.
func (r *Run) Cancel(ctx context.Context) error {
	resp, err := r.c.send(ctx, r.e, http.MethodDelete, "/v1/runs/"+url.PathEscape(r.id), nil, "", r.c.http.Timeout)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	discard(resp)
	if resp.StatusCode != http.StatusNoContent {
		r.c.log.Warn("codemode: code runner refused the cancel", "runner", r.e.label, "status", resp.StatusCode, "run", r.id)
		return fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
	return nil
}

// step reads a 200 answer: a Step of at most maxStepBytes that the protocol schema accepts. A run
// that answered otherwise is cancelled in the background.
func (r *Run) step(resp *http.Response) (Step, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxStepBytes+1))
	_ = resp.Body.Close()
	var step Step
	switch {
	case err != nil:
	case len(raw) > maxStepBytes:
		err = errors.New("the answer is too large")
	default:
		err = checkStep(raw, &step)
	}
	if err != nil {
		// The reason is not logged: a schema error may quote the answer, which holds values.
		r.c.log.Warn("codemode: code runner answer is invalid", "runner", r.e.label, "run", r.id)
		r.c.cancelInBackground(r.e, r.id)
		return Step{}, fmt.Errorf("%w: invalid answer", ErrUnavailable)
	}
	return step, nil
}

var stepSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(protocolSchema)))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(noLoader{})
	c.AssertFormat()
	if err := c.AddResource(stepSchemaID, doc); err != nil {
		return nil, err
	}
	return c.Compile(stepSchemaID + "#/$defs/Step")
})

type noLoader struct{}

func (noLoader) Load(url string) (any, error) {
	return nil, errors.New("no schema is loaded from " + url)
}

// checkStep validates raw against $defs/Step and decodes it into step.
func checkStep(raw []byte, step *Step) error {
	schema, err := stepSchema()
	if err != nil {
		return err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if err := schema.Validate(doc); err != nil {
		return err
	}
	return json.Unmarshal(raw, step)
}

// send makes one request to e with the token, and with the licence when it is not empty, and
// keeps the load the answer reports. timeout bounds the request and the reading of the answer,
// which ends with closing its body; 0 = only ctx.
func (c *Client) send(ctx context.Context, e *endpoint, method, path string, body []byte, licence string, timeout time.Duration) (*http.Response, error) {
	var rd io.Reader = http.NoBody
	if body != nil {
		rd = bytes.NewReader(body)
	}
	cancel := context.CancelFunc(func() {})
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	}
	req, err := http.NewRequestWithContext(ctx, method, e.base+path, rd)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token.Reveal())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if licence != "" {
		req.Header.Set(licenceHeader, licence)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	c.observe(e, resp)
	resp.Body = cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// cancelOnClose ends a request's timeout when its answer's body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// encode is the JSON of a request body. Unlike json.Marshal it leaves '<', '>' and '&' as they
// are, also inside a json.RawMessage value: escaped, each takes six bytes, and a tool's answer
// could outgrow the runner's body limit. (encoding/json still escapes U+2028 and U+2029.)
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// cancelInBackground sends a DELETE for a run that may have started on e and is not wanted.
func (c *Client) cancelInBackground(e *endpoint, runID string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), cancelTimeout)
		defer cancel()
		if err := (&Run{c: c, e: e, id: runID}).Cancel(ctx); err != nil {
			c.log.Debug("codemode: code runner cancel failed", "runner", e.label, "run", runID, "error", err)
		}
	}()
}

// isDialError is true when the connection could not be made, so the runner got nothing.
func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// truncate cuts s to at most n code points, at a code point boundary.
func truncate(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// discard drops what is left of an answer, so its connection can be used again.
func discard(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}
