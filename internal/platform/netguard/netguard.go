// Package netguard decides which network addresses the gateway may connect to when
// UPSTREAM_DENY_PRIVATE is on: no loopback, private, link-local, CGNAT, unspecified, multicast,
// reserved or broadcast address, nor an IPv6 prefix that embeds an IPv4 address (NAT64, 6to4,
// IPv4-compatible, Teredo) or is site-local. It judges the address a connection is really opened to (Control, for a
// net.Dialer), after name resolution, so a name that resolves to a private address, or resolves
// differently on the second lookup (DNS rebinding), is refused at connect time.
//
// A leaf of platform: the infra layers and the upstream client may import it; it imports only the
// standard library.
package netguard

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// ErrDenied is the error of a connection to a denied address. Its text names no address.
var ErrDenied = errors.New("destination address is not allowed")

// deniedPrefixes are ranges the standard library's predicates do not cover. The IPv6 ones carry
// an IPv4 address that Unmap does not unwrap (NAT64, 6to4, IPv4-compatible): they are denied
// outright rather than unwrapped, so no embedded private address can pass.
var deniedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, broadcast included
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64
	netip.MustParsePrefix("64:ff9b:1::/48"),  // local-use NAT64
	netip.MustParsePrefix("2002::/16"),       // 6to4
	netip.MustParsePrefix("::ffff:0:0:0/96"), // SIIT (IPv4-translated)
	netip.MustParsePrefix("::/96"),           // IPv4-compatible (:: and ::1 included)
	netip.MustParsePrefix("2001::/32"),       // Teredo (embeds an IPv4 address)
	netip.MustParsePrefix("fec0::/10"),       // site-local (deprecated)
}

// Denied reports whether ip is an address the gateway must not connect to: loopback, private,
// link-local, multicast, unspecified, and deniedPrefixes (0/8, CGNAT, 192.0.0/24, 198.18/15,
// 240/4, NAT64, 6to4, SIIT ::ffff:0:0:0/96, IPv4-compatible, Teredo, site-local). An IPv4-mapped IPv6 address is
// judged as its IPv4 address and an IPv6 zone is ignored; the zero Addr is denied.
func Denied(ip netip.Addr) bool {
	// Prefix.Contains and the predicates compare the zone too: without this, "::%lo0" would pass.
	ip = ip.Unmap().WithZone("")
	return !ip.IsValid() ||
		ip.IsLoopback() ||
		ip.IsPrivate() || // 10/8, 172.16/12, 192.168/16, fc00::/7
		ip.IsLinkLocalUnicast() || // 169.254/16, fe80::/10
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() ||
		inDeniedPrefix(ip)
}

func inDeniedPrefix(ip netip.Addr) bool {
	for _, p := range deniedPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Control is a net.Dialer Control function: it refuses a connection whose address is Denied, or
// is not an IP address and port (the dialer always passes the resolved address).
func Control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || Denied(ap.Addr()) {
		return ErrDenied
	}
	return nil
}

// Dialer returns the guarded dialer of a transport: Control refuses every denied address, judged
// on each connection after name resolution. Use its DialContext as http.Transport.DialContext.
func Dialer(timeout, keepAlive time.Duration) *net.Dialer {
	return &net.Dialer{Control: Control, Timeout: timeout, KeepAlive: keepAlive}
}
