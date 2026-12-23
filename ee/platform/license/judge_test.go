// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"fmt"
	"testing"
	"time"
)

func TestJudge(t *testing.T) {
	day := 24 * time.Hour
	c := Claims{Customer: "Acme Corp", IssuedAt: issued, ExpiresAt: expires}
	trial := c
	trial.Trial = true
	cases := []struct {
		name   string
		c      Claims
		err    error
		set    bool
		now    time.Time
		status Status
	}{
		{"not set", Claims{}, nil, false, expires, StatusNone},
		{"not set, whatever the error", Claims{}, ErrMalformed, false, expires, StatusNone},
		{"a parse error", Claims{}, ErrBadSignature, true, issued, StatusInvalid},
		{"before exp", c, nil, true, expires.Add(-time.Second), StatusValid},
		{"at exp", c, nil, true, expires, StatusGrace},
		{"exp + 13 days", c, nil, true, expires.Add(13 * day), StatusGrace},
		{"exp + 14 days", c, nil, true, expires.Add(GracePeriod), StatusExpired},
		{"exp + a year", c, nil, true, expires.AddDate(1, 0, 0), StatusExpired},
		{"a trial before exp", trial, nil, true, expires.Add(-time.Second), StatusValid},
		{"a trial after exp", trial, nil, true, expires, StatusExpired},
	}
	for _, x := range cases {
		t.Run(x.name, func(t *testing.T) {
			if got := Judge(x.c, x.err, x.set, x.now); got != x.status {
				t.Fatalf("%s, want %s", got, x.status)
			}
		})
	}
	if GracePeriod != 14*day {
		t.Fatalf("grace %v", GracePeriod)
	}
}

func TestReasonNamesWhyTheLicenceIsNotValid(t *testing.T) {
	cases := []struct {
		status Status
		err    error
		want   string
	}{
		{StatusValid, nil, ""},
		{StatusGrace, nil, "in_grace"},
		{StatusExpired, nil, "expired"},
		{StatusNone, nil, "not_set"},
		{StatusInvalid, ErrMalformed, "malformed"},
		{StatusInvalid, ErrUnknownKeyID, "unknown_key_id"},
		{StatusInvalid, ErrBadSignature, "bad_signature"},
		{StatusInvalid, ErrUnsupportedVersion, "unsupported_version"},
		{StatusInvalid, fmt.Errorf("wrapped: %w", ErrBadSignature), "bad_signature"},
		{StatusInvalid, fmt.Errorf("something else"), "malformed"},
	}
	for _, c := range cases {
		if got := Reason(c.status, c.err); got != c.want {
			t.Errorf("Reason(%s, %v) = %q, want %q", c.status, c.err, got, c.want)
		}
	}
}

// The grace ends GracePeriod after exp; a trial has none.
func TestGraceEnds(t *testing.T) {
	c := Claims{ExpiresAt: expires}
	if got := c.GraceEndsAt(); !got.Equal(expires.Add(GracePeriod)) {
		t.Fatalf("%v", got)
	}
	c.Trial = true
	if got := c.GraceEndsAt(); !got.Equal(expires) {
		t.Fatalf("trial: %v", got)
	}
}

// Administrators are told 30 days before a paid licence ends and 14 days before a trial does.
func TestExpiresSoon(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		name  string
		trial bool
		now   time.Time
		want  bool
	}{
		{"paid, 30 days and a second", false, expires.Add(-30*day - time.Second), false},
		{"paid, 30 days", false, expires.Add(-30 * day), true},
		{"paid, ended", false, expires, false},
		{"trial, 15 days", true, expires.Add(-15 * day), false},
		{"trial, 14 days", true, expires.Add(-14 * day), true},
	} {
		if got := ExpiresSoon(Claims{ExpiresAt: expires, Trial: c.trial}, c.now); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
