package upstream

import (
	"net/http"
	"sync"
	"time"
)

// Connection pooling. Every operation opened a connection of its own and closed it at the end, so
// each one left a socket in TIME_WAIT on the gateway's side for a minute: with the default range
// of ephemeral ports that capped one replica at roughly 470 operations per second to one upstream
// address, beyond which connecting failed. The connections of one upstream URL are therefore kept
// in one shared transport, over HTTP/1.1 only (see newTransport). Only the transport is shared:
// each operation still has its own http.Client, guard (headers, byte budget, redirect refusal) and
// deadline, so no header and no budget crosses from one operation to another. Requests of
// different people to the same URL may follow each other on one connection, so an upstream that
// ties authentication to a connection (NTLM-style) is not supported.
const (
	// idleConnTimeout closes a connection idle this long. It is short on purpose: an upstream
	// that closes an idle keep-alive connection while a POST is being written on it makes that
	// request fail with an EOF the HTTP layer does not retry (a POST is not replayable), and
	// Node's HTTP server, behind many MCP servers, closes them after 5 s.
	idleConnTimeout = 4 * time.Second
	// maxIdleConnsPerURL is how many idle connections one URL keeps (Go's default is 2, which
	// closes every connection beyond the second after each use and brings TIME_WAIT back under
	// concurrency). 64 covers eight people at the default cap of eight calls in flight each; more
	// concurrent calls still open connections, only their surplus is closed after use. An idle
	// connection costs a file descriptor for at most idleConnTimeout.
	maxIdleConnsPerURL = 64
	// transportTTL drops the transport of a URL no operation used for this long, at the first
	// sweep after that (which needs a later operation to any URL), so a changed or removed server
	// URL does not keep a map entry for good; its connections idle out after idleConnTimeout
	// anyway.
	transportTTL = 10 * time.Minute
	// sweepEvery bounds how often the map is swept. A sweep also closes the idle connections of
	// every transport it keeps: under steady load connections never idle idleConnTimeout, so
	// without it a re-pointed host name or a new upstream instance behind one would never be
	// reached. Idle connections are therefore rotated at least once a minute (the next dial
	// resolves the name again); a connection in continuous use is not rotated.
	sweepEvery = time.Minute
)

// pool holds one shared transport per upstream URL, keyed by the exact URL string: two servers
// on the same host and port under different URLs never share a connection. It starts nothing:
// the sweep runs lazily when a transport is asked for.
type pool struct {
	denyPrivate bool
	now         func() time.Time

	mu    sync.Mutex
	byURL map[string]*pooled
	swept time.Time
}

// pooled is one URL's entry: its transport and the era the last detection found there (the era
// cache: same key, dropped with the transport, cleared by close). Its fields are read and written
// under pool.mu.
type pooled struct {
	tr   *http.Transport
	used time.Time
	era  era // eraUnknown: no detection yet
}

func newPool(denyPrivate bool, now func() time.Time) *pool {
	return &pool{denyPrivate: denyPrivate, now: now, byURL: map[string]*pooled{}}
}

// transport returns the shared transport of rawURL, creating it on first use.
func (p *pool) transport(rawURL string) *http.Transport { return p.entry(rawURL).tr }

// eraOf is the era cached in e.
func (p *pool) eraOf(e *pooled) era {
	p.mu.Lock()
	defer p.mu.Unlock()
	return e.era
}

// remember caches a detection's verdict in e. An entry dropped meanwhile (the sweep, close) takes
// it with it: the next operation starts from the stored version again.
func (p *pool) remember(e *pooled, v era) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e.era = v
}

// entry returns rawURL's entry, creating it on first use.
func (p *pool) entry(rawURL string) *pooled {
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.Sub(p.swept) >= sweepEvery {
		p.swept = now
		for u, e := range p.byURL {
			if now.Sub(e.used) >= transportTTL {
				// Only idle connections close now; an operation still running on this transport
				// finishes, and its connection is closed when it comes back (the transport has
				// been told to close idle connections and gets no further request).
				e.tr.CloseIdleConnections()
				delete(p.byURL, u)
				continue
			}
			e.tr.CloseIdleConnections() // the rotation: idle connections go, busy ones stay
		}
	}
	e := p.byURL[rawURL]
	if e == nil {
		e = &pooled{tr: newTransport(p.denyPrivate)}
		p.byURL[rawURL] = e
	}
	e.used = now
	return e
}

// close closes every idle connection and forgets the transports and the cached eras.
func (p *pool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for u, e := range p.byURL {
		e.tr.CloseIdleConnections()
		delete(p.byURL, u)
	}
}
