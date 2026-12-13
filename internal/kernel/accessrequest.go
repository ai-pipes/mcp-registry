package kernel

import (
	"context"
	"slices"
	"strconv"
	"unicode/utf8"
)

// The REST contract's bounds of an access (packages/contracts AccessInput). Lengths are code
// points, as zod 4 counts them.
const (
	maxAccessGroups   = 100
	maxAccessGroupLen = 200
)

// AccessIssue is one breach of the REST contract by an access in a request body: the dotted path
// as zod reports it and the reason.
type AccessIssue struct {
	Path    string
	Message string
}

// Error is "<path>: <reason>", the message of the invalid_request the web form reads.
func (i AccessIssue) Error() string { return i.Path + ": " + i.Message }

// AccessRequestIssues applies the REST contract's limits to an access read from a request body,
// under the dotted path prefix of the member that holds it ("access", "visibility"), in schema
// order: the groups, then the people. Without people the groups are 1..100 (as before people
// existed), with people 0..100; a failed count skips the checks of the elements (zod). Only a
// groups access has limits; an unknown kind is the domain's question (kernel.ParseAccess). The
// catalog and the artifacts modules share this one rule.
func AccessRequestIssues(prefix string, a Access) []AccessIssue {
	if a.Kind != AccessGroups {
		return nil
	}
	var issues []AccessIssue
	add := func(path, message string) {
		issues = append(issues, AccessIssue{Path: prefix + "." + path, Message: message})
	}
	switch n := len(a.Groups); {
	case len(a.Users) == 0 && (n < 1 || n > maxAccessGroups):
		add("groups", "must have 1-"+strconv.Itoa(maxAccessGroups)+" items")
	case n > maxAccessGroups:
		add("groups", "must have at most "+strconv.Itoa(maxAccessGroups)+" items")
	default:
		for i, g := range a.Groups {
			if l := utf8.RuneCountInString(g); l < 1 || l > maxAccessGroupLen {
				add("groups."+strconv.Itoa(i), "must be 1-"+strconv.Itoa(maxAccessGroupLen)+" characters")
			}
		}
	}
	if len(a.Users) > MaxAccessUsers {
		add("users", "must have at most "+strconv.Itoa(MaxAccessUsers)+" items")
	} else {
		for i, u := range a.Users {
			if !IsUserID(u) {
				add("users."+strconv.Itoa(i), "must be a UUID")
			}
		}
	}
	return issues
}

// People answers which user ids name an existing person or service account (identity's).
// Existing returns the subset of ids that exist (any order); an unexpected failure is the error.
type People interface {
	Existing(ctx context.Context, ids []string) ([]string, error)
}

// CheckPeople refuses accesses that name a person who does not exist: invalid_access `unknown
// user <id>` for the first one, in the order of next. Only the people named in none of stored (the
// accesses an edit replaces; none for something new) are looked up, each once and in one call, so
// a person granted earlier never blocks an unrelated edit.
func CheckPeople(ctx context.Context, people People, stored, next []Access) error {
	granted := map[string]bool{}
	for _, a := range stored {
		for _, id := range a.Users {
			granted[id] = true
		}
	}
	var added []string
	for _, a := range next {
		for _, id := range a.Users {
			if !granted[id] && !slices.Contains(added, id) {
				added = append(added, id)
			}
		}
	}
	if len(added) == 0 {
		return nil
	}
	existing, err := people.Existing(ctx, added)
	if err != nil {
		return err
	}
	for _, id := range added {
		if !slices.Contains(existing, id) {
			return NewDomainError(codeInvalidAccess, "unknown user "+id)
		}
	}
	return nil
}
