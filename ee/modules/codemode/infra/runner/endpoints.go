// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package runner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// loadHeader carries a runner's load, "<busy>/<total>", on every answer.
	loadHeader = "X-Code-Runner-Load"
	// loadFresh is how long a reported load is trusted, and how often a runner is asked for it.
	loadFresh = 10 * time.Second
	// lookupTimeout bounds one lookup of a host name.
	lookupTimeout = 5 * time.Second
	// kickInterval bounds lookups asked for by a refused connection.
	kickInterval = time.Second
)

// target is one address of CODE_RUNNER_URL.
type target struct {
	scheme  string
	name    string // the host name or the IP literal, without brackets
	port    string
	base    string // scheme://host[:port]/path, without a trailing slash
	path    string // the path of base
	literal bool
	addrs   []string // the last good addresses; guarded by Client.mu
}

// endpoint is one runner: one address of one target. Requests go to the target's URL, so the Host
// header and the TLS server name are the configured name, over connections dialled to the address.
type endpoint struct {
	label     string // what the logs show: scheme://address:port/path (name)
	base      string
	client    *http.Client
	transport *http.Transport

	// Guarded by Client.mu.
	busy, total int
	reported    time.Time // when the load was reported; zero = never
	polled      time.Time // when /readyz was last asked
}

func parseTargets(urls []string) ([]*target, error) {
	if len(urls) == 0 {
		return nil, errors.New("codemode: CODE_RUNNER_URL is empty")
	}
	ts := make([]*target, 0, len(urls))
	for i, raw := range urls {
		t, err := parseTarget(strings.TrimSpace(raw))
		if err != nil {
			// By position only: the entry may hold a password.
			return nil, fmt.Errorf("codemode: CODE_RUNNER_URL entry %d: %w", i+1, err)
		}
		ts = append(ts, t)
	}
	return ts, nil
}

func parseTarget(raw string) (*target, error) {
	if raw == "" {
		return nil, errors.New("an empty address")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return nil, errors.New("not a URL")
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, errors.New("the scheme is not http or https")
	case u.Opaque != "" || u.Host == "" || u.Hostname() == "":
		return nil, errors.New("no host")
	case u.User != nil:
		return nil, errors.New("user information is not allowed")
	case u.RawQuery != "" || u.ForceQuery:
		return nil, errors.New("a query is not allowed")
	case u.Fragment != "" || strings.Contains(raw, "#"):
		return nil, errors.New("a fragment is not allowed")
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	ip, notIP := netip.ParseAddr(u.Hostname())
	if notIP == nil && u.Scheme == "http" && !plainTextAllowed(ip) {
		return nil, errors.New("http needs a loopback, private, link-local or CGNAT address; use https")
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	return &target{
		scheme:  u.Scheme,
		name:    u.Hostname(),
		port:    port,
		base:    u.Scheme + "://" + u.Host + path,
		path:    path,
		literal: notIP == nil,
	}, nil
}

// cgnat is the shared address space 100.64.0.0/10 (RFC 6598).
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// plainTextAllowed reports whether the token and the licence may go in clear text to a: loopback,
// private (RFC 1918, fc00::/7), link-local or CGNAT 100.64/10, an IPv4-mapped address unmapped.
// It mirrors PlainTextAllowed of ee/modules/auditexport/infra/plaintext.go, which the layer rules
// do not let this package import; keep the two equal.
func plainTextAllowed(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || (a.Is4() && cgnat.Contains(a))
}

// usable is the sorted set of addrs that t may use: addresses only, and for http only those
// plainTextAllowed takes. The others are dropped and logged, never dialled. It is nil when none
// is left, so the name keeps its last set.
func (c *Client) usable(t *target, addrs []string) []string {
	var ok []string
	for _, a := range addrs {
		ip, err := netip.ParseAddr(a)
		switch {
		case err != nil:
			c.log.Warn("codemode: code runner lookup gave a non-address", "host", t.name)
		case t.scheme == "http" && !plainTextAllowed(ip):
			c.log.Warn("codemode: code runner address dropped: http needs a private address, use https", "host", t.name, "address", a)
		default:
			ok = append(ok, a)
		}
	}
	if len(ok) == 0 {
		return nil
	}
	slices.Sort(ok)
	return slices.Compact(ok)
}

// idleConnTimeout is how long an endpoint keeps an idle connection: well below the runner's 65 s.
const idleConnTimeout = 30 * time.Second

// idleConnsPerRunner is the fewest idle connections an endpoint keeps: at least as many as runs a
// runner may hold at once, so under load a resume reuses a connection rather than dialling one
// (Go's default keeps 2 per host, and 100 in all).
const idleConnsPerRunner = 256

// baseTransport is the transport each endpoint's is cloned from.
func baseTransport(c *http.Client) (*http.Transport, error) {
	switch t := c.Transport.(type) {
	case nil:
		dt, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return nil, errors.New("codemode: http.DefaultTransport is not an *http.Transport")
		}
		return dt, nil
	case *http.Transport:
		// The deprecated hooks take precedence over DialContext and would bypass the pinning.
		if t.Dial != nil || t.DialTLS != nil { //nolint:staticcheck // SA1019: read only to refuse them
			return nil, errors.New("codemode: the code runner transport may not set Dial or DialTLS")
		}
		return t, nil
	default:
		return nil, errors.New("codemode: the code runner client needs an *http.Transport")
	}
}

// labelOf names the endpoint of t at addr in the logs: scheme://address:port/path (name).
func labelOf(t *target, addr string) string {
	key := t.scheme + "://" + net.JoinHostPort(addr, t.port) + t.path
	if !t.literal {
		key += " (" + t.name + ")"
	}
	return key
}

// newEndpoint makes the endpoint of t at addr. Its transport dials addr whatever the URL says,
// keeps its own connections (a run stays on its runner), and goes through no proxy.
func (c *Client) newEndpoint(t *target, addr string) *endpoint {
	hostPort := net.JoinHostPort(addr, t.port)
	tr := c.transport.Clone()
	tr.Proxy = nil
	// The runner closes a connection idle for 65 s (keepAliveTimeout in ee/code-runner/src/
	// server.ts). The client drops its own sooner, so it never sends a request on a connection the
	// runner has just closed: such a POST fails without reaching the runner, yet not as a dial
	// error, so a start would count as one that may have begun and a resume would lose its run.
	if tr.IdleConnTimeout <= 0 || tr.IdleConnTimeout > idleConnTimeout {
		tr.IdleConnTimeout = idleConnTimeout
	}
	tr.MaxIdleConnsPerHost = max(tr.MaxIdleConnsPerHost, idleConnsPerRunner)
	if tr.MaxIdleConns != 0 { // 0 = no limit
		tr.MaxIdleConns = max(tr.MaxIdleConns, tr.MaxIdleConnsPerHost)
	}
	// HTTP/1.1 only: a request is never replayed on another stream. Clone gave tr its own map.
	tr.ForceAttemptHTTP2 = false
	clear(tr.TLSNextProto)
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	tr.Protocols = &protocols
	if tr.TLSClientConfig != nil { // Clone gave tr its own copy
		tr.TLSClientConfig.NextProtos = nil // no ALPN offer of h2
	}
	dial := tr.DialContext
	if dial == nil {
		var d net.Dialer
		dial = d.DialContext
	}
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial(ctx, network, hostPort)
	}
	if dialTLS := tr.DialTLSContext; dialTLS != nil {
		tr.DialTLSContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialTLS(ctx, network, hostPort)
		}
	}
	hc := *c.http
	hc.Transport = tr
	hc.Timeout = 0 // send bounds each request, a start by more than Config.HTTP's Timeout
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &endpoint{label: labelOf(t, addr), base: t.base, client: &hc, transport: tr}
}

// resolve looks up the host names again, all at once, and rebuilds the set of runners. A lookup
// that fails or finds nothing keeps that name's last addresses.
func (c *Client) resolve(ctx context.Context) {
	found := make([][]string, len(c.targets))
	var lookups sync.WaitGroup
	for i, t := range c.targets {
		if t.literal {
			found[i] = []string{t.name}
			continue
		}
		// One name that does not answer holds the others up for no longer than lookupTimeout.
		lookups.Go(func() {
			lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
			addrs, err := c.resolver.LookupHost(lctx, t.name)
			cancel()
			switch {
			case err != nil:
				c.log.Warn("codemode: code runner lookup failed", "host", t.name, "error", err)
			case len(addrs) == 0:
				c.log.Warn("codemode: code runner lookup found no address", "host", t.name)
			default:
				found[i] = c.usable(t, addrs)
			}
		})
	}
	lookups.Wait()

	c.mu.Lock()
	old := make(map[string]*endpoint, len(c.endpoints))
	for _, e := range c.endpoints {
		old[e.label] = e
	}
	var next []*endpoint
	for i, t := range c.targets {
		if found[i] != nil {
			t.addrs = found[i]
		}
		for _, a := range t.addrs {
			key := labelOf(t, a)
			if slices.ContainsFunc(next, func(e *endpoint) bool { return e.label == key }) {
				continue // two entries of CODE_RUNNER_URL name the same runner
			}
			e, ok := old[key]
			if ok {
				delete(old, key)
			} else {
				e = c.newEndpoint(t, a)
			}
			next = append(next, e)
		}
	}
	slices.SortFunc(next, func(a, b *endpoint) int { return strings.Compare(a.label, b.label) })
	c.endpoints = next
	c.mu.Unlock()

	// A runner that is gone keeps serving the runs it holds; only its idle connections close.
	for _, e := range old {
		e.transport.CloseIdleConnections()
	}
}

// refreshLoop looks the names up every interval, and when a refused connection asks for it, at
// most once per kickInterval.
func (c *Client) refreshLoop(every time.Duration) {
	defer c.wg.Done()
	tick := time.NewTicker(every)
	defer tick.Stop()
	var kicked time.Time
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
		case <-c.kick:
			if now := c.now(); now.Sub(kicked) >= kickInterval {
				kicked = now
			} else {
				continue
			}
		}
		c.resolve(c.ctx)
	}
}

// kickRefresh asks the refresh loop for a lookup.
func (c *Client) kickRefresh() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// pick chooses the runner for a start among those not tried yet: the less busy of two picked at
// random. It is nil when none is left.
func (c *Client) pick(tried map[*endpoint]bool) *endpoint {
	c.mu.Lock()
	defer c.mu.Unlock()
	var free []*endpoint
	for _, e := range c.endpoints {
		if !tried[e] {
			free = append(free, e)
		}
	}
	switch len(free) {
	case 0:
		return nil
	case 1:
		c.loadOf(free[0])
		return free[0]
	}
	i := c.rand(len(free))
	j := c.rand(len(free) - 1)
	if j >= i {
		j++
	}
	a, b := free[i], free[j]
	aBusy, aTotal := c.loadOf(a)
	bBusy, bTotal := c.loadOf(b)
	// b/bt < a/at, without division.
	if bBusy*aTotal < aBusy*bTotal {
		return b
	}
	return a
}

// loadOf is e's load as busy and total. A load not reported in the last loadFresh counts as idle,
// and /readyz is asked for it, at most once per loadFresh. c.mu is held.
func (c *Client) loadOf(e *endpoint) (busy, total int) {
	now := c.now()
	if !e.reported.IsZero() && now.Sub(e.reported) <= loadFresh {
		return e.busy, e.total
	}
	if (e.polled.IsZero() || now.Sub(e.polled) >= loadFresh) && c.ctx.Err() == nil {
		e.polled = now
		c.wg.Add(1)
		go c.poll(e)
	}
	return 0, 1
}

// poll asks e for its load. It is run with c.wg incremented.
func (c *Client) poll(e *endpoint) {
	defer c.wg.Done()
	ctx, cancel := context.WithTimeout(c.ctx, lookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+"/readyz", http.NoBody)
	if err != nil {
		return
	}
	resp, err := e.client.Do(req)
	if err != nil {
		c.log.Debug("codemode: code runner load poll failed", "runner", e.label, "error", err)
		return
	}
	c.observe(e, resp)
	discard(resp)
}

// observe keeps the load resp reports.
func (c *Client) observe(e *endpoint, resp *http.Response) {
	busy, total, ok := parseLoad(resp.Header.Get(loadHeader))
	if !ok {
		return
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	e.busy, e.total, e.reported = busy, total, now
}

// parseLoad reads "<busy>/<total>": busy at least 0, total at least 1.
func parseLoad(h string) (busy, total int, ok bool) {
	b, t, found := strings.Cut(h, "/")
	if !found {
		return 0, 0, false
	}
	busy, err1 := strconv.Atoi(b)
	total, err2 := strconv.Atoi(t)
	if err1 != nil || err2 != nil || busy < 0 || total < 1 || total > 1<<20 || busy > 1<<20 {
		return 0, 0, false
	}
	return busy, total, true
}
