// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const groupColumns = `id::text, display_name, coalesce(external_id, ''), created_at, updated_at`

// displayNameIndex is the unique index on lower(display_name); a violation of it is a taken name.
const displayNameIndex = "groups_display_name_idx"

// externalIDIndex is the unique index on lower(external_id) (where there is one).
const externalIDIndex = "groups_external_id_idx"

// commitBound limits the commit of a group write, which runs detached from the request (Write).
const commitBound = 10 * time.Second

// querier is what both the pool and a transaction answer.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PgGroups is app.GroupStore over ee_scim.groups and ee_scim.group_members.
type PgGroups struct{ pool DB }

// NewPgGroups builds the Group store on pool.
func NewPgGroups(pool DB) *PgGroups { return &PgGroups{pool: pool} }

var (
	_ app.GroupStore = (*PgGroups)(nil)
	_ app.GroupTx    = (*pgGroupTx)(nil)
)

func scanGroup(row pgx.Row) (*app.GroupRecord, error) {
	var r app.GroupRecord
	if err := row.Scan(&r.ID, &r.Resource.DisplayName, &r.Resource.ExternalID, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &r, nil
}

// membersOf reads the members of the groups of recs (by user id) into them: only users with a
// record (group_members has no foreign key to ee_scim.users; Users.Delete removes a record's
// memberships, the join hides any left from before).
func membersOf(ctx context.Context, q querier, recs []*app.GroupRecord) error {
	if len(recs) == 0 {
		return nil
	}
	ids := make([]string, len(recs))
	byID := make(map[string]*app.GroupRecord, len(recs))
	for i, r := range recs {
		ids[i], byID[r.ID] = r.ID, r
	}
	rows, err := q.Query(ctx, `select m.group_id::text, m.user_id::text from ee_scim.group_members m
		join ee_scim.users u on u.user_id = m.user_id
		where m.group_id = any($1::uuid[]) order by m.group_id, m.user_id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var gid, uid string
		if err := rows.Scan(&gid, &uid); err != nil {
			return err
		}
		r := byID[gid]
		r.Resource.Members = append(r.Resource.Members, uid)
	}
	return rows.Err()
}

// one reads one group (sql returns its columns) with its members; nil when there is none.
func one(ctx context.Context, q querier, sql string, args ...any) (*app.GroupRecord, error) {
	r, err := scanGroup(q.QueryRow(ctx, sql, args...))
	if err != nil || r == nil {
		return nil, err
	}
	return r, membersOf(ctx, q, []*app.GroupRecord{r})
}

// ByID is the group of an id with its members.
func (s *PgGroups) ByID(ctx context.Context, id string) (*app.GroupRecord, error) {
	return one(ctx, s.pool, `select `+groupColumns+` from ee_scim.groups where id = $1`, id)
}

// List is a window of the groups f picks (displayName without case, the index), oldest first
// (then by id), and how many it picks; members says whether to read the members.
func (s *PgGroups) List(ctx context.Context, f *domain.Filter, offset, limit int, members bool) ([]app.GroupRecord, int, error) {
	where, args := "", []any{}
	if f != nil {
		where, args = ` where lower(display_name) = lower($1)`, []any{f.Value}
	}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from ee_scim.groups`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out := []app.GroupRecord{}
	if limit == 0 || offset >= total {
		return out, total, nil
	}
	n := len(args)
	rows, err := s.pool.Query(ctx, `select `+groupColumns+` from ee_scim.groups`+where+
		` order by created_at, id offset $`+strconv.Itoa(n+1)+` limit $`+strconv.Itoa(n+2), append(args, offset, limit)...)
	if err != nil {
		return nil, 0, err
	}
	var recs []*app.GroupRecord
	for rows.Next() {
		r, err := scanGroup(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		recs = append(recs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if members {
		if err := membersOf(ctx, s.pool, recs); err != nil {
			return nil, 0, err
		}
	}
	for _, r := range recs {
		out = append(out, *r)
	}
	return out, total, nil
}

// Write runs fn in one transaction and commits it when fn returns nil. fn's statements run on ctx;
// the commit runs on a context detached from ctx's cancellation with its own bound (commitBound):
// by then identity has answered (and committed), and a request that ended must not lose the
// ee_scim half. Every rollback (fn's error, a panic, a failed commit) is detached and bounded too,
// as db.InTx's are.
func (s *PgGroups) Write(ctx context.Context, fn func(tx app.GroupTx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	rollback := func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitBound)
		defer cancel()
		_ = tx.Rollback(rctx)
	}
	finished := false
	defer func() {
		if !finished { // a panic is unwinding through fn
			rollback()
		}
	}()
	err = fn(&pgGroupTx{tx: tx})
	finished = true
	if err != nil {
		rollback()
		return err
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitBound)
	defer cancel()
	if err := tx.Commit(cctx); err != nil {
		rollback()
		return err
	}
	return nil
}

// pgGroupTx is the Group store inside one transaction.
type pgGroupTx struct{ tx pgx.Tx }

// Lock locks the group's row for update and reads it with its members.
func (t *pgGroupTx) Lock(ctx context.Context, id string) (*app.GroupRecord, error) {
	return one(ctx, t.tx, `select `+groupColumns+` from ee_scim.groups where id = $1 for update`, id)
}

// taken runs a statement returning a group row in a savepoint, so a violation of a unique index (a
// concurrent write the check could not see) leaves the transaction usable: the displayName index
// answers nil, the externalId index domain.ExternalIDTaken.
func (t *pgGroupTx) taken(ctx context.Context, sql string, args ...any) (*app.GroupRecord, error) {
	sp, err := t.tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	r, err := scanGroup(sp.QueryRow(ctx, sql, args...))
	if err != nil {
		_ = sp.Rollback(ctx)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			switch pgErr.ConstraintName {
			case displayNameIndex:
				return nil, nil
			case externalIDIndex:
				return nil, domain.ExternalIDTaken()
			}
		}
		return nil, err
	}
	return r, sp.Commit(ctx)
}

// setMembers makes the group's members exactly ids.
func (t *pgGroupTx) setMembers(ctx context.Context, id string, ids []string) error {
	if ids == nil {
		ids = []string{}
	}
	if _, err := t.tx.Exec(ctx, `delete from ee_scim.group_members where group_id = $1 and not (user_id = any($2::uuid[]))`, id, ids); err != nil {
		return err
	}
	_, err := t.tx.Exec(ctx, `insert into ee_scim.group_members (group_id, user_id)
		select $1, u from unnest($2::uuid[]) as u on conflict do nothing`, id, ids)
	return err
}

// write stores the row (sql) and then the members; nil when the displayName is taken.
func (t *pgGroupTx) write(ctx context.Context, g domain.GroupResource, sql string, args ...any) (*app.GroupRecord, error) {
	r, err := t.taken(ctx, sql, args...)
	if err != nil || r == nil {
		return nil, err
	}
	if err := t.setMembers(ctx, r.ID, g.Members); err != nil {
		return nil, err
	}
	return r, membersOf(ctx, t.tx, []*app.GroupRecord{r})
}

// Insert stores a new group and its members; nil when the displayName is taken.
func (t *pgGroupTx) Insert(ctx context.Context, g domain.GroupResource) (*app.GroupRecord, error) {
	return t.write(ctx, g, `insert into ee_scim.groups (display_name, external_id) values ($1, nullif($2, ''))
		returning `+groupColumns, g.DisplayName, g.ExternalID)
}

// Update replaces a group's names (updated_at now) and members; nil when the displayName is taken.
func (t *pgGroupTx) Update(ctx context.Context, id string, g domain.GroupResource) (*app.GroupRecord, error) {
	return t.write(ctx, g, `update ee_scim.groups set display_name = $2, external_id = nullif($3, ''), updated_at = now()
		where id = $1 returning `+groupColumns, id, g.DisplayName, g.ExternalID)
}

// Delete removes a group (its members go with it, on delete cascade).
func (t *pgGroupTx) Delete(ctx context.Context, id string) error {
	_, err := t.tx.Exec(ctx, `delete from ee_scim.groups where id = $1`, id)
	return err
}

// LockUsers locks the ee_scim.users rows of ids for update in user id order and returns the ids
// that have one.
func (t *pgGroupTx) LockUsers(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := t.tx.Query(ctx, `select user_id::text from ee_scim.users where user_id = any($1::uuid[]) order by user_id for update`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// GroupsOf is, for each of ids, the groups (names only) they are a member of, as this transaction
// sees them.
func (t *pgGroupTx) GroupsOf(ctx context.Context, ids []string) (map[string][]domain.GroupResource, error) {
	rows, err := t.tx.Query(ctx, `select m.user_id::text, g.display_name, coalesce(g.external_id, '')
		from ee_scim.group_members m join ee_scim.groups g on g.id = m.group_id
		where m.user_id = any($1::uuid[]) order by m.user_id, g.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]domain.GroupResource{}
	for rows.Next() {
		var uid string
		var g domain.GroupResource
		if err := rows.Scan(&uid, &g.DisplayName, &g.ExternalID); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], g)
	}
	return out, rows.Err()
}
