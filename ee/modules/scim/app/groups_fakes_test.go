// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// adminGroup is the group the fake identity makes admins of (OIDC_ADMIN_GROUP).
const adminGroup = "admins"

// ApplyDirectoryGroups is identity's batch over the fake people: every person must be linked
// (else not_found, nothing written), no local: name (invalid_input), and the batch is refused
// whole when it would leave no active admin; a person is an admin by the admins group (the role
// follows the groups).
func (f *fakePeople) ApplyDirectoryGroups(_ context.Context, batch []identity.DirectoryGroups) error {
	if err := f.call("groups"); err != nil {
		return err
	}
	f.batches = append(f.batches, batch)
	next := map[string][]string{}
	for _, b := range batch {
		if _, err := f.linked(b.UserID); err != nil {
			return err
		}
		for _, g := range b.Groups {
			if strings.HasPrefix(strings.ToLower(g), "local:") {
				return kernel.NewDomainError("invalid_input", "groups: local groups are managed in the gateway, not by the directory")
			}
		}
		next[b.UserID] = b.Groups
	}
	before, after := 0, 0
	for id, p := range f.people {
		if !p.view.Active {
			continue
		}
		groups := p.view.Groups
		if g, ok := next[id]; ok {
			groups = g
		}
		if slices.Contains(p.view.Groups, adminGroup) {
			before++
		}
		if slices.Contains(groups, adminGroup) {
			after++
		}
	}
	if before > 0 && after == 0 {
		return kernel.NewDomainError(identity.CodeLastAdmin, "the change would leave no active admin")
	}
	for id, g := range next {
		f.people[id].view.Groups = g
	}
	return nil
}

// fakeGroups is the Group store over maps; Write runs on a copy and keeps it only when fn
// succeeds (a transaction). userRows are the user ids with an ee_scim.users record.
type fakeGroups struct {
	rows     map[string]*GroupRecord
	userRows func() map[string]bool
	tick     int
	nextID   int
	err      error // every call fails
	failOn   string
	locked   [][]string // what LockUsers was asked, per call
	writes   int        // committed writes
	// beforeWrite runs as Write begins, before the transaction's copy (a concurrent write).
	beforeWrite func()
}

func newGroups(users *fakeUsers) *fakeGroups {
	return &fakeGroups{rows: map[string]*GroupRecord{}, userRows: func() map[string]bool {
		out := map[string]bool{}
		for id := range users.rows {
			out[id] = true
		}
		return out
	}}
}

func (s *fakeGroups) fail(name string) error {
	if s.err != nil {
		return s.err
	}
	if s.failOn == name {
		return errDown
	}
	return nil
}

func cloneRecord(r *GroupRecord) *GroupRecord {
	c := *r
	c.Resource.Members = slices.Clone(r.Resource.Members)
	return &c
}

func (s *fakeGroups) ByID(_ context.Context, id string) (*GroupRecord, error) {
	if err := s.fail("byID"); err != nil {
		return nil, err
	}
	if r := s.rows[id]; r != nil {
		return cloneRecord(r), nil
	}
	return nil, nil
}

func (s *fakeGroups) List(_ context.Context, f *domain.Filter, offset, limit int, members bool) ([]GroupRecord, int, error) {
	if err := s.fail("list"); err != nil {
		return nil, 0, err
	}
	var all []GroupRecord
	for _, r := range s.rows {
		if f != nil && !strings.EqualFold(r.Resource.DisplayName, f.Value) {
			continue
		}
		c := cloneRecord(r)
		if !members {
			c.Resource.Members = nil
		}
		all = append(all, *c)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].CreatedAt.Before(all[j].CreatedAt) })
	total := len(all)
	if offset >= total {
		return []GroupRecord{}, total, nil
	}
	return all[offset:min(total, offset+limit)], total, nil
}

func (s *fakeGroups) Write(_ context.Context, fn func(tx GroupTx) error) error {
	if s.beforeWrite != nil {
		s.beforeWrite()
	}
	if err := s.fail("write"); err != nil {
		return err
	}
	tx := &fakeGroupTx{s: s, rows: map[string]*GroupRecord{}}
	for id, r := range s.rows {
		tx.rows[id] = cloneRecord(r)
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := s.fail("commit"); err != nil {
		return err
	}
	s.rows = tx.rows
	s.writes++
	return nil
}

type fakeGroupTx struct {
	s    *fakeGroups
	rows map[string]*GroupRecord
}

func (t *fakeGroupTx) Lock(_ context.Context, id string) (*GroupRecord, error) {
	if err := t.s.fail("lock"); err != nil {
		return nil, err
	}
	if r := t.rows[id]; r != nil {
		return cloneRecord(r), nil
	}
	return nil, nil
}

func (t *fakeGroupTx) taken(id, name string) bool {
	for rid, r := range t.rows {
		if rid != id && strings.EqualFold(r.Resource.DisplayName, name) {
			return true
		}
	}
	return false
}

func (t *fakeGroupTx) stamp() time.Time {
	t.s.tick++
	return time.Date(2026, 12, 7, 12, 0, t.s.tick, 0, time.UTC)
}

func sortedMembers(g domain.GroupResource) domain.GroupResource {
	g.Members = slices.Clone(g.Members)
	sort.Strings(g.Members)
	if len(g.Members) == 0 {
		g.Members = nil
	}
	return g
}

func (t *fakeGroupTx) Insert(_ context.Context, g domain.GroupResource) (*GroupRecord, error) {
	if err := t.s.fail("insert"); err != nil {
		return nil, err
	}
	if t.taken("", g.DisplayName) {
		return nil, nil
	}
	t.s.nextID++
	id := fmt.Sprintf("6a000000-0000-4000-8000-%012d", t.s.nextID)
	at := t.stamp()
	t.rows[id] = &GroupRecord{ID: id, Resource: sortedMembers(g), CreatedAt: at, UpdatedAt: at}
	return cloneRecord(t.rows[id]), nil
}

func (t *fakeGroupTx) Update(_ context.Context, id string, g domain.GroupResource) (*GroupRecord, error) {
	if err := t.s.fail("update"); err != nil {
		return nil, err
	}
	if t.taken(id, g.DisplayName) {
		return nil, nil
	}
	r := t.rows[id]
	r.Resource = sortedMembers(g)
	r.UpdatedAt = t.stamp()
	return cloneRecord(r), nil
}

func (t *fakeGroupTx) Delete(_ context.Context, id string) error {
	if err := t.s.fail("delete"); err != nil {
		return err
	}
	delete(t.rows, id)
	return nil
}

func (t *fakeGroupTx) LockUsers(_ context.Context, ids []string) ([]string, error) {
	if err := t.s.fail("lockUsers"); err != nil {
		return nil, err
	}
	t.s.locked = append(t.s.locked, slices.Clone(ids))
	have := t.s.userRows()
	var out []string
	for _, id := range ids {
		if have[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func (t *fakeGroupTx) GroupsOf(_ context.Context, ids []string) (map[string][]domain.GroupResource, error) {
	if err := t.s.fail("groupsOf"); err != nil {
		return nil, err
	}
	out := map[string][]domain.GroupResource{}
	for _, id := range slices.Sorted(maps.Keys(t.rows)) {
		r := t.rows[id]
		for _, uid := range ids {
			if slices.Contains(r.Resource.Members, uid) {
				out[uid] = append(out[uid], r.Resource)
			}
		}
	}
	return out, nil
}
