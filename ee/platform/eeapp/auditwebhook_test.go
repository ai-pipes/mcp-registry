// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	auditdomain "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// testWebhookSecret and testWebhookAuthorization are the tests' secrets (long enough for the
// 9-character scan of a log).
// hookKey is a valid webhook secret for the cases where its value does not matter.
var hookKey = testWebhookSecret

const (
	testWebhookSecret        = "whsec-0123456789-abcdefghij-klmnop"
	testWebhookAuthorization = "Splunk 4f1c2e9a-77b0-4c1d-9e3f-0a1b2c3d4e5f"
)

func TestWebhookSettings(t *testing.T) {
	s, err := auditExportSettingsOf(map[string]string{"AUDIT_WEBHOOK_URL": "https://audit.example.com/hook", "AUDIT_WEBHOOK_SECRET": testWebhookSecret})
	if err != nil || s.webhookURL != "https://audit.example.com/hook" || s.webhookSecret.Reveal() != testWebhookSecret ||
		s.webhookAuthorization.IsSet() || !s.configured {
		t.Fatalf("%+v %v", s, err)
	}
	// The _FILE twins, as AUDIT_CHAIN_KEY_FILE (trimmed).
	dir := t.TempDir()
	for name, v := range map[string]string{"secret": testWebhookSecret, "auth": testWebhookAuthorization} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err = auditExportSettingsOf(map[string]string{
		"AUDIT_WEBHOOK_URL": "https://audit.example.com/hook", "AUDIT_WEBHOOK_SECRET_FILE": filepath.Join(dir, "secret"),
		"AUDIT_WEBHOOK_AUTHORIZATION_FILE": filepath.Join(dir, "auth"),
	})
	if err != nil || s.webhookSecret.Reveal() != testWebhookSecret || s.webhookAuthorization.Reveal() != testWebhookAuthorization {
		t.Fatalf("%+v %v", s, err)
	}
	// http only to a loopback or private literal, or to a host name (the operator's choice).
	for _, u := range []string{
		"https://192.0.2.10/hook", "https://audit.example.com:8443/a?b=c", "http://10.1.2.3:8080/hook", "http://[::1]:9000/",
		"http://localhost:9000/", "http://collector.internal/hook", "http://172.16.0.9/", "http://192.168.1.20/", "http://[fd00::5]/",
		"http://100.64.1.2:8088/hook", "http://169.254.10.20/hook", "http://[fe80::1]/",
	} {
		if s, err := auditExportSettingsOf(map[string]string{"AUDIT_WEBHOOK_URL": u, "AUDIT_WEBHOOK_SECRET": hookKey}); err != nil || s.webhookURL != u {
			t.Errorf("%s: %v", u, err)
		}
	}
}

// A refusal names the variable, never a secret or the URL's credentials.
func TestWebhookSettingsRefusals(t *testing.T) {
	const shape = "AUDIT_WEBHOOK_URL: must be https, or http to a loopback, private, link-local or 100.64/10 address or a host name"
	absent := filepath.Join(t.TempDir(), "absent")
	withPassword := (&url.URL{Scheme: "https", User: url.UserPassword("ops", "pa55w0rd-xyz"), Host: "audit.example.com", Path: "/hook"}).String()
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"AUDIT_WEBHOOK_URL": "https://audit.example.com/hook"}, "AUDIT_WEBHOOK_SECRET: is required with AUDIT_WEBHOOK_URL"},
		{map[string]string{"AUDIT_WEBHOOK_URL": withPassword, "AUDIT_WEBHOOK_SECRET": hookKey}, "AUDIT_WEBHOOK_URL: must not carry credentials"},
		{map[string]string{"AUDIT_WEBHOOK_URL": "http://ops@10.1.2.3/hook", "AUDIT_WEBHOOK_SECRET": hookKey}, "AUDIT_WEBHOOK_URL: must not carry credentials"},
		{map[string]string{"AUDIT_WEBHOOK_URL": "http://192.0.2.10/hook", "AUDIT_WEBHOOK_SECRET": hookKey}, shape},
		{map[string]string{"AUDIT_WEBHOOK_URL": "http://100.128.0.1/hook", "AUDIT_WEBHOOK_SECRET": hookKey}, shape},
		{map[string]string{"AUDIT_WEBHOOK_SECRET": hookKey}, "AUDIT_WEBHOOK_URL: required with AUDIT_WEBHOOK_SECRET"},
		{map[string]string{"AUDIT_WEBHOOK_AUTHORIZATION": testWebhookAuthorization}, "AUDIT_WEBHOOK_URL: required with AUDIT_WEBHOOK_AUTHORIZATION"},
		{map[string]string{"AUDIT_WEBHOOK_URL": "https://audit.example.com", "AUDIT_WEBHOOK_SECRET": "fifteen-chars!!"}, "AUDIT_WEBHOOK_SECRET: must be at least 16 characters"},
		{map[string]string{"AUDIT_WEBHOOK_URL": "http://[2001:db8::1]/hook", "AUDIT_WEBHOOK_SECRET": hookKey}, shape},
		{map[string]string{"AUDIT_WEBHOOK_URL": "ftp://audit.example.com/hook", "AUDIT_WEBHOOK_SECRET": hookKey}, shape},
		{map[string]string{"AUDIT_WEBHOOK_URL": "audit.example.com/hook", "AUDIT_WEBHOOK_SECRET": hookKey}, shape},
		{map[string]string{"AUDIT_WEBHOOK_URL": "https:///hook", "AUDIT_WEBHOOK_SECRET": hookKey}, shape},
		{map[string]string{"AUDIT_WEBHOOK_URL": "https://audit.example.com/%zz", "AUDIT_WEBHOOK_SECRET": hookKey}, shape},
		{map[string]string{"AUDIT_WEBHOOK_URL": "https://audit.example.com", "AUDIT_WEBHOOK_SECRET": hookKey, "AUDIT_WEBHOOK_AUTHORIZATION": "Bearer a\nX-Injected: 1"}, "AUDIT_WEBHOOK_AUTHORIZATION: must be a header value on one line"},
		{map[string]string{"AUDIT_WEBHOOK_URL": "https://audit.example.com", "AUDIT_WEBHOOK_SECRET": testWebhookSecret, "AUDIT_WEBHOOK_SECRET_FILE": absent}, "AUDIT_WEBHOOK_SECRET_FILE: "},
		{map[string]string{"AUDIT_WEBHOOK_URL": "https://audit.example.com", "AUDIT_WEBHOOK_SECRET": hookKey, "AUDIT_WEBHOOK_AUTHORIZATION_FILE": absent}, "AUDIT_WEBHOOK_AUTHORIZATION_FILE: "},
	} {
		_, err := auditExportSettingsOf(c.env)
		var issue config.Issue
		if err == nil || !errors.As(err, &issue) || !strings.HasPrefix(err.Error(), c.want) || (!strings.HasSuffix(c.want, ": ") && err.Error() != c.want) {
			t.Errorf("%v: %v", c.env, err)
			continue
		}
		for _, secret := range []string{"pa55w0rd-xyz", testWebhookSecret, "X-Injected", "fifteen-chars", testWebhookAuthorization} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%v: the secret shows: %v", c.env, err)
			}
		}
		if _, err := Edition().Extensions(c.env); err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("Extensions %v: %v", c.env, err)
		}
	}
}

// The wiring's webhook: a receiver recomputes the signature from the bytes it got, the timestamp
// header and the shared secret, and the body is the export records byte for byte.
func TestWebhookSignatureVerifies(t *testing.T) {
	var got struct {
		body           []byte
		ts, sig, auth  string
		contentType    string
		verified, sent bool
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.body, _ = io.ReadAll(r.Body)
		got.ts, got.sig, got.auth = r.Header.Get("X-Audit-Timestamp"), r.Header.Get("X-Audit-Signature"), r.Header.Get("Authorization")
		got.contentType = r.Header.Get("Content-Type")
		mac := hmac.New(sha256.New, []byte(testWebhookSecret))
		mac.Write([]byte(got.ts + "."))
		mac.Write(got.body)
		got.verified = hmac.Equal([]byte(got.sig), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
		got.sent = true
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	s, err := auditExportSettingsOf(map[string]string{
		"AUDIT_WEBHOOK_URL": srv.URL + "/audit", "AUDIT_WEBHOOK_SECRET": testWebhookSecret, "AUDIT_WEBHOOK_AUTHORIZATION": testWebhookAuthorization,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_765_000_123, 0)
	spans := tracetest.New()
	sender := webhookSender(s, kernel.FixedClock{T: now}, spans)
	at := time.Date(2026, 12, 8, 1, 2, 3, 456789000, time.UTC)
	meta := `{"n": 1.0, "s": "é\n", "z": {"b": 1e2, "a": []}}`
	hash := bytes.Repeat([]byte{0xab}, 32)
	batch := [][]byte{
		auditdomain.ExportRecord(1, &auditdomain.Record{ID: 7, At: at, Action: "x.one", MetaText: meta}, hash, 7),
		auditdomain.ExportRecord(2, nil, nil, 8),
	}
	ctx, root := spans.StartRoot(context.Background(), "root", kernel.SpanInternal, kernel.TraceContext{})
	if err := sender.Send(ctx, batch); err != nil || !got.sent {
		t.Fatalf("%v %v", got.sent, err)
	}
	if e := spans.Spans(); len(e) != 1 || e[0].Attrs["mcp_registry.service"] != "audit_webhook" || e[0].ParentID != root.Context().SpanID() {
		t.Fatalf("spans %+v", e)
	}
	root.End()
	if !got.verified {
		t.Fatalf("the signature does not verify: %s over %q", got.sig, got.body)
	}
	if want := append(append(append(append([]byte{}, batch[0]...), '\n'), batch[1]...), '\n'); !bytes.Equal(got.body, want) {
		t.Fatalf("%q != %q", got.body, want)
	}
	if got.ts != strconv.FormatInt(now.Unix(), 10) || got.auth != testWebhookAuthorization || got.contentType != "application/x-ndjson" {
		t.Fatalf("%+v", got)
	}
	if lines := strings.Split(strings.TrimSuffix(string(got.body), "\n"), "\n"); len(lines) != 2 || !strings.Contains(lines[0], `"meta":{"n": 1.0`) ||
		!strings.Contains(lines[1], `"pruned":true`) {
		t.Fatalf("%q", got.body)
	}
	if sender.Name() != "webhook" {
		t.Fatal(sender.Name())
	}
}

// The webhook's job is there with the feature and the URL, every 2 s, before stdout's.
func TestWebhookJob(t *testing.T) {
	lic := testLicence(t, time.Now().Add(time.Hour), true, "audit_export")
	var logs bytes.Buffer
	m := buildAudit(t, map[string]string{
		"AUDIT_CHAIN_KEY": chainKey, "AUDIT_STDOUT": "on",
		"AUDIT_WEBHOOK_URL": "https://audit.example.com/hook", "AUDIT_WEBHOOK_SECRET": testWebhookSecret,
	}, lic, kernel.FixedClock{T: time.Now()}, &logs)
	want := []string{"audit-seal/5s", "audit-seal-catchup/24h0m0s", "audit-chain-prune/24h0m0s", "audit-export-webhook/2s", "audit-export-stdout/2s"}
	if got := jobNames(m); !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
}
