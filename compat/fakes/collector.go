//go:build compat

package fakes

import (
	"compress/gzip"
	"encoding/hex"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// ExportedSpan is a span the collector received, its ids in hex; ParentID is empty for the first
// span of a trace. Attrs are its text attributes.
type ExportedSpan struct {
	TraceID, SpanID, ParentID string
	Name                      string
	Attrs                     map[string]string
}

// Collector is an OpenTelemetry collector: POST <Endpoint> takes gzipped OTLP protobuf. It records
// every span.
type Collector struct {
	Endpoint string // http://host.docker.internal:<port>: the value of OTEL_EXPORTER_OTLP_ENDPOINT

	mu       sync.Mutex
	requests int
	spans    []ExportedSpan
}

// StartCollector starts a collector that stops with the test.
func StartCollector(t *testing.T) *Collector {
	t.Helper()
	c := &Collector{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.requests++
		spans, err := exportedSpans(r)
		if err != nil {
			t.Errorf("an export that is not gzipped OTLP protobuf on POST /v1/traces: %s %s: %v", r.Method, r.URL.Path, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		c.spans = append(c.spans, spans...)
	})
	c.Endpoint = baseURL(serve(t, mux))
	return c
}

func exportedSpans(r *http.Request) ([]ExportedSpan, error) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/traces" || r.Header.Get("Content-Type") != "application/x-protobuf" {
		return nil, http.ErrNotSupported
	}
	zr, err := gzip.NewReader(r.Body)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	var data tracepb.TracesData
	if err := proto.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	var out []ExportedSpan
	for _, rs := range data.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				span := ExportedSpan{
					TraceID: hex.EncodeToString(s.GetTraceId()), SpanID: hex.EncodeToString(s.GetSpanId()),
					ParentID: hex.EncodeToString(s.GetParentSpanId()), Name: s.GetName(), Attrs: map[string]string{},
				}
				for _, a := range s.GetAttributes() {
					span.Attrs[a.GetKey()] = a.GetValue().GetStringValue()
				}
				out = append(out, span)
			}
		}
	}
	return out, nil
}

// Requests is how many requests of any kind arrived.
func (c *Collector) Requests() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.requests
}

// Spans returns the spans received so far.
func (c *Collector) Spans() []ExportedSpan {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.spans)
}
