package infra

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// xorBox is a SecretBox for the tests: it "seals" by a reversible transform with a check byte, so a
// changed byte fails to open as a real AEAD would.
type xorBox struct{ fail bool }

func (b xorBox) Seal(plain string) ([]byte, error) {
	if b.fail {
		return nil, errors.New("seal failed")
	}
	out := []byte{0}
	var sum byte
	for _, c := range []byte(plain) {
		out = append(out, c^0x5a)
		sum += c
	}
	out[0] = sum
	return out, nil
}

func (xorBox) Open(sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", errors.New("short")
	}
	var sum byte
	plain := make([]byte, 0, len(sealed)-1)
	for _, c := range sealed[1:] {
		plain = append(plain, c^0x5a)
		sum += c ^ 0x5a
	}
	if sum != sealed[0] {
		return "", errors.New("tampered")
	}
	return string(plain), nil
}

func TestEnvelopeRoundTripPerPurpose(t *testing.T) {
	e := NewEnvelopes(xorBox{})
	for _, p := range []domain.EnvelopePurpose{domain.PurposeInput, domain.PurposeTask} {
		env, err := e.Seal(p, []byte(`{"x":1}`))
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(env.Reveal(), "+/=") {
			t.Errorf("not base64url without padding: %s", env.Reveal())
		}
		got, ok := e.Open(p, env)
		if !ok || string(got) != `{"x":1}` {
			t.Fatalf("purpose %d: %s %v", p, got, ok)
		}
	}
}

func TestEnvelopeRefusals(t *testing.T) {
	e := NewEnvelopes(xorBox{})
	env, _ := e.Seal(domain.PurposeInput, []byte(`{"x":1}`))
	raw, _ := base64.RawURLEncoding.DecodeString(env.Reveal())
	with := func(f func([]byte)) kernel.Secret {
		b := append([]byte(nil), raw...)
		f(b)
		return kernel.NewSecret(base64.RawURLEncoding.EncodeToString(b))
	}
	cases := map[string]struct {
		p   domain.EnvelopePurpose
		env kernel.Secret
	}{
		"other purpose":   {domain.PurposeTask, env},
		"purpose swapped": {domain.PurposeInput, with(func(b []byte) { b[1] = byte(domain.PurposeTask) })},
		"flipped byte":    {domain.PurposeInput, with(func(b []byte) { b[len(b)-1] ^= 1 })},
		"version 2":       {domain.PurposeInput, with(func(b []byte) { b[0] = 2 })},
		"too long":        {domain.PurposeInput, kernel.NewSecret(strings.Repeat("A", domain.MaxEnvelopeChars+1))},
		"not base64":      {domain.PurposeInput, kernel.NewSecret("!!!")},
		"padded":          {domain.PurposeInput, kernel.NewSecret(env.Reveal() + "=")},
		"short":           {domain.PurposeInput, kernel.NewSecret(base64.RawURLEncoding.EncodeToString([]byte{1, 1}))},
		"empty":           {domain.PurposeInput, kernel.NewSecret("")},
		"unset":           {domain.PurposeInput, kernel.Secret{}},
	}
	for name, c := range cases {
		if _, ok := e.Open(c.p, c.env); ok {
			t.Errorf("%s: opened", name)
		}
	}
	if _, err := NewEnvelopes(xorBox{fail: true}).Seal(domain.PurposeInput, nil); err == nil {
		t.Fatal("a failed seal returned no error")
	}
}

func TestEnvelopeDigest(t *testing.T) {
	sum := sha256.Sum256([]byte("abc"))
	if got := NewEnvelopes(xorBox{}).Digest([]byte("abc")); got != fmt.Sprintf("%x", sum) || len(got) != 64 {
		t.Fatalf("Digest(abc) = %s", got)
	}
}
