// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The licence key comes from the operator's environment or a file and is parsed before anything
// else of the edition runs: whatever it holds, Parse refuses with one of its fixed errors (whose
// text never carries the key) or returns claims that satisfy the documented rules.
func FuzzParse(f *testing.F) {
	valid := sign(f, validPayload())
	sig := strings.LastIndexByte(valid, '.') + 1
	flipped := []byte(valid)
	flipped[sig] ^= 1
	v2 := validPayload()
	v2.V = 2
	for _, seed := range []string{
		valid,
		string(flipped),
		valid[:sig/2] + "\n" + valid[sig/2:],
		sign(f, v2),
		"mrl1.",
		"",
		"mrl1.a.b.c",
	} {
		f.Add(seed)
	}
	keys := testKeys(f)
	sentinels := []error{ErrMalformed, ErrUnsupportedVersion, ErrUnknownKeyID, ErrBadSignature}
	f.Fuzz(func(t *testing.T, key string) {
		c, err := Parse(kernel.NewSecret(key), keys)
		if err != nil {
			// Exactly a fixed error, not one wrapped with more text: anything added could quote the key.
			if !slices.Contains(sentinels, err) {
				t.Fatalf("Parse refused with %q, which is none of its fixed errors", err)
			}
			return
		}
		if c.Customer == "" || c.Seats < 1 || !c.ExpiresAt.After(c.IssuedAt) {
			t.Fatalf("Parse accepted claims that break the rules: customer %q, seats %d, iat %v, exp %v", c.Customer, c.Seats, c.IssuedAt, c.ExpiresAt)
		}
		for _, feature := range c.Features {
			if feature == "" {
				t.Fatalf("Parse accepted an empty feature in %q", c.Features)
			}
		}
	})
}
