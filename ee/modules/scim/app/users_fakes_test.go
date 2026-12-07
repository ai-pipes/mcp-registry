// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// fakePeople is identity's directory calls over a map of people, with the rules this module relies
// on: provision creates or links by exact subject, a service account's subject is refused, writes
// apply to linked people only, and deactivating the last admin is refused.
type fakePeople struct {
	people   map[string]*fakePerson // by id
	nextID   int
	calls    []string
	batches  [][]identity.DirectoryGroups // what ApplyDirectoryGroups got
	err      error                        // returned by every call when set
	failOn   string
	failWith error
}

type fakePerson struct {
	view    identity.DirectoryView
	admin   bool
	service bool
}

func newPeople() *fakePeople { return &fakePeople{people: map[string]*fakePerson{}} }

func (f *fakePeople) id() string {
	f.nextID++
	return "00000000-0000-4000-8000-" + strings.Repeat("0", 12-len(strconv.Itoa(f.nextID))) + strconv.Itoa(f.nextID)
}

// add stores a person (unlinked) and returns their id.
func (f *fakePeople) add(sub, name string, admin, service bool) string {
	id := f.id()
	f.people[id] = &fakePerson{view: identity.DirectoryView{UserID: id, Sub: sub, Name: name, Active: true}, admin: admin, service: service}
	return id
}

func (f *fakePeople) call(name string) error {
	f.calls = append(f.calls, name)
	if f.err != nil {
		return f.err
	}
	if f.failOn == name {
		return f.failWith
	}
	return nil
}

func (f *fakePeople) bySub(sub string) *fakePerson {
	for _, p := range f.people {
		if p.view.Sub == sub {
			return p
		}
	}
	return nil
}

func notFound() error { return kernel.NewDomainError("not_found", "user not found") }

func (f *fakePeople) activeAdmins(except string) int {
	n := 0
	for id, p := range f.people {
		if p.admin && p.view.Active && id != except {
			n++
		}
	}
	return n
}

func (f *fakePeople) ProvisionDirectoryPerson(_ context.Context, in identity.DirectoryPerson) (identity.DirectoryResult, error) {
	if err := f.call("provision"); err != nil {
		return identity.DirectoryResult{}, err
	}
	if in.Sub == "local-admin" {
		return identity.DirectoryResult{}, kernel.NewDomainError("invalid_input", "local-admin cannot be provisioned by the directory")
	}
	p := f.bySub(in.Sub)
	if p != nil && p.service {
		return identity.DirectoryResult{}, kernel.NewDomainError("service_account", `"`+in.Sub+`" is a service account, not a person`)
	}
	if p == nil {
		id := f.id()
		f.people[id] = &fakePerson{view: identity.DirectoryView{UserID: id, Sub: in.Sub, Name: in.Name, Email: in.Email, Active: in.Active, DirectoryManaged: true}}
		return identity.DirectoryResult{UserID: id, Created: true}, nil
	}
	if p.view.DirectoryManaged {
		return identity.DirectoryResult{UserID: p.view.UserID}, nil
	}
	if !in.Active && p.admin && f.activeAdmins(p.view.UserID) == 0 {
		return identity.DirectoryResult{}, kernel.NewDomainError(identity.CodeLastAdmin, "the change would leave no active admin")
	}
	p.view.DirectoryManaged, p.view.Active = true, in.Active
	return identity.DirectoryResult{UserID: p.view.UserID}, nil
}

func (f *fakePeople) linked(id string) (*fakePerson, error) {
	p := f.people[id]
	if p == nil || !p.view.DirectoryManaged {
		return nil, notFound()
	}
	return p, nil
}

func (f *fakePeople) UpdateDirectoryProfile(_ context.Context, userID, name string, email *string) error {
	if err := f.call("profile"); err != nil {
		return err
	}
	p, err := f.linked(userID)
	if err != nil {
		return err
	}
	p.view.Name, p.view.Email = name, email
	return nil
}

func (f *fakePeople) SetDirectoryActive(_ context.Context, userID string, active bool) error {
	if err := f.call("active"); err != nil {
		return err
	}
	p, err := f.linked(userID)
	if err != nil {
		return err
	}
	if !active && p.admin && f.activeAdmins(userID) == 0 {
		return kernel.NewDomainError(identity.CodeLastAdmin, "the change would leave no active admin")
	}
	p.view.Active = active
	return nil
}

func (f *fakePeople) DirectoryPersonOf(_ context.Context, userID string) (identity.DirectoryView, error) {
	if err := f.call("of"); err != nil {
		return identity.DirectoryView{}, err
	}
	p := f.people[userID]
	if p == nil || p.service {
		return identity.DirectoryView{}, notFound()
	}
	return p.view, nil
}

func (f *fakePeople) DirectoryPeopleOf(_ context.Context, ids []string) (map[string]identity.DirectoryView, error) {
	if err := f.call("people"); err != nil {
		return nil, err
	}
	out := map[string]identity.DirectoryView{}
	for _, id := range ids {
		if p := f.people[id]; p != nil && !p.service {
			out[id] = p.view
		}
	}
	return out, nil
}

func (f *fakePeople) DirectoryPersonBySub(_ context.Context, sub string) (*identity.DirectoryView, error) {
	if err := f.call("bySub"); err != nil {
		return nil, err
	}
	p := f.bySub(sub)
	if p == nil || p.service {
		return nil, nil
	}
	v := p.view
	return &v, nil
}

// fakeUsers is the User store over a map, userName unique without case.
type fakeUsers struct {
	rows      map[string]*UserRecord
	tick      int
	err       error
	taken     bool // Put reports the userName taken (a race only the unique index catches)
	deleteErr error
}

func newUsers() *fakeUsers { return &fakeUsers{rows: map[string]*UserRecord{}} }

func (s *fakeUsers) ByID(_ context.Context, id string) (*UserRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	if r := s.rows[id]; r != nil {
		c := *r
		return &c, nil
	}
	return nil, nil
}

func (s *fakeUsers) ByUserName(_ context.Context, name string) (*UserRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	for _, r := range s.rows {
		if strings.EqualFold(r.UserName, name) {
			c := *r
			return &c, nil
		}
	}
	return nil, nil
}

func (s *fakeUsers) Put(_ context.Context, rec UserRecord) (*UserRecord, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.taken {
		return nil, nil
	}
	for id, r := range s.rows {
		if id != rec.UserID && strings.EqualFold(r.UserName, rec.UserName) {
			return nil, nil
		}
	}
	s.tick++
	at := time.Date(2026, 12, 7, 12, 0, s.tick, 0, time.UTC)
	if old := s.rows[rec.UserID]; old != nil {
		rec.CreatedAt = old.CreatedAt
	} else {
		rec.CreatedAt = at
	}
	rec.UpdatedAt = at
	s.rows[rec.UserID] = &rec
	c := rec
	return &c, nil
}

func (s *fakeUsers) Delete(_ context.Context, id string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.rows, id)
	return nil
}

func (s *fakeUsers) List(_ context.Context, f *domain.Filter, offset, limit int) ([]UserRecord, int, error) {
	if s.err != nil {
		return nil, 0, s.err
	}
	var all []UserRecord
	for _, r := range s.rows {
		if f != nil && ((f.Attr == "userName" && !strings.EqualFold(r.UserName, f.Value)) || (f.Attr == "externalId" && r.ExternalID != f.Value)) {
			continue
		}
		all = append(all, *r)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].CreatedAt.Before(all[j].CreatedAt) })
	total := len(all)
	if offset >= total {
		return []UserRecord{}, total, nil
	}
	return all[offset:min(total, offset+limit)], total, nil
}

// fakeAudit records what Record got.
// fakeAudit records entries; like a database write, it fails on a context that is done, and it
// keeps what the context of the last call was at the call: its error and deadline.
type fakeAudit struct {
	entries      []kernel.AuditEntry
	err          error
	called       bool
	lastErr      error
	lastDeadline *time.Time
}

func (a *fakeAudit) Record(ctx context.Context, e kernel.AuditEntry) error {
	a.called, a.lastErr, a.lastDeadline = true, ctx.Err(), nil
	if d, ok := ctx.Deadline(); ok {
		a.lastDeadline = &d
	}
	if a.err != nil {
		return a.err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.entries = append(a.entries, e)
	return nil
}

var errDown = errors.New("store down")
