// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestParseAcceptsAKeySignedByAKnownKid(t *testing.T) {
	c, err := Parse(kernel.NewSecret(sign(t, validPayload())), testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	want := Claims{
		KeyID: testKID, Customer: "Acme Corp", Features: []string{"scim", "audit-export"},
		IssuedAt: issued, ExpiresAt: expires,
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("claims %+v\nwant   %+v", c, want)
	}

	// Surrounding white space (a key pasted with its line end) is not part of the key; no features
	// is an empty list; a trial key says so; an offset time is read as the instant it names.
	p := validPayload()
	p.Features, p.Trial, p.EXP = nil, true, "2027-12-01T02:00:00+02:00"
	c, err = Parse(kernel.NewSecret("  "+sign(t, p)+"\n"), testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	if c.Features == nil || len(c.Features) != 0 || !c.Trial || !c.ExpiresAt.Equal(expires) {
		t.Fatalf("claims %+v", c)
	}
}

func TestParseRefusesATamperedPayload(t *testing.T) {
	key := sign(t, validPayload())
	parts := strings.Split(key, ".")
	p := validPayload()
	p.Customer = "Mallory"
	tampered := parts[0] + "." + encode(t, p) + "." + parts[2]
	if _, err := Parse(kernel.NewSecret(tampered), testKeys(t)); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("err %v, want ErrBadSignature", err)
	}

	// A signature by another key under the test kid is refused too.
	_, other, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(kernel.NewSecret(signRaw(other, encode(t, validPayload()))), testKeys(t)); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("err %v, want ErrBadSignature", err)
	}
}

func TestParseRefusesAnUnknownKid(t *testing.T) {
	p := validPayload()
	p.KID = "2099-9"
	if _, err := Parse(kernel.NewSecret(sign(t, p)), testKeys(t)); !errors.Is(err, ErrUnknownKeyID) {
		t.Fatalf("err %v, want ErrUnknownKeyID", err)
	}
	// The production keys do not know the test kid.
	if _, err := Parse(kernel.NewSecret(sign(t, validPayload())), Keys()); !errors.Is(err, ErrUnknownKeyID) {
		t.Fatalf("err %v, want ErrUnknownKeyID", err)
	}
}

func TestParseRefusesGarbage(t *testing.T) {
	_, priv := testPair(t)
	good := sign(t, payloadWithTrailingBits())
	parts := strings.Split(good, ".")
	with := func(edit func(*payload)) string {
		p := validPayload()
		edit(&p)
		return sign(t, p)
	}
	cases := []struct {
		name string
		key  string
		want error
	}{
		{"empty", "", ErrMalformed},
		{"two parts", parts[0] + "." + parts[1], ErrMalformed},
		{"four parts", good + ".x", ErrMalformed},
		{"another prefix", "mrl2." + parts[1] + "." + parts[2], ErrMalformed},
		{"payload not base64url", parts[0] + ".%%%." + parts[2], ErrMalformed},
		{"padded payload", parts[0] + "." + parts[1] + "==." + parts[2], ErrMalformed},
		{"signature not base64url", parts[0] + "." + parts[1] + ".***", ErrMalformed},
		{"short signature", parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString([]byte("short")), ErrMalformed},
		{"payload not JSON", signRaw(priv, base64.RawURLEncoding.EncodeToString([]byte("not json"))), ErrMalformed},
		{"payload a JSON array", signRaw(priv, base64.RawURLEncoding.EncodeToString([]byte("[1]"))), ErrMalformed},
		{"v: 2", with(func(p *payload) { p.V = 2 }), ErrUnsupportedVersion},
		{"no v", signRaw(priv, base64.RawURLEncoding.EncodeToString([]byte(`{"kid":"test"}`))), ErrUnsupportedVersion},
		{"no customer", with(func(p *payload) { p.Customer = " " }), ErrMalformed},
		{"iat not RFC 3339", with(func(p *payload) { p.IAT = "2026-12-01" }), ErrMalformed},
		{"exp not RFC 3339", with(func(p *payload) { p.EXP = "tomorrow" }), ErrMalformed},
		{"exp before iat", with(func(p *payload) { p.EXP = issued.Add(-time.Hour).Format(time.RFC3339) }), ErrMalformed},
		{"an empty feature", with(func(p *payload) { p.Features = []string{"scim", ""} }), ErrMalformed},
		// Non-canonical base64url: trailing bits that are not zero, or a line break inside a part
		// (the lenient decoder would read both as the canonical value).
		{"payload with trailing bits", signRaw(priv, nonCanonical(parts[1])), ErrMalformed},
		{"signature with trailing bits", parts[0] + "." + parts[1] + "." + nonCanonical(parts[2]), ErrMalformed},
		{"signature with a line feed", parts[0] + "." + parts[1] + "." + parts[2][:40] + "\n" + parts[2][40:], ErrMalformed},
		{"signature with a carriage return", parts[0] + "." + parts[1] + "." + parts[2][:40] + "\r" + parts[2][40:], ErrMalformed},
		{"payload with a line feed", signRaw(priv, parts[1][:20]+"\n"+parts[1][20:]), ErrMalformed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(kernel.NewSecret(c.key), testKeys(t))
			if !errors.Is(err, c.want) {
				t.Fatalf("err %v, want %v", err, c.want)
			}
			if c.key != "" && strings.Contains(err.Error(), c.key) {
				t.Fatalf("the error quotes the key: %v", err)
			}
		})
	}
	// An unset secret is no key at all.
	if _, err := Parse(kernel.Secret{}, testKeys(t)); !errors.Is(err, ErrMalformed) {
		t.Fatalf("unset: %v", err)
	}
}

// The errors name the reason, never the key: their texts are fixed.
func TestParseErrorsAreFixedTexts(t *testing.T) {
	for err, text := range map[error]string{
		ErrMalformed: "licence key: malformed", ErrUnknownKeyID: "licence key: unknown key id",
		ErrBadSignature: "licence key: bad signature", ErrUnsupportedVersion: "licence key: unsupported version",
	} {
		if err.Error() != text {
			t.Errorf("%q, want %q", err.Error(), text)
		}
	}
}

// payloadWithTrailingBits is a valid payload whose base64url text has unused trailing bits (its
// JSON's length is no multiple of 3), which nonCanonical needs.
func payloadWithTrailingBits() payload {
	p := validPayload()
	p.Customer += "."
	return p
}

// nonCanonical sets the lowest of the unused trailing bits of an unpadded base64url text (its
// length must not be a multiple of 4): the lenient decoder ignores them, the strict one refuses.
func nonCanonical(s string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := strings.IndexByte(alphabet, s[len(s)-1])
	return s[:len(s)-1] + string(alphabet[last|1])
}

// The helper really produces what the lenient decoder accepts and the strict one refuses.
func TestNonCanonicalIsReadByTheLenientDecoderOnly(t *testing.T) {
	parts := strings.Split(sign(t, payloadWithTrailingBits()), ".")
	for _, p := range parts[1:] {
		nc := nonCanonical(p)
		a, err1 := base64.RawURLEncoding.DecodeString(p)
		b, err2 := base64.RawURLEncoding.DecodeString(nc)
		if nc == p || err1 != nil || err2 != nil || string(a) != string(b) {
			t.Fatalf("%q: lenient %v %v", nc, err1, err2)
		}
		if _, err := base64.RawURLEncoding.Strict().DecodeString(nc); err == nil {
			t.Fatalf("%q: the strict decoder accepts it", nc)
		}
	}
}

// Keys issued for 3.1 and earlier carry a number of seats: it is ignored, whatever it says.
func TestParseIgnoresTheSeatsOfAnOlderKey(t *testing.T) {
	for _, seats := range []any{25, 0, "many"} {
		c, err := Parse(kernel.NewSecret(sign(t, map[string]any{
			"v": 1, "kid": testKID, "customer": "Acme Corp", "seats": seats, "features": []string{"scim"},
			"iat": issued.Format(time.RFC3339), "exp": expires.Format(time.RFC3339), "trial": false,
		})), testKeys(t))
		if err != nil || c.Customer != "Acme Corp" {
			t.Errorf("seats %v: %+v (%v)", seats, c, err)
		}
	}
}
