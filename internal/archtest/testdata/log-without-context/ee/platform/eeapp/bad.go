// Fixture: log-without-context
package eeapp

import (
	"context"
	"log/slog"
)

// Job logs from a closure: the context of the enclosing function counts.
func Job(ctx context.Context, logger *slog.Logger) func() {
	return func() { logger.Warn("job failed", "err", ctx.Err()) }
}
