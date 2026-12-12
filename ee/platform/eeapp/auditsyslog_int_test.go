// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// tcpSyslog is a plain-TCP syslog receiver on the loopback that keeps the seq of every
// octet-counted message (the MSG is the export record) in the order received; closeAfter > 0 makes
// it close its first connection after that many messages.
type tcpSyslog struct {
	mu         sync.Mutex
	seqs       []int64
	conns      int
	closeAfter int
}

func (r *tcpSyslog) serve(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conns++
		limit := 0
		if r.conns == 1 {
			limit = r.closeAfter
		}
		r.mu.Unlock()
		go r.read(c, limit)
	}
}

func (r *tcpSyslog) read(c net.Conn, limit int) {
	defer func() { _ = c.Close() }()
	br := bufio.NewReader(c)
	for n := 0; limit == 0 || n < limit; n++ {
		head, err := br.ReadString(' ')
		if err != nil {
			return
		}
		size, err := strconv.Atoi(strings.TrimSuffix(head, " "))
		if err != nil {
			return
		}
		msg := make([]byte, size)
		if _, err := io.ReadFull(br, msg); err != nil {
			return
		}
		i := strings.Index(string(msg), " - {")
		var rec struct {
			Seq int64 `json:"seq"`
		}
		if !strings.HasPrefix(string(msg), "<37>1 ") || i < 0 || json.Unmarshal(msg[i+3:], &rec) != nil {
			return
		}
		r.mu.Lock()
		r.seqs = append(r.seqs, rec.Seq)
		r.mu.Unlock()
	}
}

func (r *tcpSyslog) state() (seqs []int64, conns int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.seqs), r.conns
}

// A syslog receiver that is down fails the batch (transport, the position stays, one warn); once
// it listens the batch is delivered after the back-off. A receiver that closes the kept connection
// between batches loses nothing: the next batch goes on a new connection after the records not yet
// confirmed (written less than SyslogConfirmAfter before), which arrive twice, with one warn. Every
// record arrives, in chain order on each connection.
func TestASyslogReceiverDownOrReconnectingLosesNothing(t *testing.T) {
	pool := eeDatabase(t)
	probe, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	_ = probe.Close() // nothing listens there yet
	logs := &logSink{}
	clock := &stepClock{t: time.Now()}
	m := sinkModuleAt(t, pool, map[string]string{"AUDIT_SYSLOG_URL": "tcp://" + addr, "AUDIT_EXPORT_FROM": "start"}, logs, clock)
	defer func() {
		for _, c := range m.Closers {
			_ = c(t.Context())
		}
	}()
	for range 3 {
		insertAudit(t, pool, "x.syslog")
	}
	runJob(t, m, jobAuditSeal)
	sealed := chainSeqs(t, pool, 0)
	runJob(t, m, "audit-export-syslog")
	var label string
	if err := pool.QueryRow(t.Context(), `select last_error from ee_auditexport.sinks where name = 'syslog'`).Scan(&label); err != nil ||
		label != "transport" || sinkPosition(t, pool, "syslog") != 0 {
		t.Fatalf("%q %v", label, err)
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	recv := &tcpSyslog{closeAfter: len(sealed)}
	go recv.serve(ln)
	clock.set(clock.Now().Add(3 * time.Second))
	runJob(t, m, "audit-export-syslog")
	waitFor(t, 5*time.Second, func() bool { got, _ := recv.state(); return len(got) == len(sealed) }, logs.String)
	if got, _ := recv.state(); !slices.Equal(got, sealed) || sinkPosition(t, pool, "syslog") != int64(len(sealed)) {
		t.Fatalf("received %v, sealed %v", got, sealed)
	}
	time.Sleep(50 * time.Millisecond) // the receiver's close reaches the sink

	runJob(t, m, jobAuditSeal) // the streak's records (failing, recovered) and two more
	insertAudit(t, pool, "x.after")
	runJob(t, m, jobAuditSeal)
	runJob(t, m, "audit-export-syslog")
	all := chainSeqs(t, pool, 0)
	want := append(slices.Clone(sealed), all...) // the unconfirmed first batch again, then the rest
	waitFor(t, 5*time.Second, func() bool { got, _ := recv.state(); return len(got) == len(want) }, logs.String)
	if got, conns := recv.state(); !slices.Equal(got, want) || conns != 2 {
		t.Fatalf("received %v over %d connections, want %v", got, conns, want)
	}
	log := logs.String()
	if !strings.Contains(log, `unconfirmed records sent again","records":3`) {
		t.Fatalf("%s", log)
	}
	if strings.Count(log, "audit export: syslog failing") != 1 || !strings.Contains(log, `"reason":"transport"`) ||
		strings.Count(log, "audit export: syslog recovered") != 1 {
		t.Fatalf("%s", log)
	}
}
