package upstream

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func readAllEvents(t *testing.T, in string) ([]string, error) {
	t.Helper()
	r := newSSEReader(strings.NewReader(in))
	var out []string
	for {
		data, err := r.next()
		if err != nil {
			return out, err
		}
		out = append(out, string(data))
	}
}

func TestSSEReader(t *testing.T) {
	for _, c := range []struct {
		name, in string
		want     []string
	}{
		{"one event", "data: {\"a\":1}\n\n", []string{`{"a":1}`}},
		{"crlf", "data: x\r\n\r\ndata: y\r\n\r\n", []string{"x", "y"}},
		{"multi-line data", "data: a\ndata: b\n\n", []string{"a\nb"}},
		{"no space after the colon", "data:x\n\n", []string{"x"}},
		{"comments, id, retry, event ignored", ": keep-alive\n\nid: 7\nretry: 10\nevent: message\ndata: x\n\n", []string{"x"}},
		{"a field without a colon", "data\n\n", []string{""}},
		{"blank lines between events", "\n\n\ndata: x\n\n\n", []string{"x"}},
		{"an unfinished event at the end is dropped", "data: x\n\ndata: y\n", []string{"x"}},
	} {
		got, err := readAllEvents(t, c.in)
		if !errors.Is(err, io.EOF) || strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
}

func TestSSEReaderBoundsAnEvent(t *testing.T) {
	exact := "data: " + strings.Repeat("a", watchEventMax) + "\n\n"
	if got, err := readAllEvents(t, exact); !errors.Is(err, io.EOF) || len(got) != 1 || len(got[0]) != watchEventMax {
		t.Fatalf("exactly the limit: %d events, %v", len(got), err)
	}
	over := "data: " + strings.Repeat("a", watchEventMax+1) + "\n\n"
	if _, err := readAllEvents(t, over); !errors.Is(err, errEventTooLarge) {
		t.Fatalf("one byte over: %v", err)
	}
	split := "data: " + strings.Repeat("a", watchEventMax/2) + "\ndata: " + strings.Repeat("a", watchEventMax/2) + "\n\n"
	if _, err := readAllEvents(t, split); !errors.Is(err, errEventTooLarge) {
		t.Fatalf("over the limit in two lines: %v", err)
	}
	longComment := ":" + strings.Repeat("c", watchEventMax+maxLineOverhead) + "\n\n"
	if _, err := readAllEvents(t, longComment); !errors.Is(err, errEventTooLarge) {
		t.Fatalf("a line over the limit: %v", err)
	}
	// endless short comments never grow anything
	many := strings.Repeat(":\n", 200000) + "data: x\n\n"
	if got, err := readAllEvents(t, many); !errors.Is(err, io.EOF) || len(got) != 1 {
		t.Fatalf("comments: %v %v", got, err)
	}
}
