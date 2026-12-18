// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package licensetest signs licence keys with the test pair of ee/platform/license (the seed
// committed in its testdata, used by nothing but tests), for the tests of other packages, such as
// the code runner's integration tests. Keys it signs verify only against the test key "test",
// which is never in license.Keys(). No program imports it, and it imports nothing of the
// project, so the tests of any enterprise layer may use it.
package licensetest

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// KeyID names the test pair. It is never in license.Keys().
const KeyID = "test"

// Keys is the key map that verifies what Sign signs: the test key alone.
func Keys(t testing.TB) map[string]ed25519.PublicKey {
	t.Helper()
	pub, ok := key(t).Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("licensetest: not an Ed25519 key")
	}
	return map[string]ed25519.PublicKey{KeyID: pub}
}

// Claims are what a signed key says; its version is 1 and its key id KeyID.
type Claims struct {
	Customer            string
	Seats               int
	Features            []string
	IssuedAt, ExpiresAt time.Time
	Trial               bool
}

// Sign is a licence key for c, signed as the issuing tool signs.
func Sign(t testing.TB, c Claims) string {
	t.Helper()
	claims, err := json.Marshal(map[string]any{
		"v": 1, "kid": KeyID, "customer": c.Customer, "seats": c.Seats, "features": c.Features,
		"iat": c.IssuedAt.UTC().Format(time.RFC3339), "exp": c.ExpiresAt.UTC().Format(time.RFC3339),
		"trial": c.Trial,
	})
	if err != nil {
		t.Fatal(err)
	}
	signed := "mrl1." + base64.RawURLEncoding.EncodeToString(claims)
	sig := ed25519.Sign(key(t), []byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// key is the test pair's private key, from ../testdata/test-seed.b64 next to this file.
func key(t testing.TB) ed25519.PrivateKey {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("licensetest: no source path")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "testdata", "test-seed.b64"))
	if err != nil {
		t.Fatal(err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("licensetest: test seed: %d bytes (%v)", len(seed), err)
	}
	return ed25519.NewKeyFromSeed(seed)
}
