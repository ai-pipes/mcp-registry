// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// failurePanic is the error.type of work that panicked: what failure starts as, until the call that
// may panic has returned.
const failurePanic = "panic"

// endSpan ends the span of a batch or of a sealing. error.type is failure when it is set, else the
// label of err; work that the stop interrupted did not fail.
func endSpan(ctx context.Context, span kernel.Span, failure string, err error) {
	if failure == "" && err != nil && ctx.Err() == nil {
		failure = kernel.ErrorLabel(err)
	}
	if failure != "" {
		span.Fail(failure)
	}
	span.End()
}
