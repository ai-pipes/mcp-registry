// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

var _ app.Sender = (*WebhookSink)(nil)

// tagSigner "signs" by prefixing the message: the test sees exactly what was signed.
type tagSigner struct{}

func (tagSigner) Sum(message []byte) []byte { return append([]byte("sig:"), message...) }

// seen is what a test receiver got.
type seen struct {
	mu    sync.Mutex
	reqs  []*http.Request
	bodys []string
}

func (s *seen) add(r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, r)
	s.bodys = append(s.bodys, string(b))
}

func (s *seen) last() (*http.Request, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reqs[len(s.reqs)-1], s.bodys[len(s.bodys)-1]
}

func receiver(t *testing.T, status int, got *seen) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.add(r)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "a response body the sink never reads into a message")
	}))
	t.Cleanup(srv.Close)
	return srv
}

var at = time.Unix(1_765_000_000, 0)

func sink(url string, auth kernel.Secret) *WebhookSink {
	return NewWebhookSink(WebhookConfig{URL: url, Authorization: auth, Signer: tagSigner{}, Clock: kernel.FixedClock{T: at}})
}

func reasonOf(t *testing.T, err error) string {
	t.Helper()
	var se app.SendError
	if !errors.As(err, &se) {
		t.Fatalf("not a SendError: %v", err)
	}
	return se.Reason
}

// The batch goes as NDJSON (each record, a newline after each), signed over timestamp "." body,
// with the timestamp and, when configured, the Authorization header verbatim.
func TestWebhookPostsTheBatchSigned(t *testing.T) {
	got := &seen{}
	srv := receiver(t, http.StatusAccepted, got)
	batch := [][]byte{[]byte(`{"v":1,"seq":1}`), []byte(`{"v":1,"seq":2}`)}
	if err := sink(srv.URL+"/hook?x=1", kernel.NewSecret("Splunk abc")).Send(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	r, body := got.last()
	const want = "{\"v\":1,\"seq\":1}\n{\"v\":1,\"seq\":2}\n"
	if r.Method != http.MethodPost || r.URL.Path != "/hook" || r.URL.RawQuery != "x=1" || body != want {
		t.Fatalf("%s %s %q", r.Method, r.URL, body)
	}
	if r.Header.Get("Content-Type") != "application/x-ndjson" || r.Header.Get("X-Audit-Timestamp") != "1765000000" ||
		r.Header.Get("Authorization") != "Splunk abc" {
		t.Fatalf("%v", r.Header)
	}
	if sig := r.Header.Get("X-Audit-Signature"); sig != "sha256="+hexOf("sig:1765000000."+want) {
		t.Fatalf("%s", sig)
	}
	// Without an authorization value no Authorization header.
	if err := sink(srv.URL, kernel.Secret{}).Send(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if r, _ := got.last(); r.Header.Values("Authorization") != nil {
		t.Fatalf("%v", r.Header)
	}
}

func hexOf(s string) string {
	const digits = "0123456789abcdef"
	var b strings.Builder
	for i := range len(s) {
		b.WriteByte(digits[s[i]>>4])
		b.WriteByte(digits[s[i]&15])
	}
	return b.String()
}

// Any 2xx is delivered; anything else is status_<code>, the body never in the error.
func TestWebhookStatuses(t *testing.T) {
	for status, want := range map[int]string{200: "", 204: "", 299: "", 400: "status_400", 401: "status_401", 500: "status_500", 503: "status_503"} {
		srv := receiver(t, status, &seen{})
		err := sink(srv.URL, kernel.Secret{}).Send(context.Background(), [][]byte{[]byte(`{}`)})
		if want == "" {
			if err != nil {
				t.Errorf("%d: %v", status, err)
			}
			continue
		}
		if reasonOf(t, err) != want || strings.Contains(err.Error(), "never reads") {
			t.Errorf("%d: %v", status, err)
		}
	}
}

// wrapSpy is a Wrap that counts the requests that pass through it and keeps the transport it was
// given. One spy serves one client at a time.
type wrapSpy struct {
	inner http.RoundTripper
	seen  atomic.Int32
}

func (s *wrapSpy) wrap(next http.RoundTripper) http.RoundTripper {
	s.inner = next
	return s
}

func (s *wrapSpy) RoundTrip(r *http.Request) (*http.Response, error) {
	s.seen.Add(1)
	return s.inner.RoundTrip(r)
}

// A redirect is not followed: it is the failure status_302, and the target is never asked. A Wrap
// changes nothing of it.
func TestWebhookRefusesRedirects(t *testing.T) {
	target := &seen{}
	dst := receiver(t, http.StatusOK, target)
	src := httptest.NewServer(http.RedirectHandler(dst.URL, http.StatusFound))
	defer src.Close()
	spy := &wrapSpy{}
	for _, wrap := range []func(http.RoundTripper) http.RoundTripper{nil, spy.wrap} {
		s := NewWebhookSink(WebhookConfig{URL: src.URL, Signer: tagSigner{}, Clock: kernel.FixedClock{T: at}, Wrap: wrap})
		if err := s.Send(context.Background(), [][]byte{[]byte(`{}`)}); reasonOf(t, err) != "status_302" {
			t.Fatal(err)
		}
	}
	if len(target.reqs) != 0 {
		t.Fatal("the redirect was followed")
	}
	if tr, ok := spy.inner.(*http.Transport); !ok || tr.Proxy != nil || spy.seen.Load() != 1 {
		t.Fatalf("Wrap got a %T and saw %d requests", spy.inner, spy.seen.Load())
	}
}

// Nothing listening: transport. A receiver that does not answer within the timeout: timeout.
func TestWebhookTransportAndTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	if err := sink("http://"+addr, kernel.Secret{}).Send(context.Background(), [][]byte{[]byte(`{}`)}); reasonOf(t, err) != "transport" ||
		strings.Contains(err.Error(), addr) {
		t.Fatal(err)
	}
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(release)
	s := newWebhookSink(WebhookConfig{URL: slow.URL, Signer: tagSigner{}, Clock: kernel.SystemClock{}}, webhookSeams{timeout: 200 * time.Millisecond})
	start := time.Now()
	if err := s.Send(context.Background(), [][]byte{[]byte(`{}`)}); reasonOf(t, err) != "timeout" {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	// The caller's cancellation is not a sink failure: its error is returned as is.
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if err := sink(slow.URL, kernel.Secret{}).Send(ctx, [][]byte{[]byte(`{}`)}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// The production timeout is 10 s, and the client takes no proxy from the environment.
func TestWebhookClientSettings(t *testing.T) {
	s := sink("https://audit.example.com/hook", kernel.Secret{})
	if s.client.Timeout != 10*time.Second || WebhookTimeout != 10*time.Second {
		t.Fatal(s.client.Timeout)
	}
	tr, ok := s.client.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("a proxy from the environment")
	}
}

// https with the receiver's certificate (its roots handed in through the test seam, never by
// turning verification off), and a base transport's proxy is dropped.
func TestWebhookOverTLS(t *testing.T) {
	got := &seen{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got.add(r) }))
	defer srv.Close()
	base := srv.Client().Transport.(*http.Transport).Clone()
	base.Proxy = http.ProxyFromEnvironment
	s := newWebhookSink(WebhookConfig{URL: srv.URL, Signer: tagSigner{}, Clock: kernel.SystemClock{}}, webhookSeams{base: base})
	if s.client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("the base transport's proxy stayed")
	}
	if err := s.Send(context.Background(), [][]byte{[]byte(`{"a":1}`)}); err != nil {
		t.Fatal(err)
	}
	if _, body := got.last(); body != "{\"a\":1}\n" {
		t.Fatal(body)
	}
	// Without those roots the certificate is refused: transport.
	if err := sink(srv.URL, kernel.Secret{}).Send(context.Background(), [][]byte{[]byte(`{}`)}); reasonOf(t, err) != "transport" {
		t.Fatal(err)
	}
}

func TestWebhookName(t *testing.T) {
	if sink("https://audit.example.com", kernel.Secret{}).Name() != "webhook" {
		t.Fatal("name")
	}
}

func v4(a, b, c, d byte) netip.Addr { return netip.AddrFrom4([4]byte{a, b, c, d}) }

// Plain http goes only to an address that stays off the internet: loopback, private, link-local
// or CGNAT 100.64/10 (overlays such as Tailscale), IPv4-mapped ones unmapped.
func TestPlainTextAllowed(t *testing.T) {
	for _, c := range []struct {
		a    netip.Addr
		want bool
	}{
		{v4(127, 0, 0, 1), true},
		{netip.IPv6Loopback(), true},
		{v4(10, 1, 2, 3), true},
		{v4(172, 16, 0, 9), true},
		{v4(192, 168, 1, 20), true},
		{netip.MustParseAddr("fd00::5"), true},
		{netip.MustParseAddr("fe80::1"), true},
		{v4(169, 254, 1, 1), true},
		{v4(100, 64, 0, 1), true},
		{v4(100, 127, 255, 254), true},
		{netip.AddrFrom16(v4(10, 0, 0, 1).As16()), true},
		{v4(192, 0, 2, 10), false},
		{v4(100, 63, 255, 255), false},
		{v4(100, 128, 0, 1), false},
		{netip.MustParseAddr("2001:db8::1"), false},
		{netip.AddrFrom16(v4(192, 0, 2, 10).As16()), false},
		{netip.IPv4Unspecified(), false},
		{netip.Addr{}, false},
	} {
		if got := PlainTextAllowed(c.a); got != c.want {
			t.Errorf("%v: %v", c.a, got)
		}
	}
}

// fakeResolver answers A and AAAA queries from names (no other name exists), over the stream
// framing the Go resolver uses on a connection that is not a PacketConn.
func fakeResolver(names map[string]netip.Addr) *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		c, s := net.Pipe()
		go serveDNS(s, names)
		return c, nil
	}}
}

func serveDNS(c net.Conn, names map[string]netip.Addr) {
	defer func() { _ = c.Close() }()
	for {
		var l [2]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(l[:]))
		if _, err := io.ReadFull(c, q); err != nil {
			return
		}
		i := 12
		var labels []string
		for q[i] != 0 {
			n := int(q[i])
			labels = append(labels, string(q[i+1:i+1+n]))
			i += 1 + n
		}
		qtype := binary.BigEndian.Uint16(q[i+1:])
		qend := i + 5
		addr, known := names[strings.Join(labels, ".")]
		var answer []byte
		if known && ((qtype == 1 && addr.Is4()) || (qtype == 28 && addr.Is6())) {
			kind, rdlen := byte(1), byte(4)
			if addr.Is6() {
				kind, rdlen = 28, 16
			}
			answer = append([]byte{0xc0, 0x0c, 0, kind, 0, 1, 0, 0, 0, 60, 0, rdlen}, addr.AsSlice()...)
		}
		resp := append([]byte{}, q[:2]...)
		rcode := byte(0x80)
		if !known {
			rcode = 0x83
		}
		ancount := byte(0)
		if answer != nil {
			ancount = 1
		}
		resp = append(resp, 0x81, rcode, 0, 1, 0, ancount, 0, 0, 0, 0)
		resp = append(append(resp, q[12:qend]...), answer...)
		out := binary.BigEndian.AppendUint16(nil, uint16(len(resp))) //nolint:gosec // G115: one question and one record, far below 65535 bytes
		if _, err := c.Write(append(out, resp...)); err != nil {
			return
		}
	}
}

// For an http URL the address actually dialled, after resolution, is checked: a name resolving to
// a public address is refused before any connection (http_public_address), one resolving to
// loopback is delivered. https is not restricted.
func TestPlainHTTPIsCheckedOnTheDialledAddress(t *testing.T) {
	t.Run("plain", func(t *testing.T) { testPlainHTTPCheck(t, nil) })
	t.Run("wrapped", func(t *testing.T) { testPlainHTTPCheck(t, (&wrapSpy{}).wrap) })
}

func testPlainHTTPCheck(t *testing.T, wrap func(http.RoundTripper) http.RoundTripper) {
	t.Helper()
	got := &seen{}
	srv := receiver(t, http.StatusOK, got)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	res := fakeResolver(map[string]netip.Addr{"public.example.com": v4(192, 0, 2, 10), "local.example.com": v4(127, 0, 0, 1)})
	send := func(url string) error {
		s := newWebhookSink(WebhookConfig{URL: url, Signer: tagSigner{}, Clock: kernel.SystemClock{}, Wrap: wrap}, webhookSeams{resolver: res, timeout: 2 * time.Second})
		return s.Send(context.Background(), [][]byte{[]byte(`{}`)})
	}
	if err := send("http://local.example.com:" + port + "/hook"); err != nil || len(got.reqs) != 1 {
		t.Fatalf("%v %d", err, len(got.reqs))
	}
	start := time.Now()
	if err := send("http://public.example.com:" + port + "/hook"); reasonOf(t, err) != "http_public_address" || time.Since(start) > time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
	if err := send("http://192.0.2.10:" + port + "/hook"); reasonOf(t, err) != "http_public_address" {
		t.Fatal(err)
	}
	if len(got.reqs) != 1 {
		t.Fatal("a refused address was asked")
	}
	// https to the same public address is dialled (and fails for want of a receiver, not by the rule).
	s := newWebhookSink(WebhookConfig{URL: "https://public.example.com:" + port + "/hook", Signer: tagSigner{}, Clock: kernel.SystemClock{}, Wrap: wrap},
		webhookSeams{resolver: res, timeout: 300 * time.Millisecond})
	if err := s.Send(context.Background(), [][]byte{[]byte(`{}`)}); reasonOf(t, err) == "http_public_address" {
		t.Fatal(err)
	}
}
