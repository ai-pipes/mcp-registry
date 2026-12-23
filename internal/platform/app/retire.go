package app

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// retireFor is how long a stopping server goes on answering before it closes its connections. It
// counts within callsGrace and shutdownLimit.
const retireFor = 2 * time.Second

// drain is the state of the main listener's shutdown.
type drain struct {
	begun atomic.Bool
	open  atomic.Int64 // connections, idle ones included
}

// started reports that the shutdown has begun. A nil drain never begins.
func (d *drain) started() bool { return d != nil && d.begun.Load() }

// count is the server's ConnState hook.
func (d *drain) count(_ net.Conn, s http.ConnState) {
	switch s {
	case http.StateNew:
		d.open.Add(1)
	case http.StateClosed, http.StateHijacked:
		d.open.Add(-1)
	case http.StateActive, http.StateIdle:
	}
}

// lastAnswer puts `Connection: close` on every answer once the shutdown has begun, so a client that
// keeps its connection opens its next one elsewhere.
func (d *drain) lastAnswer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.started() {
			w.Header().Set("Connection", "close")
		}
		next.ServeHTTP(w, r)
	})
}

// stop retires srv's connections and shuts it down. http.Server.Shutdown alone (and
// SetKeepAlivesEnabled(false)) closes an idle connection at once, also when a request is already on
// its way on it: the client sees its request cut off and does not repeat a POST. So the server first
// answers for retireFor with lastAnswer, or until no connection is left; a client that stays idle
// longer than that can still lose the race.
func (d *drain) stop(ctx context.Context, srv *http.Server) error {
	limit, cancel := context.WithTimeout(ctx, retireFor)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for d.open.Load() > 0 && limit.Err() == nil {
		select {
		case <-limit.Done():
		case <-tick.C:
		}
	}
	return srv.Shutdown(ctx)
}
