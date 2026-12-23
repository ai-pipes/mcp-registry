// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package license

import (
	"errors"
	"time"
)

// Status is what the licence is worth now.
type Status string

const (
	// StatusNone means no key is configured; the image runs as the core edition.
	StatusNone Status = "none"
	// StatusInvalid means the key does not parse or verify; the image runs as the core edition.
	StatusInvalid Status = "invalid"
	// StatusValid means before exp.
	StatusValid Status = "valid"
	// StatusGrace means after exp, within GracePeriod (never for a trial); the licence still counts.
	StatusGrace Status = "grace"
	// StatusExpired means past the grace (or past exp for a trial). A trial's image then runs as the
	// core edition; a paid licence's keeps the features License.Keeps names.
	StatusExpired Status = "expired"
)

// GracePeriod is how long after exp a (non-trial) licence still counts.
const GracePeriod = 14 * 24 * time.Hour

// How long before exp administrators are told to renew.
const (
	renewalNotice = 30 * 24 * time.Hour
	trialNotice   = 14 * 24 * time.Hour
)

// Judge is the licence's status at now: none without a key (set false), invalid when the key did
// not parse (parseErr), else by the claims' times. Pure.
func Judge(c Claims, parseErr error, set bool, now time.Time) Status {
	switch {
	case !set:
		return StatusNone
	case parseErr != nil:
		return StatusInvalid
	case now.Before(c.ExpiresAt):
		return StatusValid
	case now.Before(c.GraceEndsAt()):
		return StatusGrace
	default:
		return StatusExpired
	}
}

// ExpiresSoon reports whether a licence still before its exp has reached its renewal notice.
func ExpiresSoon(c Claims, now time.Time) bool {
	notice := renewalNotice
	if c.Trial {
		notice = trialNotice
	}
	return now.Before(c.ExpiresAt) && !now.Before(c.ExpiresAt.Add(-notice))
}

// Counts reports whether a licence of this status is in force (valid, or in its grace).
func (s Status) Counts() bool { return s == StatusValid || s == StatusGrace }

// Reason is the machine-readable why of a status that is not valid, for the start-up record and
// the `license` command: not_set, malformed, unknown_key_id, bad_signature, unsupported_version,
// in_grace or expired. Empty for valid. An unknown parse error counts as malformed.
func Reason(s Status, parseErr error) string {
	switch s {
	case StatusValid:
		return ""
	case StatusNone:
		return "not_set"
	case StatusGrace:
		return "in_grace"
	case StatusExpired:
		return "expired"
	}
	switch {
	case errors.Is(parseErr, ErrUnknownKeyID):
		return "unknown_key_id"
	case errors.Is(parseErr, ErrBadSignature):
		return "bad_signature"
	case errors.Is(parseErr, ErrUnsupportedVersion):
		return "unsupported_version"
	default:
		return "malformed"
	}
}
