// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eecrypto

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"testing"
	"time"

	auditinfra "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/infra"
)

var _ auditinfra.SyslogTLS = (*SyslogTLS)(nil)

// testServer is a TLS listener on the loopback with a leaf issued by a fresh CA for "localhost";
// caPEM is that CA's certificate.
func testServer(t *testing.T) (ln net.Listener, caPEM []byte) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ln, err = tls.Listen("tcp", "localhost:0", &tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); _ = c.Close() }()
		}
	}()
	return ln, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
}

func handshake(t *testing.T, h *SyslogTLS, addr, name string) error {
	t.Helper()
	raw, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := h.Handshake(ctx, raw, name)
	if err != nil {
		_ = raw.Close()
		return err
	}
	_, err = c.Write([]byte("5 hello"))
	_ = c.Close()
	return err
}

// The CA bundle is added to the system roots: a receiver issued by it verifies, by its name; the
// wrong name, or the system roots alone, refuse it.
func TestSyslogTLSVerifiesWithTheAddedCA(t *testing.T) {
	ln, caPEM := testServer(t)
	withCA, err := NewSyslogTLS(caPEM)
	if err != nil {
		t.Fatal(err)
	}
	if err := handshake(t, withCA, ln.Addr().String(), "localhost"); err != nil {
		t.Fatal(err)
	}
	if err := handshake(t, withCA, ln.Addr().String(), "collector.example.com"); err == nil {
		t.Fatal("a certificate for another name was accepted")
	}
	system, err := NewSyslogTLS(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handshake(t, system, ln.Addr().String(), "localhost"); err == nil {
		t.Fatal("a private CA was trusted without the bundle")
	}
}

// A bundle without a certificate is refused.
func TestSyslogTLSRefusesABundleWithoutACertificate(t *testing.T) {
	for _, b := range [][]byte{[]byte("not pem"), []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")} {
		if _, err := NewSyslogTLS(b); !errors.Is(err, ErrNoCertificate) {
			t.Fatalf("%q: %v", b, err)
		}
	}
}
