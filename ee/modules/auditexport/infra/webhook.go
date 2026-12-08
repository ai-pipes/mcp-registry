// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"syscall"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// WebhookTimeout bounds one delivery (connect, request, answer); webhookDrainLimit is the most of
// an answer's body read (and discarded) so the connection can be reused.
const (
	WebhookTimeout    = 10 * time.Second
	webhookDrainLimit = 64 << 10
)

// Webhook failure labels (stored and logged as the reason; never the answer's body).
const (
	webhookTimeout       = "timeout"
	webhookTransport     = "transport"
	webhookPublicAddress = "http_public_address"
)

// WebhookSigner signs a delivery: HMAC-SHA256 with AUDIT_WEBHOOK_SECRET over the message
// (implemented outside the module, which holds no crypto).
type WebhookSigner interface {
	Sum(message []byte) []byte
}

// WebhookConfig is the webhook sink's configuration: the URL (AUDIT_WEBHOOK_URL, checked by the
// composition), the Authorization header's value (AUDIT_WEBHOOK_AUTHORIZATION; unset sends none),
// the signer and the clock of the timestamp.
type WebhookConfig struct {
	URL           string
	Authorization kernel.Secret
	Signer        WebhookSigner
	Clock         kernel.Clock
}

// WebhookSink posts each batch as NDJSON (every record followed by a newline, byte for byte the
// export encoding) with X-Audit-Timestamp (Unix seconds) and X-Audit-Signature
// (sha256=<hex HMAC(secret, timestamp "." body)>). Any 2xx is delivered; anything else, a
// redirect included (never followed), is status_<code>; no answer within WebhookTimeout is
// timeout, an http URL whose dialled address is not loopback, private, link-local or CGNAT
// http_public_address, any other failure transport. No proxy from the environment.
type WebhookSink struct {
	cfg    WebhookConfig
	client *http.Client
}

// NewWebhookSink is the webhook sink of cfg.
func NewWebhookSink(cfg WebhookConfig) *WebhookSink { return newWebhookSink(cfg, webhookSeams{}) }

// webhookSeams are the tests' seams: a base transport (a TLS receiver's roots; nil = the default)
// whose proxy is dropped, a resolver (nil = the system's) and the timeout (0 = WebhookTimeout).
type webhookSeams struct {
	base     *http.Transport
	resolver *net.Resolver
	timeout  time.Duration
}

func newWebhookSink(cfg WebhookConfig, seams webhookSeams) *WebhookSink {
	timeout := seams.timeout
	if timeout == 0 {
		timeout = WebhookTimeout
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Resolver: seams.resolver}
	var tr *http.Transport
	if seams.base == nil {
		tr = &http.Transport{
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   timeout,
			ResponseHeaderTimeout: timeout,
			IdleConnTimeout:       30 * time.Second,
			MaxIdleConnsPerHost:   2,
		}
	} else {
		tr = seams.base.Clone()
	}
	tr.Proxy = nil
	if u, err := url.Parse(cfg.URL); err != nil || u.Scheme != "https" {
		// Plain http: every connection's address, as dialled after resolution, must stay off the
		// internet (the records and the Authorization value travel in clear).
		dialer.Control = plainHTTPControl
		tr.DialContext = dialer.DialContext
	}
	return &WebhookSink{cfg: cfg, client: &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// cgnat is the shared address space 100.64.0.0/10 (RFC 6598), where overlays such as Tailscale
// put their addresses.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// PlainHTTPAllowed reports whether plain http may go to a: loopback, private (RFC 1918,
// fc00::/7), link-local or CGNAT 100.64/10, an IPv4-mapped address unmapped. The rule of
// AUDIT_WEBHOOK_URL's http literals at start and of every dialled address of an http webhook.
func PlainHTTPAllowed(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || (a.Is4() && cgnat.Contains(a))
}

// errPlainHTTPPublic refuses a dial of an http webhook to a public address.
var errPlainHTTPPublic = errors.New("audit webhook: plain http to a public address")

// plainHTTPControl is the dialer's check of the address actually dialled.
func plainHTTPControl(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !PlainHTTPAllowed(ap.Addr()) {
		return errPlainHTTPPublic
	}
	return nil
}

// Name is the sink's name.
func (*WebhookSink) Name() string { return "webhook" }

// Send posts the batch; a failure is an app.SendError with its label, or the caller's own
// cancellation.
func (s *WebhookSink) Send(ctx context.Context, batch [][]byte) error {
	var body bytes.Buffer
	for _, r := range batch {
		body.Write(r)
		body.WriteByte('\n')
	}
	ts := strconv.FormatInt(s.cfg.Clock.Now().Unix(), 10)
	msg := make([]byte, 0, len(ts)+1+body.Len())
	msg = append(append(append(msg, ts...), '.'), body.Bytes()...)
	sig := "sha256=" + hex.EncodeToString(s.cfg.Signer.Sum(msg))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.URL, bytes.NewReader(body.Bytes()))
	if err != nil {
		return app.SendError{Reason: webhookTransport}
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	req.Header.Set("X-Audit-Timestamp", ts)
	req.Header.Set("X-Audit-Signature", sig)
	if s.cfg.Authorization.IsSet() {
		req.Header.Set("Authorization", s.cfg.Authorization.Reveal())
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errPlainHTTPPublic) {
			return app.SendError{Reason: webhookPublicAddress}
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return app.SendError{Reason: webhookTimeout}
		}
		return app.SendError{Reason: webhookTransport}
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, webhookDrainLimit))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return app.SendError{Reason: "status_" + strconv.Itoa(resp.StatusCode)}
	}
	return nil
}
