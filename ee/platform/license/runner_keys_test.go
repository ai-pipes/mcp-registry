// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"encoding/json"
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
// the grace period (design section 8). The copy is generated (make code-runner-keys writes
// ee/code-runner/licence-keys.json, which the Rust runner builds in); this test keeps it equal to
// productionKeys and GracePeriod. The TypeScript runner's copy (src/licence-keys.ts, pnpm --filter
// @mcp/code-runner gen:protocol) is checked too while it lives.
func TestRunnerKeysMatch(t *testing.T) {
	raw, err := os.ReadFile("../../code-runner/licence-keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Keys          map[string]string `json:"keys"`
		GracePeriodMs int64             `json:"gracePeriodMs"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("licence-keys.json: %v", err)
	}
	if !maps.Equal(file.Keys, productionKeys) {
		t.Errorf("runner keys %v, want %v: run make code-runner-keys", file.Keys, productionKeys)
	}
	if file.GracePeriodMs != GracePeriod.Milliseconds() {
		t.Errorf("runner grace %d ms, want %d: run make code-runner-keys", file.GracePeriodMs, GracePeriod.Milliseconds())
	}

	raw, err = os.ReadFile("../../code-runner/src/licence-keys.ts")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range runnerKeyLine.FindAllStringSubmatch(string(raw), -1) {
		got[m[1]] = m[2]
	}
	if !maps.Equal(got, productionKeys) {
		t.Errorf("TypeScript runner keys %v, want %v: run pnpm --filter @mcp/code-runner gen:protocol", got, productionKeys)
	}
	m := runnerGraceLine.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("no gracePeriodMs in the runner's licence-keys.ts")
	}
	grace, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || grace != GracePeriod.Milliseconds() {
		t.Errorf("TypeScript runner grace %s ms, want %d", m[1], GracePeriod.Milliseconds())
	}
}
