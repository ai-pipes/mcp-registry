package app

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// config.Load refuses a bad key, so this is a last line of defence: publishing stays off, and the
// log says so without a word of the value.
func TestResourceClientWarnsAboutAnUnusableKey(t *testing.T) {
	var log bytes.Buffer
	env := envTrustOf(Runtime{Logger: slog.New(slog.NewTextHandler(&log, nil)), Config: config.Config{CallTokens: &config.CallTokenTrust{
		Audience: "urn:uuid:0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01", ResourceKey: config.NewSecret("SECRET-NOT-A-KEY"),
	}}})
	if env == nil || env.Key != nil {
		t.Fatalf("env = %+v", env)
	}
	if !strings.Contains(log.String(), `level=WARN msg="call tokens: not publishing sections: the resource key cannot be used"`) ||
		strings.Contains(log.String(), "SECRET-NOT-A-KEY") {
		t.Fatalf("log: %s", log.String())
	}
}
