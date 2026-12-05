package app_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// fakeGroup is a stored local group: its members by id, in the order added.
type fakeGroup struct {
	id, name string
	created  time.Time
	members  []string
}

// fakeGroups is app.GroupRepository over the store; a user's LocalGroups are not derived from it
// (tests that need them set them on the stored user).
type fakeGroups struct{ s *store }

func (r fakeGroups) byID(id string) *fakeGroup {
	for _, g := range r.s.groups {
		if g.id == id {
			return g
		}
	}
	return nil
}

func (r fakeGroups) byName(name string) *fakeGroup {
	for _, g := range r.s.groups {
		if g.name == name {
			return g
		}
	}
	return nil
}

func (r fakeGroups) view(g *fakeGroup) app.LocalGroup {
	out := app.LocalGroup{ID: g.id, Name: g.name, CreatedAt: g.created, Members: []app.GroupMember{}}
	for _, id := range g.members {
		if u := r.s.userByID(id); u != nil {
			out.Members = append(out.Members, app.GroupMember{ID: u.ID, Name: u.Name, Kind: u.Kind})
		}
	}
	slices.SortFunc(out.Members, func(a, b app.GroupMember) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
	return out
}

func (r fakeGroups) Create(_ context.Context, name string, at time.Time, audit app.AuditFor[app.LocalGroup]) (app.LocalGroup, bool, error) {
	if r.s.groupsErr != nil {
		return app.LocalGroup{}, false, r.s.groupsErr
	}
	if r.byName(name) != nil {
		return app.LocalGroup{}, false, nil
	}
	g := &fakeGroup{id: fmt.Sprintf("group-%d", len(r.s.groups)+1), name: name, created: at}
	if err := r.s.commit("groups.create", auditOf(audit, r.view(g))); err != nil {
		return app.LocalGroup{}, false, err
	}
	r.s.groups = append(r.s.groups, g)
	return r.view(g), true, nil
}

func (r fakeGroups) Delete(_ context.Context, id string, audit app.AuditFor[app.LocalGroup]) (bool, error) {
	if r.s.groupsErr != nil {
		return false, r.s.groupsErr
	}
	g := r.byID(id)
	if g == nil {
		return false, nil
	}
	if err := r.s.commit("groups.delete", auditOf(audit, app.LocalGroup{ID: g.id, Name: g.name, CreatedAt: g.created, Members: []app.GroupMember{}})); err != nil {
		return false, err
	}
	r.s.groups = slices.DeleteFunc(r.s.groups, func(x *fakeGroup) bool { return x == g })
	return true, nil
}

func (r fakeGroups) List(context.Context) ([]app.LocalGroup, error) {
	if r.s.groupsErr != nil {
		return nil, r.s.groupsErr
	}
	out := []app.LocalGroup{}
	for _, g := range r.s.groups {
		out = append(out, r.view(g))
	}
	slices.SortFunc(out, func(a, b app.LocalGroup) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (r fakeGroups) SetMembers(_ context.Context, id string, userIDs []string, audit app.AuditFor[app.MembersReplaced]) (app.MembersReplaced, error) {
	if r.s.groupsErr != nil {
		return app.MembersReplaced{}, r.s.groupsErr
	}
	g := r.byID(id)
	if g == nil {
		return app.MembersReplaced{}, domain.Err(domain.CodeNotFound, "group not found")
	}
	for _, u := range userIDs {
		if r.s.userByID(u) == nil {
			return app.MembersReplaced{}, domain.Err(domain.CodeInvalidInput, "members: unknown user "+u)
		}
	}
	added, removed := domain.MembershipChange(g.members, userIDs)
	res := app.MembersReplaced{Name: g.name, Added: added, Removed: removed}
	if err := r.s.commit("groups.setMembers", auditOf(audit, res)); err != nil {
		return app.MembersReplaced{}, err
	}
	g.members = slices.Clone(userIDs)
	return res, nil
}

func (r fakeGroups) AddMember(_ context.Context, name, userID string, at time.Time, audit app.AuditFor[app.MemberAdded]) (app.MemberAdded, error) {
	if r.s.groupsErr != nil {
		return app.MemberAdded{}, r.s.groupsErr
	}
	g := r.byName(name)
	res := app.MemberAdded{Name: name}
	if g == nil {
		g = &fakeGroup{id: fmt.Sprintf("group-%d", len(r.s.groups)+1), name: name, created: at}
		res.Created = true
	}
	res.GroupID = g.id
	res.Added = !slices.Contains(g.members, userID)
	if err := r.s.commit("groups.addMember", auditOf(audit, res)); err != nil {
		return app.MemberAdded{}, err
	}
	if res.Created {
		r.s.groups = append(r.s.groups, g)
	}
	if res.Added {
		g.members = append(g.members, userID)
	}
	return res, nil
}

func (r fakeGroups) KnownGroups(_ context.Context, limit int) ([]string, error) {
	if r.s.groupsErr != nil {
		return nil, r.s.groupsErr
	}
	seen := map[string]bool{}
	for _, g := range r.s.groups {
		seen[g.name] = true
	}
	for _, u := range r.s.users {
		if u.Disabled {
			continue
		}
		for _, g := range domain.IDPGroups(u.Groups) {
			seen[g] = true
		}
	}
	out := make([]string, 0, len(seen))
	for g := range seen {
		out = append(out, g)
	}
	slices.Sort(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
