// Package tracingtest is an OpenTelemetry collector on httptest for tests: it decodes what the
// gateway exports (gzipped OTLP protobuf) into plain values and judges it. It lives under
// internal/platform/tracing, the only place that may import OpenTelemetry, and is imported only by
// _test files, so nothing here reaches the server binary.
package tracingtest

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Collector keeps every span it receives and the decompressed bodies they came in.
type Collector struct {
	// URL is the full address of its traces endpoint.
	URL string

	mu    sync.Mutex
	raw   bytes.Buffer
	spans Spans
}

// Span is one exported span. ParentID is "" for the first span of a trace; Links are the ids of
// the linked spans as "<trace id>-<span id>".
type Span struct {
	TraceID, SpanID, ParentID string
	Name, Kind                string
	Attrs                     map[string]any
	Failed                    bool // the status is Error
	Links                     []string
	Start                     time.Time
}

// Start starts a collector that stops with the test.
func Start(t testing.TB) *Collector {
	t.Helper()
	c := &Collector{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := c.receive(r.Body); err != nil {
			t.Errorf("export: %v", err)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	c.URL = srv.URL + "/v1/traces"
	return c
}

func (c *Collector) receive(body io.Reader) error {
	zr, err := gzip.NewReader(body)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return err
	}
	var data tracepb.TracesData
	if err := proto.Unmarshal(raw, &data); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.raw.Write(raw)
	for _, rs := range data.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				c.spans = append(c.spans, spanOf(s))
			}
		}
	}
	return nil
}

func spanOf(s *tracepb.Span) Span {
	out := Span{
		TraceID: hex.EncodeToString(s.GetTraceId()), SpanID: hex.EncodeToString(s.GetSpanId()),
		ParentID: hex.EncodeToString(s.GetParentSpanId()),
		Name:     s.GetName(), Kind: s.GetKind().String(), Attrs: map[string]any{},
		Failed: s.GetStatus().GetCode() == tracepb.Status_STATUS_CODE_ERROR,
		Start:  time.Unix(0, int64(s.GetStartTimeUnixNano())), //nolint:gosec // G115: a time of now
	}
	for _, a := range s.GetAttributes() {
		out.Attrs[a.GetKey()] = valueOf(a.GetValue())
	}
	for _, l := range s.GetLinks() {
		out.Links = append(out.Links, hex.EncodeToString(l.GetTraceId())+"-"+hex.EncodeToString(l.GetSpanId()))
	}
	return out
}

func valueOf(v *commonpb.AnyValue) any {
	switch v := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return v.StringValue
	case *commonpb.AnyValue_IntValue:
		return v.IntValue
	case *commonpb.AnyValue_BoolValue:
		return v.BoolValue
	}
	return v // of no kind the gateway writes
}

// Spans are the spans received so far.
func (c *Collector) Spans() Spans {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.spans)
}

// Raw is every body received so far, decompressed: names and values are plain bytes in it.
func (c *Collector) Raw() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.raw.Bytes())
}
