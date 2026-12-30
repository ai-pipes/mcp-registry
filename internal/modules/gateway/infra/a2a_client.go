package infra

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/netguard"
)

const (
	a2aDialTimeout     = 10 * time.Second
	a2aDialKeepAlive   = 30 * time.Second
	a2aIdleConnTimeout = 30 * time.Second
)

// A2AClientConfig is what the client of agents needs.
type A2AClientConfig struct {
	// DenyPrivate (UPSTREAM_DENY_PRIVATE) refuses every address netguard.Denied denies, judged on
	// the address each connection is really opened to.
	DenyPrivate bool
}

// A2AClient is app.AgentCaller over HTTP.
type A2AClient struct{ client *http.Client }

var _ app.AgentCaller = (*A2AClient)(nil)

// NewA2AClient builds the client. As the upstream MCP client, it uses no proxy from the
// environment (the token goes to the agent and nowhere else), speaks HTTP/1.1 only and follows no
// redirect.
func NewA2AClient(cfg A2AClientConfig) *A2AClient {
	dialer := &net.Dialer{Timeout: a2aDialTimeout, KeepAlive: a2aDialKeepAlive}
	if cfg.DenyPrivate {
		dialer = netguard.Dialer(a2aDialTimeout, a2aDialKeepAlive)
	}
	return &A2AClient{client: &http.Client{
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			TLSClientConfig:        &tls.Config{NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12},
			TLSNextProto:           map[string]func(string, *tls.Conn) http.RoundTripper{},
			TLSHandshakeTimeout:    a2aDialTimeout,
			IdleConnTimeout:        a2aIdleConnTimeout,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Call sends one request. No error carries the address, the token or anything of the answer. A call
// without a body, a timeout or a size limit is a mistake of the caller: nothing is sent.
func (a *A2AClient) Call(ctx context.Context, c app.AgentCall) ([]byte, error) {
	if len(c.Body) == 0 || c.Timeout <= 0 || c.MaxResponseBytes <= 0 {
		return nil, &kernel.UpstreamError{Kind: kernel.UpstreamTransport}
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(c.Body))
	if err != nil {
		return nil, &kernel.UpstreamError{Kind: kernel.UpstreamTransport}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token.Reveal())
	if c.Traceparent != "" {
		req.Header.Set("Traceparent", c.Traceparent)
	}
	if c.Dialect == domain.A2AV1 {
		req.Header.Set("A2A-Version", string(domain.A2AV1))
	}
	res, err := a.client.Do(req)
	if err != nil {
		return nil, agentFailure(ctx)
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return nil, &kernel.UpstreamError{Kind: kernel.UpstreamUnauthorized}
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= http.StatusInternalServerError:
		// The agent (or a proxy before it) cannot serve now: nothing was judged.
		return nil, &kernel.UpstreamError{Kind: kernel.UpstreamTransport}
	case res.StatusCode >= http.StatusBadRequest:
		return nil, &kernel.UpstreamError{Kind: kernel.UpstreamRejected, Rejection: &kernel.UpstreamRejection{Code: res.StatusCode}}
	case res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices:
		return nil, &kernel.UpstreamError{Kind: kernel.UpstreamTransport}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, c.MaxResponseBytes+1))
	if err != nil {
		return nil, agentFailure(ctx)
	}
	if int64(len(body)) > c.MaxResponseBytes {
		return nil, &kernel.UpstreamError{Kind: kernel.UpstreamTooLarge}
	}
	return body, nil
}

// agentFailure is the failure of an exchange that broke: a timeout when the deadline passed,
// otherwise transport.
func agentFailure(ctx context.Context) *kernel.UpstreamError {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &kernel.UpstreamError{Kind: kernel.UpstreamTimeout}
	}
	return &kernel.UpstreamError{Kind: kernel.UpstreamTransport}
}
