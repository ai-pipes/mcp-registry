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
	"strconv"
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
	webhookTimeout   = "timeout"
	webhookTransport = "transport"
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
// timeout, any other failure transport. No proxy from the environment.
type WebhookSink struct {
	cfg    WebhookConfig
	client *http.Client
}

// NewWebhookSink is the webhook sink of cfg.
func NewWebhookSink(cfg WebhookConfig) *WebhookSink { return newWebhookSink(cfg, nil, WebhookTimeout) }

// newWebhookSink takes a base transport (a test's roots for its TLS receiver; nil = the default)
// whose proxy is dropped, and the timeout.
func newWebhookSink(cfg WebhookConfig, base *http.Transport, timeout time.Duration) *WebhookSink {
	tr := base
	if tr == nil {
		tr = &http.Transport{
			DialContext:           (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   timeout,
			ResponseHeaderTimeout: timeout,
			IdleConnTimeout:       30 * time.Second,
			MaxIdleConnsPerHost:   2,
		}
	} else {
		tr = tr.Clone()
	}
	tr.Proxy = nil
	return &WebhookSink{cfg: cfg, client: &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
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
