package infra

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// SealedEnvelopes is app.Envelopes over the process's SecretBox: an envelope is base64url without
// padding of the version byte, the purpose byte and the box's sealed payload. The two leading bytes
// only route; the payload repeats both inside the seal, where the domain checks them.
type SealedEnvelopes struct {
	box kernel.SecretBox
}

var _ app.Envelopes = SealedEnvelopes{}

// NewEnvelopes is the envelopes sealed with box (with SECRETS_KEY_OLD it also opens the previous
// key's, so a rotation does not cut an exchange short).
func NewEnvelopes(box kernel.SecretBox) SealedEnvelopes { return SealedEnvelopes{box: box} }

// Seal seals payload for p.
func (e SealedEnvelopes) Seal(p domain.EnvelopePurpose, payload []byte) (kernel.Secret, error) {
	sealed, err := e.box.Seal(string(payload))
	if err != nil {
		return kernel.Secret{}, err
	}
	raw := make([]byte, 0, len(sealed)+2)
	raw = append(raw, domain.EnvelopeVersion, byte(p))
	raw = append(raw, sealed...)
	return kernel.NewSecret(base64.RawURLEncoding.EncodeToString(raw)), nil
}

// Open opens an envelope sealed for p.
func (e SealedEnvelopes) Open(p domain.EnvelopePurpose, envelope kernel.Secret) ([]byte, bool) {
	if !envelope.IsSet() {
		return nil, false
	}
	text := envelope.Reveal()
	if len(text) == 0 || len(text) > domain.MaxEnvelopeChars {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(raw) < 3 || raw[0] != domain.EnvelopeVersion || raw[1] != byte(p) {
		return nil, false
	}
	plain, err := e.box.Open(raw[2:])
	if err != nil {
		return nil, false
	}
	return []byte(plain), true
}

// Digest is the SHA-256 of b in lower-case hex.
func (SealedEnvelopes) Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
