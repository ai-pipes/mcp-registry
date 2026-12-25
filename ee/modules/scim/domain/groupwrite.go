// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"sort"
	"strings"
)

// GroupNotFound is the 404 of a Group id the module does not hold.
func GroupNotFound() Error { return Error{Status: 404, Detail: "group not found"} }

// DisplayNameTaken is the 409 of a displayName another Group holds (compared without case).
func DisplayNameTaken() Error {
	return Error{Status: 409, ScimType: ScimTypeUniqueness, Detail: "displayName is already taken"}
}

// ExternalIDTaken is the 409 of an externalId another Group holds (compared without case).
func ExternalIDTaken() Error {
	return Error{Status: 409, ScimType: ScimTypeUniqueness, Detail: "externalId is already taken"}
}

// UnknownMember is the 400 of a member that is not a provisioned User (it names no value).
func UnknownMember() Error { return badRequest(ScimTypeInvalidValue, "unknown member") }

// GroupFilter is the filter of a Groups list: only displayName (eq); anything else is a 400
// invalidFilter. An empty filter is nil.
func GroupFilter(s string) (*Filter, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	f, err := ParseFilter(s)
	if err != nil {
		return nil, err
	}
	if f.Attr != "displayName" {
		return nil, badRequest(ScimTypeInvalidFilter, "a Groups filter may name displayName only")
	}
	return &f, nil
}

// CheckGroupName refuses a group that has no name under the source: with the source externalId
// the group needs an externalId (400 invalidValue), since its members' groups would otherwise
// carry a name of another kind. Any other source (displayName, or "" for the default) needs
// nothing more than the displayName every group has.
func CheckGroupName(g GroupResource, source string) error {
	if source == GroupNameExternalID && strings.TrimSpace(g.ExternalID) == "" {
		return badRequest(ScimTypeInvalidValue, "externalId is required: group names come from externalId")
	}
	return nil
}

// ChangeBetween is the members change that turns before into after: the users of after not in
// before (Add) and those of before not in after (Remove), each in its list's order.
func ChangeBetween(before, after GroupResource) MemberChange {
	return MemberChange{Add: missing(after.Members, before.Members), Remove: missing(before.Members, after.Members)}
}

// AffectedMembers are the users whose group names a write of a group changes, sorted: nil before
// is a create, nil after a delete (every member either way; not both nil); otherwise the members
// that joined or left, and every member when the group's name under source changed (a rename).
func AffectedMembers(before, after *GroupResource, source string) []string {
	var ids []string
	switch {
	case before == nil:
		ids = append(ids, after.Members...)
	case after == nil:
		ids = append(ids, before.Members...)
	default:
		c := ChangeBetween(*before, *after)
		ids = append(append(ids, c.Add...), c.Remove...)
		if GroupNameOf(*before, source) != GroupNameOf(*after, source) {
			ids = append(ids, after.Members...)
		}
	}
	return distinctSorted(ids)
}

// GroupNames are the names the groups give their members under source, distinct and sorted (never
// nil): a person's whole set of directory groups. A group whose name is empty (blank) is a 400
// invalidValue: identity never gets an empty group name. A name starting with ar: (a Group stored
// before the prefix was reserved) is left out, so it never fails the batch it is recomputed into.
func GroupNames(groups []GroupResource, source string) ([]string, error) {
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		n := GroupNameOf(g, source)
		if strings.TrimSpace(n) == "" {
			return nil, badRequest(ScimTypeInvalidValue, "a group of a member has no name")
		}
		if !hasPrefix(n, ecosystemPrefix) {
			names = append(names, n)
		}
	}
	if out := distinctSorted(names); out != nil {
		return out, nil
	}
	return []string{}, nil
}

func distinctSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	s := append([]string(nil), in...)
	sort.Strings(s)
	out := s[:1]
	for _, v := range s[1:] {
		if v != out[len(out)-1] {
			out = append(out, v)
		}
	}
	return out
}
