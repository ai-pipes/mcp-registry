package infra

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgDirectoryRepository is app.DirectoryRepository on identity.users.
type pgDirectoryRepository struct{ pool *pgxpool.Pool }

var _ app.DirectoryRepository = (*pgDirectoryRepository)(nil)

// Provision inserts the person unless the sub is taken; a taken sub is read under a row lock and
// linked (a person not linked yet: directory_managed, and a disabled one blocked), returned as it is
// (linked already) or refused (a service account). Two concurrent provisions of one sub store one
// row: the loser of the insert waits on the winner's row and links or returns it.
func (r *pgDirectoryRepository) Provision(ctx context.Context, in app.NewDirectoryPerson, audit app.AuditFor[app.ProvisionedPerson]) (app.ProvisionedPerson, error) {
	var p app.ProvisionedPerson
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		u, err := scanUser(tx.QueryRow(ctx, `
      insert into identity.users (oidc_sub, name, email, groups, role, created_at, last_login_at, kind,
                                  directory_managed, directory_active, disabled)
      values ($1, $2, $3, '{}', 'member', $4, null, 'person', true, $5, not $5)
      on conflict (oidc_sub) do nothing
      returning `+userColumns, in.Sub, in.Name, in.Email, us(in.At), in.Active))
		if err == nil {
			p = app.ProvisionedPerson{User: u, Created: true}
			return appendAudit(ctx, tx, audit, p)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		existing, err := scanUser(tx.QueryRow(ctx, `select `+userColumns+` from identity.users where oidc_sub = $1 for update`, in.Sub))
		if err != nil {
			return err
		}
		if existing.Kind == domain.KindService {
			return domain.Err(domain.CodeServiceAccount, `"`+in.Sub+`" is a service account, not a person`)
		}
		if existing.DirectoryManaged {
			p = app.ProvisionedPerson{User: existing}
			return errNothingStored
		}
		u, err = scanUser(tx.QueryRow(ctx, `
      update identity.users set directory_managed = true, blocked = blocked or disabled
      where id = $1 returning `+userColumns, existing.ID))
		if err != nil {
			return err
		}
		p = app.ProvisionedPerson{User: u, Linked: true}
		return appendAudit(ctx, tx, audit, p)
	})
	if err != nil && !errors.Is(err, errNothingStored) {
		return app.ProvisionedPerson{}, err
	}
	return p, nil
}

// Change locks the persons of ids and, with guard, every active admin, in one statement ordered by
// id (Postgres locks the rows of a select ... order by ... for update in that order), so changes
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

func lockDirectoryRows(ctx context.Context, tx pgx.Tx, ids []string, guard bool) ([]domain.User, error) {
	rows, err := tx.Query(ctx, `
    select `+userColumns+` from identity.users
    where (id = any($1::uuid[]) and kind = 'person')
       or ($2 and role = 'admin' and not disabled and not blocked and access_suspended_at is null)
    order by id
    for update`, ids, guard)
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
    set name = $2, email = $3, groups = $4, role = $5, access_suspended_at = $6, directory_active = $7, disabled = $8
    where id = $1
    returning now()`,
		a.ID, a.Name, a.Email, domain.CopyGroups(a.Groups), string(a.Role), usPtr(a.AccessSuspendedAt), a.DirectoryActive, a.Disabled).Scan(&at)
	if err != nil {
		return err
	}
	if w.Change == domain.ActiveDisables {
		return endAccess(ctx, tx, a.ID, "", now, at)
	}
	return nil
}
