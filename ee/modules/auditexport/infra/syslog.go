// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
)

// SyslogTimeout bounds the connect (and the TLS handshake) and the writing of one batch.
// SyslogUserTimeout (TCP_USER_TIMEOUT, Linux) and syslogKeepAlive bound a silent network failure
// (no FIN, no RST): data a receiver no longer acknowledges for 30 s ends the connection, so the
// next write fails instead of every batch being taken by the local buffer for the ~15 minutes
// Linux would otherwise retransmit (keep-alive probes an idle connection only).
const (
	SyslogTimeout     = 10 * time.Second
	SyslogUserTimeout = 30 * time.Second
	syslogKeepAlive   = 30 * time.Second
)

// SyslogConfirmAfter is how long written frames stay unconfirmed: until a later batch finds the
// connection still open at least this long after they were written, they are kept and written
// again first on the next connection the sink opens. SyslogUnconfirmedMax bounds what is kept
// (the oldest go first past it).
const (
	SyslogConfirmAfter   = 5 * time.Second
	SyslogUnconfirmedMax = 8 << 20
)

// Syslog failure labels (stored and logged as the reason).
const (
	syslogTimeout       = "timeout"
	syslogTransport     = "transport"
	syslogTLSFailed     = "tls"
	syslogPublicAddress = "tcp_public_address"
)

// The fixed parts of every message: PRI 37 (facility auth 4, severity notice 5) and version 1;
// APP-NAME, an empty PROCID; no STRUCTURED-DATA.
const (
	syslogHead     = "<37>1 "
	syslogApp      = " mcp-registry - "
	syslogNil      = "-"
	syslogMsgIDCut = 32
	syslogHostCut  = 255
)

// SyslogTLS opens TLS on a connection (implemented outside the module, which holds no crypto):
// the handshake against serverName, bounded by ctx, verifying the certificate.
type SyslogTLS interface {
	Handshake(ctx context.Context, conn net.Conn, serverName string) (net.Conn, error)
}

// SyslogConfig is the syslog sink's configuration: the receiver's host:port (AUDIT_SYSLOG_URL,
// checked by the composition), the TLS client for tls:// (nil = plain tcp://), the HOSTNAME of
// the messages ("" = NILVALUE) and the logger of a resend (nil = none).
type SyslogConfig struct {
	Address  string
	TLS      SyslogTLS
	Hostname string
	Logger   *slog.Logger
}

// SyslogSink sends each record as one RFC 5424 message, RFC 6587 octet counting ("<len> <msg>"),
// over one connection it keeps: TCP, or TLS (RFC 5425). The MSG is the export record byte for
// byte (a receiver can recompute its hash), TIMESTAMP the record's at, MSGID its action (cut to
// 32 printable ASCII characters). A batch counts as delivered once written without error, but TCP
// gives no application acknowledgement, so the sink keeps what it wrote as unconfirmed until a
// later batch finds the connection still open SyslogConfirmAfter (5 s) after it, and writes the
// unconfirmed frames again first on every new connection: a receiver that drops the connection
// mid-batch (a restart, a crash) gets the rest again instead of losing it (load test of
// 2026-12-12: up to 99 records lost per drop, no error anywhere), so records may come twice and the
// receiver deduplicates by seq, as after any failure. A drop the sink notices before a batch logs
// one warn naming the records written again. Still lost can be: records a receiver had not read
// SyslogConfirmAfter after they were written when it drops the connection, the unconfirmed ones
// when the process ends, and what a silent network failure takes before SyslogUserTimeout (30 s);
// the webhook, delivered on the receiver's answer, has no such window. Any failure closes the
// connection and the next send opens a new one. Labels: timeout (connect, handshake or the batch's write past SyslogTimeout),
// tls (the TLS handshake failed, e.g. the certificate refused), tcp_public_address
// (tcp:// to an address PlainTextAllowed rejects, as dialled after resolution), transport.
type SyslogSink struct {
	cfg          SyslogConfig
	timeout      time.Duration
	confirmAfter time.Duration
	dialer       *net.Dialer

	mu          sync.Mutex
	conn        net.Conn
	unconfirmed []written
	pending     int // bytes in unconfirmed
}

// written is frames written on the kept connection at at, records of them, not yet confirmed.
type written struct {
	at      time.Time
	frames  []byte
	records int
}

// NewSyslogSink is the syslog sink of cfg.
func NewSyslogSink(cfg SyslogConfig) *SyslogSink { return newSyslogSink(cfg, syslogSeams{}) }

// syslogSeams are the tests' seams: a resolver (nil = the system's), the timeout
// (0 = SyslogTimeout) and the confirmation delay (0 = SyslogConfirmAfter).
type syslogSeams struct {
	resolver     *net.Resolver
	timeout      time.Duration
	confirmAfter time.Duration
}

// errSyslogPublic refuses a dial of a tcp:// syslog to a public address.
var errSyslogPublic = errors.New("audit syslog: plain tcp to a public address")

func newSyslogSink(cfg SyslogConfig, seams syslogSeams) *SyslogSink {
	timeout := seams.timeout
	if timeout == 0 {
		timeout = SyslogTimeout
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: syslogKeepAlive, Resolver: seams.resolver}
	var check func(string, string, syscall.RawConn) error
	if cfg.TLS == nil {
		// Plain tcp: records travel in clear, so only to addresses that stay off the internet.
		check = plainTextControl(errSyslogPublic)
	}
	dialer.Control = withUserTimeout(check)
	confirmAfter := seams.confirmAfter
	if confirmAfter == 0 {
		confirmAfter = SyslogConfirmAfter
	}
	return &SyslogSink{cfg: cfg, timeout: timeout, confirmAfter: confirmAfter, dialer: dialer}
}

// withUserTimeout runs check (nil: none), then sets the socket's TCP_USER_TIMEOUT to
// SyslogUserTimeout (the core upstream dialer's pattern). A refusal of check is the dial's error; a
// failure to set the option is not (the connection works without it, as on other platforms).
func withUserTimeout(check func(string, string, syscall.RawConn) error) func(string, string, syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		if check != nil {
			if err := check(network, address, c); err != nil {
				return err
			}
		}
		if c != nil && strings.HasPrefix(network, "tcp") {
			_ = setUserTimeout(c, SyslogUserTimeout)
		}
		return nil
	}
}

// Name is the sink's name.
func (*SyslogSink) Name() string { return "syslog" }

// Send writes the batch's frames on the kept connection (opened first when there is none, the
// unconfirmed frames written first on it); a failure is an app.SendError with its label, or the
// caller's own cancellation.
func (s *SyslogSink) Send(ctx context.Context, batch [][]byte) error {
	if len(batch) == 0 {
		return nil
	}
	host := syslogToken(s.cfg.Hostname, syslogHostCut)
	var frames []byte
	for _, r := range batch {
		msg := syslogMessage(r, host)
		frames = append(strconv.AppendInt(frames, int64(len(msg)), 10), ' ')
		frames = append(frames, msg...)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		if connAlive(s.conn) {
			s.confirm(time.Now())
		} else {
			s.drop()
			if n := s.unconfirmedRecords(); n > 0 && s.cfg.Logger != nil {
				s.cfg.Logger.Warn("audit export: syslog receiver closed the connection; unconfirmed records sent again", "records", n)
			}
		}
	}
	payload := frames
	fresh := s.conn == nil
	if fresh {
		c, err := s.open(ctx)
		if err != nil {
			return err
		}
		s.conn = c
		payload = append(s.unconfirmedFrames(), frames...)
	}
	conn := s.conn
	_ = conn.SetWriteDeadline(time.Now().Add(s.timeout))
	stop := context.AfterFunc(ctx, func() { _ = conn.SetWriteDeadline(time.Unix(1, 0)) })
	_, err := conn.Write(payload)
	stop()
	if err == nil {
		now := time.Now()
		if fresh { // everything on this connection was written now
			s.keep(written{at: now, frames: payload, records: s.unconfirmedRecords() + len(batch)}, true)
		} else {
			s.keep(written{at: now, frames: frames, records: len(batch)}, false)
		}
		return nil
	}
	s.drop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return app.SendError{Reason: failureLabel(err, syslogTransport)}
}

// open dials the receiver and, for tls://, runs the handshake, both within the timeout.
func (s *SyslogSink) open(ctx context.Context) (net.Conn, error) {
	octx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	c, err := s.dialer.DialContext(octx, "tcp", s.cfg.Address)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errSyslogPublic) {
			return nil, app.SendError{Reason: syslogPublicAddress}
		}
		return nil, app.SendError{Reason: failureLabel(err, syslogTransport)}
	}
	if s.cfg.TLS == nil {
		return c, nil
	}
	host, _, _ := net.SplitHostPort(s.cfg.Address)
	tc, err := s.cfg.TLS.Handshake(octx, c, host)
	if err != nil {
		_ = c.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if octx.Err() != nil {
			return nil, app.SendError{Reason: syslogTimeout}
		}
		return nil, app.SendError{Reason: failureLabel(err, syslogTLSFailed)}
	}
	return tc, nil
}

// confirm forgets the frames written at least confirmAfter before now: the connection was found
// open after that.
func (s *SyslogSink) confirm(now time.Time) {
	i := 0
	for i < len(s.unconfirmed) && now.Sub(s.unconfirmed[i].at) >= s.confirmAfter {
		s.pending -= len(s.unconfirmed[i].frames)
		i++
	}
	s.unconfirmed = s.unconfirmed[i:]
}

// keep records w as unconfirmed (replacing everything when all was written again), dropping the
// oldest past SyslogUnconfirmedMax.
func (s *SyslogSink) keep(w written, replace bool) {
	if replace {
		s.unconfirmed, s.pending = nil, 0
	}
	s.unconfirmed = append(s.unconfirmed, w)
	s.pending += len(w.frames)
	for len(s.unconfirmed) > 1 && s.pending > SyslogUnconfirmedMax {
		s.pending -= len(s.unconfirmed[0].frames)
		s.unconfirmed = s.unconfirmed[1:]
	}
}

func (s *SyslogSink) unconfirmedFrames() []byte {
	b := make([]byte, 0, s.pending)
	for _, w := range s.unconfirmed {
		b = append(b, w.frames...)
	}
	return b
}

func (s *SyslogSink) unconfirmedRecords() int {
	n := 0
	for _, w := range s.unconfirmed {
		n += w.records
	}
	return n
}

// drop closes the kept connection; the next send opens a new one.
func (s *SyslogSink) drop() {
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

// Close closes the kept connection (at shutdown).
func (s *SyslogSink) Close(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop()
	return nil
}

// failureLabel is timeout for a timeout, else other.
func failureLabel(err error, other string) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return syslogTimeout
	}
	return other
}

// aliveProbe is how long connAlive waits for an answer that a live receiver never sends.
const aliveProbe = time.Millisecond

// connAlive reports whether the receiver kept c open: a syslog receiver sends nothing, so a read
// that ends other than by the probe's deadline (end of stream, a reset) means it closed it.
func connAlive(c net.Conn) bool {
	_ = c.SetReadDeadline(time.Now().Add(aliveProbe))
	var b [1]byte
	_, err := c.Read(b[:])
	_ = c.SetReadDeadline(time.Time{})
	var ne net.Error
	return err == nil || (errors.As(err, &ne) && ne.Timeout())
}

// syslogMessage is the RFC 5424 message of one export record: TIMESTAMP the record's at (UTC,
// microseconds; NILVALUE when it has none, a pruned record), MSGID its action, MSG the record.
func syslogMessage(record []byte, host string) []byte {
	var head struct {
		At     string `json:"at"`
		Action string `json:"action"`
	}
	_ = json.Unmarshal(record, &head) // the export encoding always parses; anything else gets NILVALUEs
	ts := syslogNil
	if t, err := time.Parse(time.RFC3339Nano, head.At); err == nil && head.At != "" {
		ts = t.UTC().Format("2006-01-02T15:04:05.000000Z")
	}
	b := make([]byte, 0, len(syslogHead)+len(ts)+len(host)+len(syslogApp)+syslogMsgIDCut+3+len(record))
	b = append(append(append(b, syslogHead...), ts...), ' ')
	b = append(append(b, host...), syslogApp...)
	b = append(append(b, syslogToken(head.Action, syslogMsgIDCut)...), " - "...)
	return append(b, record...)
}

// syslogToken is s as an RFC 5424 header field: every character outside printable ASCII 33..126
// replaced by "_", cut to limit characters; NILVALUE when empty.
func syslogToken(s string, limit int) string {
	if s == "" {
		return syslogNil
	}
	var b strings.Builder
	for _, r := range s {
		if b.Len() == limit {
			break
		}
		if r < 33 || r > 126 {
			r = '_'
		}
		b.WriteRune(r)
	}
	return b.String()
}
