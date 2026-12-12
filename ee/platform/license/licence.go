// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"crypto/ed25519"
	"time"
)

// License is the configured key, parsed once. The licence module and every feature extension of
// the edition share one value, so the key is read and verified a single time.
type License struct {
	claims Claims
	err    error
	set    bool
}

// Load parses the configured key against keys. A missing or refused key is no error here: the
// value then allows nothing.
func Load(cfg Config, keys map[string]ed25519.PublicKey) *License {
	c, err := Parse(cfg.Key, keys)
	return &License{claims: c, err: err, set: cfg.Key.IsSet()}
}

// Allows reports whether the licence counts at now (status valid or grace) and lists the feature
// (compared exactly).
func (v *License) Allows(feature string, now time.Time) bool {
	if !Judge(v.claims, v.err, v.set, now).Counts() {
		return false
	}
	for _, f := range v.claims.Features {
		if f == feature {
			return true
		}
	}
	return false
}
