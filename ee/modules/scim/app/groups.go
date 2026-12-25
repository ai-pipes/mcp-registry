// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// GroupView is a Group as the module answers it. Members is nil when they were not read.
type GroupView struct {
	ID           string
	DisplayName  string
	ExternalID   string
	Members      []string
	Created      time.Time
	LastModified time.Time
}

// GroupList is a window of Groups and how many the filter picks in all.
type GroupList struct {
	Total      int
	StartIndex int
	Groups     []GroupView
}

func groupViewOf(r GroupRecord) GroupView {
	return GroupView{
		ID: r.ID, DisplayName: r.Resource.DisplayName, ExternalID: r.Resource.ExternalID,
		Members: r.Resource.Members, Created: r.CreatedAt, LastModified: r.UpdatedAt,
	}
}

// groupName is the configured source of group names (displayName when unset).
func groupName(d Deps) string {
	if d.GroupName == "" {
		return domain.GroupNameDisplayName
	}
	return d.GroupName
}

// CreateGroup is POST /Groups.
func CreateGroup(ctx context.Context, d Deps, g domain.GroupResource) (GroupView, error) {
	return writeGroup(ctx, d, "", func(*GroupRecord) (*domain.GroupResource, error) { return &g, nil })
}

// ReplaceGroup is PUT /Groups/{id}: g replaces the Group whole (members included).
func ReplaceGroup(ctx context.Context, d Deps, id string, g domain.GroupResource) (GroupView, error) {
	return writeGroup(ctx, d, id, func(*GroupRecord) (*domain.GroupResource, error) { return &g, nil })
}

// PatchGroup is PATCH /Groups/{id}: the operations (domain.ApplyGroupPatch) applied to the Group
// as stored, read under its row lock.
func PatchGroup(ctx context.Context, d Deps, id string, ops []domain.PatchOp) (GroupView, error) {
	return writeGroup(ctx, d, id, func(stored *GroupRecord) (*domain.GroupResource, error) {
		after, _, err := domain.ApplyGroupPatch(stored.Resource, ops)
		return &after, err
	})
}

// DeleteGroup is DELETE /Groups/{id}: the Group's name leaves its members' sets, then the Group is
// deleted.
func DeleteGroup(ctx context.Context, d Deps, id string) error {
	_, err := writeGroup(ctx, d, id, func(*GroupRecord) (*domain.GroupResource, error) { return nil, nil })
	return err
}

// GetGroup is GET /Groups/{id}; members false leaves them out (excludedAttributes=members).
func GetGroup(ctx context.Context, d Deps, id string, members bool) (GroupView, error) {
	if !domain.IsResourceID(id) {
		return GroupView{}, domain.GroupNotFound()
	}
	r, err := d.Groups.ByID(ctx, strings.ToLower(id))
	if err != nil {
		return GroupView{}, err
	}
	if r == nil {
		return GroupView{}, domain.GroupNotFound()
	}
	if !members {
		r.Resource.Members = nil
	}
	return groupViewOf(*r), nil
}

// ListGroups is GET /Groups: the Groups filter picks (domain.GroupFilter), oldest first, a window
// of page; members false leaves the members out (and unread).
func ListGroups(ctx context.Context, d Deps, filter string, page domain.Page, members bool) (GroupList, error) {
	f, err := domain.GroupFilter(filter)
	if err != nil {
		return GroupList{}, err
	}
	recs, total, err := d.Groups.List(ctx, f, page.StartIndex-1, page.Count, members)
	if err != nil {
		return GroupList{}, err
	}
	out := GroupList{Total: total, StartIndex: page.StartIndex, Groups: make([]GroupView, 0, len(recs))}
	for _, r := range recs {
		out.Groups = append(out.Groups, groupViewOf(r))
	}
	return out, nil
}

// writeGroup is every write of a Group, in one ee_scim transaction: the Group's row is locked
// (for update; a create has none yet), plan turns the stored Group (nil for a create) into the
// new one (nil for a delete), the ee_scim.users rows of the people whose names change are locked
// in user id order BEFORE any membership is read (so two writes of different groups that touch
// one person serialise and each sees the other's members), the Group is written, each affected
// person's WHOLE set is recomputed from ee_scim.group_members as this transaction sees it, and the
// sets go to identity as ONE batch. The ee_scim transaction commits only after identity accepted
// the batch; a refusal (the last admin, say) rolls it back, so nothing is written on either side.
//
// The people's identity state (linked or not) is read in ONE batch before the transaction opens
// (prefetch, judged on the Group as stored then); only someone the write touches that this read
// did not cover (another write changed the Group meanwhile) is read inside it, again in one batch.
// The final guard stays identity's: a person unlinked after either read makes the batch not_found,
// an unknown member.
//
// Identity commits first. Once it has answered, the store commits on a context detached from the
// request's (GroupStore.Write), so an identity provider that hangs up does not leave identity
// holding sets ee_scim does not record. If the ee_scim commit still fails (the database, its own
// bound), the guaranteed convergence is the identity provider's retry of the request (it got no
// success): the retry recomputes the people's sets from ee_scim whole and sends them again; so
// does the next write of any group touching them. A set identity already holds is a no-op there,
// so the recompute is idempotent.
func writeGroup(ctx context.Context, d Deps, id string, plan func(stored *GroupRecord) (*domain.GroupResource, error)) (GroupView, error) {
	if id != "" {
		if !domain.IsResourceID(id) {
			return GroupView{}, domain.GroupNotFound()
		}
		id = strings.ToLower(id)
	}
	known, err := prefetch(ctx, d, id, plan)
	if err != nil {
		return GroupView{}, groupRefusal(ctx, d, id, err)
	}
	var out *GroupRecord
	err = d.Groups.Write(ctx, func(tx GroupTx) error {
		var stored *GroupRecord
		var before *domain.GroupResource
		if id != "" {
			var err error
			if stored, err = tx.Lock(ctx, id); err != nil {
				return err
			}
			if stored == nil {
				return domain.GroupNotFound()
			}
			before = &stored.Resource
		}
		after, err := plan(stored)
		if err != nil {
			return err
		}
		if after != nil {
			if err := normalise(before, after, groupName(d)); err != nil {
				return err
			}
		}
		affected := domain.AffectedMembers(before, after, groupName(d))
		withRecord, err := tx.LockUsers(ctx, affected)
		if err != nil {
			return err
		}
		batchIDs, err := managed(ctx, d, known, affected, withRecord, added(before, after))
		if err != nil {
			return err
		}
		rec, err := storeGroup(ctx, tx, id, after)
		if err != nil {
			return err
		}
		if err := applySets(ctx, d, tx, batchIDs); err != nil {
			return err
		}
		out = rec
		return nil
	})
	if err != nil {
		return GroupView{}, groupRefusal(ctx, d, id, err)
	}
	if out == nil {
		return GroupView{}, nil
	}
	return groupViewOf(*out), nil
}

// normalise trims the Group's names and turns its members into distinct lower-case user ids; a
// member that is not a resource id is an unknown member, and a Group refused by domain.CheckGroup,
// bringing in an ar: name against before, the stored Group (nil for a create:
// domain.CheckEcosystemNames), or without a name under the configured source
// (domain.CheckGroupName) is refused.
func normalise(before, g *domain.GroupResource, source string) error {
	g.DisplayName, g.ExternalID = kernel.JSTrim(g.DisplayName), kernel.JSTrim(g.ExternalID)
	if err := domain.CheckGroup(*g); err != nil {
		return err
	}
	var stored domain.GroupResource
	if before != nil {
		stored = *before
	}
	if err := domain.CheckEcosystemNames(stored, *g); err != nil {
		return err
	}
	members := make([]string, 0, len(g.Members))
	for _, m := range g.Members {
		if !domain.IsResourceID(m) {
			return domain.UnknownMember()
		}
		if m = strings.ToLower(m); !slices.Contains(members, m) {
			members = append(members, m)
		}
	}
	g.Members = nil
	if len(members) > 0 {
		g.Members = members
	}
	return domain.CheckGroupName(*g, source)
}

// added are the members the write brings into the Group.
func added(before, after *domain.GroupResource) []string {
	switch {
	case after == nil:
		return nil
	case before == nil:
		return after.Members
	}
	return domain.ChangeBetween(*before, *after).Add
}

// planned is what plan makes of the Group, normalised, and the people it touches; a copy, so the
// transaction plans again from the resource as given.
func planned(stored *GroupRecord, d Deps, plan func(stored *GroupRecord) (*domain.GroupResource, error)) ([]string, error) {
	var before *domain.GroupResource
	if stored != nil {
		before = &stored.Resource
	}
	after, err := plan(stored)
	if err != nil {
		return nil, err
	}
	if after != nil {
		c := *after
		c.Members = slices.Clone(after.Members)
		if err := normalise(before, &c, groupName(d)); err != nil {
			return nil, err
		}
		after = &c
	}
	return domain.AffectedMembers(before, after, groupName(d)), nil
}

// people are the identity state of some user ids (DirectoryPeopleOf: persons only) and which ids
// were read, found or not.
type people struct {
	views map[string]identity.DirectoryView
	read  map[string]bool
}

// readPeople reads ids (those not read yet) in one batch into p.
func (p *people) readPeople(ctx context.Context, d Deps, ids []string) error {
	var missing []string
	for _, id := range ids {
		if !p.read[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	views, err := d.People.DirectoryPeopleOf(ctx, missing)
	if err != nil {
		return err
	}
	for _, id := range missing {
		p.read[id] = true
		if v, ok := views[id]; ok {
			p.views[id] = v
		}
	}
	return nil
}

// prefetch reads, before the transaction, the people the write touches judged on the Group as
// stored now (read without a lock): one batch. A Group that is gone, or a plan that fails on that
// read, reads nobody (the transaction decides on the locked row).
func prefetch(ctx context.Context, d Deps, id string, plan func(stored *GroupRecord) (*domain.GroupResource, error)) (*people, error) {
	p := &people{views: map[string]identity.DirectoryView{}, read: map[string]bool{}}
	var stored *GroupRecord
	if id != "" {
		var err error
		if stored, err = d.Groups.ByID(ctx, id); err != nil || stored == nil {
			return p, err
		}
	}
	affected, err := planned(stored, d, plan)
	if err != nil {
		return p, nil
	}
	return p, p.readPeople(ctx, d, affected)
}

// managed are the affected people whose sets this module manages: a SCIM record (withRecord) and a
// person the directory still links (known, completed here in one batch for anyone it lacks). A
// member being added without both is an unknown member; one already in the Group or leaving it
// without both is stale (an admin unlinked them) and left out.
func managed(ctx context.Context, d Deps, known *people, affected, withRecord, adding []string) ([]string, error) {
	if err := known.readPeople(ctx, d, affected); err != nil {
		return nil, err
	}
	var out []string
	for _, uid := range affected {
		ok := slices.Contains(withRecord, uid)
		if ok {
			ok = known.views[uid].DirectoryManaged
		}
		switch {
		case ok:
			out = append(out, uid)
		case slices.Contains(adding, uid):
			return nil, domain.UnknownMember()
		}
	}
	return out, nil
}

// storeGroup writes the Group: a delete (after nil), an insert (no id) or an update; a displayName
// another Group holds is a 409. A delete returns nil.
func storeGroup(ctx context.Context, tx GroupTx, id string, after *domain.GroupResource) (*GroupRecord, error) {
	var rec *GroupRecord
	var err error
	switch {
	case after == nil:
		return nil, tx.Delete(ctx, id)
	case id == "":
		rec, err = tx.Insert(ctx, *after)
	default:
		rec, err = tx.Update(ctx, id, *after)
	}
	if err == nil && rec == nil {
		return nil, domain.DisplayNameTaken()
	}
	return rec, err
}

// applySets sends identity the whole set of each of ids, recomputed from the memberships this
// transaction sees, as one batch (nothing when ids is empty).
func applySets(ctx context.Context, d Deps, tx GroupTx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	groups, err := tx.GroupsOf(ctx, ids)
	if err != nil {
		return err
	}
	batch := make([]identity.DirectoryGroups, 0, len(ids))
	for _, uid := range ids {
		names, err := domain.GroupNames(groups[uid], groupName(d))
		if err != nil {
			return err
		}
		batch = append(batch, identity.DirectoryGroups{UserID: uid, Groups: names})
	}
	return d.People.ApplyDirectoryGroups(ctx, batch)
}

// groupRefusal turns an identity refusal of a group write into a SCIM error: a person no longer
// linked (unlinked between the check and the batch) is an unknown member, invalid input a 400
// invalidValue, the last admin a 409 recorded against the Group (refusal). Anything else is
// returned as it is.
func groupRefusal(ctx context.Context, d Deps, groupID string, err error) error {
	if de, ok := kernel.AsDomainError(err); ok && de.Code == identityNotFound {
		return domain.UnknownMember()
	}
	return refusal(ctx, d, groupID, err)
}
