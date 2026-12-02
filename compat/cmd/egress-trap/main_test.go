//go:build compat

package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

// query builds a DNS query for name with the given type, recursion desired.
func query(name string, qtype uint16) []byte {
	q := []byte{0xab, 0xcd, 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, label := range bytes.Split([]byte(name), []byte(".")) {
		q = append(q, byte(len(label)&0x3f))
		q = append(q, label...)
	}
	q = binary.BigEndian.AppendUint16(append(q, 0), qtype)
	return append(q, 0, 1)
}

func TestAnAQueryIsAnsweredWithTheTrapsOwnAddress(t *testing.T) {
	self := net.IPv4(192, 0, 2, 7).To4()
	q := query("mobile.events.data.microsoft.com", 1)
	a := answerDNS(q, self)
	if a == nil {
		t.Fatal("no answer")
	}
	if a[0] != 0xab || a[1] != 0xcd || a[2]&0x80 == 0 || a[3]&0x0f != 0 {
		t.Fatalf("header %x: want the id, the response bit and NOERROR", a[:4])
	}
	if a[7] != 1 {
		t.Fatalf("%d answers, want 1", a[7])
	}
	if !bytes.Equal(a[len(a)-4:], self) {
		t.Fatalf("the answer ends with %v, want %v", a[len(a)-4:], self)
	}
	if !bytes.Equal(a[12:len(q)], q[12:]) {
		t.Fatal("the question is not repeated as asked")
	}
}

func TestOtherTypesGetNoRecordsAndNonQueriesNoAnswer(t *testing.T) {
	self := net.IPv4(192, 0, 2, 7).To4()
	if a := answerDNS(query("example.org", 28), self); a == nil || a[7] != 0 || len(a) != len(query("example.org", 28)) {
		t.Fatalf("AAAA answer %x: want the question and no record", a)
	}
	resp := query("example.org", 1)
	resp[2] |= 0x80
	for name, p := range map[string][]byte{"a response": resp, "short": {1, 2, 3}, "no question": query("x", 1)[:12]} {
		if a := answerDNS(p, self); a != nil {
			t.Errorf("%s: answered %x", name, a)
		}
	}
}

func TestReadNameRefusesALabelPastTheEnd(t *testing.T) {
	if _, _, ok := readName([]byte{5, 'a', 'b'}, 0); ok {
		t.Fatal("a truncated label was read")
	}
	name, end, ok := readName([]byte{1, 'a', 2, 'b', 'c', 0, 9}, 0)
	if !ok || name != "a.bc." || end != 6 {
		t.Fatalf("%q %d %v", name, end, ok)
	}
}
