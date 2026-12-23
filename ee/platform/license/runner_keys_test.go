// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"encoding/json"
	"maps"
	"os"
	"testing"
)

// The code runner checks the gateway's licence offline with its own copy of the issuer's keys and
// the grace period (design section 8). The copy is generated (make code-runner-keys writes
// ee/code-runner/licence-keys.json, which the runner builds in); this test keeps it equal to
// productionKeys and GracePeriod.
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
}
