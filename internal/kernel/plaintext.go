package kernel

import "net/netip"

// cgnat is the shared address space 100.64.0.0/10 (RFC 6598), where overlays such as Tailscale
// put their addresses.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// PlainTextAllowed reports whether a secret may be sent in clear text to a: loopback, private
// (RFC 1918, fc00::/7), link-local or CGNAT 100.64/10, an IPv4-mapped address unmapped. The one
// rule of every plain-text connection the edition opens: an http AUDIT_WEBHOOK_URL, a tcp://
// AUDIT_SYSLOG_URL and an http CODE_RUNNER_URL, for their address literals at start and for every
// address they dial after resolution.
func PlainTextAllowed(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || (a.Is4() && cgnat.Contains(a))
}
