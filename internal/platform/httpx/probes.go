package httpx

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// readyzTimeout bounds the database check of /readyz: shorter than /healthz's, so a probe with a
// timeout of a few seconds always gets an answer.
const readyzTimeout = time.Second

// Livez is the liveness probe for an orchestrator: the process answers HTTP, nothing else. It
// asks no database, so a database outage never restarts the gateway (which would lose its
// in-memory limiters and single-flight renewals); always "ok" 200, text/plain.
func Livez() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeProbe(w, true)
	})
}

// Readyz is the readiness probe: "fail" 503 once draining reports true (the shutdown has begun,
// checked first and without the database) or when `select 1` does not answer within 1 s; "ok" 200
// otherwise, text/plain. The migrations have been applied and the model loaded before the listener
// opens, so a ready answer means the gateway can serve. A nil draining is never draining; a nil
// pool is never ready.
func Readyz(pool *pgxpool.Pool, draining func() bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if draining != nil && draining() {
			writeProbe(w, false)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), readyzTimeout)
		defer cancel()
		writeProbe(w, pool != nil && ping(ctx, pool) == nil)
	})
}

func writeProbe(w http.ResponseWriter, ok bool) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("fail"))
		return
	}
	_, _ = w.Write([]byte("ok"))
}
