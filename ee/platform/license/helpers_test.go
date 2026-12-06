// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// testKID names the test-only key pair of testdata/test-seed.b64. It is never in Keys().
const testKID = "test"

// testPair is the key pair the tests sign with: its seed is committed in testdata and used by
// nothing but the tests.
func testPair(t testing.TB) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	raw, err := os.ReadFile("testdata/test-seed.b64")
	if err != nil {
		t.Fatal(err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("test seed: %d bytes (%v)", len(seed), err)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	return priv.Public().(ed25519.PublicKey), priv
}

// testKeys is the key map the tests verify with: the test key alone.
func testKeys(t testing.TB) map[string]ed25519.PublicKey {
	t.Helper()
	pub, _ := testPair(t)
	return map[string]ed25519.PublicKey{testKID: pub}
}

// payload is a licence's claims as the issuing tool writes them.
type payload struct {
	V        int      `json:"v"`
	KID      string   `json:"kid"`
	Customer string   `json:"customer"`
	Seats    int      `json:"seats"`
	Features []string `json:"features"`
	IAT      string   `json:"iat"`
	EXP      string   `json:"exp"`
	Trial    bool     `json:"trial"`
}

var (
	issued  = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	expires = time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC)
)

func validPayload() payload {
	return payload{
		V: 1, KID: testKID, Customer: "Acme Corp", Seats: 25, Features: []string{"scim", "audit-export"},
		IAT: issued.Format(time.RFC3339), EXP: expires.Format(time.RFC3339),
	}
}

// encode is the payload's base64url text.
func encode(t testing.TB, p any) string {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// signRaw signs the given payload text (already encoded) as the issuing tool does.
func signRaw(priv ed25519.PrivateKey, encoded string) string {
	signed := prefix + "." + encoded
	return signed + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(signed)))
}

// sign issues a key for p with the test pair.
func sign(t testing.TB, p any) string {
	t.Helper()
	_, priv := testPair(t)
	return signRaw(priv, encode(t, p))
}
