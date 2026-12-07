// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package license is the enterprise edition's offline licence key (owner decision 6 of 2.5.0):
// `mrl1.<payload>.<sig>`, base64url without padding, the payload a JSON object
// {"v":1,"kid","customer","seats","features","iat","exp","trial"} with RFC 3339 times and the
// signature Ed25519 over the ASCII bytes of `mrl1.<payload>` (the payload as it appears in the
// key). The public keys are built in (keys.go); the private key and the issuing tool are never in
// this repository. Nothing here talks to a network.
package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// prefix is the key format's version marker: the first part of every key.
const prefix = "mrl1"

// The reasons a key is refused. Their texts name the reason, never the key or a part of it.
var (
	ErrMalformed          = errors.New("licence key: malformed")
	ErrUnknownKeyID       = errors.New("licence key: unknown key id")
	ErrBadSignature       = errors.New("licence key: bad signature")
	ErrUnsupportedVersion = errors.New("licence key: unsupported version")
)

// Claims is what a valid key grants: whose it is, how many seats (enabled people who signed in, service
// accounts excluded), which features, from when until when, and whether it is a trial.
type Claims struct {
	KeyID, Customer     string
	Seats               int
	Features            []string
	IssuedAt, ExpiresAt time.Time
	Trial               bool
}

// GraceEndsAt is when the licence stops counting: GracePeriod after ExpiresAt, or ExpiresAt itself
// for a trial (a trial has no grace).
func (c Claims) GraceEndsAt() time.Time {
	if c.Trial {
		return c.ExpiresAt
	}
	return c.ExpiresAt.Add(GracePeriod)
}

// wire is the payload as the issuing tool writes it. V is a pointer so that a missing "v" is not
// read as version 0 by accident: it is an unsupported version too.
type wire struct {
	V        *int     `json:"v"`
	KID      string   `json:"kid"`
	Customer string   `json:"customer"`
	Seats    int      `json:"seats"`
	Features []string `json:"features"`
	IAT      string   `json:"iat"`
	EXP      string   `json:"exp"`
	Trial    bool     `json:"trial"`
}

// Parse reads and verifies a key against keys (kid -> public key). The checks, in order: the
// shape (three parts, the prefix, canonical base64url without padding or line breaks, a 64-byte
// signature, a JSON object),
// the version, the kid, the signature, then the claims themselves (a customer, at least one seat,
// RFC 3339 times with exp after iat, no empty feature). White space around the key is ignored.
// An unset secret is malformed. The error is one of the Err values, never carrying the key.
func Parse(key kernel.Secret, keys map[string]ed25519.PublicKey) (Claims, error) {
	if !key.IsSet() {
		return Claims{}, ErrMalformed
	}
	text := strings.TrimSpace(key.Reveal())
	// Canonical base64url only: the strict decoder refuses trailing bits that are not zero, and a
	// line break inside the key (which even the strict decoder skips) is refused here.
	if strings.ContainsAny(text, "\r\n") {
		return Claims{}, ErrMalformed
	}
	parts := strings.Split(text, ".")
	if len(parts) != 3 || parts[0] != prefix {
		return Claims{}, ErrMalformed
	}
	b64 := base64.RawURLEncoding.Strict()
	body, err := b64.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrMalformed
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Claims{}, ErrMalformed
	}
	var w wire
	if err := json.Unmarshal(body, &w); err != nil {
		return Claims{}, ErrMalformed
	}
	if w.V == nil || *w.V != 1 {
		return Claims{}, ErrUnsupportedVersion
	}
	pub, ok := keys[w.KID]
	if !ok {
		return Claims{}, ErrUnknownKeyID
	}
	if !ed25519.Verify(pub, []byte(prefix+"."+parts[1]), sig) {
		return Claims{}, ErrBadSignature
	}
	return claimsOf(w)
}

// claimsOf checks a signed payload's claims.
func claimsOf(w wire) (Claims, error) {
	iat, err1 := time.Parse(time.RFC3339, w.IAT)
	exp, err2 := time.Parse(time.RFC3339, w.EXP)
	if err1 != nil || err2 != nil || !exp.After(iat) || strings.TrimSpace(w.Customer) == "" || w.Seats < 1 {
		return Claims{}, ErrMalformed
	}
	features := make([]string, 0, len(w.Features))
	for _, f := range w.Features {
		if strings.TrimSpace(f) == "" {
			return Claims{}, ErrMalformed
		}
		features = append(features, f)
	}
	return Claims{
		KeyID: w.KID, Customer: w.Customer, Seats: w.Seats, Features: features,
		IssuedAt: iat.UTC(), ExpiresAt: exp.UTC(), Trial: w.Trial,
	}, nil
}
