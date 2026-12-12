// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eecrypto

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
)

// ErrNoCertificate refuses a CA bundle (AUDIT_SYSLOG_CA_FILE) holding no PEM certificate.
var ErrNoCertificate = errors.New("no PEM certificate")

// SyslogTLS is the audit syslog sink's TLS client (the module's infra.SyslogTLS): TLS 1.2 or
// later, the certificate verified against the system roots plus the operator's CA bundle, for the
// host of AUDIT_SYSLOG_URL. Verification is never turned off.
type SyslogTLS struct {
	roots *x509.CertPool // nil: the system roots
}

// NewSyslogTLS is the client trusting the system roots and, when caPEM is given, its certificates
// too; a bundle with no certificate is ErrNoCertificate.
func NewSyslogTLS(caPEM []byte) (*SyslogTLS, error) {
	if caPEM == nil {
		return &SyslogTLS{}, nil
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	if !roots.AppendCertsFromPEM(caPEM) {
		return nil, ErrNoCertificate
	}
	return &SyslogTLS{roots: roots}, nil
}

// Handshake runs the client handshake on conn for serverName, bounded by ctx.
func (t *SyslogTLS) Handshake(ctx context.Context, conn net.Conn, serverName string) (net.Conn, error) {
	c := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName, RootCAs: t.roots})
	if err := c.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	return c, nil
}
