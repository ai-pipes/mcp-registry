// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eecrypto

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/secrettest"
)

var _ domain.MAC = (*ChainMAC)(nil)

func key(b byte) kernel.SecretBytes { return kernel.NewSecretBytes(bytes.Repeat([]byte{b}, 32)) }

// RFC 4231 test case 2 (key "Jefe"): HMAC-SHA256 over prev || data.
func TestSumIsHMACSHA256OverPrevAndData(t *testing.T) {
	m := NewChainMAC(kernel.NewSecretBytes([]byte("Jefe")))
	got := hex.EncodeToString(m.Sum([]byte("what do ya want "), []byte("for nothing?")))
	if got != "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843" {
		t.Fatal(got)
	}
	if !bytes.Equal(m.Sum(nil, []byte("what do ya want for nothing?")), m.Sum([]byte("what do ya want "), []byte("for nothing?"))) {
		t.Fatal("prev and data are concatenated")
	}
}

func TestFingerprint(t *testing.T) {
	a, b := NewChainMAC(key(1)), NewChainMAC(key(2))
	if len(a.Fingerprint()) != 32 || a.Fingerprint() == b.Fingerprint() || a.Fingerprint() != NewChainMAC(key(1)).Fingerprint() {
		t.Fatalf("%s %s", a.Fingerprint(), b.Fingerprint())
	}
	want := hex.EncodeToString(NewChainMAC(key(1)).Sum(nil, []byte("mcp-registry audit chain key v1"))[:16])
	if a.Fingerprint() != want {
		t.Fatalf("%s != %s", a.Fingerprint(), want)
	}
	// Never the key itself.
	if bytes.Contains([]byte(a.Fingerprint()), []byte(hex.EncodeToString(key(1).Reveal())[:16])) {
		t.Fatal("the key shows")
	}
}

func TestSecretCarryingTypesAreUnprintableHoweverHeld(t *testing.T) {
	secrettest.AssertUnprintable(t, "ChainMAC", NewChainMAC(kernel.NewSecretBytes([]byte("top-secret-chain-key-material!!"))), []string{"top-secret-chain-key-material!!"})
	secrettest.AssertUnprintable(t, "WebhookSigner", NewWebhookSigner(kernel.NewSecret("top-secret-webhook-secret!!")), []string{"top-secret-webhook-secret!!"})
}

// RFC 4231 test case 2: the webhook signature is HMAC-SHA256 with the secret's bytes as the key.
func TestWebhookSignerIsHMACSHA256(t *testing.T) {
	got := hex.EncodeToString(NewWebhookSigner(kernel.NewSecret("Jefe")).Sum([]byte("what do ya want for nothing?")))
	if got != "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843" {
		t.Fatal(got)
	}
}
