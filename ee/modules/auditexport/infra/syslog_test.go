// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
)

var _ app.Sender = (*SyslogSink)(nil)

// syslogReceiver is a test syslog server: it accepts connections one after another and parses
// RFC 6587 octet-counted frames. onConn decides per accepted connection (0-based) how many frames
// it reads before closing it (-1: all, until the peer closes).
type syslogReceiver struct {
	ln     net.Listener
	mu     sync.Mutex
	frames []string
	conns  int
	limit  func(conn int) int
}

func newSyslogReceiver(t *testing.T, limit func(int) int) *syslogReceiver {
	t.Helper()
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &syslogReceiver{ln: ln, limit: limit}
	if r.limit == nil {
		r.limit = func(int) int { return -1 }
	}
	t.Cleanup(func() { _ = ln.Close() })
	go r.serve()
	return r
}

func (r *syslogReceiver) addr() string { return r.ln.Addr().String() }

func (r *syslogReceiver) serve() {
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		n := r.conns
		r.conns++
		r.mu.Unlock()
		go r.read(c, r.limit(n))
	}
}

// read parses frames "<len> <msg>"; limit frames (or all) and then closes. Closing with unread
// data makes the kernel reset the connection, so the sender's pending writes fail.
func (r *syslogReceiver) read(c net.Conn, limit int) {
	defer func() { _ = c.Close() }()
	br := bufio.NewReader(c)
	for read := 0; limit < 0 || read < limit; read++ {
		head, err := br.ReadString(' ')
		if err != nil {
			return
		}
		n, err := strconv.Atoi(strings.TrimSuffix(head, " "))
		if err != nil || n <= 0 {
			r.add("BAD FRAME " + head)
			return
		}
		msg := make([]byte, n)
		if _, err := io.ReadFull(br, msg); err != nil {
			return
		}
		r.add(string(msg))
	}
}

func (r *syslogReceiver) add(f string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frames = append(r.frames, f)
}

func (r *syslogReceiver) state() (frames []string, conns int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.frames...), r.conns
}

// waitFrames waits until the receiver holds at least n frames.
func (r *syslogReceiver) waitFrames(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f, _ := r.state()
		if len(f) >= n {
			return f
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d frames, want %d", len(f), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func syslogSink(addr string) *SyslogSink {
	return NewSyslogSink(SyslogConfig{Address: addr, Hostname: "gw-1"})
}

const (
	recA = `{"v":1,"seq":1,"id":7,"at":"2026-12-08T01:02:03.456789Z","action":"auth.login","actorId":null,"target":null,"ip":null,"requestId":null,"via":"session","meta":{"n": 1.0},"hash":null}`
	recB = `{"v":1,"seq":2,"id":9,"pruned":true}`
)

// Each record is one RFC 5424 message, octet-counted: PRI 37 (auth.notice), version 1, the
// record's own timestamp, the host, APP-NAME mcp-registry, no PROCID, MSGID the action, no
// structured data, MSG the export record byte for byte. A pruned record has no timestamp or
// action: both NILVALUE.
func TestSyslogFramesEveryRecordInOrder(t *testing.T) {
	rcv := newSyslogReceiver(t, nil)
	s := syslogSink(rcv.addr())
	defer func() { _ = s.Close(context.Background()) }()
	if err := s.Send(context.Background(), [][]byte{[]byte(recA), []byte(recB)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), [][]byte{[]byte(recA)}); err != nil {
		t.Fatal(err)
	}
	frames := rcv.waitFrames(t, 3)
	want := []string{
		"<37>1 2026-12-08T01:02:03.456789Z gw-1 mcp-registry - auth.login - " + recA,
		"<37>1 - gw-1 mcp-registry - - - " + recB,
		"<37>1 2026-12-08T01:02:03.456789Z gw-1 mcp-registry - auth.login - " + recA,
	}
	if len(frames) != 3 {
		t.Fatalf("%q", frames)
	}
	for i := range want {
		if frames[i] != want[i] {
			t.Errorf("frame %d:\n got %q\nwant %q", i, frames[i], want[i])
		}
	}
	// One connection kept for both batches.
	if _, conns := rcv.state(); conns != 1 {
		t.Fatalf("%d connections", conns)
	}
	if s.Name() != "syslog" {
		t.Fatal(s.Name())
	}
}

// MSGID: the action with every character outside printable ASCII 33..126 replaced by "_", cut to
// 32 characters; empty is "-". The host likewise (up to 255), empty "-".
func TestSyslogMsgIDAndHostShaping(t *testing.T) {
	for in, want := range map[string]string{
		"auth.login":                       "auth.login",
		"":                                 "-",
		"a b":                              "a_b",
		"é.x":                              "_.x",
		"tab\there":                        "tab_here",
		"x\x7fy":                           "x_y",
		strings.Repeat("abcdefgh", 5):      strings.Repeat("abcdefgh", 4),
		strings.Repeat("é", 40):            strings.Repeat("_", 32),
		"audit.sink_failing":               "audit.sink_failing",
		"scim.user_create~[]{}!#$%&'()*+,": "scim.user_create~[]{}!#$%&'()*+,",
	} {
		if got := syslogToken(in, 32); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := syslogToken(strings.Repeat("h", 300), 255); len(got) != 255 {
		t.Fatal(len(got))
	}
	// A record that is not the export encoding (never produced) still goes, with NILVALUEs.
	if got := string(syslogMessage([]byte(`not json`), "-")); got != "<37>1 - - mcp-registry - - - not json" {
		t.Fatal(got)
	}
	if got := string(syslogMessage([]byte(`{"at":"yesterday","action":"x"}`), "h")); got != `<37>1 - h mcp-registry - x - {"at":"yesterday","action":"x"}` {
		t.Fatal(got)
	}
}

// The receiver resets the connection in the middle of a batch: the write fails, the batch is a
// SendError, the connection is dropped, and the next send (the engine's retry) opens a new one
// and delivers the whole batch again: at least once.
func TestSyslogResendsABatchAfterTheReceiverDropsIt(t *testing.T) {
	rcv := newSyslogReceiver(t, func(conn int) int {
		if conn == 0 {
			return 1
		}
		return -1
	})
	s := syslogSink(rcv.addr())
	defer func() { _ = s.Close(context.Background()) }()
	// Large enough that the kernel buffers cannot take it all before the reset arrives.
	pad := strings.Repeat("x", 160<<10)
	var batch [][]byte
	for i := range 100 {
		batch = append(batch, []byte(`{"v":1,"seq":`+strconv.Itoa(i+1)+`,"id":1,"at":"2026-12-08T01:02:03.000000Z","action":"a","p":"`+pad+`"}`))
	}
	err := s.Send(context.Background(), batch)
	if reasonOf(t, err) != "transport" {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	frames := rcv.waitFrames(t, 101)
	if len(frames) != 101 {
		t.Fatalf("%d frames", len(frames))
	}
	// The first frame twice (before and after the reset), then every record once, in order.
	for i, f := range frames[1:] {
		if !strings.Contains(f, `"seq":`+strconv.Itoa(i+1)+`,`) {
			t.Fatalf("frame %d out of order", i+1)
		}
	}
	if !strings.Contains(frames[0], `"seq":1,`) {
		t.Fatal("first frame")
	}
	if _, conns := rcv.state(); conns != 2 {
		t.Fatalf("%d connections", conns)
	}
}

// A receiver that closed the kept connection between batches is noticed before writing: the next
// batch goes on a new connection after the unconfirmed one, which comes twice; nothing is lost, and
// one warn names the records written again.
func TestSyslogReconnectsWhenTheReceiverClosedBetweenBatches(t *testing.T) {
	rcv := newSyslogReceiver(t, func(conn int) int {
		if conn == 0 {
			return 1
		}
		return -1
	})
	var logs bytes.Buffer
	s := NewSyslogSink(SyslogConfig{Address: rcv.addr(), Hostname: "gw-1", Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	defer func() { _ = s.Close(context.Background()) }()
	if err := s.Send(context.Background(), [][]byte{[]byte(recA)}); err != nil {
		t.Fatal(err)
	}
	rcv.waitFrames(t, 1)
	time.Sleep(50 * time.Millisecond) // the receiver's close reaches the sink
	if err := s.Send(context.Background(), [][]byte{[]byte(recB)}); err != nil {
		t.Fatal(err)
	}
	frames := rcv.waitFrames(t, 3)
	if len(frames) != 3 || !strings.HasSuffix(frames[0], recA) || !strings.HasSuffix(frames[1], recA) || !strings.HasSuffix(frames[2], recB) {
		t.Fatalf("%q", frames)
	}
	if !strings.Contains(logs.String(), "syslog receiver closed the connection; unconfirmed records sent again") ||
		!strings.Contains(logs.String(), "records=1") {
		t.Fatalf("%s", logs.String())
	}
}

// The load test's loss: the receiver reads part of a batch and drops the connection; the write had
// already succeeded. The next batch writes the whole earlier one again first: every seq arrives.
func TestSyslogAReceiverThatDropsMidBatchLosesNothing(t *testing.T) {
	rcv := newSyslogReceiver(t, func(conn int) int {
		if conn == 0 {
			return 2
		}
		return -1
	})
	s := syslogSink(rcv.addr())
	defer func() { _ = s.Close(context.Background()) }()
	rec := func(seq int) []byte {
		return []byte(`{"v":1,"seq":` + strconv.Itoa(seq) + `,"id":1,"at":"2026-12-08T01:02:03.000000Z","action":"a"}`)
	}
	if err := s.Send(context.Background(), [][]byte{rec(1), rec(2), rec(3)}); err != nil {
		t.Fatal(err)
	}
	rcv.waitFrames(t, 2)
	time.Sleep(50 * time.Millisecond)
	if err := s.Send(context.Background(), [][]byte{rec(4), rec(5)}); err != nil {
		t.Fatal(err)
	}
	frames := rcv.waitFrames(t, 7)
	var seqs []string
	for _, f := range frames {
		i := strings.Index(f, `"seq":`)
		seqs = append(seqs, f[i+6:i+7])
	}
	if strings.Join(seqs, "") != "1212345" {
		t.Fatalf("%v", seqs)
	}
}

// A receiver that drops every connection after one frame: each reconnect writes the kept frames
// again, and what is kept never passes SyslogUnconfirmedMax plus a batch.
func TestSyslogReconnectsKeepTheBound(t *testing.T) {
	rcv := newSyslogReceiver(t, func(int) int { return 1 })
	s := syslogSink(rcv.addr())
	defer func() { _ = s.Close(context.Background()) }()
	rec := []byte(`{"v":1,"seq":1,"id":1,"at":"2026-12-08T01:02:03.000000Z","action":"a","p":"` + strings.Repeat("y", 1<<20) + `"}`)
	for range 20 {
		_ = s.Send(context.Background(), [][]byte{rec})
		time.Sleep(20 * time.Millisecond)
		s.mu.Lock()
		over := s.pending > SyslogUnconfirmedMax+len(rec)+64
		s.mu.Unlock()
		if over {
			t.Fatalf("kept %d bytes", s.pending)
		}
	}
}

// Frames the connection outlived by confirmAfter are confirmed: a later drop sends again only what
// came after them.
func TestSyslogConfirmedFramesAreNotSentAgain(t *testing.T) {
	rcv := newSyslogReceiver(t, func(conn int) int {
		if conn == 0 {
			return 2
		}
		return -1
	})
	s := newSyslogSink(SyslogConfig{Address: rcv.addr()}, syslogSeams{confirmAfter: 20 * time.Millisecond})
	defer func() { _ = s.Close(context.Background()) }()
	for _, r := range []string{recA, recB} {
		if err := s.Send(context.Background(), [][]byte{[]byte(r)}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	recC := strings.Replace(recB, `"seq":2`, `"seq":3`, 1)
	if err := s.Send(context.Background(), [][]byte{[]byte(recC)}); err != nil {
		t.Fatal(err)
	}
	frames := rcv.waitFrames(t, 4)
	if len(frames) != 4 || !strings.HasSuffix(frames[0], recA) || !strings.HasSuffix(frames[1], recB) ||
		!strings.HasSuffix(frames[2], recB) || !strings.HasSuffix(frames[3], recC) {
		t.Fatalf("%q", frames)
	}
}

// What is kept is bounded: past SyslogUnconfirmedMax the oldest frames go (the newest batch stays),
// also across reconnects, which write the kept frames again as they are.
func TestSyslogUnconfirmedIsBounded(t *testing.T) {
	s := newSyslogSink(SyslogConfig{Address: "localhost:1"}, syslogSeams{})
	big := make([]byte, SyslogUnconfirmedMax/2+1)
	for range 3 {
		s.keep(written{at: time.Now(), frames: big, records: 1})
	}
	if len(s.unconfirmed) != 1 || s.pending != len(big) || s.unconfirmedRecords() != 1 {
		t.Fatalf("%d %d", len(s.unconfirmed), s.pending)
	}
	s.confirm(time.Now().Add(SyslogConfirmAfter))
	if len(s.unconfirmed) != 0 || s.pending != 0 {
		t.Fatalf("%d %d", len(s.unconfirmed), s.pending)
	}
}

// Nothing listening: transport, and the address is not in the error. A receiver that never
// reads: the write deadline ends the batch as timeout. The caller's cancellation is returned as is.
func TestSyslogTransportTimeoutAndCancellation(t *testing.T) {
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	if err := syslogSink(addr).Send(context.Background(), [][]byte{[]byte(recA)}); reasonOf(t, err) != "transport" || strings.Contains(err.Error(), addr) {
		t.Fatal(err)
	}

	stuck, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stuck.Close() }()
	var held []net.Conn
	var mu sync.Mutex
	go func() {
		for {
			c, err := stuck.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c) // never read
			mu.Unlock()
		}
	}()
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			_ = c.Close()
		}
	}()
	big := [][]byte{bytes.Repeat([]byte("y"), 32<<20)}
	s := newSyslogSink(SyslogConfig{Address: stuck.Addr().String()}, syslogSeams{timeout: 300 * time.Millisecond})
	start := time.Now()
	if err := s.Send(context.Background(), big); reasonOf(t, err) != "timeout" {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	s = newSyslogSink(SyslogConfig{Address: stuck.Addr().String()}, syslogSeams{timeout: time.Minute})
	if err := s.Send(ctx, big); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// The production bounds are 10 s.
func TestSyslogSettings(t *testing.T) {
	s := syslogSink("collector.example.com:6514")
	if SyslogTimeout != 10*time.Second || s.timeout != SyslogTimeout || s.dialer.Timeout != SyslogTimeout {
		t.Fatal(s.timeout)
	}
	if err := s.Send(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

// fakeTLS stands for the TLS client (the module holds no crypto): it records the server name and
// either fails or hands the connection back with a marker written first.
type fakeTLS struct {
	mu   sync.Mutex
	name string
	fail bool
	slow bool
}

func (f *fakeTLS) Handshake(ctx context.Context, c net.Conn, serverName string) (net.Conn, error) {
	f.mu.Lock()
	f.name = serverName
	f.mu.Unlock()
	if f.slow {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.fail {
		return nil, errors.New("x509: certificate signed by unknown authority")
	}
	return c, nil
}

// tls://: the handshake runs on every new connection with the URL's host as the server name; a
// failed handshake is tls, a handshake past the bound timeout. Any address may be dialled.
func TestSyslogTLSHandshake(t *testing.T) {
	rcv := newSyslogReceiver(t, nil)
	_, port, _ := net.SplitHostPort(rcv.addr())
	res := fakeResolver(map[string]netip.Addr{"collector.example.com": v4(127, 0, 0, 1)})
	hs := &fakeTLS{}
	s := newSyslogSink(SyslogConfig{Address: "collector.example.com:" + port, TLS: hs}, syslogSeams{resolver: res})
	if err := s.Send(context.Background(), [][]byte{[]byte(recA)}); err != nil {
		t.Fatal(err)
	}
	rcv.waitFrames(t, 1)
	if hs.name != "collector.example.com" {
		t.Fatal(hs.name)
	}
	hs = &fakeTLS{fail: true}
	s = newSyslogSink(SyslogConfig{Address: rcv.addr(), TLS: hs}, syslogSeams{})
	if err := s.Send(context.Background(), [][]byte{[]byte(recA)}); reasonOf(t, err) != "tls" || strings.Contains(err.Error(), "x509") {
		t.Fatal(err)
	}
	hs = &fakeTLS{slow: true}
	s = newSyslogSink(SyslogConfig{Address: rcv.addr(), TLS: hs}, syslogSeams{timeout: 200 * time.Millisecond})
	if err := s.Send(context.Background(), [][]byte{[]byte(recA)}); reasonOf(t, err) != "timeout" {
		t.Fatal(err)
	}
	// A public address is dialled over TLS (and fails for want of a receiver, not by the rule).
	pub := fakeResolver(map[string]netip.Addr{"public.example.com": v4(192, 0, 2, 10)})
	s = newSyslogSink(SyslogConfig{Address: "public.example.com:" + port, TLS: &fakeTLS{}}, syslogSeams{resolver: pub, timeout: 300 * time.Millisecond})
	if err := s.Send(context.Background(), [][]byte{[]byte(recA)}); reasonOf(t, err) == "tcp_public_address" {
		t.Fatal(err)
	}
}

// tcp:// is plain text: the address dialled, after resolution, must pass kernel.PlainTextAllowed (the
// webhook's rule), else tcp_public_address before any connection.
func TestSyslogPlainTCPIsCheckedOnTheDialledAddress(t *testing.T) {
	rcv := newSyslogReceiver(t, nil)
	_, port, _ := net.SplitHostPort(rcv.addr())
	res := fakeResolver(map[string]netip.Addr{"public.example.com": v4(192, 0, 2, 10), "local.example.com": v4(127, 0, 0, 1)})
	send := func(addr string) error {
		s := newSyslogSink(SyslogConfig{Address: addr}, syslogSeams{resolver: res, timeout: 2 * time.Second})
		defer func() { _ = s.Close(context.Background()) }()
		return s.Send(context.Background(), [][]byte{[]byte(recA)})
	}
	if err := send("local.example.com:" + port); err != nil {
		t.Fatal(err)
	}
	rcv.waitFrames(t, 1)
	start := time.Now()
	if err := send("public.example.com:" + port); reasonOf(t, err) != "tcp_public_address" || time.Since(start) > time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
	if err := send(net.JoinHostPort(v4(192, 0, 2, 10).String(), port)); reasonOf(t, err) != "tcp_public_address" {
		t.Fatal(err)
	}
	if _, conns := rcv.state(); conns != 1 {
		t.Fatalf("%d connections", conns)
	}
}

// dialSyslogLocal dials a loopback listener with the syslog sink's dialer (tcp:// or tls://).
func dialSyslogLocal(t *testing.T, plain bool) *net.TCPConn {
	t.Helper()
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	cfg := SyslogConfig{Address: ln.Addr().String()}
	if !plain {
		cfg.TLS = &fakeTLS{}
	}
	c, err := NewSyslogSink(cfg).dialer.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c.(*net.TCPConn)
}

// A silent network failure (no FIN, no RST) must end the connection within a bound: keep-alive
// 30 s and TCP_USER_TIMEOUT 30 s on every socket (the core upstream dialer's values), and the
// plain-text check still runs first on tcp://.
func TestSyslogDialerBoundsASilentFailure(t *testing.T) {
	if SyslogUserTimeout != 30*time.Second {
		t.Fatal(SyslogUserTimeout)
	}
	for _, tls := range []SyslogTLS{nil, &fakeTLS{}} {
		d := NewSyslogSink(SyslogConfig{Address: "collector.example.com:6514", TLS: tls}).dialer
		if d.KeepAlive != 30*time.Second || d.Control == nil {
			t.Fatalf("tls %v: keep-alive %v, control %v", tls != nil, d.KeepAlive, d.Control != nil)
		}
	}
	plain := NewSyslogSink(SyslogConfig{Address: "collector.example.com:514"}).dialer
	if err := plain.Control("tcp4", net.JoinHostPort(v4(192, 0, 2, 10).String(), "514"), nil); !errors.Is(err, errSyslogPublic) {
		t.Fatal(err)
	}
	if err := plain.Control("tcp4", net.JoinHostPort(v4(127, 0, 0, 1).String(), "514"), nil); err != nil {
		t.Fatal(err)
	}
}
