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
	// AllowedHosts (A2A_ALLOWED_HOSTS) are the agents' hosts the administrator vouches for.
	AllowedHosts kernel.AgentHosts
}

// A2AClient is app.AgentCaller over HTTP.
type A2AClient struct {
	allowed kernel.AgentHosts
	// open dials any address, for allowed hosts; guarded refuses every address netguard.Denied
	// denies, judged on the address each connection is really opened to.
	open, guarded *http.Client
}

var _ app.AgentCaller = (*A2AClient)(nil)

// NewA2AClient builds the client. An agent's address comes from its card, so only an allowed host
// is called over http or at a private address, whatever UPSTREAM_DENY_PRIVATE says.
func NewA2AClient(cfg A2AClientConfig) *A2AClient {
	return &A2AClient{
		allowed: cfg.AllowedHosts,
		open:    newAgentHTTPClient(&net.Dialer{Timeout: a2aDialTimeout, KeepAlive: a2aDialKeepAlive}),
		guarded: newAgentHTTPClient(netguard.Dialer(a2aDialTimeout, a2aDialKeepAlive)),
	}
}

// newAgentHTTPClient: as the upstream MCP client, no proxy from the environment (the token goes to
// the agent and nowhere else), HTTP/1.1 only and no redirect.
func newAgentHTTPClient(dialer *net.Dialer) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			TLSClientConfig:        &tls.Config{NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12},
			TLSNextProto:           map[string]func(string, *tls.Conn) http.RoundTripper{},
			TLSHandshakeTimeout:    a2aDialTimeout,
			IdleConnTimeout:        a2aIdleConnTimeout,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// clientFor is the client that may send the token to url; nil when the address may get none: it has
// userinfo or is not parsed, or it is not https and its host is not allowed.
func (a *A2AClient) clientFor(url string) *http.Client {
	e, ok := kernel.ParseAgentEndpoint(url)
	switch {
	case !ok:
		return nil
	case a.allowed.Allows(e):
		return a.open
	case !e.TLS:
		return nil
	default:
		return a.guarded
	}
}

// Call sends one request. No error carries the address, the token or anything of the answer. A call
// without a body, a timeout or a size limit is a mistake of the caller: nothing is sent, as nothing
// is sent to an address that fails clientFor.
func (a *A2AClient) Call(ctx context.Context, c app.AgentCall) ([]byte, error) {
	client := a.clientFor(c.URL)
	if client == nil || len(c.Body) == 0 || c.Timeout <= 0 || c.MaxResponseBytes <= 0 {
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
	res, err := client.Do(req)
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
