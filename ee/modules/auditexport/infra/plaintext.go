// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"net/netip"
	"syscall"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// plainTextControl is a dialer's Control refusing, with refused, every address
// kernel.PlainTextAllowed rejects (the address actually dialled, after resolution): the rule of an
// http AUDIT_WEBHOOK_URL and a tcp:// AUDIT_SYSLOG_URL.
func plainTextControl(refused error) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !kernel.PlainTextAllowed(ap.Addr()) {
			return refused
		}
		return nil
	}
}
