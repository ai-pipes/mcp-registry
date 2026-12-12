// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"net/netip"
	"syscall"
)

// cgnat is the shared address space 100.64.0.0/10 (RFC 6598), where overlays such as Tailscale
// put their addresses.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// PlainTextAllowed reports whether a sink may send in clear to a: loopback, private (RFC 1918,
// fc00::/7), link-local or CGNAT 100.64/10, an IPv4-mapped address unmapped. The one rule of an
// http AUDIT_WEBHOOK_URL and a tcp:// AUDIT_SYSLOG_URL: of their address literals at start and of
// every address their dialers open after resolution.
func PlainTextAllowed(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || (a.Is4() && cgnat.Contains(a))
}

// plainTextControl is a dialer's Control refusing, with refused, every address PlainTextAllowed
// rejects (the address actually dialled, after resolution).
func plainTextControl(refused error) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !PlainTextAllowed(ap.Addr()) {
			return refused
		}
		return nil
	}
}
