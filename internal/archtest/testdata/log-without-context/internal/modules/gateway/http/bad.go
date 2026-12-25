// Fixture: log-without-context
package http

import (
	"log/slog"
	"net/http"
)

// Handler has the context of its request.
func Handler(logger *slog.Logger) http.HandlerFunc {
	return func(_ http.ResponseWriter, r *http.Request) {
		logger.Error("unhandled error", "path", r.URL.Path)
	}
}
