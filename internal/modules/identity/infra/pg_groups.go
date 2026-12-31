package infra

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgGroupRepository is app.GroupRepository on identity.local_groups and
// identity.local_group_members. Every write writes its audit records in its own transaction.
type pgGroupRepository struct{ pool *pgxpool.Pool }

var _ app.GroupRepository = (*pgGroupRepository)(nil)

// localGroupsOfUser is the sorted array of the local group names of the identity.users row in
// scope: a column of userColumns, so every read of a user carries them in the same statement.
const localGroupsOfUser = `array(select g.name from identity.local_group_members m join identity.local_groups g on g.id = m.group_id
      where m.user_id = identity.users.id order by g.name)`

// Create inserts the group unless its name is taken; a conflict writes nothing.
func (r *pgGroupRepository) Create(ctx context.Context, name string, at time.Time, audit app.AuditFor[app.LocalGroup]) (app.LocalGroup, bool, error) {
	var g app.LocalGroup
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `insert into identity.local_groups (name, created_at) values ($1, $2)
      on conflict (name) do nothing returning id::text, name, created_at`, name, us(at)).Scan(&g.ID, &g.Name, &g.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		g.CreatedAt = g.CreatedAt.UTC()
		g.Members = []app.GroupMember{}
		return appendAudit(ctx, tx, audit, g)
	})
	if errors.Is(err, errNothingStored) {
		return app.LocalGroup{}, false, nil
	}
	if err != nil {
		return app.LocalGroup{}, false, err
	}
	return g, true, nil
}

// Delete removes the group; its memberships go with it (on delete cascade).
func (r *pgGroupRepository) Delete(ctx context.Context, id string, audit app.AuditFor[app.LocalGroup]) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		g := app.LocalGroup{Members: []app.GroupMember{}}
		err := tx.QueryRow(ctx, `delete from identity.local_groups where id = $1 returning id::text, name, created_at`, id).Scan(&g.ID, &g.Name, &g.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		g.CreatedAt = g.CreatedAt.UTC()
		return appendAudit(ctx, tx, audit, g)
	})
	if errors.Is(err, errNothingStored) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// List reads every group and its members (by name, then id) in one statement.
func (r *pgGroupRepository) List(ctx context.Context) ([]app.LocalGroup, error) {
	rows, err := r.pool.Query(ctx, `
    select g.id::text, g.name, g.created_at,
      coalesce(array_agg(u.id::text order by u.name, u.id) filter (where u.id is not null), '{}'),
      coalesce(array_agg(u.name order by u.name, u.id) filter (where u.id is not null), '{}'),
      coalesce(array_agg(u.kind order by u.name, u.id) filter (where u.id is not null), '{}')
    from identity.local_groups g
    left join identity.local_group_members m on m.group_id = g.id
    left join identity.users u on u.id = m.user_id
    group by g.id
    order by g.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.LocalGroup{}
	for rows.Next() {
		var g app.LocalGroup
		var ids, names, kinds []string
		if err := rows.Scan(&g.ID, &g.Name, &g.CreatedAt, &ids, &names, &kinds); err != nil {
			return nil, err
		}
		g.CreatedAt = g.CreatedAt.UTC()
		g.Members = make([]app.GroupMember, 0, len(ids))
		for i := range ids {
			g.Members = append(g.Members, app.GroupMember{ID: ids[i], Name: names[i], Kind: domain.Kind(kinds[i])})
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SetMembers locks the group row, checks every id against identity.users, and replaces the
// memberships; the audit records follow in the same transaction.
func (r *pgGroupRepository) SetMembers(ctx context.Context, id string, userIDs []string, audit app.AuditFor[app.MembersReplaced]) (app.MembersReplaced, error) {
	if !isUUID(id) {
		return app.MembersReplaced{}, domain.Err(domain.CodeNotFound, "group not found")
	}
	for _, u := range userIDs {
		if !isUUID(u) {
			return app.MembersReplaced{}, unknownMember(u)
		}
	}
	var res app.MembersReplaced
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `select name from identity.local_groups where id = $1 for update`, id).Scan(&res.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Err(domain.CodeNotFound, "group not found")
		}
		if err != nil {
			return err
		}
		var known []string
		if err := tx.QueryRow(ctx, `select coalesce(array_agg(id::text), '{}') from identity.users where id = any($1::uuid[])`, userIDs).Scan(&known); err != nil {
			return err
		}
		have := map[string]bool{}
		for _, k := range known {
			have[k] = true
		}
		for _, u := range userIDs {
			if !have[canonicalUUID(u)] {
				return unknownMember(u)
			}
		}
		var before []string
		if err := tx.QueryRow(ctx, `select coalesce(array_agg(user_id::text), '{}') from identity.local_group_members where group_id = $1`, id).Scan(&before); err != nil {
			return err
		}
		after := make([]string, 0, len(userIDs))
		for _, u := range userIDs {
			after = append(after, canonicalUUID(u))
		}
		res.Added, res.Removed = domain.MembershipChange(before, after)
		if _, err := tx.Exec(ctx, `delete from identity.local_group_members where group_id = $1 and not (user_id = any($2::uuid[]))`, id, after); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into identity.local_group_members (group_id, user_id)
      select $1, u from unnest($2::uuid[]) u on conflict do nothing`, id, after); err != nil {
			return err
		}
		return appendAudit(ctx, tx, audit, res)
	})
	if err != nil {
		return app.MembersReplaced{}, err
	}
	return res, nil
}

func unknownMember(id string) error {
	return domain.Err(domain.CodeInvalidInput, "members: unknown user "+id)
}

// canonicalUUID is a UUID as Postgres prints it (lower case), so ids from the outside compare with
// the ones read back.
func canonicalUUID(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'F' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// AddMember creates the group when there is none and adds the user, in one transaction; the group
// row is locked (for share) so a concurrent delete cannot drop it between the two statements.
func (r *pgGroupRepository) AddMember(ctx context.Context, name, userID string, at time.Time, audit app.AuditFor[app.MemberAdded]) (app.MemberAdded, error) {
	res := app.MemberAdded{Name: name}
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `insert into identity.local_groups (name, created_at) values ($1, $2)
      on conflict (name) do nothing returning id::text`, name, us(at)).Scan(&res.GroupID)
		switch {
		case err == nil:
			res.Created = true
		case errors.Is(err, pgx.ErrNoRows):
			if err := tx.QueryRow(ctx, `select id::text from identity.local_groups where name = $1 for share`, name).Scan(&res.GroupID); err != nil {
				return err
			}
		default:
			return err
		}
		tag, err := tx.Exec(ctx, `insert into identity.local_group_members (group_id, user_id) values ($1, $2) on conflict do nothing`, res.GroupID, userID)
		if err != nil {
			return err
		}
		res.Added = tag.RowsAffected() == 1
		return appendAudit(ctx, tx, audit, res)
	})
	if err != nil {
		return app.MemberAdded{}, err
	}
	return res, nil
}

// KnownGroups reads the local group names, the distinct groups of enabled users and the ar: groups
// of enabled accounts the agents registry manages in one statement; the reserved local: and ar:
// names among the users' own groups are dropped by the domain's rule, then the names are sorted by
// their bytes and cut to limit.
func (r *pgGroupRepository) KnownGroups(ctx context.Context, limit int) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
    select name, true from identity.local_groups
    union
    select distinct g, false from identity.users, unnest(groups) g where not disabled
    union
    select distinct g, true from identity.users, unnest(ecosystem_groups) g where not disabled and ecosystem_managed`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	out := []string{}
	for rows.Next() {
		var n string
		var reservedAllowed bool
		if err := rows.Scan(&n, &reservedAllowed); err != nil {
			return nil, err
		}
		if (!reservedAllowed && domain.IsReservedGroup(n)) || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
