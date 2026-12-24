package domain

import (
	"strings"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Kind tells a person from a service account: a non-human account (a CI job, a bot) that never
// signs in and acts only through its API tokens.
type Kind string

// The two kinds of account. A stored row always has one; the zero value reads as a person.
const (
	KindPerson  Kind = "person"
	KindService Kind = "service"
)

// The limits of a service account's name and groups.
const (
	// ServiceNameMax is the longest name, in characters (code points, as zod counts), after trimming.
	ServiceNameMax = 100
	// ServiceSubPrefix starts the sub of every service account.
	ServiceSubPrefix = "svc-"
	// ServiceSlugMax is the longest slug after the prefix.
	ServiceSlugMax = 50
	// ServiceGroupsMax is the most groups a service account may have.
	ServiceGroupsMax = 50
	// ServiceGroupMaxChars is the longest group name, in characters.
	ServiceGroupMaxChars = 200
)

// ServiceName is the name of a service account as stored: trimmed as JavaScript trims, 1 to 100
// characters. REST (CreateServiceAccountRequest) and the CLI both reach it through
// CreateServiceAccount, so the bound is the same everywhere.
func ServiceName(name string) (string, *Error) {
	name = kernel.JSTrim(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > ServiceNameMax {
		return "", Err(CodeInvalidInput, "service account name must be from 1 to 100 characters")
	}
	return name, nil
}

// ServiceSub derives the sub of a service account from its name: "svc-" and the name in lower
// case with every character outside [a-z0-9] turned into "-", repeated dashes collapsed, leading
// and trailing ones dropped, and the slug cut to 50 characters (a dash the cut leaves at the end is
// dropped too). The sub is predictable, so scripts can name it (`create-token svc-ci-bot`). Only
// an empty slug is refused.
func ServiceSub(name string) (string, *Error) {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			continue
		}
		dash = true
	}
	slug := b.String()
	if len(slug) > ServiceSlugMax {
		slug = strings.TrimRight(slug[:ServiceSlugMax], "-")
	}
	if slug == "" {
		return "", Err(CodeInvalidInput, "service account name must contain a letter or digit")
	}
	return ServiceSubPrefix + slug, nil
}

// ServiceGroups are the groups a service account is given: exactly those listed (no login group is
// added: it only opens sign-in, which a service account never does), each trimmed, without empty
// ones, repeats and names with a reserved prefix (local: and ar:, IsReservedGroup: a local group's
// members are kept in its own table, ar: groups come from the agents registry), in the order given.
// At most 50, each at most 200 characters; never nil.
func ServiceGroups(in []string) ([]string, *Error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, g := range in {
		g = kernel.JSTrim(g)
		if g == "" || seen[g] || IsReservedGroup(g) {
			continue
		}
		if utf8.RuneCountInString(g) > ServiceGroupMaxChars {
			return nil, Err(CodeInvalidInput, "a group name has at most 200 characters")
		}
		seen[g] = true
		out = append(out, g)
	}
	if len(out) > ServiceGroupsMax {
		return nil, Err(CodeInvalidInput, "a service account has at most 50 groups")
	}
	return out, nil
}

// Exempt reports whether the rules about a person's sign-ins do not apply to u: a service account
// never signs in, so neither a refused sign-in's suspension (C2.2) nor the age limit of the last
// sign-in (OIDC_MAX_LOGIN_AGE_DAYS, C2.3) refuses its tokens.
func Exempt(u User) bool { return u.Kind == KindService }

// TakesASeat reports whether u counts against the seats of the enterprise licence: an enabled
// person who has signed in at least once. Service accounts, disabled people and people a directory
// created who never signed in take none (the repository counts by the same rule).
func TakesASeat(u User) bool { return u.Kind != KindService && !u.Disabled && u.LastLoginAt != nil }

// IsServiceAccount reports whether u is a stored service account (nil: nobody).
func IsServiceAccount(u *User) bool { return u != nil && u.Kind == KindService }

// PeopleOf is what the first-start bootstrap counts: the people among users, service accounts left
// out (a server whose only account is a bot still needs its first admin).
func PeopleOf(users []User) []Person {
	out := make([]Person, 0, len(users))
	for _, u := range users {
		if u.Kind == KindService {
			continue
		}
		out = append(out, Person{Sub: u.OIDCSub, Disabled: u.Disabled, CreatedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt})
	}
	return out
}
