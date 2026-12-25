// Fixture: log-without-context
package main

import (
	"context"
	"log/slog"
)

func main() { run(context.Background()) }

func run(ctx context.Context) {
	<-ctx.Done()
	slog.Info("stopped")
}
