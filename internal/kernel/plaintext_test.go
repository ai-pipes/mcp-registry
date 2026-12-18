package kernel_test

import (
	"net/netip"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func v4(a, b, c, d byte) netip.Addr { return netip.AddrFrom4([4]byte{a, b, c, d}) }

// Clear text goes only to an address that stays off the internet: loopback, private, link-local
// or CGNAT 100.64/10 (overlays such as Tailscale), IPv4-mapped ones unmapped. The one rule of the
// audit export's webhook and syslog sinks and of the code runner client.
func TestPlainTextAllowed(t *testing.T) {
	for _, c := range []struct {
		a    netip.Addr
		want bool
	}{
		{v4(127, 0, 0, 1), true},
		{netip.IPv6Loopback(), true},
		{v4(10, 1, 2, 3), true},
		{v4(172, 16, 0, 9), true},
		{v4(192, 168, 1, 20), true},
		{netip.MustParseAddr("fd00::5"), true},
		{netip.MustParseAddr("fe80::1"), true},
		{v4(169, 254, 1, 1), true},
		{v4(100, 64, 0, 1), true},
		{v4(100, 127, 255, 254), true},
		{netip.AddrFrom16(v4(10, 0, 0, 1).As16()), true},
		{netip.MustParseAddr("::ffff:192.168.0.1"), true},
		{v4(192, 0, 2, 10), false},
		{v4(8, 8, 8, 8), false},
		{v4(100, 63, 255, 255), false},
		{v4(100, 128, 0, 1), false},
		{netip.MustParseAddr("2001:db8::1"), false},
		{netip.MustParseAddr("2001:4860::8888"), false},
		{netip.AddrFrom16(v4(192, 0, 2, 10).As16()), false},
		{netip.IPv4Unspecified(), false},
		{netip.Addr{}, false},
	} {
		if got := kernel.PlainTextAllowed(c.a); got != c.want {
			t.Errorf("%v: %v", c.a, got)
		}
	}
}
