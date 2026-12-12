// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"bufio"
	"bytes"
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
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	auditapp "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	auditdomain "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

func TestSyslogSettings(t *testing.T) {
	for _, c := range []struct{ url, addr string }{
		{"tls://collector.example.com:6514", "collector.example.com:6514"},
		{"tls://192.0.2.10:6514", "192.0.2.10:6514"},
		{"tls://[2001:db8::1]:6514", "[2001:db8::1]:6514"},
		{"tcp://localhost:514", "localhost:514"},
		{"tcp://collector.internal:601", "collector.internal:601"},
		{"tcp://10.0.0.5:514", "10.0.0.5:514"},
		{"tcp://192.168.1.20:514", "192.168.1.20:514"},
		{"tcp://100.64.0.1:514", "100.64.0.1:514"},
		{"tcp://[::1]:514", "[::1]:514"},
		{"tcp://[fd00::5]:514", "[fd00::5]:514"},
	} {
		s, err := auditExportSettingsOf(map[string]string{"AUDIT_SYSLOG_URL": c.url})
		if err != nil || s.syslogAddress != c.addr || s.syslogTLS != strings.HasPrefix(c.url, "tls://") || s.syslogCA != nil || !s.configured {
			t.Errorf("%s: %+v %v", c.url, s, err)
		}
	}
	_, caPEM := syslogTLSServer(t)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := auditExportSettingsOf(map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com:6514", "AUDIT_SYSLOG_CA_FILE": ca})
	if err != nil || !bytes.Equal(s.syslogCA, caPEM) {
		t.Fatalf("%+v %v", s, err)
	}
}

// A refusal names the variable (and, for the CA file, its path), never the file's contents.
func TestSyslogSettingsRefusals(t *testing.T) {
	const shape = "AUDIT_SYSLOG_URL: must be tcp://host:port or tls://host:port"
	withPassword := (&url.URL{Scheme: "tls", User: url.UserPassword("ops", "pa55w0rd-xyz"), Host: "collector.example.com:6514"}).String()
	const public = "AUDIT_SYSLOG_URL: tcp:// sends in clear: use tls:// for an address that is not loopback, private, link-local or 100.64/10"
	dir := t.TempDir()
	absent := filepath.Join(dir, "absent.pem")
	junk := filepath.Join(dir, "junk.pem")
	if err := os.WriteFile(junk, []byte("secret-looking-junk-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"AUDIT_SYSLOG_URL": "udp://collector.example.com:514"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "collector.example.com:514"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com:"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com:0"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com:65536"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com:6514/"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com:6514/x"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com:6514?x=1"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://collector.example.com:6514#f"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": withPassword}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://:6514"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls:collector.example.com:6514"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://[::1:6514"}, shape},
		{map[string]string{"AUDIT_SYSLOG_URL": "tcp://192.0.2.10:514"}, public},
		{map[string]string{"AUDIT_SYSLOG_URL": "tcp://[2001:db8::1]:514"}, public},
		{map[string]string{"AUDIT_SYSLOG_URL": "tcp://0.0.0.0:514"}, public},
		{map[string]string{"AUDIT_SYSLOG_CA_FILE": junk}, "AUDIT_SYSLOG_URL: required with AUDIT_SYSLOG_CA_FILE"},
		{map[string]string{"AUDIT_SYSLOG_URL": "tcp://localhost:514", "AUDIT_SYSLOG_CA_FILE": junk}, "AUDIT_SYSLOG_CA_FILE: needs a tls:// AUDIT_SYSLOG_URL"},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://localhost:6514", "AUDIT_SYSLOG_CA_FILE": absent}, "AUDIT_SYSLOG_CA_FILE: cannot read the file " + absent},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://localhost:6514", "AUDIT_SYSLOG_CA_FILE": junk}, "AUDIT_SYSLOG_CA_FILE: the file " + junk + " holds no PEM certificate"},
		{map[string]string{"AUDIT_SYSLOG_URL": "tls://localhost:6514", "AUDIT_SYSLOG_CA_FILE": empty}, "AUDIT_SYSLOG_CA_FILE: the file " + empty + " holds no PEM certificate"},
	} {
		_, err := auditExportSettingsOf(c.env)
		var issue config.Issue
		if err == nil || !errors.As(err, &issue) || err.Error() != c.want {
			t.Errorf("%v: %v", c.env, err)
			continue
		}
		for _, secret := range []string{"pa55w0rd-xyz", "secret-looking"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%v: shows %q: %v", c.env, secret, err)
			}
		}
		if _, err := Edition().Extensions(c.env); err == nil || err.Error() != c.want {
			t.Errorf("Extensions %v: %v", c.env, err)
		}
	}
}

// syslogTLSServer is a TLS listener for "localhost" with a certificate of a fresh CA (caPEM); it
// keeps the octet-counted frames it receives on got.
func syslogTLSServer(t *testing.T) (got chan string, caPEM []byte) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "audit test CA"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &caKey.PublicKey, caKey)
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
	ln, err := tls.Listen("tcp", "localhost:0", &tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got = make(chan string, 100)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				br := bufio.NewReader(c)
				for {
					head, err := br.ReadString(' ')
					if err != nil {
						return
					}
					n, err := strconv.Atoi(strings.TrimSuffix(head, " "))
					if err != nil {
						return
					}
					msg := make([]byte, n)
					if _, err := io.ReadFull(br, msg); err != nil {
						return
					}
					got <- string(msg)
				}
			}()
		}
	}()
	t.Setenv("MCP_TEST_SYSLOG_TLS_ADDR", ln.Addr().String())
	return got, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
}

// The wiring's syslog over TLS, trusting the receiver's private CA through AUDIT_SYSLOG_CA_FILE:
// each record arrives as one RFC 5424 message whose MSG is the export record byte for byte.
// Without the CA file the handshake is refused (tls) and nothing arrives.
func TestSyslogOverTLSWithTheCAFile(t *testing.T) {
	got, caPEM := syslogTLSServer(t)
	_, port, _ := net.SplitHostPort(os.Getenv("MCP_TEST_SYSLOG_TLS_ADDR"))
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	target := "tls://localhost:" + port
	s, err := auditExportSettingsOf(map[string]string{"AUDIT_SYSLOG_URL": target, "AUDIT_SYSLOG_CA_FILE": ca})
	if err != nil {
		t.Fatal(err)
	}
	sender, closer := syslogSender(s, "gw-1", nil)
	defer func() { _ = closer(context.Background()) }()
	at := time.Date(2026, 12, 8, 1, 2, 3, 456789000, time.UTC)
	batch := [][]byte{
		auditdomain.ExportRecord(1, &auditdomain.Record{ID: 7, At: at, Action: "auth.login", MetaText: `{"n": 1.0, "s": "é\n"}`}, bytes.Repeat([]byte{0xab}, 32), 7),
		auditdomain.ExportRecord(2, nil, nil, 8),
	}
	if err := sender.Send(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"<37>1 2026-12-08T01:02:03.456789Z gw-1 mcp-registry - auth.login - " + string(batch[0]),
		"<37>1 - gw-1 mcp-registry - - - " + string(batch[1]),
	}
	for i, w := range want {
		select {
		case f := <-got:
			if f != w {
				t.Fatalf("frame %d:\n got %q\nwant %q", i, f, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("frame %d never arrived", i)
		}
	}
	if sender.Name() != "syslog" {
		t.Fatal(sender.Name())
	}

	s, err = auditExportSettingsOf(map[string]string{"AUDIT_SYSLOG_URL": target})
	if err != nil {
		t.Fatal(err)
	}
	system, closeSystem := syslogSender(s, "gw-1", nil)
	defer func() { _ = closeSystem(context.Background()) }()
	var se auditapp.SendError
	if err := system.Send(context.Background(), batch); !errors.As(err, &se) || se.Reason != "tls" {
		t.Fatal(err)
	}
	select {
	case f := <-got:
		t.Fatalf("delivered without trusting the CA: %q", f)
	case <-time.After(100 * time.Millisecond):
	}
}

// The syslog's job is there with the feature and the URL, every 2 s, between the webhook's and
// stdout's, and its connection is closed with the module.
func TestSyslogJob(t *testing.T) {
	lic := testLicence(t, time.Now().Add(time.Hour), true, "audit_export")
	var logs bytes.Buffer
	m := buildAudit(t, map[string]string{
		"AUDIT_CHAIN_KEY": chainKey, "AUDIT_STDOUT": "on", "AUDIT_SYSLOG_URL": "tls://collector.example.com:6514",
		"AUDIT_WEBHOOK_URL": "https://audit.example.com/hook", "AUDIT_WEBHOOK_SECRET": hookKey,
	}, lic, kernel.FixedClock{T: time.Now()}, &logs)
	want := []string{"audit-seal/5s", "audit-seal-catchup/24h0m0s", "audit-chain-prune/24h0m0s", "audit-export-webhook/2s", "audit-export-syslog/2s", "audit-export-stdout/2s"}
	if got := jobNames(m); !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	if len(m.Closers) != 1 || m.Closers[0](context.Background()) != nil {
		t.Fatalf("%d closers", len(m.Closers))
	}
}

// The licence lapsing stops audit-export-syslog like every job: it returns without touching the
// database (the runtime has no pool) or dialling the receiver, and the lapse is logged once.
func TestSyslogJobStopsWhenTheLicenceLapses(t *testing.T) {
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	dialled := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			dialled <- struct{}{}
			_ = c.Close()
		}
	}()
	clock := &stepClock{t: time.Now()}
	var logs bytes.Buffer
	lic := testLicence(t, time.Now().Add(time.Hour), true, "audit_export")
	m := buildAudit(t, map[string]string{"AUDIT_CHAIN_KEY": chainKey, "AUDIT_SYSLOG_URL": "tcp://" + ln.Addr().String()}, lic, clock, &logs)
	clock.set(time.Now().Add(2 * time.Hour))
	ran := false
	for _, j := range m.Jobs {
		if j.Name == "audit-export-syslog" {
			ran = true
			if err := j.Run(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !ran {
		t.Fatal("no audit-export-syslog job")
	}
	if got := warnings(t, logs.String()); !slices.Equal(got, []string{msgAuditLapsed}) {
		t.Fatalf("%v", got)
	}
	select {
	case <-dialled:
		t.Fatal("the receiver was dialled after the lapse")
	case <-time.After(100 * time.Millisecond):
	}
}
