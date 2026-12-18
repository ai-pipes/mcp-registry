// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Command keysgen prints the licence issuer's public keys (kid -> base64 of the raw key) and the
// grace period in milliseconds as JSON. The code runner's generator
// (ee/code-runner/scripts/protocol-gen.ts) copies them into ee/code-runner/src/licence-keys.ts;
// TestRunnerKeysMatch keeps that copy equal to this package.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"

	"github.com/ai-pipes/mcp-registry/ee/platform/license"
)

func main() {
	keys := map[string]string{}
	for kid, key := range license.Keys() {
		keys[kid] = base64.StdEncoding.EncodeToString(key)
	}
	out, err := json.Marshal(struct {
		Keys          map[string]string `json:"keys"`
		GracePeriodMs int64             `json:"gracePeriodMs"`
	}{keys, license.GracePeriod.Milliseconds()})
	if err == nil {
		_, err = os.Stdout.Write(append(out, '\n'))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "keysgen:", err)
		os.Exit(1)
	}
}
