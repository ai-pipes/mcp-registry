package logging

import (
	"context"
	"log/slog"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The fields that lead from a record to its trace.
const (
	traceIDKey = "traceId"
	spanIDKey  = "spanId"
)

// WithTrace adds the top-level fields traceId and spanId to every record whose context is inside a
// span of the gateway (kernel.ActiveSpanOf); an agent's trace context alone adds nothing. An id the
// caller has given at the top level, in the record or through With, is kept and not written again.
func WithTrace(h slog.Handler) slog.Handler { return &traceHandler{next: h, top: h} }

// traceHandler is immutable: WithAttrs and WithGroup return a new one.
type traceHandler struct {
	next slog.Handler // the caller's attributes and groups applied
	// top is next before its first group, the last place where a field is still top-level; regroup
	// makes next of it again.
	top     slog.Handler
	regroup []func(slog.Handler) slog.Handler
	given   ids // set at the top level through With
}

// ids says which of the two fields the caller has given.
type ids struct{ trace, span bool }

func (h *traceHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h *traceHandler) Handle(ctx context.Context, r slog.Record) error {
	span, ok := kernel.ActiveSpanOf(ctx)
	if !ok {
		return h.next.Handle(ctx, r)
	}
	given := h.given
	if len(h.regroup) == 0 { // else the record's attributes belong to the open group
		r.Attrs(func(a slog.Attr) bool {
			given = given.and(a)
			return true
		})
	}
	var add []slog.Attr
	if !given.trace {
		add = append(add, slog.String(traceIDKey, span.TraceID()))
	}
	if !given.span {
		add = append(add, slog.String(spanIDKey, span.SpanID()))
	}
	if len(add) == 0 {
		return h.next.Handle(ctx, r)
	}
	next := h.top.WithAttrs(add)
	for _, apply := range h.regroup {
		next = apply(next)
	}
	return next.Handle(ctx, r)
}

func (h *traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	if len(h.regroup) > 0 {
		return h.within(func(n slog.Handler) slog.Handler { return n.WithAttrs(attrs) })
	}
	given := h.given
	for _, a := range attrs {
		given = given.and(a)
	}
	next := h.next.WithAttrs(attrs)
	return &traceHandler{next: next, top: next, given: given}
}

func (h *traceHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return h.within(func(n slog.Handler) slog.Handler { return n.WithGroup(name) })
}

// within is h with one more step below its top level.
func (h *traceHandler) within(apply func(slog.Handler) slog.Handler) slog.Handler {
	return &traceHandler{next: apply(h.next), top: h.top, regroup: append(slices.Clip(h.regroup), apply), given: h.given}
}

// and is i with what a gives; a group without a name is written as its attributes.
func (i ids) and(a slog.Attr) ids {
	switch a.Key {
	case traceIDKey:
		i.trace = true
	case spanIDKey:
		i.span = true
	case "":
		if v := a.Value.Resolve(); v.Kind() == slog.KindGroup {
			for _, inner := range v.Group() {
				i = i.and(inner)
			}
		}
	}
	return i
}
