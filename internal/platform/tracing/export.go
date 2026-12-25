package tracing

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const (
	requestTimeout = 10 * time.Second
	maxPause       = 5 * time.Second // the longest Retry-After honoured
	maxAnswer      = 64 << 10        // bytes read of an answer, so that its connection is used again
	logInterval    = time.Minute
)

// retryPauses are the pauses before the second and the third attempt of a batch, the last one.
var retryPauses = []time.Duration{time.Second, 2 * time.Second}

// client sends batches of spans as OTLP over HTTP (binary protobuf, gzip).
type client struct {
	http     *http.Client
	endpoint string
	headers  []Header
	pauses   []time.Duration
	log      *errorLog
	// stopped is done after abort, which ends a request or a pause under way: the batch processor
	// exports on a context of its own, which the end of a Shutdown does not cancel.
	stopped context.Context
	abort   context.CancelFunc
}

var _ otlptrace.Client = (*client)(nil)

func newClient(endpoint string, headers []Header, pauses []time.Duration, log *errorLog) *client {
	c := &client{
		http: &http.Client{
			Transport: &http.Transport{
				Proxy:               nil, // no outbound client of the server uses the proxy variables
				DialContext:         (&net.Dialer{Timeout: requestTimeout, KeepAlive: 30 * time.Second}).DialContext,
				TLSHandshakeTimeout: requestTimeout,
				IdleConnTimeout:     30 * time.Second,
				ForceAttemptHTTP2:   true, // a DialContext of our own turns it off otherwise
			},
			Timeout: requestTimeout,
			// The headers may carry a credential: they go to the configured address only.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		endpoint: endpoint, headers: headers, pauses: pauses, log: log,
	}
	c.stopped, c.abort = context.WithCancel(context.Background())
	return c
}

// Start implements otlptrace.Client; there is no connection to open.
func (*client) Start(context.Context) error { return nil }

// Stop implements otlptrace.Client.
func (c *client) Stop(context.Context) error {
	c.http.CloseIdleConnections()
	return nil
}

// UploadTraces implements otlptrace.Client. It logs a failure itself: OpenTelemetry's handler, which
// gets the error too, belongs to the process and not to this client.
func (c *client) UploadTraces(ctx context.Context, spans []*tracepb.ResourceSpans) error {
	if failure := c.upload(ctx, spans); failure != nil {
		c.log.write("tracing: spans not exported", failure.reason)
		return failure
	}
	return nil
}

// upload sends one batch and repeats a temporary failure.
func (c *client) upload(ctx context.Context, spans []*tracepb.ResourceSpans) *exportError {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(c.stopped, cancel)()

	body, err := encode(spans)
	if err != nil {
		return &exportError{reason: "encoding"}
	}
	for attempt := 0; ; attempt++ {
		failure := c.send(ctx, body)
		if failure == nil {
			return nil
		}
		if !failure.temporary || attempt == len(c.pauses) {
			return failure
		}
		pause := time.NewTimer(pauseFor(failure.retryAfter, c.pauses[attempt]))
		select {
		case <-pause.C:
		case <-ctx.Done():
			pause.Stop()
			return failure
		}
	}
}

// encode is the gzipped body. TracesData is the same on the wire as ExportTraceServiceRequest,
// whose package (proto/otlp/collector) links gRPC.
func encode(spans []*tracepb.ResourceSpans) ([]byte, error) {
	raw, err := proto.Marshal(&tracepb.TracesData{ResourceSpans: spans})
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	zw := gzip.NewWriter(&body)
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

// send makes one attempt; nil means the collector took the batch.
func (c *client) send(ctx context.Context, body []byte) *exportError {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return &exportError{reason: "request"}
	}
	for _, h := range c.headers {
		req.Header.Set(h.Name, h.Value.Reveal())
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Content-Encoding", "gzip")

	resp, err := c.http.Do(req)
	if err != nil {
		var ne net.Error
		if ctx.Err() != nil || (errors.As(err, &ne) && ne.Timeout()) {
			return &exportError{reason: "timeout", temporary: true}
		}
		return &exportError{reason: "network", temporary: true}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxAnswer))
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return nil
	}
	failure := &exportError{reason: "http_" + strconv.Itoa(resp.StatusCode), retryAfter: resp.Header.Get("Retry-After")}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		failure.temporary = true
	}
	return failure
}

// pauseFor is the pause a Retry-After header asks for (seconds or a date), else fallback; never
// longer than maxPause.
func pauseFor(retryAfter string, fallback time.Duration) time.Duration {
	if seconds, err := strconv.Atoi(retryAfter); err == nil {
		return time.Duration(min(max(seconds, 0), int(maxPause/time.Second))) * time.Second
	}
	if at, err := http.ParseTime(retryAfter); err == nil {
		return min(max(time.Until(at), 0), maxPause)
	}
	return fallback
}

// exportError is a batch that was not exported. Its reason is a neutral code: the errors of
// net/http quote the URL.
type exportError struct {
	reason     string // http_<status>, timeout, network, ...
	temporary  bool
	retryAfter string
}

func (e *exportError) Error() string { return "tracing: export failed: " + e.reason }

// errorLog writes at most one record a minute, with a neutral code and never an error's text.
type errorLog struct {
	log  *slog.Logger
	mu   sync.Mutex
	last time.Time
}

// Handle implements otel.ErrorHandler for the SDK's other errors; the client has logged its own.
func (l *errorLog) Handle(err error) {
	var failure *exportError
	if !errors.As(err, &failure) {
		l.write("tracing: OpenTelemetry error", kernel.ErrorLabel(err))
	}
}

func (l *errorLog) write(message, code string) {
	now := time.Now()
	l.mu.Lock()
	quiet := !l.last.IsZero() && now.Sub(l.last) < logInterval
	if !quiet {
		l.last = now
	}
	l.mu.Unlock()
	if !quiet {
		l.log.Warn(message, "code", code)
	}
}
