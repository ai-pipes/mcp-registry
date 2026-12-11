package upstream

import (
	"encoding/base64"
	"strings"
)

const (
	base64Prefix = "=?base64?"
	base64Suffix = "?="
)

// modernMeta is the params._meta every modern request carries.
func modernMeta() map[string]any {
	return map[string]any{
		"io.modelcontextprotocol/protocolVersion":    modernVersion,
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "mcp-registry", "version": "1.0.0"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
}

// encodeHeaderValue makes a value safe for an Mcp-Param header: sent as is when
// every byte is visible ASCII, or a space or tab with a visible one on each end,
// and the value is not itself shaped like the sentinel; else
// =?base64?<std base64 of the UTF-8 bytes>?=.
func encodeHeaderValue(s string) string {
	if headerSafe(s) {
		return s
	}
	return base64Prefix + base64.StdEncoding.EncodeToString([]byte(s)) + base64Suffix
}

func headerSafe(s string) bool {
	if s == "" {
		return true
	}
	if s[0] == ' ' || s[0] == '\t' || s[len(s)-1] == ' ' || s[len(s)-1] == '\t' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != '\t' && (c < 0x20 || c > 0x7e) {
			return false
		}
	}
	return !strings.HasPrefix(s, base64Prefix) || !strings.HasSuffix(s, base64Suffix)
}
