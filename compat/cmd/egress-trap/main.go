//go:build compat

// Command egress-trap records every attempt of a container to reach the outside world by name. It
// runs in its own container on a compat stack's network (scenario
// TestSearchMakesNoUnexpectedOutboundConnections, compat/egress_test.go) and the app is started with
// `--dns <this container's address>`: Docker's embedded resolver answers the stack's own names (db,
// the container names) itself and forwards every other lookup here. Nothing is forwarded on: each
// query is written to stdout as `dns <type> <name>` and an A query is answered with this
// container's own address, so a client that goes on to connect reaches the listeners below, which
// write `tcp <port> <first request line or "-">` and close the connection. The line `ready` is
// written once every socket is open. Standard library only, no root: the container runs it as its
// entry point.
package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// tcpPorts are the ports a redirected client most likely tries (HTTP, HTTPS).
var tcpPorts = []int{80, 443}

var out = struct {
	sync.Mutex
	w *bufio.Writer
}{w: bufio.NewWriter(os.Stdout)}

func record(format string, args ...any) {
	out.Lock()
	defer out.Unlock()
	_, _ = fmt.Fprintf(out.w, format+"\n", args...)
	_ = out.w.Flush()
}

func main() {
	self, err := ownAddress()
	if err != nil {
		fmt.Fprintln(os.Stderr, "egress-trap:", err)
		os.Exit(1)
	}
	udp, err := net.ListenPacket("udp4", ":53")
	if err != nil {
		fmt.Fprintln(os.Stderr, "egress-trap:", err)
		os.Exit(1)
	}
	for _, port := range tcpPorts {
		ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
		if err != nil {
			fmt.Fprintln(os.Stderr, "egress-trap:", err)
			os.Exit(1)
		}
		go serveTCP(ln, port)
	}
	record("ready %s", self)
	buf := make([]byte, 1500)
	for {
		n, from, err := udp.ReadFrom(buf)
		if err != nil {
			fmt.Fprintln(os.Stderr, "egress-trap:", err)
			os.Exit(1)
		}
		if answer := answerDNS(buf[:n], self); answer != nil {
			_, _ = udp.WriteTo(answer, from)
		}
	}
}

// ownAddress is the container's first non-loopback IPv4 address.
func ownAddress() (net.IP, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
			return ipn.IP.To4(), nil
		}
	}
	return nil, errors.New("no IPv4 address")
}

// answerDNS records the question of one DNS query and builds the answer: an A record with self for
// type A, no records (NOERROR) for any other type. A packet that is not a query is ignored (nil).
func answerDNS(q []byte, self net.IP) []byte {
	if len(q) < 12 || q[2]&0x80 != 0 || binary.BigEndian.Uint16(q[4:6]) < 1 {
		return nil
	}
	name, end, ok := readName(q, 12)
	if !ok || end+4 > len(q) {
		return nil
	}
	qtype := binary.BigEndian.Uint16(q[end : end+2])
	record("dns %s %s", typeName(qtype), name)

	resp := make([]byte, 0, end+4+16)
	resp = append(resp, q[0:2]...)            // id
	resp = append(resp, 0x81|q[2]&0x01, 0x80) // response, recursion desired copied, recursion available
	resp = append(resp, 0, 1)                 // one question
	if qtype == 1 {
		resp = append(resp, 0, 1) // one answer
	} else {
		resp = append(resp, 0, 0)
	}
	resp = append(resp, 0, 0, 0, 0)     // no authority, no additional
	resp = append(resp, q[12:end+4]...) // the question as asked
	if qtype == 1 {
		resp = append(resp, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 5, 0, 4) // pointer to the name, A, IN, TTL 5, 4 bytes
		resp = append(resp, self...)
	}
	return resp
}

// readName reads an uncompressed name (queries carry no compression) and returns it with the
// offset after it.
func readName(b []byte, off int) (string, int, bool) {
	var labels []string
	for off < len(b) {
		l := int(b[off])
		off++
		if l == 0 {
			return strings.Join(labels, ".") + ".", off, true
		}
		if l > 63 || off+l > len(b) {
			return "", 0, false
		}
		labels = append(labels, string(b[off:off+l]))
		off += l
	}
	return "", 0, false
}

func typeName(t uint16) string {
	switch t {
	case 1:
		return "A"
	case 28:
		return "AAAA"
	case 5:
		return "CNAME"
	case 33:
		return "SRV"
	case 16:
		return "TXT"
	case 65:
		return "HTTPS"
	}
	return fmt.Sprintf("TYPE%d", t)
}

// serveTCP records every connection with its first line (an HTTP request line; a TLS handshake
// shows as unprintable, so only "tls" is written) and closes it.
func serveTCP(ln net.Listener, port int) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = c.Close() }()
			_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
			first := make([]byte, 256)
			n, _ := c.Read(first)
			line := "-"
			switch {
			case n > 0 && first[0] == 0x16:
				line = "tls"
			case n > 0:
				line = strings.TrimSpace(strings.SplitN(string(first[:n]), "\n", 2)[0])
				line = strings.Map(func(r rune) rune {
					if r < 0x20 || r > 0x7e {
						return '?'
					}
					return r
				}, line)
			}
			record("tcp %d %s", port, line)
		}()
	}
}
