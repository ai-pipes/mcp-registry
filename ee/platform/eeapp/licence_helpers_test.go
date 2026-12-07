// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// testKeys verify the licences testLicence signs: the test pair of ee/platform/license/testdata,
// kid test, never among the built-in keys.
func testKeys(t testing.TB) map[string]ed25519.PublicKey {
	t.Helper()
	return map[string]ed25519.PublicKey{"test": testPrivate(t).Public().(ed25519.PublicKey)}
}

func testPrivate(t testing.TB) ed25519.PrivateKey {
	t.Helper()
	raw, err := os.ReadFile("../license/testdata/test-seed.b64")
	if err != nil {
		t.Fatal(err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("test seed: %d bytes (%v)", len(seed), err)
	}
	return ed25519.NewKeyFromSeed(seed)
}

// testLicence is a key of the test pair granting features until exp; a trial has no grace.
func testLicence(t testing.TB, exp time.Time, trial bool, features ...string) string {
	t.Helper()
	if features == nil {
		features = []string{}
	}
	payload, err := json.Marshal(map[string]any{
		"v": 1, "kid": "test", "customer": "Acme Corp", "seats": 25, "features": features, "trial": trial,
		"iat": exp.Add(-365 * 24 * time.Hour).UTC().Format(time.RFC3339), "exp": exp.UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	signed := "mrl1." + base64.RawURLEncoding.EncodeToString(payload)
	return signed + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(testPrivate(t), []byte(signed)))
}
