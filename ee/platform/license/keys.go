// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"crypto/ed25519"
	"encoding/base64"
)

// productionKeys are the issuer's public keys by kid: raw 32-byte Ed25519 keys, base64 (standard).
// A new kid is added here, an old one stays while keys signed with it are in use. The private keys
// are kept outside this repository. Never add a test key here: tests carry their own pair.
var productionKeys = map[string]string{
	"2026-1": "oldogFBDHAEapeybdpGmqN/3n9MvlJSu0MMVOBvy/3E=",
}

// Keys returns the production public keys, a fresh map on each call.
func Keys() map[string]ed25519.PublicKey {
	out := make(map[string]ed25519.PublicKey, len(productionKeys))
	for kid, b64 := range productionKeys {
		out[kid] = mustKey(b64)
	}
	return out
}

// mustKey decodes a built-in key; a bad constant is a programming error.
func mustKey(b64 string) ed25519.PublicKey {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		panic("license: a built-in public key is not a base64 Ed25519 key")
	}
	return ed25519.PublicKey(raw)
}
