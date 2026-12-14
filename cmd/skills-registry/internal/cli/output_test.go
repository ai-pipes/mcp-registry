package cli

import "testing"

func TestSafe(t *testing.T) {
	if got := safe("a\x1b[31mb\tc\u0085d\n"); got != "a?[31mb?c?d?" {
		t.Fatalf("safe = %q", got)
	}
	if got := safe("plain ünïcode \x7f"); got != "plain ünïcode ?" {
		t.Fatalf("safe = %q", got)
	}
}
