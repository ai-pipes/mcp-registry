package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	// TokenMark starts every API token.
	TokenMark = "sk_"
	// TokenPrefixLength is how much of a token is safe to show in lists.
	TokenPrefixLength = 10
	// MaxTokenLength is the longest string that is looked up as a token.
	MaxTokenLength = 100
	// LastUsedGranularity is how often at most lastUsedAt is refreshed.
	LastUsedGranularity = time.Minute
)

// utf16Len is the length JavaScript's String.length reports.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// LooksLikeToken is a cheap shape check before a token reaches the database.
func LooksLikeToken(token string) bool {
	return utf16Len(token) <= MaxTokenLength && strings.HasPrefix(token, TokenMark)
}

// NewTokenValue marks a random part as a token.
func NewTokenValue(randomPart string) string { return TokenMark + randomPart }

// TokenPrefix is the first 10 UTF-16 code units of a token.
func TokenPrefix(token string) string {
	units := utf16.Encode([]rune(token))
	if len(units) <= TokenPrefixLength {
		return token
	}
	return string(utf16.Decode(units[:TokenPrefixLength]))
}

// DefaultTokenMaxDays is the longest a token lives when API_TOKEN_MAX_DAYS is unset.
const DefaultTokenMaxDays = 90

// RevokedReasonUpgrade is the stored revoked_reason of a token the upgrade to 2.2 revoked.
const RevokedReasonUpgrade = "upgrade"

// RejectReason says why a stored token is refused.
type RejectReason string

const (
	// RejectRevoked is an ordinary revocation (by the owner, an admin, or disabling the person).
	RejectRevoked RejectReason = "revoked"
	// RejectRevokedByUpgrade is a token that worked until the upgrade to 2.2 revoked it.
	RejectRevokedByUpgrade RejectReason = "revoked_by_upgrade"
	// RejectExpired is a token past its expiry.
	RejectExpired RejectReason = "expired"
	// RejectSuspended is a usable token whose owner's access is suspended by a refused sign-in.
	RejectSuspended RejectReason = "suspended"
	// RejectUnknownPerson is a call token for a person who has never signed in here.
	RejectUnknownPerson RejectReason = "unknown_person"
	// RejectLoginTooOld is a usable token whose owner has not signed in within OIDC_MAX_LOGIN_AGE_DAYS.
	RejectLoginTooOld RejectReason = "login_too_old"
)

// TokenState is what decides whether a stored token is usable.
type TokenState struct {
	RevokedAt     *time.Time
	RevokedReason *string
	ExpiresAt     time.Time
}

// TokenUsable decides whether a token works at now: a revocation by the upgrade first, then any
// other revocation, then the expiry (a token is dead at its ExpiresAt).
func TokenUsable(t TokenState, now time.Time) (ok bool, reason RejectReason) {
	switch {
	case t.RevokedReason != nil && *t.RevokedReason == RevokedReasonUpgrade:
		return false, RejectRevokedByUpgrade
	case t.RevokedAt != nil:
		return false, RejectRevoked
	case !now.Before(t.ExpiresAt):
		return false, RejectExpired
	}
	return true, ""
}

// RejectText is what the refusal of a token tells its client. An empty text keeps the generic
// answer (an ordinary revocation is not described, as for an unknown token).
func RejectText(r RejectReason, tokensURL string) string {
	switch r {
	case RejectExpired:
		return "token expired"
	case RejectRevokedByUpgrade:
		return "token revoked by the upgrade to 2.2: create a new one at " + tokensURL
	case RejectSuspended:
		return "access suspended: sign in to the web UI to restore it"
	case RejectUnknownPerson:
		return "the person this token acts for has not signed in to this gateway yet: they sign in to the web UI once"
	case RejectLoginTooOld:
		return "sign in to the web UI to keep your tokens working"
	}
	return ""
}

// LoginTooOld reports whether a person's last sign-in is older than maxAge (an age of exactly
// maxAge is still allowed). maxAge 0 switches the rule off; a person who never signed in is too old.
func LoginTooOld(lastLoginAt *time.Time, now time.Time, maxAge time.Duration) bool {
	if maxAge == 0 {
		return false
	}
	if lastLoginAt == nil {
		return true
	}
	return now.Sub(*lastLoginAt) > maxAge
}

// TokenDaysRange is the one rule for a requested token lifetime: from 1 to maxDays days.
func TokenDaysRange(maxDays int) (lo, hi int) { return 1, maxDays }

// TokenExpiry is when a token issued at now for days days expires; 0 days means maxDays.
func TokenExpiry(now time.Time, days, maxDays int) (time.Time, *Error) {
	if days == 0 {
		days = maxDays
	}
	lo, hi := TokenDaysRange(maxDays)
	if days < lo || days > hi {
		return time.Time{}, Err(CodeInvalidInput, fmt.Sprintf("days must be from %d to %d", lo, hi))
	}
	return now.Add(time.Duration(days) * 24 * time.Hour), nil
}

const (
	// DefaultRotationGrace is how long a rotated token keeps working when no window is given.
	DefaultRotationGrace = 24 * time.Hour
	// MaxRotationGraceHours is the longest window a rotated token may keep working, in hours.
	MaxRotationGraceHours = 720
)

// RotationGraceHoursRange is the one rule for a rotation window: from 0 (the old token stops at
// once) to MaxRotationGraceHours hours.
func RotationGraceHoursRange() (lo, hi int) { return 0, MaxRotationGraceHours }

// CheckRotationGrace refuses a window outside RotationGraceHoursRange.
func CheckRotationGrace(grace time.Duration) *Error {
	lo, hi := RotationGraceHoursRange()
	if grace < time.Duration(lo)*time.Hour || grace > time.Duration(hi)*time.Hour {
		return Err(CodeInvalidInput, fmt.Sprintf("graceHours must be from %d to %d", lo, hi))
	}
	return nil
}

// RotationDeadline is the one rule for the token a rotation replaces: it stops working at
// now+grace, or at its own expiry when that comes first. A rotation never extends a token.
func RotationDeadline(expiresAt, now time.Time, grace time.Duration) time.Time {
	if cut := now.Add(grace); cut.Before(expiresAt) {
		return cut
	}
	return expiresAt
}

// ShouldTouchLastUsed reports whether lastUsedAt is refreshed: when never set or at least a minute old, so reads
// do not become writes.
func ShouldTouchLastUsed(lastUsedAt *time.Time, now time.Time) bool {
	return lastUsedAt == nil || now.Sub(*lastUsedAt) >= LastUsedGranularity
}
