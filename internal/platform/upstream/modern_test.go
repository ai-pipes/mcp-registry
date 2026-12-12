package upstream

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestEncodeHeaderValue(t *testing.T) {
	for _, s := range []string{"read_file", "", "a b", "a\tb", "~!@ ok", "=?base64?", "x=?base64?eA==?=", "=?base64?eA==?=x"} {
		if got := encodeHeaderValue(s); got != s {
			t.Errorf("%q should be sent as is, got %q", s, got)
		}
	}
	for _, s := range []string{"é", " lead", "trail ", "\tlead", "a\nb", "a\x7fb", "=?base64?eA==?=", "日本"} {
		got := encodeHeaderValue(s)
		if !strings.HasPrefix(got, "=?base64?") || !strings.HasSuffix(got, "?=") {
			t.Errorf("%q not wrapped: %q", s, got)
			continue
		}
		dec, err := base64.StdEncoding.DecodeString(got[len("=?base64?") : len(got)-2])
		if err != nil || string(dec) != s {
			t.Errorf("%q does not round-trip: %q", s, got)
		}
	}
}

func TestModernMeta(t *testing.T) {
	m := modernMeta()
	if m["io.modelcontextprotocol/protocolVersion"] != "2026-07-28" || len(m) != 3 {
		t.Fatalf("%v", m)
	}
	ci, _ := m["io.modelcontextprotocol/clientInfo"].(map[string]any)
	if ci["name"] != "mcp-registry" || ci["version"] != "1.0.0" {
		t.Fatalf("%v", ci)
	}
	if c, ok := m["io.modelcontextprotocol/clientCapabilities"].(map[string]any); !ok || len(c) != 0 {
		t.Fatalf("%v", m)
	}
}
