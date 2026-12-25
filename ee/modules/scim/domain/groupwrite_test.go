// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"errors"
	"reflect"
	"testing"
)

func TestTheGroupRefusalsCarryTheirStatusAndType(t *testing.T) {
	for _, c := range []struct {
		e        Error
		status   int
		scimType string
	}{
		{GroupNotFound(), 404, ""},
		{DisplayNameTaken(), 409, ScimTypeUniqueness},
		{ExternalIDTaken(), 409, ScimTypeUniqueness},
		{UnknownMember(), 400, ScimTypeInvalidValue},
	} {
		if c.e.Status != c.status || c.e.ScimType != c.scimType || c.e.Detail == "" {
			t.Errorf("%+v, want %d %q", c.e, c.status, c.scimType)
		}
	}
	if UnknownMember().Detail != "unknown member" {
		t.Errorf("unknown member detail %q", UnknownMember().Detail)
	}
}

func TestGroupFilterNamesDisplayNameOnly(t *testing.T) {
	f, err := GroupFilter(`DisplayName EQ "Sales"`)
	if err != nil || f == nil || *f != (Filter{Attr: "displayName", Value: "Sales"}) {
		t.Fatalf("got %+v, %v", f, err)
	}
	if f, err := GroupFilter("  "); f != nil || err != nil {
		t.Fatalf("empty: %+v, %v", f, err)
	}
	for _, s := range []string{`userName eq "a"`, `externalId eq "a"`, `displayName co "a"`} {
		_, err := GroupFilter(s)
		var e Error
		if !errors.As(err, &e) || e.Status != 400 || e.ScimType != ScimTypeInvalidFilter {
			t.Errorf("%s: %v", s, err)
		}
	}
}

func TestCheckGroupNameNeedsAnExternalIDWithThatSource(t *testing.T) {
	g := GroupResource{DisplayName: "Sales"}
	if err := CheckGroupName(g, GroupNameDisplayName); err != nil {
		t.Fatalf("displayName source: %v", err)
	}
	if err := CheckGroupName(g, ""); err != nil {
		t.Fatalf("default source: %v", err)
	}
	wantSCIMError(t, CheckGroupName(g, GroupNameExternalID), ScimTypeInvalidValue)
	wantSCIMError(t, CheckGroupName(GroupResource{DisplayName: "Sales", ExternalID: "  "}, GroupNameExternalID), ScimTypeInvalidValue)
	if err := CheckGroupName(GroupResource{DisplayName: "Sales", ExternalID: "0f3c"}, GroupNameExternalID); err != nil {
		t.Fatalf("externalId given: %v", err)
	}
}

func TestChangeBetween(t *testing.T) {
	before := GroupResource{DisplayName: "a", Members: []string{"u1", "u2", "u3"}}
	after := GroupResource{DisplayName: "a", Members: []string{"u3", "u4", "u1"}}
	got := ChangeBetween(before, after)
	if !reflect.DeepEqual(got, MemberChange{Add: []string{"u4"}, Remove: []string{"u2"}}) {
		t.Fatalf("got %+v", got)
	}
	if got := ChangeBetween(before, before); !reflect.DeepEqual(got, MemberChange{}) {
		t.Fatalf("no change: %+v", got)
	}
}

func TestAffectedMembers(t *testing.T) {
	sales := &GroupResource{DisplayName: "Sales", ExternalID: "s-1", Members: []string{"u3", "u1"}}
	cases := []struct {
		name          string
		before, after *GroupResource
		source        string
		want          []string
	}{
		{"a create affects its members", nil, sales, GroupNameDisplayName, []string{"u1", "u3"}},
		{"a delete affects its members", sales, nil, GroupNameDisplayName, []string{"u1", "u3"}},
		{"nothing changed", sales, sales, GroupNameDisplayName, nil},
		{"members added and removed", sales, &GroupResource{DisplayName: "Sales", ExternalID: "s-1", Members: []string{"u1", "u2"}}, GroupNameDisplayName, []string{"u2", "u3"}},
		{"a rename by the name's source affects every member", sales, &GroupResource{DisplayName: "Sales EU", ExternalID: "s-1", Members: []string{"u3", "u1", "u4"}}, GroupNameDisplayName, []string{"u1", "u3", "u4"}},
		{"a rename of the other attribute changes no name", sales, &GroupResource{DisplayName: "Sales EU", ExternalID: "s-1", Members: []string{"u3", "u1"}}, GroupNameExternalID, nil},
		{"a new externalId renames with that source", sales, &GroupResource{DisplayName: "Sales", ExternalID: "s-2", Members: []string{"u3", "u1"}}, GroupNameExternalID, []string{"u1", "u3"}},
		{"removing everyone", sales, &GroupResource{DisplayName: "Sales"}, GroupNameDisplayName, []string{"u1", "u3"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := AffectedMembers(c.before, c.after, c.source); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestGroupNamesAreDistinctAndSorted(t *testing.T) {
	groups := []GroupResource{
		{DisplayName: "Sales", ExternalID: "b"},
		{DisplayName: "Eng", ExternalID: "a"},
		{DisplayName: "Ops"},
		{DisplayName: "Sales2", ExternalID: "b"},
	}
	if got, err := GroupNames(groups, GroupNameDisplayName); err != nil || !reflect.DeepEqual(got, []string{"Eng", "Ops", "Sales", "Sales2"}) {
		t.Fatalf("displayName: %v %v", got, err)
	}
	if got, err := GroupNames(groups, GroupNameExternalID); err != nil || !reflect.DeepEqual(got, []string{"Ops", "a", "b"}) {
		t.Fatalf("externalId: %v %v", got, err)
	}
	if got, err := GroupNames(nil, GroupNameDisplayName); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("none: %#v %v", got, err)
	}
}

// A group that would give its members an empty name is refused (400 invalidValue), never sent.
func TestGroupNamesRefuseAnEmptyName(t *testing.T) {
	for _, g := range []GroupResource{{DisplayName: ""}, {DisplayName: " \t"}, {DisplayName: " ", ExternalID: " "}} {
		for _, source := range []string{GroupNameDisplayName, GroupNameExternalID} {
			_, err := GroupNames([]GroupResource{{DisplayName: "Ops"}, g}, source)
			var e Error
			if !errors.As(err, &e) || e.Status != 400 || e.ScimType != ScimTypeInvalidValue {
				t.Errorf("%+v under %s: %v", g, source, err)
			}
		}
	}
}

// A stored ar: name is left out of a person's set: it gives nothing and fails nothing.
func TestGroupNamesDropTheAgentsRegistrysPrefix(t *testing.T) {
	groups := []GroupResource{{DisplayName: "ar:ops", ExternalID: "o"}, {DisplayName: "Eng", ExternalID: " AR:e"}}
	if got, err := GroupNames(groups, GroupNameDisplayName); err != nil || !reflect.DeepEqual(got, []string{"Eng"}) {
		t.Fatalf("displayName: %v %v", got, err)
	}
	if got, err := GroupNames(groups, GroupNameExternalID); err != nil || !reflect.DeepEqual(got, []string{"o"}) {
		t.Fatalf("externalId: %v %v", got, err)
	}
}
