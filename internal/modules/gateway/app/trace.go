package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// reached is the server and the tool a call got to, by the catalog's names; empty until both were
// found. Metrics and spans name only these, never what the agent typed.
type reached struct{ server, tool string }

// describeCall puts how a call or a task request ended on its span. An empty outcome (a task that
// still runs, an answered update) sets none.
func describeCall(span kernel.Span, to reached, outcome domain.CallOutcome) {
	if to.server != "" {
		span.Set(kernel.AttrString("mcp_registry.server", to.server), kernel.AttrString("mcp_registry.tool", to.tool))
	}
	if outcome != "" {
		span.Set(kernel.AttrString("mcp_registry.outcome", string(outcome)))
	}
	switch outcome {
	case "", domain.OutcomeOK, domain.OutcomeInputRequired, domain.OutcomeTask:
	default:
		span.Fail(string(outcome))
	}
}

// step runs one step of a call in a span of its own. fn returns the span's error.type, "" when the
// step succeeded; a panic of fn passes through with the span failed and ended.
func step(ctx context.Context, d Deps, name string, fn func(ctx context.Context) string, attrs ...kernel.SpanAttr) {
	ctx, span := kernel.TracerOr(d.Tracer).Start(ctx, name, kernel.SpanInternal, attrs...)
	errorType := kernel.ErrorLabel(errCallPanicked{})
	defer func() {
		if errorType != "" {
			span.Fail(errorType)
		}
		span.End()
	}()
	errorType = fn(ctx)
}
