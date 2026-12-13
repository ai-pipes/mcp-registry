package domain

import (
	"fmt"
	"regexp"
)

const maxSlugLength = 64

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// reservedSlugs are the web UI's new-artifact pages (/skills/new, /folders/new, ...): no new
// artifact or folder may be called that. Only creation checks it (IsReservedSlug); ParseSlug
// stays permissive, so an artifact stored with such a slug before the reservation can still be
// loaded, archived and indexed.
var reservedSlugs = map[string]bool{"new": true}

// ParseSlug checks an artifact's or folder's slug: kebab-case, 1-64 characters.
func ParseSlug(raw string) (string, error) {
	if len(raw) < 1 || len(raw) > maxSlugLength || !slugPattern.MatchString(raw) {
		return "", newError(CodeInvalidSlug, fmt.Sprintf("slug must be kebab-case, 1-%d characters", maxSlugLength))
	}
	return raw, nil
}

// IsReservedSlug reports whether creation must refuse the slug.
func IsReservedSlug(s string) bool { return reservedSlugs[s] }
