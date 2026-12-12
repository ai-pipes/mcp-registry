// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "strings"

// The answers about a User resource that are not about one attribute's value.
const (
	// LastAdminDetail is the detail of the 409 of a change that would leave no active admin.
	LastAdminDetail = "the change would leave no active administrator; fix it in the identity provider"
	// ReasonLastAdmin is the reason of the scim.change_refused audit record of that refusal.
	ReasonLastAdmin = "last_admin"
	// ListMax is the most resources a list answers at once (count above it is cut to it).
	ListMax = 200
	// ListDefault is the page size of a list that names no count.
	ListDefault = 100
)

// UserNotFound is the 404 of a User id the module does not hold.
func UserNotFound() Error { return Error{Status: 404, Detail: "user not found"} }

// UserNameTaken is the 409 of a userName another User holds (compared without case).
func UserNameTaken() Error {
	return Error{Status: 409, ScimType: ScimTypeUniqueness, Detail: "userName is already taken"}
}

// SubjectTaken is the 409 of a subject (externalId, else userName) a provisioned User already has.
func SubjectTaken() Error {
	return Error{Status: 409, ScimType: ScimTypeUniqueness, Detail: "a user with this subject (externalId, else userName) already exists"}
}

// SubjectOfServiceAccount is the 409 of a subject that belongs to a service account.
func SubjectOfServiceAccount() Error {
	return Error{Status: 409, ScimType: ScimTypeUniqueness, Detail: "the subject belongs to a service account"}
}

// SubjectChanged is the 400 of a PUT or PATCH that would change the person's subject.
func SubjectChanged() Error {
	return Error{Status: 400, ScimType: ScimTypeMutability, Detail: "the subject (externalId, else userName) cannot change; re-key the person with rekey-user"}
}

// BodyTooLarge is the 413 of a request body over the server's size limit (no scimType).
func BodyTooLarge() Error { return Error{Status: 413, Detail: "request body too large"} }

// LastAdmin is the 409 of a change that would leave no active admin (no scimType).
func LastAdmin() Error { return Error{Status: 409, Detail: LastAdminDetail} }

// IsResourceID reports whether id has the shape of a resource id (a UUID in its text form, any
// case), so an id of another shape is not found without asking the store.
func IsResourceID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", rune(c)) {
				return false
			}
		}
	}
	return true
}

// Page is the window of a list: StartIndex (1-based, at least 1) and Count (0 to ListMax).
type Page struct {
	StartIndex int
	Count      int
}

// PageOf reads startIndex and count as a client sent them (nil = not sent): startIndex below 1 is
// 1 (RFC 7644 section 3.4.2.4), count defaults to ListDefault, below 0 is 0, above ListMax is
// ListMax.
func PageOf(startIndex, count *int) Page {
	p := Page{StartIndex: 1, Count: ListDefault}
	if startIndex != nil && *startIndex > 1 {
		p.StartIndex = *startIndex
	}
	if count != nil {
		p.Count = min(max(*count, 0), ListMax)
	}
	return p
}

// UserFilter is the filter of a Users list: only userName and externalId (eq); displayName and
// anything else is a 400 invalidFilter. An empty filter is nil.
func UserFilter(s string) (*Filter, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	f, err := ParseFilter(s)
	if err != nil {
		return nil, err
	}
	if f.Attr == "displayName" {
		return nil, badRequest(ScimTypeInvalidFilter, "a Users filter may name userName or externalId only")
	}
	return &f, nil
}

// NameAfterPatch is the person's name after a PATCH that turned before into after, where before
// carries the stored name as its displayName (and the name parts when they are stored; the identity
// module keeps the whole name only): a changed displayName wins, else a changed name.formatted,
// else changed given and family names when both are known after the PATCH (sent together, or one
// sent and the other stored), else the stored name. One part alone over a stored name without parts
// keeps that name: the other part cannot be told from it.
func NameAfterPatch(before, after UserResource) string {
	if strings.TrimSpace(after.DisplayName) != "" && after.DisplayName != before.DisplayName {
		return PersonNameOf(after)
	}
	if after.Name != before.Name {
		if f := strings.TrimSpace(after.Name.Formatted); f != "" && after.Name.Formatted != before.Name.Formatted {
			return f
		}
		given, family := strings.TrimSpace(after.Name.GivenName), strings.TrimSpace(after.Name.FamilyName)
		if given != "" && family != "" {
			return given + " " + family
		}
	}
	if strings.TrimSpace(after.DisplayName) != "" {
		return strings.TrimSpace(after.DisplayName)
	}
	return PersonNameOf(after)
}
