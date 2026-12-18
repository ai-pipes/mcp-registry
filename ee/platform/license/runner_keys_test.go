// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"maps"
	"os"
	"regexp"
	"strconv"
	"testing"
)

var (
	runnerKeyLine   = regexp.MustCompile(`(?m)^  '?([^':\s]+)'?: '([A-Za-z0-9+/=]+)',$`)
	runnerGraceLine = regexp.MustCompile(`(?m)^export const gracePeriodMs = ([0-9]+);$`)
)

// The code runner checks the gateway's licence offline with its own copy of the issuer's keys and
// the grace period (design section 8). The copy is generated (pnpm --filter @mcp/code-runner
// gen:protocol); this test keeps it equal to productionKeys and GracePeriod.
func TestRunnerKeysMatch(t *testing.T) {
	raw, err := os.ReadFile("../../code-runner/src/licence-keys.ts")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range runnerKeyLine.FindAllStringSubmatch(string(raw), -1) {
		got[m[1]] = m[2]
	}
	if !maps.Equal(got, productionKeys) {
		t.Errorf("runner keys %v, want %v: run pnpm --filter @mcp/code-runner gen:protocol", got, productionKeys)
	}
	m := runnerGraceLine.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("no gracePeriodMs in the runner's licence-keys.ts")
	}
	grace, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || grace != GracePeriod.Milliseconds() {
		t.Errorf("runner grace %s ms, want %d", m[1], GracePeriod.Milliseconds())
	}
}
