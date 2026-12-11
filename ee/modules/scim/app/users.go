// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// ActionChangeRefused is the audit action of a directory change the gateway refused.
const ActionChangeRefused = "scim.change_refused"

// The codes of the identity module's refusals this module answers (kernel.DomainError codes).
const (
	identityNotFound       = "not_found"
	identityInvalidInput   = "invalid_input"
	identityServiceAccount = "service_account"
)

// UserView is a User as the module answers it: the record's SCIM attributes and the person's name,
// email and the directory's active flag.
type UserView struct {
	ID           string
	UserName     string
	ExternalID   string
	DisplayName  string
	Email        string
	Active       bool
	Created      time.Time
	LastModified time.Time
}

// UserList is a window of Users and how many the filter picks in all.
type UserList struct {
	Total      int
	StartIndex int
	Users      []UserView
}

func viewOf(rec UserRecord, p identity.DirectoryView) UserView {
	v := UserView{
		ID: rec.UserID, UserName: rec.UserName, ExternalID: rec.ExternalID, DisplayName: p.Name,
		Active: p.Active, Created: rec.CreatedAt, LastModified: rec.UpdatedAt,
	}
	if p.Email != nil {
		v.Email = *p.Email
	}
	return v
}

// emailPtr is the person's email of u: nil when it has none.
func emailPtr(u domain.UserResource) *string {
	if e := strings.TrimSpace(domain.EmailOf(u)); e != "" {
		return &e
	}
	return nil
}

// recordBound bounds a record written after a refusal (recordDetached).
const recordBound = 5 * time.Second

// recordDetached records e on a context the request's cancellation does not reach, bounded at
// recordBound: a record written after a refusal (no change goes with it) is written whether or not
// the client is still there, so a client that hung up never turns the refusal into a failure. The
// context keeps the request's values (address, request id, via).
func recordDetached(ctx context.Context, d Deps, e kernel.AuditEntry) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordBound)
	defer cancel()
	return d.Audit.Record(ctx, e)
}

// refusal turns an identity refusal into a SCIM error: the last-admin refusal is a 409 recorded as
// scim.change_refused {reason: last_admin} (target the person when known; no change happened, so the
// record goes on its own, detached from the request: recordDetached), a service account's subject a 409 uniqueness, invalid input a 400
// invalidValue, not found a 404. Anything else is returned as it is.
func refusal(ctx context.Context, d Deps, userID string, err error) error {
	de, ok := kernel.AsDomainError(err)
	if !ok {
		return err
	}
	switch de.Code {
	case identity.CodeLastAdmin:
		e := kernel.AuditEntry{Action: ActionChangeRefused, Meta: map[string]any{"reason": domain.ReasonLastAdmin}}
		if userID != "" {
			e.Target = &userID
		}
		if rerr := recordDetached(ctx, d, e); rerr != nil {
			return rerr
		}
		return domain.LastAdmin()
	case identityServiceAccount:
		return domain.SubjectOfServiceAccount()
	case identityInvalidInput:
		return domain.BadRequest(domain.ScimTypeInvalidValue, de.Message)
	case identityNotFound:
		return domain.UserNotFound()
	}
	return err
}

// linkedPerson is the person of userID when the directory manages them; nil otherwise.
func linkedPerson(ctx context.Context, d Deps, userID string) (*identity.DirectoryView, error) {
	p, err := d.People.DirectoryPersonOf(ctx, userID)
	if err != nil {
		if de, ok := kernel.AsDomainError(err); ok && de.Code == identityNotFound {
			return nil, nil
		}
		return nil, err
	}
	if !p.DirectoryManaged {
		return nil, nil
	}
	return &p, nil
}

// CreateUser is POST /Users: the person with the resource's subject (domain.SubjectOf) is created,
// or an existing person with exactly that subject is linked (adoption), with the resource's name,
// email and active flag; then its SCIM attributes are stored. Checked before any write (the unique
// index on userName is the final guard): a userName another person's User holds is a 409
// uniqueness, and so is the subject of an active, provisioned User. The same subject again is
// accepted when its User was deleted (deactivated: the POST activates it again) or has no record
// (an earlier attempt stopped between the two writes: the retry repairs it).
func CreateUser(ctx context.Context, d Deps, u domain.UserResource) (UserView, error) {
	sub := domain.SubjectOf(u)
	existing, err := d.People.DirectoryPersonBySub(ctx, sub)
	if err != nil {
		return UserView{}, err
	}
	target := ""
	if existing != nil {
		target = existing.UserID
		rec, err := d.Users.ByID(ctx, existing.UserID)
		if err != nil {
			return UserView{}, err
		}
		if rec != nil && existing.DirectoryManaged && existing.Active {
			return UserView{}, domain.SubjectTaken()
		}
	}
	if err := claimUserName(ctx, d, u.UserName, target); err != nil {
		return UserView{}, err
	}
	res, err := d.People.ProvisionDirectoryPerson(ctx, identity.DirectoryPerson{
		Sub: sub, Name: domain.PersonNameOf(u), Email: emailPtr(u), Active: u.Active,
	})
	if err != nil {
		return UserView{}, refusal(ctx, d, target, err)
	}
	// A creation or a link applied the flag in its own write; a person linked already (a deleted
	// User the POST activates again) keeps theirs until store sets it.
	active := u.Active
	if existing != nil && existing.DirectoryManaged {
		active = existing.Active
	}
	return store(ctx, d, res.UserID, active, domain.PersonNameOf(u), u)
}

// claimUserName checks userName is free for the User of owner ("" for a person not known yet): a
// record of another linked person holding it (without case) is a 409 uniqueness; a record of a
// person who is no longer linked (an admin unlinked them) is stale and deleted, so it never blocks
// the name. The unique index stays the final guard against a concurrent write.
func claimUserName(ctx context.Context, d Deps, userName, owner string) error {
	holder, err := d.Users.ByUserName(ctx, strings.TrimSpace(userName))
	if err != nil || holder == nil || holder.UserID == owner {
		return err
	}
	p, err := linkedPerson(ctx, d, holder.UserID)
	if err != nil {
		return err
	}
	if p != nil {
		return domain.UserNameTaken()
	}
	return d.Users.Delete(ctx, holder.UserID)
}

// store applies the person's active flag when it differs from active (the flag as read before) and
// then the profile (a no-op when unchanged), writes the User's record, then reads the User back.
// Each identity call is its own transaction, so the guarded write (the active flag, refused when it
// would leave no active admin) goes FIRST: a refusal then leaves nothing of the request written. Any
// later guarded write keeps that rule. A profile-only write never calls it, so it locks no admin
// rows.
func store(ctx context.Context, d Deps, userID string, active bool, name string, u domain.UserResource) (UserView, error) {
	if u.Active != active {
		if err := d.People.SetDirectoryActive(ctx, userID, u.Active); err != nil {
			return UserView{}, refusal(ctx, d, userID, err)
		}
	}
	if err := d.People.UpdateDirectoryProfile(ctx, userID, name, emailPtr(u)); err != nil {
		return UserView{}, refusal(ctx, d, userID, err)
	}
	rec, err := d.Users.Put(ctx, UserRecord{UserID: userID, UserName: strings.TrimSpace(u.UserName), ExternalID: strings.TrimSpace(u.ExternalID)})
	if err != nil {
		return UserView{}, err
	}
	if rec == nil {
		return UserView{}, domain.UserNameTaken()
	}
	p, err := d.People.DirectoryPersonOf(ctx, userID)
	if err != nil {
		return UserView{}, refusal(ctx, d, userID, err)
	}
	return viewOf(*rec, p), nil
}

// resource is the record and linked person of a User id; a 404 when the id is not a resource id,
// has no record or its person is no longer linked (an admin unlinked them).
func resource(ctx context.Context, d Deps, id string) (*UserRecord, identity.DirectoryView, error) {
	if !domain.IsResourceID(id) {
		return nil, identity.DirectoryView{}, domain.UserNotFound()
	}
	id = strings.ToLower(id)
	p, err := linkedPerson(ctx, d, id)
	if err != nil {
		return nil, identity.DirectoryView{}, err
	}
	if p == nil {
		return nil, identity.DirectoryView{}, domain.UserNotFound()
	}
	rec, err := d.Users.ByID(ctx, id)
	if err != nil {
		return nil, identity.DirectoryView{}, err
	}
	return rec, *p, nil
}

// GetUser is GET /Users/{id}.
func GetUser(ctx context.Context, d Deps, id string) (UserView, error) {
	rec, p, err := resource(ctx, d, id)
	if err != nil {
		return UserView{}, err
	}
	if rec == nil {
		return UserView{}, domain.UserNotFound()
	}
	return viewOf(*rec, p), nil
}

// ListUsers is GET /Users: the Users filter picks (domain.UserFilter), oldest first, a window of
// page, its people read in one call. A record whose person is gone or no longer linked is stale: it is deleted on sight and the
// window read again, so it is neither listed nor counted in Total.
func ListUsers(ctx context.Context, d Deps, filter string, page domain.Page) (UserList, error) {
	f, err := domain.UserFilter(filter)
	if err != nil {
		return UserList{}, err
	}
	for {
		recs, total, err := d.Users.List(ctx, f, page.StartIndex-1, page.Count)
		if err != nil {
			return UserList{}, err
		}
		out := UserList{Total: total, StartIndex: page.StartIndex, Users: make([]UserView, 0, len(recs))}
		ids := make([]string, 0, len(recs))
		for _, rec := range recs {
			ids = append(ids, rec.UserID)
		}
		// The window's people in one read (ids as stored: lower case).
		people, err := d.People.DirectoryPeopleOf(ctx, ids)
		if err != nil {
			return UserList{}, err
		}
		stale := false
		for _, rec := range recs {
			p, ok := people[rec.UserID]
			if !ok || !p.DirectoryManaged {
				if err := d.Users.Delete(ctx, rec.UserID); err != nil {
					return UserList{}, err
				}
				stale = true
				continue
			}
			out.Users = append(out.Users, viewOf(rec, p))
		}
		// Each pass that found a stale record deleted it, so this ends.
		if !stale {
			return out, nil
		}
	}
}

// ReplaceUser is PUT /Users/{id}: the whole resource replaces the User. Its subject must stay the
// person's (400 mutability); a userName another User holds is a 409 uniqueness. A linked person
// without a record gets one (the repair of an interrupted POST).
func ReplaceUser(ctx context.Context, d Deps, id string, u domain.UserResource) (UserView, error) {
	_, p, err := resource(ctx, d, id)
	if err != nil {
		return UserView{}, err
	}
	return replace(ctx, d, p, domain.PersonNameOf(u), u)
}

func replace(ctx context.Context, d Deps, p identity.DirectoryView, name string, u domain.UserResource) (UserView, error) {
	if domain.SubjectOf(u) != p.Sub {
		return UserView{}, domain.SubjectChanged()
	}
	if err := claimUserName(ctx, d, u.UserName, p.UserID); err != nil {
		return UserView{}, err
	}
	return store(ctx, d, p.UserID, p.Active, name, u)
}

// PatchUser is PATCH /Users/{id}: the operations (domain.ApplyUserPatch) applied to the User as
// stored, then written as ReplaceUser writes. Entra ID's "False" deactivates the person (the whole
// disable). A User without a record is not found.
func PatchUser(ctx context.Context, d Deps, id string, ops []domain.PatchOp) (UserView, error) {
	rec, p, err := resource(ctx, d, id)
	if err != nil {
		return UserView{}, err
	}
	if rec == nil {
		return UserView{}, domain.UserNotFound()
	}
	before := domain.UserResource{UserName: rec.UserName, ExternalID: rec.ExternalID, DisplayName: p.Name, Active: p.Active}
	if p.Email != nil {
		// As the User is answered (bodyOf): one work email, primary, so Entra's
		// emails[type eq "work"].value replaces it.
		before.Emails = []domain.Email{{Value: *p.Email, Type: "work", Primary: true}}
	}
	after, err := domain.ApplyUserPatch(before, ops)
	if err != nil {
		return UserView{}, err
	}
	return replace(ctx, d, p, domain.NameAfterPatch(before, after), after)
}

// DeleteUser is DELETE /Users/{id}: the person is deactivated (the whole disable) and the record
// kept, so a later POST of the same subject activates them again. A User without a record is not
// found (as GET and PATCH).
func DeleteUser(ctx context.Context, d Deps, id string) error {
	rec, p, err := resource(ctx, d, id)
	if err != nil {
		return err
	}
	if rec == nil {
		return domain.UserNotFound()
	}
	if err := d.People.SetDirectoryActive(ctx, p.UserID, false); err != nil {
		return refusal(ctx, d, p.UserID, err)
	}
	return nil
}
