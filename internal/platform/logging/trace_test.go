package logging_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/slogtest"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

const (
	spanTrace  = "0af7651916cd43dd8448eb211c80319c"
	spanID     = "b7ad6b7169203331"
	otherTrace = "11111111111111111111111111111111"
)

func spanContext() kernel.TraceContext {
	return kernel.TraceContext{Traceparent: "00-" + spanTrace + "-" + spanID + "-01"}
}

func inSpan(t *testing.T) context.Context { return kernel.WithActiveSpan(t.Context(), spanContext()) }

func traced(buf *bytes.Buffer) *slog.Logger {
	return slog.New(logging.WithTrace(logging.New("info", buf).Handler()))
}

// logOne writes one record and returns its line and its fields. The line is checked for repeated
// keys apart, since decoding hides them.
func logOne(t *testing.T, write func(l *slog.Logger)) (string, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	write(traced(&buf))
	got := records(t, &buf)
	if len(got) != 1 {
		t.Fatalf("%d records: %s", len(got), buf.String())
	}
	return buf.String(), got[0]
}

func TestRecordsInsideASpanNameIt(t *testing.T) {
	ctx := inSpan(t)
	ids := slog.Group("", slog.String("traceId", otherTrace))
	for name, c := range map[string]struct {
		write func(l *slog.Logger)
		trace string
		span  string
	}{
		"plain":                 {func(l *slog.Logger) { l.InfoContext(ctx, "m", "a", 1) }, spanTrace, spanID},
		"with":                  {func(l *slog.Logger) { l.With("a", 1).InfoContext(ctx, "m") }, spanTrace, spanID},
		"traceId in the record": {func(l *slog.Logger) { l.InfoContext(ctx, "m", "traceId", otherTrace) }, otherTrace, spanID},
		"traceId through With":  {func(l *slog.Logger) { l.With("traceId", otherTrace).With("a", 1).InfoContext(ctx, "m") }, otherTrace, spanID},
		"traceId inlined":       {func(l *slog.Logger) { l.InfoContext(ctx, "m", ids) }, otherTrace, spanID},
		"traceId inlined, With": {func(l *slog.Logger) { l.With(ids).InfoContext(ctx, "m") }, otherTrace, spanID},
		"spanId in the record":  {func(l *slog.Logger) { l.InfoContext(ctx, "m", "spanId", "mine") }, spanTrace, "mine"},
		"both through With":     {func(l *slog.Logger) { l.With("traceId", otherTrace, "spanId", "mine").InfoContext(ctx, "m") }, otherTrace, "mine"},
		"With before a group": {func(l *slog.Logger) {
			l.With("traceId", otherTrace).WithGroup("g").InfoContext(ctx, "m", "a", 1)
		}, otherTrace, spanID},
	} {
		t.Run(name, func(t *testing.T) {
			line, r := logOne(t, c.write)
			if r["traceId"] != c.trace || r["spanId"] != c.span {
				t.Errorf("ids: %s", line)
			}
			if strings.Count(line, `"traceId"`) != 1 || strings.Count(line, `"spanId"`) != 1 {
				t.Errorf("each id once: %s", line)
			}
		})
	}
}

// The ids are top-level fields whatever group is open; a traceId inside the group is another field.
func TestTheIDsStayOutsideAnOpenGroup(t *testing.T) {
	ctx := inSpan(t)
	line, r := logOne(t, func(l *slog.Logger) {
		l.With("a", 1).WithGroup("g").With("b", 2).WithGroup("h").InfoContext(ctx, "m", "traceId", otherTrace)
	})
	g, _ := r["g"].(map[string]any)
	h, _ := g["h"].(map[string]any)
	if r["traceId"] != spanTrace || r["spanId"] != spanID || r["a"] != 1.0 || g["b"] != 2.0 || h["traceId"] != otherTrace {
		t.Fatalf("record: %s", line)
	}
	if len(g) != 2 || len(h) != 1 {
		t.Fatalf("the ids are in a group: %s", line)
	}
}

// Without a span of the gateway the output is that of the wrapped handler byte for byte, also when
// the agent sent a trace context.
func TestWithoutASpanNothingChanges(t *testing.T) {
	agent := kernel.WithTraceContext(t.Context(), spanContext())
	for name, ctx := range map[string]context.Context{"no trace context": t.Context(), "an agent's": agent} {
		t.Run(name, func(t *testing.T) {
			var plain, wrapped bytes.Buffer
			for buf, wrap := range map[*bytes.Buffer]func(slog.Handler) slog.Handler{
				&plain:   func(h slog.Handler) slog.Handler { return h },
				&wrapped: logging.WithTrace,
			} {
				h := slog.NewJSONHandler(buf, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
					if a.Key == slog.TimeKey {
						return slog.Attr{}
					}
					return a
				}})
				l := slog.New(wrap(h))
				l.InfoContext(ctx, "m", "a", 1)
				l.With("a", 1).WithGroup("g").With("b", 2).ErrorContext(ctx, "m", "c", 3)
				l.WithGroup("empty").InfoContext(ctx, "m")
				l.DebugContext(ctx, "below the level")
			}
			if plain.String() != wrapped.String() || plain.Len() == 0 {
				t.Fatalf("got\n%swant\n%s", wrapped.String(), plain.String())
			}
		})
	}
}

// spanHandler puts every record inside a span: slogtest logs without a context.
type spanHandler struct{ slog.Handler }

func (h spanHandler) Handle(ctx context.Context, r slog.Record) error {
	return h.Handler.Handle(kernel.WithActiveSpan(ctx, spanContext()), r)
}

func (h spanHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return spanHandler{h.Handler.WithAttrs(as)}
}

func (h spanHandler) WithGroup(name string) slog.Handler {
	return spanHandler{h.Handler.WithGroup(name)}
}

func TestTheHandlerKeepsTheRulesOfSlog(t *testing.T) {
	for name, wrap := range map[string]func(slog.Handler) slog.Handler{
		"no span": logging.WithTrace,
		"span":    func(h slog.Handler) slog.Handler { return spanHandler{logging.WithTrace(h)} },
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := slogtest.TestHandler(wrap(slog.NewJSONHandler(&buf, nil)), func() []map[string]any { return records(t, &buf) }); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Loggers derived from one logger do not see each other's attributes, also when they are derived
// at once.
func TestDerivedLoggersShareNothing(t *testing.T) {
	ctx := inSpan(t)
	var buf bytes.Buffer
	base := traced(&buf).WithGroup("g").With("a", 1).With("b", 2).With("c", 3)
	var wg sync.WaitGroup
	for _, name := range []string{"x", "y", "z"} {
		wg.Go(func() { base.With("own", name).InfoContext(ctx, name) })
	}
	wg.Wait()
	got := records(t, &buf)
	if len(got) != 3 {
		t.Fatalf("records %v", got)
	}
	for _, r := range got {
		g, _ := r["g"].(map[string]any)
		if g["own"] != r["msg"] || len(g) != 4 {
			t.Errorf("record %v", r)
		}
	}
}
