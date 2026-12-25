// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// failurePanic is the error.type of work that panicked: what failure starts as, until the call that
// may panic has returned.
const failurePanic = "panic"

// FailureLabel is the error.type of err: a fixed word for a refusal of the chain's head, which
// kernel.ErrorLabel cannot tell from any other plain error, else kernel.ErrorLabel.
func FailureLabel(err error) string {
	switch {
	case errors.Is(err, ErrHeadUnverified):
		return "head_unverified"
	case errors.Is(err, ErrHeadKeyNotHeld):
		return "head_key_not_held"
	}
	return kernel.ErrorLabel(err)
}

// endSpan ends the span of a batch or of a sealing. error.type is failure when it is set, else the
// label of err; work that the stop interrupted did not fail. An error or a panic is logged by whoever
// ran the job, in this span (kernel.KeepFailedSpan); a failure without an error has its record.
func endSpan(ctx context.Context, span kernel.Span, failure string, err error) {
	if failure == "" && err != nil && ctx.Err() == nil {
		failure = FailureLabel(err)
	}
	if failure != "" {
		span.Fail(failure)
		if err != nil || failure == failurePanic {
			kernel.KeepFailedSpan(ctx)
		}
	}
	span.End()
}
