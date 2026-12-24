// Package tracetest is a kernel.Tracer that keeps its spans in memory. It is test support: only
// _test.go files import it.
package tracetest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Span is one ended span.
type Span struct {
	Name, SpanID, ParentID, TraceID, ErrorType string
	Kind                                       kernel.SpanKind
	Attrs                                      map[string]any
	LinkedSpanIDs                              []string
}

// Recorder implements kernel.Tracer with the parent rules of the interface. It is safe for
// concurrent use.
type Recorder struct {
	mu    sync.Mutex
	last  uint64 // ids are counted from 1, so none is zero
	ended []Span
}

// New returns an empty Recorder.
func New() *Recorder { return &Recorder{} }

// Spans returns the ended spans in the order of their end.
func (r *Recorder) Spans() []Span {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.ended)
}

// StartRoot implements kernel.Tracer.
func (r *Recorder) StartRoot(ctx context.Context, name string, kind kernel.SpanKind, remote kernel.TraceContext, attrs ...kernel.SpanAttr) (context.Context, kernel.Span) {
	parent, linked := kernel.ActiveSpanOf(ctx)
	var links []string
	if remote.Traceparent != "" {
		if linked {
			links = []string{parent.SpanID()}
		}
		parent = remote
	}
	return r.open(ctx, name, kind, parent, links, attrs)
}

// Start implements kernel.Tracer.
func (r *Recorder) Start(ctx context.Context, name string, kind kernel.SpanKind, attrs ...kernel.SpanAttr) (context.Context, kernel.Span) {
	parent, ok := kernel.ActiveSpanOf(ctx)
	if !ok {
		return kernel.NoTracer.Start(ctx, name, kind)
	}
	return r.open(ctx, name, kind, parent, nil, attrs)
}

// open starts a span under parent; a zero parent starts a new trace.
func (r *Recorder) open(ctx context.Context, name string, kind kernel.SpanKind, parent kernel.TraceContext, links []string, attrs []kernel.SpanAttr) (context.Context, kernel.Span) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last++
	traceID := parent.TraceID()
	if traceID == "" {
		traceID = fmt.Sprintf("%032x", r.last)
	}
	s := &span{r: r, data: Span{
		Name: name, SpanID: fmt.Sprintf("%016x", r.last), ParentID: parent.SpanID(), TraceID: traceID,
		Kind: kind, Attrs: map[string]any{}, LinkedSpanIDs: links,
	}}
	s.tc = kernel.TraceContext{Traceparent: "00-" + traceID + "-" + s.data.SpanID + "-01", Tracestate: parent.Tracestate}
	s.set(attrs)
	return kernel.WithActiveSpan(ctx, s.tc), s
}

// span is an open span; data and done are guarded by the recorder's mutex.
type span struct {
	r    *Recorder
	tc   kernel.TraceContext
	data Span
	done bool
}

func (s *span) set(attrs []kernel.SpanAttr) {
	for _, a := range attrs {
		s.data.Attrs[a.Key()] = a.Value()
	}
}

func (s *span) Set(attrs ...kernel.SpanAttr) {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	if !s.done {
		s.set(attrs)
	}
}

func (s *span) Fail(errorType string) {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	if !s.done {
		s.data.ErrorType = errorType
	}
}

func (s *span) Context() kernel.TraceContext { return s.tc }

func (s *span) End() {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	if s.done {
		return
	}
	s.done = true
	ended := s.data
	ended.Attrs = maps.Clone(s.data.Attrs)
	s.r.ended = append(s.r.ended, ended)
}
