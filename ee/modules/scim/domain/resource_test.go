// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "testing"

// aliceUserName is a userName.
const aliceUserName = "alice" + "@" + "example.com"

func TestTheUserRefusalsCarryTheirStatusAndType(t *testing.T) {
	for _, c := range []struct {
		e        Error
		status   int
		scimType string
	}{
		{UserNotFound(), 404, ""},
		{UserNameTaken(), 409, ScimTypeUniqueness},
		{SubjectTaken(), 409, ScimTypeUniqueness},
		{SubjectOfServiceAccount(), 409, ScimTypeUniqueness},
		{SubjectChanged(), 400, ScimTypeMutability},
		{LastAdmin(), 409, ""},
		{BodyTooLarge(), 413, ""},
		{BadRequest(ScimTypeInvalidSyntax, "x"), 400, ScimTypeInvalidSyntax},
	} {
		if c.e.Status != c.status || c.e.ScimType != c.scimType || c.e.Detail == "" {
			t.Errorf("%+v, want %d %q", c.e, c.status, c.scimType)
		}
	}
	if LastAdmin().Detail != "the change would leave no active administrator; fix it in the identity provider" {
		t.Errorf("last admin detail %q", LastAdmin().Detail)
	}
}

func TestIsResourceID(t *testing.T) {
	for id, want := range map[string]bool{
		"0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2f": true,
		"0B8F9C1E-1D2A-4C3B-9E8F-7A6B5C4D3E2F": true,
		"0b8f9c1e1d2a4c3b9e8f7a6b5c4d3e2f":     false,
		"0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2":  false,
		"0b8f9c1e_1d2a-4c3b-9e8f-7a6b5c4d3e2f": false,
		"0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2g": false,
		"":                                     false,
	} {
		if IsResourceID(id) != want {
			t.Errorf("IsResourceID(%q) != %v", id, want)
		}
	}
}

func TestPageOf(t *testing.T) {
	n := func(v int) *int { return &v }
	for _, c := range []struct {
		start, count *int
		want         Page
	}{
		{nil, nil, Page{1, 100}},
		{n(0), n(-5), Page{1, 0}},
		{n(-3), n(500), Page{1, 200}},
		{n(7), n(200), Page{7, 200}},
		{n(2), n(0), Page{2, 0}},
	} {
		if got := PageOf(c.start, c.count); got != c.want {
			t.Errorf("PageOf = %+v, want %+v", got, c.want)
		}
	}
}

func TestUserFilter(t *testing.T) {
	if f, err := UserFilter("  "); f != nil || err != nil {
		t.Errorf("empty: %v %v", f, err)
	}
	f, err := UserFilter(`USERNAME Eq "` + aliceUserName + `"`)
	if err != nil || f.Attr != "userName" || f.Value != aliceUserName {
		t.Errorf("userName: %+v %v", f, err)
	}
	if f, err := UserFilter(`externalId eq "x"`); err != nil || f.Attr != "externalId" {
		t.Errorf("externalId: %+v %v", f, err)
	}
	for _, s := range []string{`displayName eq "x"`, `userName co "x"`, `emails eq "x"`} {
		_, err := UserFilter(s)
		wantSCIMError(t, err, ScimTypeInvalidFilter)
	}
}

func TestNameAfterPatch(t *testing.T) {
	before := UserResource{UserName: aliceUserName, DisplayName: "Alice"}
	with := func(f func(*UserResource)) UserResource {
		u := before
		f(&u)
		return u
	}
	for _, c := range []struct {
		name  string
		after UserResource
		want  string
	}{
		{"nothing", before, "Alice"},
		{"displayName", with(func(u *UserResource) { u.DisplayName = "Alice D" }), "Alice D"},
		{"displayName and parts", with(func(u *UserResource) { u.DisplayName = "Alice D"; u.Name.Formatted = "F" }), "Alice D"},
		{"formatted", with(func(u *UserResource) { u.Name.Formatted = "Alice F" }), "Alice F"},
		{"given and family", with(func(u *UserResource) { u.Name.GivenName = "Al"; u.Name.FamilyName = "Ice" }), "Al Ice"},
		{"blank parts", with(func(u *UserResource) { u.Name.GivenName = " " }), "Alice"},
		{"displayName removed", with(func(u *UserResource) { u.DisplayName = "" }), aliceUserName},
	} {
		if got := NameAfterPatch(before, c.after); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A PATCH of one name part keeps the stored name's other parts: with the parts stored they are
// recomposed, without them (identity keeps the whole name only) the stored name stays.
func TestNameAfterPatchOfOnePart(t *testing.T) {
	ann := UserResource{UserName: aliceUserName, DisplayName: "Ann Lee"}
	family := ann
	family.Name.FamilyName = "Smith"
	if got := NameAfterPatch(ann, family); got != "Ann Lee" {
		t.Errorf("family name alone, no stored parts: %q", got)
	}
	given := ann
	given.Name.GivenName = "Anne"
	if got := NameAfterPatch(ann, given); got != "Ann Lee" {
		t.Errorf("given name alone, no stored parts: %q", got)
	}
	stored := ann
	stored.Name = Name{GivenName: "Ann", FamilyName: "Lee"}
	changed := stored
	changed.Name.FamilyName = "Smith"
	if got := NameAfterPatch(stored, changed); got != "Ann Smith" {
		t.Errorf("family name with stored parts: %q", got)
	}
	both := ann
	both.Name = Name{GivenName: "Ann", FamilyName: "Smith"}
	if got := NameAfterPatch(ann, both); got != "Ann Smith" {
		t.Errorf("both parts: %q", got)
	}
}
