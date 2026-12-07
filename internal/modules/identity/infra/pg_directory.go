package infra

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgDirectoryRepository is app.DirectoryRepository on identity.users.
type pgDirectoryRepository struct{ pool *pgxpool.Pool }

var _ app.DirectoryRepository = (*pgDirectoryRepository)(nil)

// Provision inserts the person unless the sub is taken; a taken sub is refused (a service account)
// or locked with every active admin (in id order, as Change) and linked by domain.PlanDirectoryLink
// (directory_managed, a disabled person blocked, the directory's active flag applied: a link that
// disables runs endAccess, the event without by, under the last-admin guard), or returned as it is
// (linked already). Two concurrent provisions of one sub store one row: the loser of the insert
// waits on the winner's row and links or returns it.
func (r *pgDirectoryRepository) Provision(ctx context.Context, in app.NewDirectoryPerson, audit app.AuditFor[app.ProvisionedPerson]) (app.ProvisionedPerson, error) {
	var p app.ProvisionedPerson
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		created, err := scanUser(tx.QueryRow(ctx, `
      insert into identity.users (oidc_sub, name, email, groups, role, created_at, last_login_at, kind,
                                  directory_managed, directory_active, disabled, directory_groups_set)
      values ($1, $2, $3, '{}', 'member', $4, null, 'person', true, $5, not $5, true)
      on conflict (oidc_sub) do nothing
      returning `+userColumns, in.Sub, in.Name, in.Email, us(in.At), in.Active))
		if err == nil {
			p = app.ProvisionedPerson{User: created, Created: true}
			return appendAudit(ctx, tx, audit, p)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var id, kind string
		if err := tx.QueryRow(ctx, `select id::text, kind from identity.users where oidc_sub = $1`, in.Sub).Scan(&id, &kind); err != nil {
			return err
		}
		if kind == string(domain.KindService) {
			return domain.Err(domain.CodeServiceAccount, `"`+in.Sub+`" is a service account, not a person`)
		}
		// The person and every active admin, locked in id order as Change locks them: a link
		// that disables is judged by the last-admin guard like any directory change.
		locked, err := lockDirectoryRows(ctx, tx, []string{id}, true)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(locked, func(u domain.User) bool { return u.ID == id })
		if i < 0 || locked[i].OIDCSub != in.Sub {
			return errors.New("directory provision: the person changed while it was linked")
		}
		existing := locked[i]
		if existing.DirectoryManaged {
			p = app.ProvisionedPerson{User: existing}
			return errNothingStored
		}
		next, change, _ := domain.PlanDirectoryLink(existing, in.Active)
		after := slices.Clone(locked)
		after[i] = next
		if domain.WouldLeaveNoAdmin(locked, after) {
			return domain.Err(domain.CodeLastAdmin, domain.LastAdminMessage)
		}
		var at time.Time
		u, err := scanUser(rowWithTail{tx.QueryRow(ctx, `
      update identity.users set directory_managed = true, blocked = $2, directory_active = $3, disabled = $4,
                                directory_groups_set = $5
      where id = $1 returning `+userColumns+`, now()`, id, next.Blocked, next.DirectoryActive, next.Disabled, next.DirectoryGroupsSet), &at})
		if err != nil {
			return err
		}
		disabled := change == domain.ActiveDisables
		if disabled {
			if err := endAccess(ctx, tx, id, "", in.At, at); err != nil {
				return err
			}
		}
		p = app.ProvisionedPerson{User: u, Linked: true, Disabled: disabled}
		return appendAudit(ctx, tx, audit, p)
	})
	if err != nil && !errors.Is(err, errNothingStored) {
		return app.ProvisionedPerson{}, err
	}
	return p, nil
}

// Change locks the persons of ids and, with guard, every active admin, in one statement ordered by
// id (Postgres locks the rows of a select ... order by ... for no key update in that order), so changes
// that touch overlapping rows wait for each other instead of deadlocking, and a change that waited
// sees the admins as the earlier one left them (an admin demoted meanwhile no longer matches and is
// not returned). The plan's writes and records follow in the same transaction.
func (r *pgDirectoryRepository) Change(ctx context.Context, ids []string, guard bool, now time.Time, plan app.DirectoryPlan) error {
	uuids := make([]string, 0, len(ids))
	for _, id := range ids {
		if isUUID(id) {
			uuids = append(uuids, id)
		}
	}
	return db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := lockDirectoryRows(ctx, tx, uuids, guard)
		if err != nil {
			return err
		}
		writes, audit, err := plan(locked)
		if err != nil {
			return err
		}
		for _, w := range writes {
			if err := writeDirectoryRow(ctx, tx, w, now); err != nil {
				return err
			}
		}
		return auditlog.Append(ctx, tx, audit)
	})
}

// lockDirectoryRows locks the persons of ids and, with guard, every active admin, in id order, with
// for no key update: directory changes serialise on the rows as with for update, while the inserts
// that only reference a person (a session, a token, a local group membership: key share) do not
// wait for them.
func lockDirectoryRows(ctx context.Context, tx pgx.Tx, ids []string, guard bool) ([]domain.User, error) {
	rows, err := tx.Query(ctx, `
    select `+userColumns+` from identity.users
    where (id = any($1::uuid[]) and kind = 'person')
       or ($2 and role = 'admin' and not disabled and not blocked and access_suspended_at is null)
    order by id
    for no key update`, ids, guard)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	locked := []domain.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		locked = append(locked, u)
	}
	return locked, rows.Err()
}

// writeDirectoryRow writes the directory-owned fields of w.After and, for a disable, the rest of it
// (endAccess, without an actor).
func writeDirectoryRow(ctx context.Context, tx pgx.Tx, w app.DirectoryWrite, now time.Time) error {
	a := w.After
	var at time.Time
	err := tx.QueryRow(ctx, `
    update identity.users
    set name = $2, email = $3, groups = $4, role = $5, access_suspended_at = $6, directory_active = $7, disabled = $8,
        directory_groups_set = $9
    where id = $1
    returning now()`,
		a.ID, a.Name, a.Email, domain.CopyGroups(a.Groups), string(a.Role), usPtr(a.AccessSuspendedAt), a.DirectoryActive, a.Disabled,
		a.DirectoryGroupsSet).Scan(&at)
	if err != nil {
		return err
	}
	if w.Change == domain.ActiveDisables {
		return endAccess(ctx, tx, a.ID, "", now, at)
	}
	return nil
}

// SetBlocked locks the directory-managed person id (for no key update, as lockDirectoryRows), applies
// domain.PlanBlock and writes blocked and disabled; a block that disables runs endAccess with by as
// the event's by, in the same transaction as the audit records. Another id writes nothing.
func (r *pgDirectoryRepository) SetBlocked(ctx context.Context, id string, blocked bool, by string, now time.Time, audit []kernel.AuditEntry) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		u, err := scanUser(tx.QueryRow(ctx, `
      select `+userColumns+` from identity.users
      where id = $1 and kind = 'person' and directory_managed
      for no key update`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		next, change := domain.PlanBlock(u, blocked)
		var at time.Time
		if err := tx.QueryRow(ctx, `update identity.users set blocked = $2, disabled = $3 where id = $1 returning now()`,
			id, next.Blocked, next.Disabled).Scan(&at); err != nil {
			return err
		}
		if change == domain.ActiveDisables {
			if err := endAccess(ctx, tx, id, by, now, at); err != nil {
				return err
			}
		}
		return auditlog.Append(ctx, tx, audit)
	})
	if errors.Is(err, errNothingStored) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Unlink drops the mark of the directory-managed person id in one statement: directory_managed
// false, blocked false, directory_active true, directory_groups_set false, disabled as it is; the audit records only when a
// row changed, in its transaction.
func (r *pgDirectoryRepository) Unlink(ctx context.Context, id string, audit []kernel.AuditEntry) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	return changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `
      update identity.users set directory_managed = false, blocked = false, directory_active = true, directory_groups_set = false
      where id = $1 and kind = 'person' and directory_managed`, id)
	})
}
