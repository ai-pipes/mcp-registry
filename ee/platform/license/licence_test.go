// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestAllows(t *testing.T) {
	keys := testKeys(t)
	valid := Load(Config{Key: kernel.NewSecret(sign(t, validPayload()))}, keys)
	unlisted := validPayload()
	unlisted.Features = []string{"audit-export"}
	other := Load(Config{Key: kernel.NewSecret(sign(t, unlisted))}, keys)
	inValid := expires.Add(-time.Hour)
	inGrace := expires.Add(24 * time.Hour)
	past := expires.Add(GracePeriod + time.Hour)
	for _, tc := range []struct {
		name    string
		l       *License
		feature string
		now     time.Time
		want    bool
	}{
		{"valid and listed", valid, "scim", inValid, true},
		{"grace and listed", valid, "scim", inGrace, true},
		{"expired", valid, "scim", past, false},
		{"valid, unlisted", other, "scim", inValid, false},
		{"exact name only", valid, "SCIM", inValid, false},
		{"no key", Load(Config{}, keys), "scim", inValid, false},
		{"invalid key", Load(Config{Key: kernel.NewSecret("mrl1.x.y")}, keys), "scim", inValid, false},
	} {
		if got := tc.l.Allows(tc.feature, tc.now); got != tc.want {
			t.Errorf("%s: Allows = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A paid licence keeps its features after it lapsed; a trial, an unlisted feature and a key that
// does not verify keep nothing.
func TestKeeps(t *testing.T) {
	load := func(change func(*payload)) *License {
		p := validPayload()
		change(&p)
		return Load(Config{Key: kernel.NewSecret(sign(t, p))}, testKeys(t))
	}
	paid := load(func(*payload) {})
	trial := load(func(p *payload) { p.Trial = true })
	past := expires.Add(10 * 365 * 24 * time.Hour)
	for _, tc := range []struct {
		name    string
		l       *License
		feature string
		now     time.Time
		want    bool
	}{
		{"paid, valid", paid, "scim", issued, true},
		{"paid, grace", paid, "scim", expires, true},
		{"paid, lapsed", paid, "scim", past, true},
		{"paid, lapsed, unlisted", paid, "ha", past, false},
		{"trial, valid", trial, "scim", issued, true},
		{"trial, ended", trial, "scim", expires, false},
		{"no key", Load(Config{}, testKeys(t)), "scim", past, false},
		{"invalid key", Load(Config{Key: kernel.NewSecret("mrl1.x.y")}, testKeys(t)), "scim", past, false},
	} {
		if got := tc.l.Keeps(tc.feature, tc.now); got != tc.want {
			t.Errorf("%s: Keeps = %v, want %v", tc.name, got, tc.want)
		}
	}
}
