package infra

import (
	"regexp"
	"strings"
	"testing"
)

func TestTracingShape(t *testing.T) {
	shape := regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-01$`)
	seen := map[string]bool{}
	tr := NewTracing()
	for range 1000 {
		id, parent := tr.NewTrace()
		m := shape.FindStringSubmatch(parent)
		if m == nil || m[1] != id {
			t.Fatalf("trace %q traceparent %q", id, parent)
		}
		if seen[id] || seen[m[2]] {
			t.Fatal("repeated id")
		}
		seen[id], seen[m[2]] = true, true
	}
}

// An all zero trace or span id is invalid in W3C Trace Context.
func TestTracingRedrawsZero(t *testing.T) {
	calls := 0
	tr := Tracing{read: func(b []byte) {
		calls++
		// The first draw of each id is zero.
		if calls%2 == 0 {
			b[len(b)-1] = 1
		}
	}}
	id, parent := tr.NewTrace()
	want := strings.Repeat("0", 31) + "1"
	if id != want || parent != "00-"+want+"-"+strings.Repeat("0", 15)+"1-01" || calls != 4 {
		t.Fatalf("%q %q %d", id, parent, calls)
	}
}
