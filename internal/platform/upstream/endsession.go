package upstream

import (
	"context"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Ending an upstream session (design Part G3). An upstream of a 2025 revision may give the
// operation an MCP session (Mcp-Session-Id on a response); the revision asks the client to end it
// with a DELETE when it is done. The SDK's own DELETE stays refused by the guard (errNoDelete: it
// runs before the operation returns, and an upstream that never answered it would hold the call);
// instead, once the operation has ended, success or failure, endSessionOf sends one DELETE in the
// background, bounded at endSessionTimeout on a context of its own, never retried, its answer and
// any failure ignored (405 included), no redirect followed, at most endSessionReadLimit bytes of
// its body read. A call never waits for it. The 2026-07-28 revision has no sessions: no session id,
// no DELETE.
const (
	endSessionTimeout   = 2 * time.Second
	endSessionReadLimit = 4 << 10
)

// endSessionOf ends the operation's session, if it got one, in the background; Close waits for it.
// Once Close has begun nothing is sent (the check and the Add are one step under endingMu).
func (c *Client) endSessionOf(url string, op *operation) {
	session, ok := op.sessionID()
	if !ok {
		return
	}
	protocol := ""
	if pv := op.protocol.Load(); pv != nil {
		protocol = *pv
	}
	c.endingMu.Lock()
	if c.closed {
		c.endingMu.Unlock()
		return
	}
	c.ending.Add(1)
	c.endingMu.Unlock()
	rt := c.pool.transport(url)
	go func() {
		defer c.ending.Done()
		endSession(rt, url, op.headers, session, protocol)
	}()
}

// endSession sends the session-ending DELETE through rt with the target's headers (not the ones
// the protocol sets), the session id and the negotiated revision, and ignores the outcome.
func endSession(rt http.RoundTripper, url string, headers kernel.UpstreamHeaders, session kernel.Secret, protocol string) {
	ctx, cancel := context.WithTimeout(context.Background(), endSessionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, url, http.NoBody)
	if err != nil {
		return
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys) // names that differ only in case: the same winner as the guard's
	for _, k := range keys {
		if !protocolHeaders[http.CanonicalHeaderKey(k)] {
			req.Header.Set(k, headers[k].Reveal())
		}
	}
	req.Header.Set("Mcp-Session-Id", session.Reveal())
	if protocol != "" {
		req.Header.Set("Mcp-Protocol-Version", protocol)
	}
	client := &http.Client{
		Transport:     rt,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_, _ = io.CopyN(io.Discard, resp.Body, endSessionReadLimit)
	_ = resp.Body.Close()
}
