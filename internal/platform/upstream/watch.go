package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

var _ kernel.UpstreamWatcher = (*Client)(nil)

// streamKey marks, on a request's context, the request that opens a change stream: the guard hands
// its 2xx body on uncounted (an open stream has no total budget; watchEventMax bounds each event).
type streamKey struct{}

// errStreamFailed is a stream request answered with a status that is the upstream's failure (a
// 5xx, a 429) or a 401 (the guard noted it): classified by watchErr.
var errStreamFailed = errors.New("upstream stream request failed")

// listenParams is the subscriptions/listen filter of the watcher: tool-list changes only.
var listenParams = json.RawMessage(`{"notifications":{"toolsListChanged":true}}`)

// WatchTools follows the upstream's tool-list changes (design Part H). It speaks the URL's cached
// era, else the stored version's, else probes (no re-probe: the next sync detects again). Modern:
// subscriptions/listen with the toolsListChanged filter, whose acknowledgment must grant it. Legacy:
// initialize, then the session's GET event stream (405 or another type: no stream), ended with a
// DELETE in the background afterwards. The setup is bounded by target.Timeout and
// target.MaxResponseBytes and goes through the operation's guard (target headers, no redirects, the
// 401 note) on the URL's pooled transport; the open stream has no deadline and is read event by
// event (watchEventMax). The setup's requests carry the traceparent of the gateway's span in ctx, when
// there is one, and never an agent's trace context or a tracestate; the open stream holds no span.
func (c *Client) WatchTools(ctx context.Context, t kernel.UpstreamTarget, h kernel.UpstreamWatchHandlers) error {
	if err := ctx.Err(); err != nil {
		return cancelled(err)
	}
	if u, err := url.Parse(t.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return kernel.NewUpstreamError(kernel.UpstreamTransport)
	}
	opCtx, cancelCause := context.WithCancelCause(ctx)
	cancel := func() { cancelCause(nil) }
	defer cancel()
	op := &operation{ctx: opCtx, cancel: cancel, headers: maps(t.Headers), limit: t.MaxResponseBytes, tracer: c.tracer}
	if around, ok := kernel.ActiveSpanOf(ctx); ok {
		op.trace = kernel.TraceContext{Traceparent: around.Traceparent}
	}
	var timedOut atomic.Bool
	setup := time.AfterFunc(t.Timeout, func() {
		timedOut.Store(true)
		cancelCause(errOperationTimeout)
	})
	defer setup.Stop()
	entry := c.pool.entry(t.URL)
	w := &watching{c: c, op: op, client: newHTTPClient(op, entry.tr), endpoint: t.URL, h: h, setup: setup}

	err := w.watch(entry, t.Protocol)
	op.waitBodies()
	c.endSessionOf(t.URL, op)
	return watchErr(ctx, err, op, timedOut.Load())
}

// watching is one WatchTools call.
type watching struct {
	c        *Client
	op       *operation
	client   *http.Client
	endpoint string
	h        kernel.UpstreamWatchHandlers
	setup    *time.Timer
}

func (w *watching) watch(entry *pooled, stored string) error {
	e := w.c.pool.eraOf(entry)
	if e == eraUnknown {
		e = eraOfStored(stored)
	}
	if e == eraUnknown {
		var err error
		if e, err = w.probe(entry); err != nil {
			return err
		}
	}
	if e == eraModern {
		return w.listen()
	}
	return w.legacy()
}

// probe detects the era as a sync does and caches it.
func (w *watching) probe(entry *pooled) (era, error) {
	conn, err := connect(w.op, w.client, w.endpoint, noRetries)
	if err != nil {
		return eraUnknown, err
	}
	v, err := w.c.detect(&session{conn: conn, op: w.op, modern: true, toolsCapability: true})
	_ = conn.Close()
	if err != nil {
		return eraUnknown, err
	}
	w.c.pool.remember(entry, v.era)
	return v.era, nil
}

// listen opens the modern stream: subscriptions/listen, answered as an event stream whose first
// message acknowledges the toolsListChanged filter.
func (w *watching) listen() error {
	body := append([]byte(`{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":`), withMeta(listenParams, w.op.trace)...)
	body = append(body, '}')
	ctx := context.WithValue(w.streamContext(), eraHeadersKey{}, map[string]string{"Mcp-Protocol-Version": modernVersion, "Mcp-Method": "subscriptions/listen"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := w.open(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	r := newSSEReader(resp.Body)
	for {
		data, err := r.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return kernel.ErrNoUpstreamStream // ended before an acknowledgment
			}
			return err
		}
		var m streamMessage
		if json.Unmarshal(data, &m) != nil {
			continue // a priming event or a stray line before the acknowledgment
		}
		var ack struct {
			Notifications struct {
				ToolsListChanged json.RawMessage `json:"toolsListChanged"`
			} `json:"notifications"`
		}
		if m.Method != "notifications/subscriptions/acknowledged" || json.Unmarshal(m.Params, &ack) != nil ||
			string(ack.Notifications.ToolsListChanged) != "true" {
			return kernel.ErrNoUpstreamStream
		}
		break
	}
	if err := w.established(); err != nil {
		return err
	}
	return w.follow(r, true)
}

// legacy opens the session's GET stream after initialize.
func (w *watching) legacy() error {
	w.op.protocol.Store(nil)
	conn, err := connect(w.op, w.client, w.endpoint, noRetries)
	if err != nil {
		return err
	}
	err = w.c.handshake(&session{conn: conn, op: w.op})
	_ = conn.Close() // its DELETE is refused by the guard: the session lives on for the GET
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(w.streamContext(), http.MethodGet, w.endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if sid, ok := w.op.sessionID(); ok {
		req.Header.Set("Mcp-Session-Id", sid.Reveal())
	}
	resp, err := w.open(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := w.established(); err != nil {
		return err
	}
	return w.follow(newSSEReader(resp.Body), false)
}

// streamContext is the context of the request that opens the stream, without the span of the setup:
// the request lasts as long as the stream, for hours after that span has ended.
func (w *watching) streamContext() context.Context {
	return context.WithValue(kernel.WithActiveSpan(w.op.ctx, kernel.TraceContext{}), streamKey{}, true)
}

// open sends a stream request: an event stream is the answer; a 401, 429 or 5xx is the upstream's
// failure; any other answer (405, another 4xx, a JSON or HTML 2xx) means it offers no stream.
func (w *watching) open(req *http.Request) (*http.Response, error) {
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300 && isEventStream(resp.Header.Get("Content-Type"))
	if ok {
		return resp, nil
	}
	if resp.StatusCode >= 300 {
		// a refusal's body is short (the guard read a 4xx one already): drained, so the
		// connection can be reused; a 2xx of another type may never end, so it is only closed
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, errStreamFailed
	}
	return nil, kernel.ErrNoUpstreamStream
}

func isEventStream(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && mt == "text/event-stream"
}

// established ends the setup: from here on the stream has no deadline. A setup timer that already
// fired is the setup's timeout.
func (w *watching) established() error {
	if !w.setup.Stop() {
		return context.DeadlineExceeded
	}
	if w.h.Established != nil {
		w.h.Established()
	}
	return nil
}

// streamMessage is a JSON-RPC message of a change stream.
type streamMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// follow reads the open stream: notifications/tools/list_changed calls Changed, everything else is
// ignored (requests of the server get no answer); the response to the listen request (modern) is
// the graceful closure. The end of the stream is nil.
func (w *watching) follow(r *sseReader, modern bool) error {
	for {
		data, err := r.next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		var m streamMessage
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch {
		case m.Method == "notifications/tools/list_changed" && len(m.ID) == 0:
			if w.h.Changed != nil {
				w.h.Changed()
			}
		case modern && m.Method == "" && string(m.ID) == "1":
			return nil
		}
	}
}

// watchErr maps a watch's end to the port's answer, in classify's order.
func watchErr(parent context.Context, err error, op *operation, timedOut bool) error {
	if err == nil {
		return nil
	}
	var ue *kernel.UpstreamError
	switch {
	case errors.As(err, &ue):
		return ue // no known version
	case errors.Is(err, errEventTooLarge) || op.tooLarge.Load():
		return kernel.NewUpstreamError(kernel.UpstreamTooLarge)
	case op.unauthorized.Load():
		return kernel.NewUpstreamError(kernel.UpstreamUnauthorized)
	case parent.Err() != nil:
		return cancelled(parent.Err())
	case timedOut:
		return kernel.NewUpstreamError(kernel.UpstreamTimeout)
	case errors.Is(err, kernel.ErrNoUpstreamStream):
		return err
	}
	return kernel.NewUpstreamError(kernel.UpstreamTransport)
}
