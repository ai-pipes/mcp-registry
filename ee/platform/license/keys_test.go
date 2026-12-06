// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"crypto/ed25519"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/secrettest"
)

// The owner's public key (decision 6 of 2.5.0) decodes to an Ed25519 public key, and the
// production map holds it alone: never the test pair.
func TestTheProductionKeysAreTheOwners(t *testing.T) {
	keys := Keys()
	if len(keys) != 1 {
		t.Fatalf("%d keys, want 1", len(keys))
	}
	k, ok := keys["2026-1"]
	if !ok || len(k) != ed25519.PublicKeySize {
		t.Fatalf("kid 2026-1: present %v, %d bytes", ok, len(k))
	}
	pub, _ := testPair(t)
	for kid, k := range keys {
		if kid == testKID || k.Equal(pub) {
			t.Fatalf("the production keys hold the test key (kid %q)", kid)
		}
	}
	// Each call is a fresh map: a caller cannot change the next one.
	delete(keys, "2026-1")
	if len(Keys()) != 1 {
		t.Fatal("Keys shares its map")
	}
}

func TestMustKeyPanicsOnABadConstant(t *testing.T) {
	for _, bad := range []string{"not base64!", "AAAA"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%q: no panic", bad)
				}
			}()
			mustKey(bad)
		}()
	}
}

func TestSecretCarryingTypesAreUnprintableHoweverHeld(t *testing.T) {
	key := sign(t, validPayload())
	secrettest.AssertUnprintable(t, "Config", Config{Key: kernel.NewSecret(key)}, secrettest.Strings(t, key))
}
