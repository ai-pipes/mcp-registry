package app_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
)

func TestResourceMetadataURL(t *testing.T) {
	for _, c := range []struct{ issuer, path, url string }{
		{"https://mcp.example.com", "/.well-known/oauth-protected-resource/mcp", "https://mcp.example.com/.well-known/oauth-protected-resource/mcp"},
		{"https://mcp.example.com/", "/.well-known/oauth-protected-resource/mcp", "https://mcp.example.com/.well-known/oauth-protected-resource/mcp"},
		{"http://localhost:3000/gw/x", "/.well-known/oauth-protected-resource/gw/x/mcp", "http://localhost:3000/.well-known/oauth-protected-resource/gw/x/mcp"},
		{"https://mcp.example.com/g%20w", "/.well-known/oauth-protected-resource/g%20w/mcp", "https://mcp.example.com/.well-known/oauth-protected-resource/g%20w/mcp"},
		{"::bad", "/.well-known/oauth-protected-resource/mcp", ""},
		{"/relative", "/.well-known/oauth-protected-resource/relative/mcp", ""},
	} {
		if got := app.ResourceMetadataPath(c.issuer); got != c.path {
			t.Errorf("path(%q) = %q, want %q", c.issuer, got, c.path)
		}
		if got := app.ResourceMetadataURL(c.issuer); got != c.url {
			t.Errorf("url(%q) = %q, want %q", c.issuer, got, c.url)
		}
	}
}
