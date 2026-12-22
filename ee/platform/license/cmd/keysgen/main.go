// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Command keysgen prints the licence issuer's public keys (kid -> base64 of the raw key) and the
// grace period in milliseconds as JSON. make code-runner-keys writes its output to
// ee/code-runner/licence-keys.json, which the Rust code runner builds in, and the TypeScript
// runner's generator (ee/code-runner/scripts/protocol-gen.ts) copies it into
// ee/code-runner/src/licence-keys.ts; TestRunnerKeysMatch keeps both equal to this package.
//
// With -test it prints the test pair's public key instead (the kid "test", from the seed in
// ee/platform/license/testdata, which is used by tests only), for ee/code-runner/licence-keys.test.json:
// the keys of the runner's test build (cargo feature test-keys), never of a published one.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ai-pipes/mcp-registry/ee/platform/license"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is keysgen with its arguments and output: 0 on success, 2 for bad arguments, 1 otherwise.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("keysgen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	test := flags.Bool("test", false, "print the test pair's public key (kid test) instead of the issuer's")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return 2
	}
	keys := map[string]string{}
	if *test {
		pub, err := testKey()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "keysgen:", err)
			return 1
		}
		keys["test"] = base64.StdEncoding.EncodeToString(pub)
	} else {
		for kid, key := range license.Keys() {
			keys[kid] = base64.StdEncoding.EncodeToString(key)
		}
	}
	out, err := json.Marshal(struct {
		Keys          map[string]string `json:"keys"`
		GracePeriodMs int64             `json:"gracePeriodMs"`
	}{keys, license.GracePeriod.Milliseconds()})
	if err == nil {
		_, err = stdout.Write(append(out, '\n'))
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "keysgen:", err)
		return 1
	}
	return 0
}

// testKey is the public key of the test pair, from ../../testdata/test-seed.b64 next to this file
// (keysgen runs from the source tree, with go run).
func testKey() (ed25519.PublicKey, error) {
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		return nil, errors.New("no source path for the test seed")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "..", "testdata", "test-seed.b64"))
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the test seed is not a base64 Ed25519 seed")
	}
	pub, ok := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("the test seed gives no Ed25519 public key")
	}
	return pub, nil
}
