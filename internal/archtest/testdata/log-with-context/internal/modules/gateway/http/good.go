// Allowed: log-without-context
package http

import (
	"log/slog"
	"net/http"
)

// Handler passes the context of its request; mixed arguments are allowed.
func Handler(logger *slog.Logger) http.HandlerFunc {
	return func(_ http.ResponseWriter, r *http.Request) {
		logger.ErrorContext(r.Context(), "unhandled error", "path", r.URL.Path, slog.String("method", r.Method))
	}
}

// Started has no context to pass.
func Started(logger *slog.Logger) { logger.Info("started") }
