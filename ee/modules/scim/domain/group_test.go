// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"errors"
	"reflect"
	"testing"
)

func engineering() GroupResource {
	return GroupResource{DisplayName: "Engineering", ExternalID: "grp-1", Members: []string{"u1", "u2"}}
}

// One row per group PATCH shape of Microsoft Entra ID's and Okta's public SCIM documentation, each
// applied to engineering().
func TestApplyGroupPatchTheShapesOfEntraAndOkta(t *testing.T) {
	cases := []struct {
		name       string
		ops        string
		members    []string
		change     MemberChange
		changeName func(g *GroupResource)
	}{
		{
			"entra Add members", `[{"op":"Add","path":"members","value":[{"value":"u3"}]}]`,
			[]string{"u1", "u2", "u3"},
			MemberChange{Add: []string{"u3"}},
			nil,
		},
		{
			"entra Remove a member by the members[value eq] path", `[{"op":"Remove","path":"members[value eq \"u1\"]"}]`,
			[]string{"u2"},
			MemberChange{Remove: []string{"u1"}},
			nil,
		},
		{
			"entra Remove members by value", `[{"op":"Remove","path":"members","value":[{"value":"u2"}]}]`,
			[]string{"u1"},
			MemberChange{Remove: []string{"u2"}},
			nil,
		},
		{
			"entra Replace displayName", `[{"op":"Replace","path":"displayName","value":"Eng"}]`,
			[]string{"u1", "u2"},
			MemberChange{},
			func(g *GroupResource) { g.DisplayName = "Eng" },
		},
		{
			"entra Replace without a path", `[{"op":"Replace","value":{"id":"ignored","displayName":"Eng"}}]`,
			[]string{"u1", "u2"},
			MemberChange{},
			func(g *GroupResource) { g.DisplayName = "Eng" },
		},
		{
			"okta add and remove members in one request", `[{"op":"remove","path":"members[value eq \"u2\"]"},{"op":"add","path":"members","value":[{"value":"u4","display":"dana"}]}]`,
			[]string{"u1", "u4"},
			MemberChange{Add: []string{"u4"}, Remove: []string{"u2"}},
			nil,
		},
		{
			"okta replace members", `[{"op":"replace","path":"members","value":[{"value":"u2"},{"value":"u5"},{"value":"u5"}]}]`,
			[]string{"u2", "u5"},
			MemberChange{Add: []string{"u5"}, Remove: []string{"u1"}},
			nil,
		},
		{
			"okta replace displayName and externalId without a path", `[{"op":"replace","value":{"displayName":"Eng","externalId":"grp-9"}}]`,
			[]string{"u1", "u2"},
			MemberChange{},
			func(g *GroupResource) { g.DisplayName = "Eng"; g.ExternalID = "grp-9" },
		},
		{
			"add without a path adds members", `[{"op":"add","value":{"members":[{"value":"u3"}]}}]`,
			[]string{"u1", "u2", "u3"},
			MemberChange{Add: []string{"u3"}},
			nil,
		},
		{
			"adding a member already there changes nothing", `[{"op":"add","path":"members","value":{"value":"u1"}}]`,
			[]string{"u1", "u2"},
			MemberChange{},
			nil,
		},
		{
			"removing a member and adding it back is no change", `[{"op":"remove","path":"members[value eq \"u1\"]"},{"op":"add","path":"members","value":[{"value":"u1"}]}]`,
			[]string{"u2", "u1"},
			MemberChange{},
			nil,
		},
		{
			"remove every member", `[{"op":"remove","path":"members"}]`,
			nil,
			MemberChange{Remove: []string{"u1", "u2"}},
			nil,
		},
		{
			"remove externalId", `[{"op":"remove","path":"externalId"}]`,
			[]string{"u1", "u2"},
			MemberChange{},
			func(g *GroupResource) { g.ExternalID = "" },
		},
		{
			"the core schema's prefix and any case", `[{"op":"ADD","path":"urn:ietf:params:scim:schemas:core:2.0:Group:MEMBERS","value":[{"value":"u3"}]}]`,
			[]string{"u1", "u2", "u3"},
			MemberChange{Add: []string{"u3"}},
			nil,
		},
		{
			"an unknown attribute is ignored", `[{"op":"replace","path":"description","value":"x"}]`,
			[]string{"u1", "u2"},
			MemberChange{},
			nil,
		},
		{
			"a member sub-attribute is ignored", `[{"op":"replace","path":"members[value eq \"u1\"].display","value":"x"}]`,
			[]string{"u1", "u2"},
			MemberChange{},
			nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := engineering()
			want.Members = c.members
			if c.changeName != nil {
				c.changeName(&want)
			}
			before := engineering()
			got, change, err := ApplyGroupPatch(before, ops(t, c.ops))
			if err != nil {
				t.Fatalf("ApplyGroupPatch: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
			if !reflect.DeepEqual(change, c.change) {
				t.Fatalf("change %+v, want %+v", change, c.change)
			}
			if !reflect.DeepEqual(before, engineering()) {
				t.Fatalf("the input was changed: %+v", before)
			}
		})
	}
}

func TestApplyGroupPatchRefusals(t *testing.T) {
	cases := []struct {
		name, ops, scimType string
	}{
		{"an unknown op", `[{"op":"merge","path":"members","value":[]}]`, ScimTypeInvalidValue},
		{"remove without a path", `[{"op":"Remove"}]`, ScimTypeNoTarget},
		{"no path and no object", `[{"op":"add","value":[{"value":"u3"}]}]`, ScimTypeInvalidValue},
		{"a nested group", `[{"op":"add","path":"members","value":[{"value":"g2","type":"Group"}]}]`, ScimTypeInvalidValue},
		{"a member without a value", `[{"op":"add","path":"members","value":[{"display":"x"}]}]`, ScimTypeInvalidValue},
		{"a member that is not an object", `[{"op":"add","path":"members","value":["u3"]}]`, ScimTypeInvalidValue},
		{"members that are not a list", `[{"op":"add","path":"members","value":"u3"}]`, ScimTypeInvalidValue},
		{"a local: displayName", `[{"op":"replace","path":"displayName","value":"local:admins"}]`, ScimTypeInvalidValue},
		{"a local: externalId", `[{"op":"replace","path":"externalId","value":" LOCAL:admins"}]`, ScimTypeInvalidValue},
		{"an ar: displayName", `[{"op":"replace","path":"displayName","value":"ar:ops"}]`, ScimTypeInvalidValue},
		{"an ar: externalId", `[{"op":"replace","path":"externalId","value":" AR:ops"}]`, ScimTypeInvalidValue},
		{"remove displayName", `[{"op":"remove","path":"displayName"}]`, ScimTypeInvalidValue},
		{"an empty displayName", `[{"op":"replace","path":"displayName","value":""}]`, ScimTypeInvalidValue},
		{"displayName is not a string", `[{"op":"replace","path":"displayName","value":true}]`, ScimTypeInvalidValue},
		{"add through a member filter", `[{"op":"add","path":"members[value eq \"u3\"]","value":[{"value":"u3"}]}]`, ScimTypeInvalidPath},
		{"a member filter on another attribute", `[{"op":"remove","path":"members[display eq \"x\"]"}]`, ScimTypeInvalidPath},
		{"a broken member filter", `[{"op":"remove","path":"members[value eq u1]"}]`, ScimTypeInvalidPath},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := ApplyGroupPatch(engineering(), ops(t, c.ops))
			wantSCIMError(t, err, c.scimType)
		})
	}
}

func TestNewGroupIsAFullReplace(t *testing.T) {
	got, err := NewGroup(attrs(t, `{
		"schemas": ["urn:ietf:params:scim:schemas:core:2.0:Group"],
		"displayName": "Sales",
		"externalId": "8a3f",
		"members": [{"value": "u1", "display": "a"}, {"value": "u2"}]
	}`))
	want := GroupResource{DisplayName: "Sales", ExternalID: "8a3f", Members: []string{"u1", "u2"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
	_, err = NewGroup(attrs(t, `{"externalId":"x"}`))
	wantSCIMError(t, err, ScimTypeInvalidValue)
	_, err = NewGroup(attrs(t, `{"displayName":"local:x"}`))
	wantSCIMError(t, err, ScimTypeInvalidValue)
}

func TestGroupNameOfFollowsTheSource(t *testing.T) {
	g := GroupResource{DisplayName: "Engineering", ExternalID: "0f3c"}
	if n := GroupNameOf(g, GroupNameDisplayName); n != "Engineering" {
		t.Fatalf("displayName source: %q", n)
	}
	if n := GroupNameOf(g, GroupNameExternalID); n != "0f3c" {
		t.Fatalf("externalId source: %q", n)
	}
	if n := GroupNameOf(GroupResource{DisplayName: "Engineering"}, GroupNameExternalID); n != "Engineering" {
		t.Fatalf("externalId source without an externalId: %q", n)
	}
}

func TestANewAgentsRegistryNameIsRefused(t *testing.T) {
	for _, g := range []GroupResource{{DisplayName: "ar:ops"}, {DisplayName: "Ops", ExternalID: " Ar:ops"}} {
		var e Error
		err := CheckEcosystemNames(GroupResource{DisplayName: "Ops"}, g)
		if !errors.As(err, &e) || e.Status != 400 || e.ScimType != ScimTypeInvalidValue ||
			e.Detail != "a group name may not start with ar: (groups of the agents registry)" {
			t.Errorf("%+v: %v", g, err)
		}
	}
	if err := CheckEcosystemNames(GroupResource{}, GroupResource{DisplayName: "arch", ExternalID: "arn:x"}); err != nil {
		t.Errorf("a name that only begins with ar: %v", err)
	}
	stored := GroupResource{DisplayName: " AR:ops", ExternalID: "ar:x"}
	if err := CheckEcosystemNames(stored, GroupResource{DisplayName: "ar:OPS", ExternalID: "AR:x "}); err != nil {
		t.Errorf("a stored ar: name kept as it is: %v", err)
	}
}

// A POST or PUT body is read without the stored Group, so it cannot tell a new ar: name from a
// kept one: the write decides.
func TestNewGroupLeavesTheAgentsRegistrysPrefixToTheWrite(t *testing.T) {
	if _, err := NewGroup(attrs(t, `{"displayName":"ar:ops","externalId":"ar:x"}`)); err != nil {
		t.Fatal(err)
	}
}
