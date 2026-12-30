package domain

import (
	"regexp"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// A local group is a group the gateway keeps itself (identity.local_groups), managed by admins
// under /admin/groups and by create-user --group: its members get its name among their groups, as
// if the identity provider had sent it, so server access lists name it like any group. Its name
// always starts with LocalGroupPrefix, and that prefix is reserved: a name with it from the
// provider's claim or among a service account's groups is dropped, so membership comes only from
// the gateway's own table and cannot be forged at the provider.
const (
	// LocalGroupPrefix starts the name of every local group.
	LocalGroupPrefix = "local:"
	// LocalGroupNameMax is the longest name, prefix included.
	LocalGroupNameMax = 100
	// LocalGroupMembersMax is the most members one SetGroupMembers may name.
	LocalGroupMembersMax = 1000
	// KnownGroupsMax is the most names KnownGroups lists.
	KnownGroupsMax = 1000
)

// localGroupShape is the name after the prefix: lower-case words of letters and digits joined by
// single dashes.
var localGroupShape = regexp.MustCompile(`^local:[a-z0-9]+(-[a-z0-9]+)*$`)

// LocalGroupName is the stored name of a local group: trimmed as JavaScript trims, in lower case,
// "local:" followed by lower-case words of letters and digits joined by single dashes, at most 100
// characters in all. Anything else is invalid_input.
func LocalGroupName(raw string) (string, *Error) {
	name := strings.ToLower(kernel.JSTrim(raw))
	if len(name) > LocalGroupNameMax || !localGroupShape.MatchString(name) {
		return "", Err(CodeInvalidInput, "group name must be local:<lowercase-words-with-dashes>")
	}
	return name, nil
}

// IsLocalGroup reports whether name uses the reserved prefix, in any case and with blanks around it
// (so no spelling of it from the provider gets through).
func IsLocalGroup(name string) bool {
	return strings.HasPrefix(strings.ToLower(kernel.JSTrim(name)), LocalGroupPrefix)
}

// IDPGroups are groups from outside the gateway (the provider's claim, a service account's list)
// without the names that use a reserved prefix (local: or ar:), in their order; never nil.
func IDPGroups(groups []string) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		if !IsReservedGroup(g) {
			out = append(out, g)
		}
	}
	return out
}

// ClaimGroups is claims as a sign-in stores and judges them: the reserved names dropped from its
// groups, and no NUL, which Postgres cannot store. A NUL is cut out of the name and the email; a
// group with one is dropped whole, since without it the name would be another group's.
func ClaimGroups(claims OIDCClaims) OIDCClaims {
	claims.Groups = slices.DeleteFunc(IDPGroups(claims.Groups), func(g string) bool { return strings.Contains(g, "\x00") })
	claims.Name = strings.ReplaceAll(claims.Name, "\x00", "")
	if claims.Email != nil {
		email := strings.ReplaceAll(*claims.Email, "\x00", "")
		claims.Email = &email
	}
	return claims
}

// EffectiveGroups are a person's groups: those from the provider (or a service account's own) without
// the reserved names, in their order, then the local groups they are a member of, sorted; without
// repeats and never nil.
func EffectiveGroups(idp, local []string) []string {
	out := make([]string, 0, len(idp)+len(local))
	seen := map[string]bool{}
	add := func(g string) {
		if !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	for _, g := range IDPGroups(idp) {
		add(g)
	}
	sorted := slices.Clone(local)
	slices.Sort(sorted)
	for _, g := range sorted {
		add(g)
	}
	return out
}

// MembershipChange is who a replacement of a group's members adds (in after, not in before) and
// removes (the reverse), each sorted and without repeats; never nil.
func MembershipChange(before, after []string) (added, removed []string) {
	return groupDifference(before, after)
}

// UniqueMembers is the member list of a replacement without repeats, in the order given; at most
// LocalGroupMembersMax (invalid_input past it). Never nil.
func UniqueMembers(ids []string) ([]string, *Error) {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) > LocalGroupMembersMax {
		return nil, Err(CodeInvalidInput, "members: a group has at most 1000 members")
	}
	return out, nil
}
