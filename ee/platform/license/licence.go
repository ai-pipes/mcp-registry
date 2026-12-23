// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"crypto/ed25519"
	"slices"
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
	return Judge(v.claims, v.err, v.set, now).Counts() && slices.Contains(v.claims.Features, feature)
}

// Keeps reports whether a feature the customer's security rests on works at now: while Allows
// does, and also after a paid licence lapsed, so that a late payment never leaves a dismissed
// person with access or a gap in the sealed audit log. A trial ends at its expiry.
func (v *License) Keeps(feature string, now time.Time) bool {
	lapsed := Judge(v.claims, v.err, v.set, now) == StatusExpired && !v.claims.Trial
	return v.Allows(feature, now) || lapsed && slices.Contains(v.claims.Features, feature)
}
