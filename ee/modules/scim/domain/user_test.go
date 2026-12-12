// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"reflect"
	"testing"
)

func alice() UserResource {
	return UserResource{
		UserName:    "alice-wonderland",
		ExternalID:  "ext-alice",
		DisplayName: "Alice",
		Name:        Name{Formatted: "Alice Liddell", GivenName: "Alice", FamilyName: "Liddell"},
		Emails:      []Email{{Value: "alice-work-mail", Type: "work", Primary: true}},
		Active:      true,
	}
}

// One row per PATCH shape the identity providers send (Microsoft Entra ID's and Okta's public
// SCIM documentation), each applied to alice().
func TestApplyUserPatchTheShapesOfEntraAndOkta(t *testing.T) {
	cases := []struct {
		name string
		ops  string
		want func(u *UserResource)
	}{
		{
			"entra Replace active with the string False", `[{"op":"Replace","path":"active","value":"False"}]`,
			func(u *UserResource) { u.Active = false },
		},
		{
			"entra Replace active with the string True", `[{"op":"Replace","path":"active","value":"True"}]`,
			nil,
		},
		{
			"entra Replace without a path, active as a string", `[{"op":"Replace","value":{"active":"False"}}]`,
			func(u *UserResource) { u.Active = false },
		},
		{
			"entra Add without a path and a value object", `[{"op":"Add","value":{"displayName":"x"}}]`,
			func(u *UserResource) { u.DisplayName = "x" },
		},
		{
			"entra Replace userName", `[{"op":"Replace","path":"userName","value":"alice-renamed"}]`,
			func(u *UserResource) { u.UserName = "alice-renamed" },
		},
		{
			"entra Add externalId", `[{"op":"Add","path":"externalId","value":"0f3c"}]`,
			func(u *UserResource) { u.ExternalID = "0f3c" },
		},
		{
			"entra Replace the work email's value and the family name", `[{"op":"Replace","path":"emails[type eq \"work\"].value","value":"alice-new-mail"},{"op":"Replace","path":"name.familyName","value":"Pleasance"}]`,
			func(u *UserResource) { u.Emails[0].Value = "alice-new-mail"; u.Name.FamilyName = "Pleasance" },
		},
		{
			"entra Add a name sub-attribute with the core schema's prefix", `[{"op":"Add","path":"urn:ietf:params:scim:schemas:core:2.0:User:name.givenName","value":"Al"}]`,
			func(u *UserResource) { u.Name.GivenName = "Al" },
		},
		{
			"entra Add an enterprise extension attribute (ignored)", `[{"op":"Add","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department","value":"Sales"}]`,
			nil,
		},
		{
			"entra Add an address (ignored)", `[{"op":"Add","path":"addresses[type eq \"work\"].formatted","value":"1 Main St"}]`,
			nil,
		},
		{
			"entra Replace without a path, the extension as an object (ignored)", `[{"op":"Replace","value":{"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User":{"department":"Sales"},"displayName":"A."}}]`,
			func(u *UserResource) { u.DisplayName = "A." },
		},
		{
			"okta replace without a path, active false", `[{"op":"replace","value":{"active":false}}]`,
			func(u *UserResource) { u.Active = false },
		},
		{
			"okta replace active true", `[{"op":"replace","path":"active","value":true}]`,
			nil,
		},
		{
			"okta replace the profile without a path", `[{"op":"replace","value":{"userName":"ann-lee","name":{"givenName":"Ann","familyName":"Lee"}}}]`,
			func(u *UserResource) {
				u.UserName = "ann-lee"
				u.Name = Name{GivenName: "Ann", FamilyName: "Lee"}
			},
		},
		{
			"add name merges the sub-attributes", `[{"op":"add","path":"name","value":{"givenName":"Ali"}}]`,
			func(u *UserResource) { u.Name.GivenName = "Ali" },
		},
		{
			"replace name.formatted", `[{"op":"replace","path":"name.formatted","value":"A. Liddell"}]`,
			func(u *UserResource) { u.Name.Formatted = "A. Liddell" },
		},
		{
			"remove name and displayName and externalId", `[{"op":"remove","path":"name"},{"op":"remove","path":"displayName"},{"op":"remove","path":"externalId"}]`,
			func(u *UserResource) { u.Name = Name{}; u.DisplayName = ""; u.ExternalID = "" },
		},
		{
			"an unknown name sub-attribute is ignored", `[{"op":"replace","path":"name.honorificPrefix","value":"Dr"}]`,
			nil,
		},
		{
			"add an email appends it", `[{"op":"add","path":"emails","value":[{"value":"alice-home-mail","type":"home"}]}]`,
			func(u *UserResource) { u.Emails = append(u.Emails, Email{Value: "alice-home-mail", Type: "home"}) },
		},
		{
			"add an email already there changes nothing", `[{"op":"add","path":"emails","value":{"value":"ALICE-WORK-MAIL"}}]`,
			nil,
		},
		{
			"replace emails replaces the list", `[{"op":"replace","path":"emails","value":[{"value":"only-mail","primary":true}]}]`,
			func(u *UserResource) { u.Emails = []Email{{Value: "only-mail", Primary: true}} },
		},
		{
			"replace the value of an email type not held adds it", `[{"op":"replace","path":"emails[type eq \"home\"].value","value":"alice-home-mail"}]`,
			func(u *UserResource) { u.Emails = append(u.Emails, Email{Value: "alice-home-mail", Type: "home"}) },
		},
		{
			"replace a filtered email with an object", `[{"op":"replace","path":"emails[value eq \"alice-work-mail\"]","value":{"value":"alice-moved-mail","type":"work","primary":true}}]`,
			func(u *UserResource) { u.Emails = []Email{{Value: "alice-moved-mail", Type: "work", Primary: true}} },
		},
		{
			"remove the work email", `[{"op":"remove","path":"emails[type eq \"work\"]"}]`,
			func(u *UserResource) { u.Emails = nil },
		},
		{
			"remove an email by value", `[{"op":"remove","path":"emails","value":[{"value":"alice-work-mail"}]}]`,
			func(u *UserResource) { u.Emails = nil },
		},
		{
			"remove every email", `[{"op":"remove","path":"emails"}]`,
			func(u *UserResource) { u.Emails = nil },
		},
		{
			"an unknown email sub-attribute is ignored", `[{"op":"replace","path":"emails[type eq \"work\"].display","value":"x"}]`,
			nil,
		},
		{
			"a null string value clears it", `[{"op":"replace","path":"displayName","value":null}]`,
			func(u *UserResource) { u.DisplayName = "" },
		},
		{
			"attribute names in any case", `[{"op":"REPLACE","path":"DISPLAYNAME","value":"B"}]`,
			func(u *UserResource) { u.DisplayName = "B" },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := alice()
			want.Emails = append([]Email(nil), want.Emails...)
			if c.want != nil {
				c.want(&want)
			}
			before := alice()
			got, err := ApplyUserPatch(before, ops(t, c.ops))
			if err != nil {
				t.Fatalf("ApplyUserPatch: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got  %+v\nwant %+v", got, want)
			}
			if !reflect.DeepEqual(before, alice()) {
				t.Fatalf("the input was changed: %+v", before)
			}
		})
	}
}

func TestApplyUserPatchRefusals(t *testing.T) {
	cases := []struct {
		name, ops, scimType string
	}{
		{"an unknown op", `[{"op":"update","path":"active","value":false}]`, ScimTypeInvalidValue},
		{"remove without a path", `[{"op":"remove"}]`, ScimTypeNoTarget},
		{"no path and no object", `[{"op":"replace","value":"x"}]`, ScimTypeInvalidValue},
		{"active is not a boolean", `[{"op":"replace","path":"active","value":"yes"}]`, ScimTypeInvalidValue},
		{"active is a number", `[{"op":"replace","path":"active","value":1}]`, ScimTypeInvalidValue},
		{"remove active", `[{"op":"remove","path":"active"}]`, ScimTypeInvalidValue},
		{"userName is not a string", `[{"op":"replace","path":"userName","value":7}]`, ScimTypeInvalidValue},
		{"remove userName", `[{"op":"remove","path":"userName"}]`, ScimTypeInvalidValue},
		{"an empty userName", `[{"op":"replace","path":"userName","value":"  "}]`, ScimTypeInvalidValue},
		{"name is not an object", `[{"op":"replace","path":"name","value":"Alice"}]`, ScimTypeInvalidValue},
		{"a name part is not a string", `[{"op":"replace","path":"name","value":{"givenName":1}}]`, ScimTypeInvalidValue},
		{"emails is not a list of objects", `[{"op":"replace","path":"emails","value":["a-mail"]}]`, ScimTypeInvalidValue},
		{"an email value is not a string", `[{"op":"add","path":"emails","value":[{"value":1}]}]`, ScimTypeInvalidValue},
		{"an email primary is not a boolean", `[{"op":"add","path":"emails","value":[{"value":"a@b","primary":"maybe"}]}]`, ScimTypeInvalidValue},
		{"an unclosed filter", `[{"op":"remove","path":"emails[type eq \"work\""}]`, ScimTypeInvalidPath},
		{"text after the filter", `[{"op":"remove","path":"emails[type eq \"work\"]x"}]`, ScimTypeInvalidPath},
		{"a filter that is not an equality", `[{"op":"remove","path":"emails[type co \"w\"]"}]`, ScimTypeInvalidPath},
		{"a filter on another sub-attribute", `[{"op":"remove","path":"emails[display eq \"w\"]"}]`, ScimTypeInvalidPath},
		{"a filtered email value that is not a string", `[{"op":"replace","path":"emails[type eq \"work\"].value","value":1}]`, ScimTypeInvalidValue},
		{"a filtered email replaced by a non-object", `[{"op":"replace","path":"emails[type eq \"work\"]","value":"x"}]`, ScimTypeInvalidValue},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ApplyUserPatch(alice(), ops(t, c.ops))
			wantSCIMError(t, err, c.scimType)
		})
	}
}

// Okta's PUT replaces the whole resource: what the body leaves out is cleared, active defaults to
// true when absent, and the read-only attributes (schemas, id, meta) are ignored.
func TestNewUserIsAFullReplace(t *testing.T) {
	got, err := NewUser(attrs(t, `{
		"schemas": ["urn:ietf:params:scim:schemas:core:2.0:User"],
		"id": "e9e30dba-f08f-4109-8486-d5c6a331660a",
		"userName": "test-user",
		"name": {"givenName": "Test", "familyName": "User"},
		"emails": [{"primary": true, "value": "test-user-mail", "type": "work"}],
		"active": true,
		"externalId": "00u1abcd",
		"meta": {"resourceType": "User"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := UserResource{
		UserName:   "test-user",
		ExternalID: "00u1abcd",
		Name:       Name{GivenName: "Test", FamilyName: "User"},
		Emails:     []Email{{Value: "test-user-mail", Type: "work", Primary: true}},
		Active:     true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	inactive, err := NewUser(attrs(t, `{"userName":"b","active":"False"}`))
	if err != nil || inactive.Active {
		t.Fatalf("active False: %+v, %v", inactive, err)
	}
	defaulted, err := NewUser(attrs(t, `{"userName":"c"}`))
	if err != nil || !defaulted.Active {
		t.Fatalf("active absent: %+v, %v", defaulted, err)
	}
	_, err = NewUser(attrs(t, `{"displayName":"no user name"}`))
	wantSCIMError(t, err, ScimTypeInvalidValue)
	_, err = NewUser(attrs(t, `{"userName":"d","active":"maybe"}`))
	wantSCIMError(t, err, ScimTypeInvalidValue)
}

func TestSubjectOfIsTheExternalIDElseTheUserName(t *testing.T) {
	if s := SubjectOf(UserResource{UserName: "u", ExternalID: "e"}); s != "e" {
		t.Fatalf("SubjectOf = %q, want e", s)
	}
	if s := SubjectOf(UserResource{UserName: "u", ExternalID: "  "}); s != "u" {
		t.Fatalf("SubjectOf = %q, want u", s)
	}
}

func TestPersonNameOf(t *testing.T) {
	cases := []struct {
		u    UserResource
		want string
	}{
		{UserResource{DisplayName: "D", Name: Name{Formatted: "F", GivenName: "G"}}, "D"},
		{UserResource{Name: Name{Formatted: "F", GivenName: "G"}}, "F"},
		{UserResource{Name: Name{GivenName: "G", FamilyName: "H"}}, "G H"},
		{UserResource{Name: Name{FamilyName: "H"}}, "H"},
		{UserResource{UserName: "u"}, "u"},
	}
	for _, c := range cases {
		if got := PersonNameOf(c.u); got != c.want {
			t.Errorf("PersonNameOf(%+v) = %q, want %q", c.u, got, c.want)
		}
	}
}

func TestEmailOfIsThePrimaryElseTheFirst(t *testing.T) {
	if e := EmailOf(UserResource{Emails: []Email{{Value: "a"}, {Value: "b", Primary: true}}}); e != "b" {
		t.Fatalf("EmailOf = %q, want b", e)
	}
	if e := EmailOf(UserResource{Emails: []Email{{Value: "a"}, {Value: "b"}}}); e != "a" {
		t.Fatalf("EmailOf = %q, want a", e)
	}
	if e := EmailOf(UserResource{}); e != "" {
		t.Fatalf("EmailOf = %q, want empty", e)
	}
}

// A name part given under several spellings applies the same way every time: the exact
// canonical spelling wins, else the first of the others in byte order.
func TestApplyNameIsDeterministicForKeysThatDifferOnlyInCase(t *testing.T) {
	for range 50 {
		for value, want := range map[string]string{
			`{"givenname":"B","givenName":"A","GIVENNAME":"C"}`: "A",
			`{"givenname":"B","GIVENNAME":"C"}`:                 "C",
		} {
			got, err := ApplyUserPatch(alice(), ops(t, `[{"op":"Replace","path":"name","value":`+value+`}]`))
			if err != nil {
				t.Fatal(err)
			}
			if got.Name.GivenName != want {
				t.Fatalf("%s: given name %q, want %q", value, got.Name.GivenName, want)
			}
		}
	}
}

// field reads a key in any case: the exact name wins, else the first matching key in byte order.
func TestFieldPrefersTheExactNameThenByteOrder(t *testing.T) {
	for range 50 {
		if got := field(map[string]any{"Value": "a", "value": "b", "VALUE": "c"}, "value"); got != "b" {
			t.Fatalf("exact: %v", got)
		}
		if got := field(map[string]any{"Value": "a", "VALUE": "c", "vALUE": "d"}, "value"); got != "c" {
			t.Fatalf("byte order: %v", got)
		}
		if got := field(map[string]any{"type": "work"}, "value"); got != nil {
			t.Fatalf("absent: %v", got)
		}
	}
}

// A remove whose path filters the emails and names a sub-attribute removes the whole email the
// filter picks: an email without its value means nothing, so the module keeps no such entry.
func TestRemovingAFilteredEmailsSubAttributeDropsTheWholeEmail(t *testing.T) {
	u := alice()
	u.Emails = append(u.Emails, Email{Value: "alice-home-mail", Type: "home"})
	got, err := ApplyUserPatch(u, ops(t, `[{"op":"remove","path":"emails[type eq \"work\"].value"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []Email{{Value: "alice-home-mail", Type: "home"}}; !reflect.DeepEqual(got.Emails, want) {
		t.Fatalf("emails %+v, want %+v", got.Emails, want)
	}
}
