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

// fakeDirectory is app.DirectoryRepository over the store, as the Postgres one behaves: Change
// hands the plan the persons of ids and (with guard) the active admins, by id, and writes nothing
// when the plan refuses.
type fakeDirectory struct{ s *store }

func (r fakeDirectory) Provision(_ context.Context, in app.NewDirectoryPerson, audit app.AuditFor[app.ProvisionedPerson]) (app.ProvisionedPerson, error) {
	for _, u := range r.s.users {
		if u.OIDCSub != in.Sub {
			continue
		}
		if u.Kind == domain.KindService {
			return app.ProvisionedPerson{}, domain.Err(domain.CodeServiceAccount, "service account")
		}
		if u.DirectoryManaged {
			return app.ProvisionedPerson{User: *u}, nil
		}
		next := *u
		next.DirectoryManaged = true
		next.Blocked = next.Blocked || next.Disabled
		p := app.ProvisionedPerson{User: next, Linked: true}
		if err := r.s.commit("directory.provision", auditOf(audit, p)); err != nil {
			return app.ProvisionedPerson{}, err
		}
		*u = next
		return p, nil
	}
	u := &domain.User{
		ID: fmt.Sprintf("user-%d", r.s.nextID+1), OIDCSub: in.Sub, Name: in.Name, Email: in.Email,
		Groups: []string{}, Role: domain.RoleMember, Kind: domain.KindPerson, CreatedAt: in.At,
		DirectoryManaged: true, DirectoryActive: in.Active, Disabled: !in.Active,
	}
	p := app.ProvisionedPerson{User: *u, Created: true}
	if err := r.s.commit("directory.provision", auditOf(audit, p)); err != nil {
		return app.ProvisionedPerson{}, err
	}
	r.s.nextID++
	r.s.users = append(r.s.users, u)
	return p, nil
}

func (r fakeDirectory) Change(_ context.Context, ids []string, guard bool, now time.Time, plan app.DirectoryPlan) error {
	var locked []domain.User
	for _, u := range r.s.users {
		target := slices.Contains(ids, u.ID) && u.Kind == domain.KindPerson
		admin := guard && domain.IsActiveAdmin(u) && !u.Blocked
		if target || admin {
			locked = append(locked, *u)
		}
	}
	slices.SortFunc(locked, func(a, b domain.User) int { return strings.Compare(a.ID, b.ID) })
	writes, audit, err := plan(locked)
	if err != nil {
		return err
	}
	if len(writes) == 0 && len(audit) == 0 {
		return nil
	}
	if err := r.s.commit("directory.change", audit); err != nil {
		return err
	}
	r.s.calls = append(r.s.calls, "directory.change")
	for _, w := range writes {
		u := r.s.userByID(w.After.ID)
		u.Name, u.Email, u.Groups, u.Role = w.After.Name, w.After.Email, slices.Clone(w.After.Groups), w.After.Role
		u.AccessSuspendedAt, u.DirectoryActive, u.Disabled = w.After.AccessSuspendedAt, w.After.DirectoryActive, w.After.Disabled
		if w.Change == domain.ActiveDisables {
			r.s.disables = append(r.s.disables, disableCall{userID: u.ID, at: now})
			for k, sess := range r.s.sessions {
				if sess.UserID == u.ID {
					delete(r.s.sessions, k)
				}
			}
			for _, t := range r.s.tokens {
				if t.UserID == u.ID && t.RevokedAt == nil {
					at := now
					t.RevokedAt = &at
				}
			}
		}
	}
	return nil
}

// directoryWrites counts the committed directory changes.
func (s *store) directoryWrites() int {
	n := 0
	for _, w := range s.writes {
		if strings.HasPrefix(w.Op, "directory.") {
			n++
		}
	}
	return n
}
