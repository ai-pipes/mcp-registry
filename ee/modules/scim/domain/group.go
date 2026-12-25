// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "strings"

// groupURN is the core Group schema's URN with its separator: a path may carry it as a prefix.
const groupURN = "urn:ietf:params:scim:schemas:core:2.0:Group:"

// The values of SCIM_GROUP_NAME: which attribute of a SCIM Group is the group name written into
// its members' groups.
const (
	GroupNameDisplayName = "displayName"
	GroupNameExternalID  = "externalId"
)

// The group name prefixes identity reserves, never a directory's: localPrefix marks the gateway's
// own groups (identity's local groups), ecosystemPrefix the groups of the agents registry.
const (
	localPrefix     = "local:"
	ecosystemPrefix = "ar:"
)

// GroupResource is the SCIM Group as this module keeps it: its names and its members' user ids
// (the SCIM ids of Users), in the order they were added.
type GroupResource struct {
	DisplayName string
	ExternalID  string
	Members     []string
}

// MemberChange is what a PATCH did to a group's members against the group before it: the user ids
// that joined and those that left, each in the order of the members lists.
type MemberChange struct {
	Add    []string
	Remove []string
}

// NewGroup reads a POST or PUT body: a full resource (what the body leaves out is empty;
// attributes the module does not keep are ignored). displayName is required. CheckEcosystemNames
// is left to the write, which knows the stored Group.
func NewGroup(attrs map[string]any) (GroupResource, error) {
	return patched(GroupResource{}, []PatchOp{{Op: opReplace, Value: attrs}})
}

// ApplyGroupPatch applies a PATCH request to g and returns the result and the members change (g is
// not changed): add, replace and remove in any case, with or without a path, on displayName,
// externalId and members (add appends the users not in the group yet, replace sets the list,
// remove takes the users given, every member without a value, or the one Entra ID's
// `members[value eq "<id>"]` path names). Members are Users: a member of type Group is a 400
// invalidValue (no nested groups). Other attributes are ignored. A removed or empty displayName
// and a result CheckGroup or CheckEcosystemNames (against g) refuses are a 400 invalidValue.
func ApplyGroupPatch(g GroupResource, ops []PatchOp) (GroupResource, MemberChange, error) {
	out, err := patched(g, ops)
	if err == nil {
		err = CheckEcosystemNames(g, out)
	}
	if err != nil {
		return g, MemberChange{}, err
	}
	return out, MemberChange{Add: missing(out.Members, g.Members), Remove: missing(g.Members, out.Members)}, nil
}

// patched is g with the operations applied, refused as CheckGroup refuses it.
func patched(g GroupResource, ops []PatchOp) (GroupResource, error) {
	targets, err := targetsOf(ops, groupURN)
	if err != nil {
		return g, err
	}
	out := g
	out.Members = append([]string(nil), g.Members...)
	for _, t := range targets {
		if err := out.apply(t); err != nil {
			return g, err
		}
	}
	if err := CheckGroup(out); err != nil {
		return g, err
	}
	if len(out.Members) == 0 {
		out.Members = nil
	}
	return out, nil
}

func (g *GroupResource) apply(t target) error {
	if t.path.hasFilter {
		if t.path.attr != "members" {
			return nil
		}
		return g.removeFilteredMember(t)
	}
	var err error
	switch t.path.attr {
	case "displayname":
		if t.op == opRemove {
			return badRequest(ScimTypeInvalidValue, "displayName is required")
		}
		g.DisplayName, err = stringOf(t.value, "displayName")
	case "externalid":
		g.ExternalID, err = removableString(t, "externalId")
	case "members":
		if t.path.sub == "" {
			err = g.applyMembers(t)
		}
	}
	return err
}

// applyMembers replaces the list, appends the users not in it (add), or removes the users given,
// or every member when none is given (remove).
func (g *GroupResource) applyMembers(t target) error {
	if t.op == opRemove && t.value == nil {
		g.Members = nil
		return nil
	}
	ids, err := memberIDsOf(t.value)
	if err != nil {
		return err
	}
	switch t.op {
	case opReplace:
		g.Members = nil
		g.add(ids)
	case opAdd:
		g.add(ids)
	case opRemove:
		g.remove(ids...)
	}
	return nil
}

// removeFilteredMember applies Entra ID's `members[value eq "<id>"]` path: only remove, only on
// value; a sub-attribute of the member (display) is ignored.
func (g *GroupResource) removeFilteredMember(t target) error {
	vp, err := filterOf(t.path, "value")
	if err != nil {
		return err
	}
	if vp.sub != "" {
		return nil
	}
	if t.op != opRemove {
		return badRequest(ScimTypeInvalidPath, "members are added and replaced through the path members")
	}
	g.remove(vp.filterValue)
	return nil
}

func (g *GroupResource) add(ids []string) {
	for _, id := range ids {
		if indexOf(g.Members, id) < 0 {
			g.Members = append(g.Members, id)
		}
	}
}

func (g *GroupResource) remove(ids ...string) {
	for _, id := range ids {
		if i := indexOf(g.Members, id); i >= 0 {
			g.Members = append(g.Members[:i], g.Members[i+1:]...)
		}
	}
}

// CheckGroup refuses a Group without a displayName, whose displayName or externalId starts with
// local: (the gateway's own groups) or is over MaxGroupChars characters, each a 400 invalidValue.
// The ar: prefix is CheckEcosystemNames's: it depends on the Group as stored.
func CheckGroup(g GroupResource) error {
	if strings.TrimSpace(g.DisplayName) == "" {
		return badRequest(ScimTypeInvalidValue, "displayName is required")
	}
	if hasPrefix(g.DisplayName, localPrefix) || hasPrefix(g.ExternalID, localPrefix) {
		return badRequest(ScimTypeInvalidValue, "a group name may not start with local: (the gateway's own groups)")
	}
	if err := tooLong("displayName", g.DisplayName, MaxGroupChars); err != nil {
		return err
	}
	return tooLong("externalId", g.ExternalID, MaxGroupChars)
}

// CheckEcosystemNames refuses a write that brings in a displayName or externalId starting with ar:
// (groups of the agents registry), a 400 invalidValue; before is the stored Group, zero for a
// create. A stored ar: value kept as it is (without case and surrounding spaces) passes: refusing
// it would block the removal of a member. It names no directory group (GroupNames).
func CheckEcosystemNames(before, after GroupResource) error {
	if bringsIn(before.DisplayName, after.DisplayName) || bringsIn(before.ExternalID, after.ExternalID) {
		return badRequest(ScimTypeInvalidValue, "a group name may not start with ar: (groups of the agents registry)")
	}
	return nil
}

func bringsIn(before, after string) bool {
	return hasPrefix(after, ecosystemPrefix) && !strings.EqualFold(strings.TrimSpace(before), strings.TrimSpace(after))
}

// memberIDsOf reads the members given: objects with a non-empty value, never of type Group.
func memberIDsOf(v any) ([]string, error) {
	objs, err := objectsOf(v, "members")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(objs))
	for _, obj := range objs {
		if typ, _ := field(obj, "type").(string); strings.EqualFold(typ, "Group") {
			return nil, badRequest(ScimTypeInvalidValue, "members must be users: groups do not nest")
		}
		id, _ := field(obj, "value").(string)
		if strings.TrimSpace(id) == "" {
			return nil, badRequest(ScimTypeInvalidValue, "a member needs a value")
		}
		out = append(out, id)
	}
	return out, nil
}

// GroupNameOf is the group name written into the members' groups: the externalId with the source
// externalId (the displayName when the group has none), else the displayName.
func GroupNameOf(g GroupResource, source string) string {
	if source == GroupNameExternalID && strings.TrimSpace(g.ExternalID) != "" {
		return g.ExternalID
	}
	return g.DisplayName
}

// hasPrefix judges a reserved prefix without case, after trimming.
func hasPrefix(name, prefix string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), prefix)
}

// missing lists the ids of a that b does not hold, in a's order.
func missing(a, b []string) []string {
	var out []string
	for _, id := range a {
		if indexOf(b, id) < 0 {
			out = append(out, id)
		}
	}
	return out
}

func indexOf(list []string, id string) int {
	for i, v := range list {
		if v == id {
			return i
		}
	}
	return -1
}
