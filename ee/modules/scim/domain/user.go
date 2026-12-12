// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// userURN is the core User schema's URN with its separator: a path may carry it as a prefix.
const userURN = "urn:ietf:params:scim:schemas:core:2.0:User:"

// Name is the SCIM User's complex name attribute (the parts the gateway reads).
type Name struct {
	Formatted  string
	GivenName  string
	FamilyName string
}

// Email is one value of the SCIM User's emails.
type Email struct {
	Value   string
	Type    string
	Primary bool
}

// UserResource is the SCIM User as this module keeps it: the attributes the gateway maps (to the
// person's subject, name, email and being enabled) and nothing else. No attribute is a secret.
type UserResource struct {
	UserName    string
	ExternalID  string
	DisplayName string
	Name        Name
	Emails      []Email
	Active      bool
}

// NewUser reads a POST or PUT body: a full resource, so what the body leaves out is empty, active
// is true unless the body says otherwise, and attributes the module does not keep (schemas, id,
// meta, extensions) are ignored. userName is required.
func NewUser(attrs map[string]any) (UserResource, error) {
	return ApplyUserPatch(UserResource{Active: true}, []PatchOp{{Op: opReplace, Value: attrs}})
}

// ApplyUserPatch applies a PATCH request to u and returns the result (u is not changed): add,
// replace and remove in any case, with or without a path, on active (a boolean, or Entra ID's
// "True"/"False"), userName, externalId, displayName, name (and its formatted, givenName and
// familyName) and emails (a whole list, or the entries a `[type eq ...]`/`[value eq ...]` filter
// picks, and their value). A path the module does not keep (an extension's attribute, addresses,
// phone numbers...) is ignored: Entra ID sends them whatever the mapping. A removed or empty
// userName, a removed active and a value of the wrong type are a 400 invalidValue.
func ApplyUserPatch(u UserResource, ops []PatchOp) (UserResource, error) {
	targets, err := targetsOf(ops, userURN)
	if err != nil {
		return u, err
	}
	out := u
	out.Emails = append([]Email(nil), u.Emails...)
	for _, t := range targets {
		if err := out.apply(t); err != nil {
			return u, err
		}
	}
	if strings.TrimSpace(out.UserName) == "" {
		return u, badRequest(ScimTypeInvalidValue, "userName is required")
	}
	if err := checkUserLengths(out); err != nil {
		return u, err
	}
	return out, nil
}

// MaxUserChars bounds each string of a User (userName, externalId, displayName, the name parts
// and each email), counted in characters (code points).
const MaxUserChars = 256

// MaxGroupChars bounds a Group's displayName and externalId, as the core bounds the group names
// of a service account.
const MaxGroupChars = 200

// tooLong is the 400 invalidValue of attr over limit characters, or nil.
func tooLong(attr, value string, limit int) error {
	if utf8.RuneCountInString(value) > limit {
		return badRequest(ScimTypeInvalidValue, attr+" must be at most "+strconv.Itoa(limit)+" characters")
	}
	return nil
}

func checkUserLengths(u UserResource) error {
	for _, f := range []struct{ attr, value string }{
		{"userName", u.UserName},
		{"externalId", u.ExternalID},
		{"displayName", u.DisplayName},
		{"name.formatted", u.Name.Formatted},
		{"name.givenName", u.Name.GivenName},
		{"name.familyName", u.Name.FamilyName},
	} {
		if err := tooLong(f.attr, f.value, MaxUserChars); err != nil {
			return err
		}
	}
	for _, e := range u.Emails {
		if err := tooLong("emails.value", e.Value, MaxUserChars); err != nil {
			return err
		}
	}
	return nil
}

func (u *UserResource) apply(t target) error {
	if t.path.hasFilter {
		if t.path.attr != "emails" {
			return nil
		}
		return u.applyFilteredEmails(t)
	}
	var err error
	switch t.path.attr {
	case "active":
		if t.op == opRemove {
			return badRequest(ScimTypeInvalidValue, "active cannot be removed")
		}
		u.Active, err = boolOf(t.value, "active")
	case "username":
		if t.op == opRemove {
			return badRequest(ScimTypeInvalidValue, "userName is required")
		}
		u.UserName, err = stringOf(t.value, "userName")
	case "externalid":
		u.ExternalID, err = removableString(t, "externalId")
	case "displayname":
		u.DisplayName, err = removableString(t, "displayName")
	case "name":
		err = u.applyName(t)
	case "emails":
		if t.path.sub == "" {
			err = u.applyEmails(t)
		}
	}
	return err
}

// removableString is the new value of an optional string attribute: empty on remove.
func removableString(t target, attr string) (string, error) {
	if t.op == opRemove {
		return "", nil
	}
	return stringOf(t.value, attr)
}

// applyName sets the whole name (replace), merges the parts given (add), clears it (remove), or
// sets one part (a path name.<part>; an unknown part is ignored).
func (u *UserResource) applyName(t target) error {
	if t.path.sub != "" {
		part := u.namePart(t.path.sub)
		if part == nil {
			return nil
		}
		v, err := removableString(t, "name."+t.path.sub)
		*part = v
		return err
	}
	switch t.op {
	case opRemove:
		u.Name = Name{}
		return nil
	case opReplace:
		u.Name = Name{}
	}
	obj, ok := t.value.(map[string]any)
	if !ok {
		return badRequest(ScimTypeInvalidValue, "name must be an object")
	}
	// Each part by its canonical name: the exact spelling wins, else the first other spelling in
	// byte order (fieldKey), so parts given under several spellings apply the same way every time.
	for _, name := range []string{"formatted", "givenName", "familyName"} {
		k, ok := fieldKey(obj, name)
		if !ok {
			continue
		}
		s, err := stringOf(obj[k], "name."+k)
		if err != nil {
			return err
		}
		*u.namePart(strings.ToLower(name)) = s
	}
	return nil
}

func (u *UserResource) namePart(sub string) *string {
	switch sub {
	case "formatted":
		return &u.Name.Formatted
	case "givenname":
		return &u.Name.GivenName
	case "familyname":
		return &u.Name.FamilyName
	}
	return nil
}

// applyEmails replaces the list, appends the values not held yet (add), or removes the values
// given, or all of them when none is given (remove).
func (u *UserResource) applyEmails(t target) error {
	if t.op == opRemove && t.value == nil {
		u.Emails = nil
		return nil
	}
	given, err := emailsOf(t.value)
	if err != nil {
		return err
	}
	switch t.op {
	case opReplace:
		u.Emails = given
	case opAdd:
		for _, e := range given {
			if u.emailIndex(e.Value) < 0 {
				u.Emails = append(u.Emails, e)
			}
		}
	case opRemove:
		for _, e := range given {
			if i := u.emailIndex(e.Value); i >= 0 {
				u.Emails = append(u.Emails[:i], u.Emails[i+1:]...)
			}
		}
		if len(u.Emails) == 0 {
			u.Emails = nil
		}
	}
	return nil
}

// applyFilteredEmails applies an operation to the emails a `[type eq ...]` or `[value eq ...]`
// filter picks: remove drops them (also with a sub-attribute, `emails[type eq "work"].value`: an
// email without its value is not kept); a `.value` path sets their value (or adds an email of that
// type when none matches); no sub-attribute replaces them by the object given (or adds it).
// Another sub-attribute is ignored.
func (u *UserResource) applyFilteredEmails(t target) error {
	vp, err := filterOf(t.path, "type", "value")
	if err != nil {
		return err
	}
	matches := func(e Email) bool {
		if vp.filterAttr == "type" {
			return strings.EqualFold(e.Type, vp.filterValue)
		}
		return strings.EqualFold(e.Value, vp.filterValue)
	}
	if t.op == opRemove {
		kept := u.Emails[:0]
		for _, e := range u.Emails {
			if !matches(e) {
				kept = append(kept, e)
			}
		}
		u.Emails = kept
		if len(u.Emails) == 0 {
			u.Emails = nil
		}
		return nil
	}
	var set func(*Email)
	var added Email
	switch vp.sub {
	case "value":
		v, err := stringOf(t.value, "emails.value")
		if err != nil {
			return err
		}
		set = func(e *Email) { e.Value = v }
		added = Email{Value: v}
		if vp.filterAttr == "type" {
			added.Type = vp.filterValue
		}
	case "":
		obj, ok := t.value.(map[string]any)
		if !ok {
			return badRequest(ScimTypeInvalidValue, "emails must be a list of objects")
		}
		e, err := emailOf(obj)
		if err != nil {
			return err
		}
		set = func(dst *Email) { *dst = e }
		added = e
	default:
		return nil
	}
	found := false
	for i := range u.Emails {
		if matches(u.Emails[i]) {
			set(&u.Emails[i])
			found = true
		}
	}
	if !found {
		u.Emails = append(u.Emails, added)
	}
	return nil
}

func (u *UserResource) emailIndex(value string) int {
	for i, e := range u.Emails {
		if strings.EqualFold(e.Value, value) {
			return i
		}
	}
	return -1
}

func emailsOf(v any) ([]Email, error) {
	objs, err := objectsOf(v, "emails")
	if err != nil {
		return nil, err
	}
	out := make([]Email, 0, len(objs))
	for _, obj := range objs {
		e, err := emailOf(obj)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func emailOf(obj map[string]any) (Email, error) {
	var e Email
	var err error
	if e.Value, err = stringOf(field(obj, "value"), "emails.value"); err != nil {
		return e, err
	}
	if e.Type, err = stringOf(field(obj, "type"), "emails.type"); err != nil {
		return e, err
	}
	if p := field(obj, "primary"); p != nil {
		if e.Primary, err = boolOf(p, "emails.primary"); err != nil {
			return e, err
		}
	}
	return e, nil
}

// SubjectOf is the OIDC subject the resource stands for: its externalId, else its userName.
func SubjectOf(u UserResource) string {
	if s := strings.TrimSpace(u.ExternalID); s != "" {
		return s
	}
	return strings.TrimSpace(u.UserName)
}

// PersonNameOf is the person's name: displayName, else name.formatted, else the given and family
// names, else the userName.
func PersonNameOf(u UserResource) string {
	if s := strings.TrimSpace(u.DisplayName); s != "" {
		return s
	}
	if s := strings.TrimSpace(u.Name.Formatted); s != "" {
		return s
	}
	if s := strings.TrimSpace(strings.TrimSpace(u.Name.GivenName) + " " + strings.TrimSpace(u.Name.FamilyName)); s != "" {
		return s
	}
	return strings.TrimSpace(u.UserName)
}

// EmailOf is the person's email: the primary value, else the first, else empty.
func EmailOf(u UserResource) string {
	for _, e := range u.Emails {
		if e.Primary {
			return e.Value
		}
	}
	if len(u.Emails) > 0 {
		return u.Emails[0].Value
	}
	return ""
}
