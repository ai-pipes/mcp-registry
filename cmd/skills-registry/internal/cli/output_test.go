package cli

import "testing"

func TestSafe(t *testing.T) {
	if got := safe("a\x1b[31mb\tc\u0085d\n"); got != "a?[31mb?c?d?" {
		t.Fatalf("safe = %q", got)
	}
	// Invalid UTF-8 never reaches the terminal raw (a lone 0x9b byte is CSI to an 8-bit
	// terminal): each bad byte becomes U+FFFD, as TS sees it after decoding. The real CSI rune
	// U+009B is a C1 control.
	if got := safe("\xff\x9b"); got != "\ufffd\ufffd" {
		t.Fatalf("safe = %q", got)
	}
	if got := safe("a\u009b2J"); got != "a?2J" {
		t.Fatalf("safe = %q", got)
	}
	if got := safe("plain ünïcode \x7f"); got != "plain ünïcode ?" {
		t.Fatalf("safe = %q", got)
	}
}
