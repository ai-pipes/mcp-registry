// Package netguard decides which network addresses the gateway may connect to when
// UPSTREAM_DENY_PRIVATE is on: no loopback, private, link-local, CGNAT, unspecified, multicast or
// broadcast address. It judges the address a connection is really opened to (Control, for a
// net.Dialer), after name resolution, so a name that resolves to a private address, or resolves
// differently on the second lookup (DNS rebinding), is refused at connect time.
//
// A leaf of platform: the infra layers and the upstream client may import it; it imports only the
// standard library.
package netguard

import (
	"errors"
	"net/netip"
	"syscall"
)

// ErrDenied is the error of a connection to a denied address. Its text names no address.
var ErrDenied = errors.New("destination address is not allowed")

var (
	cgnat     = netip.MustParsePrefix("100.64.0.0/10")
	broadcast = netip.AddrFrom4([4]byte{255, 255, 255, 255})
)

// Denied reports whether ip is an address the gateway must not connect to. An IPv4-mapped IPv6
// address is judged as its IPv4 address; the zero Addr is denied.
func Denied(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !ip.IsValid() ||
		ip.IsLoopback() ||
		ip.IsPrivate() || // 10/8, 172.16/12, 192.168/16, fc00::/7
		ip.IsLinkLocalUnicast() || // 169.254/16, fe80::/10
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() ||
		cgnat.Contains(ip) ||
		ip == broadcast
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
