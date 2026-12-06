package upstream

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/netguard"
)

// recordingConn is a syscall.RawConn that notes whether anything tried to reach its socket.
type recordingConn struct{ controls int }

func (r *recordingConn) Control(func(uintptr)) error    { r.controls++; return nil }
func (r *recordingConn) Read(func(uintptr) bool) error  { return nil }
func (r *recordingConn) Write(func(uintptr) bool) error { return nil }
func (r *recordingConn) controlled() bool               { return r.controls > 0 }

var _ syscall.RawConn = (*recordingConn)(nil)

// Both dialers, guarded or not, open connections within dialTimeout (10 s, not the 30 s of
// http.DefaultTransport) and keep http.DefaultTransport's keep-alive, and both set the socket option.
func TestTheDialerBoundsTheConnect(t *testing.T) {
	if dialTimeout != 10*time.Second || dialKeepAlive != 30*time.Second || userTimeout != 30*time.Second {
		t.Fatalf("dial %v, keep-alive %v, user timeout %v", dialTimeout, dialKeepAlive, userTimeout)
	}
	for _, deny := range []bool{false, true} {
		d := newDialer(deny)
		if d.Timeout != dialTimeout || d.KeepAlive != dialKeepAlive || d.Control == nil {
			t.Fatalf("deny %v: %+v", deny, d)
		}
		if tr := newTransport(deny); tr.DialContext == nil || tr.TLSHandshakeTimeout != 10*time.Second {
			t.Fatalf("deny %v: dial %v, TLS handshake %v", deny, tr.DialContext != nil, tr.TLSHandshakeTimeout)
		}
	}
}

// The connect bound is the dialer's: a dial to an address that does not answer (TEST-NET-1, which
// most hosts cannot reach: a dropped SYN or an immediate refusal) ends within it.
func TestTheDialerGivesUpWithinItsTimeout(t *testing.T) {
	d := newDialer(false)
	d.Timeout = 200 * time.Millisecond // the same dialer, a bound a test can wait for
	start := time.Now()
	c, err := d.DialContext(context.Background(), "tcp", "192.0.2.1:9")
	if err == nil {
		_ = c.Close()
		t.Skip("this host reaches TEST-NET-1")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the dial took %v: %v", took, err)
	}
}

// With deny-private the address check runs first: a denied address is refused with netguard's
// error before the socket option is touched, and a real dial to 127.0.0.1 is refused.
func TestDenyPrivateStillRefusesFirst(t *testing.T) {
	d := newDialer(true)
	rc := &recordingConn{}
	if err := d.Control("tcp4", "127.0.0.1:443", rc); !errors.Is(err, netguard.ErrDenied) {
		t.Fatalf("control: %v", err)
	}
	if rc.controlled() {
		t.Fatal("the socket was touched before the address was refused")
	}
	c, err := d.Dial("tcp", "127.0.0.1:9")
	if err == nil {
		_ = c.Close()
	}
	if !errors.Is(err, netguard.ErrDenied) {
		t.Fatalf("dial: %v", err)
	}
	// an allowed address passes the check and reaches the socket option
	if err := d.Control("tcp4", "1.1.1.1:443", rc); err != nil {
		t.Fatal(err)
	}
	if rc.controlled() != setsSocketOption {
		t.Fatalf("socket option reached: %v, want %v", rc.controlled(), setsSocketOption)
	}
}

// Without deny-private nothing is refused, the option is applied to TCP sockets only, and a dialer
// handed no RawConn (as a test of the check alone does) is not an error.
func TestUserTimeoutWithoutDenyPrivate(t *testing.T) {
	d := newDialer(false)
	rc := &recordingConn{}
	if err := d.Control("tcp4", "127.0.0.1:443", rc); err != nil {
		t.Fatal(err)
	}
	if rc.controlled() != setsSocketOption {
		t.Fatalf("socket option reached: %v, want %v", rc.controlled(), setsSocketOption)
	}
	udp := &recordingConn{}
	if err := d.Control("udp4", "127.0.0.1:53", udp); err != nil || udp.controlled() {
		t.Fatalf("udp: %v, touched %v", err, udp.controlled())
	}
	if err := d.Control("tcp4", "127.0.0.1:443", nil); err != nil {
		t.Fatal(err)
	}
}

// dialLocal dials a local listener with the unguarded upstream dialer and returns the connection
// (sockopt_*_test.go read the option back from it).
func dialLocal(t *testing.T) *net.TCPConn {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err == nil {
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	c, err := newDialer(false).Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	tc, ok := c.(*net.TCPConn)
	if !ok {
		t.Fatalf("%T", c)
	}
	return tc
}
