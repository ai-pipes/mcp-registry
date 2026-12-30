package infra

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/auditlog"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgUserRepository is app.UserRepository on identity.users.
type pgUserRepository struct{ pool *pgxpool.Pool }

var _ app.UserRepository = (*pgUserRepository)(nil)

// userColumns end with the user's local groups (localGroupsOfUser), so every read of a user, and
// every write that returns the row, carries them in its one statement.
const userColumns = `id::text, oidc_sub, name, email, groups, role, disabled, created_at, last_login_at, access_suspended_at, kind, owner_id::text, directory_managed, blocked, directory_active, directory_groups_set, ecosystem_managed, ecosystem_groups, ` + localGroupsOfUser

// scanUser reads userColumns, then the caller's own extra columns.
func scanUser(row pgx.Row, extra ...any) (domain.User, error) {
	var u domain.User
	var role, kind string
	var groups, ecosystem, local []string
	var created time.Time
	err := row.Scan(append([]any{&u.ID, &u.OIDCSub, &u.Name, &u.Email, &groups, &role, &u.Disabled, &created, &u.LastLoginAt, &u.AccessSuspendedAt, &kind, &u.OwnerID, &u.DirectoryManaged, &u.Blocked, &u.DirectoryActive, &u.DirectoryGroupsSet, &u.EcosystemManaged, &ecosystem, &local}, extra...)...)
	if err != nil {
		return domain.User{}, err
	}
	u.Role = domain.Role(role)
	u.Kind = domain.Kind(kind)
	u.Groups = domain.CopyGroups(groups)
	u.EcosystemGroups = domain.CopyGroups(ecosystem)
	u.LocalGroups = domain.CopyGroups(local)
	u.CreatedAt = created.UTC()
	u.LastLoginAt = utcPtr(u.LastLoginAt)
	u.AccessSuspendedAt = utcPtr(u.AccessSuspendedAt)
	return u, nil
}

func (r *pgUserRepository) FindByID(ctx context.Context, id string) (*domain.User, error) {
	if !isUUID(id) {
		return nil, nil
	}
	return one(scanUser(r.pool.QueryRow(ctx, `select `+userColumns+` from identity.users where id = $1`, id)))
}

// FindByIDs reads the users of ids in one statement; ids that are not UUIDs are never sent.
func (r *pgUserRepository) FindByIDs(ctx context.Context, ids []string) ([]domain.User, error) {
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if isUUID(id) {
			valid = append(valid, id)
		}
	}
	out := []domain.User{}
	if len(valid) == 0 {
		return out, nil
	}
	rows, err := r.pool.Query(ctx, `select `+userColumns+` from identity.users where id = any($1::uuid[]) order by id`, valid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r *pgUserRepository) FindBySub(ctx context.Context, sub string) (*domain.User, error) {
	return one(scanUser(r.pool.QueryRow(ctx, `select `+userColumns+` from identity.users where oidc_sub = $1`, sub)))
}

// UpsertFromLogin inserts or refreshes a person; a conflict on oidc_sub never touches disabled or
// created_at, and clears access_suspended_at in the same statement. With in.DirectoryMode ($9) a
// directory-managed person keeps name and email and, once the directory has set their groups
// (directory_groups_set, domain.DirectoryOwnsGroups), groups and access_suspended_at (the
// directory's: only it lifts its suspensions); their role is then decided in the statement from the row's groups as stored now (domain.DirectoryRole:
// AccessFor's exact name match of in.AdminGroup, else member), so a directory change that committed
// after the caller's read is never overwritten by a role computed from that read. The row of a service account is
// never updated (the use cases refuse its sub before; a service account created in between is
// refused here): no row comes back, which is the service_account refusal, and nothing is written.
// The audit records built from the stored row go in the same transaction. Inserted is (xmax = 0)
// of the returned row: a fresh insert has no deleting transaction, an updated row carries this one.
func (r *pgUserRepository) UpsertFromLogin(ctx context.Context, in app.UpsertLogin, audit app.AuditFor[app.UpsertedUser]) (app.UpsertedUser, error) {
	at := us(in.At)
	var u app.UpsertedUser
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		u, err = scanUpserted(tx.QueryRow(ctx, `
      insert into identity.users (oidc_sub, name, email, groups, role, created_at, last_login_at)
      values ($1, $2, $3, $4, $5, $6, $7)
      on conflict (oidc_sub) do update
        set name = case when $9::boolean and identity.users.directory_managed then identity.users.name else excluded.name end,
            email = case when $9::boolean and identity.users.directory_managed then identity.users.email else excluded.email end,
            groups = case when $9::boolean and identity.users.directory_managed and identity.users.directory_groups_set
                          then identity.users.groups else excluded.groups end,
            role = case when not ($9::boolean and identity.users.directory_managed and identity.users.directory_groups_set) then excluded.role
                        when $8 = any(identity.users.groups) then 'admin' else 'member' end,
            last_login_at = excluded.last_login_at,
            access_suspended_at = case when $9::boolean and identity.users.directory_managed and identity.users.directory_groups_set
                                       then identity.users.access_suspended_at else null end
        where identity.users.kind = 'person'
      returning `+userColumns+`, (xmax = 0)`,
			in.Claims.Sub, in.Claims.Name, in.Claims.Email, domain.CopyGroups(in.Claims.Groups), string(in.Role), at, at, in.AdminGroup, in.DirectoryMode))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Err(domain.CodeServiceAccount, `"`+in.Claims.Sub+`" is a service account, not a person`)
		}
		if err != nil {
			return err
		}
		return appendAudit(ctx, tx, audit, u)
	})
	if err != nil {
		return app.UpsertedUser{}, err
	}
	return u, nil
}

// scanUpserted reads userColumns followed by the inserted flag.
func scanUpserted(row pgx.Row) (app.UpsertedUser, error) {
	var inserted bool
	u, err := scanUser(rowWithTail{row, &inserted})
	if err != nil {
		return app.UpsertedUser{}, err
	}
	return app.UpsertedUser{User: u, Inserted: inserted}, nil
}

// rowWithTail scans a row whose last columns go to tail, after the destinations its reader names.
type rowWithTail struct {
	pgx.Row
	tail any
}

func (r rowWithTail) Scan(dest ...any) error { return r.Row.Scan(append(dest, r.tail)...) }

// CreateServiceAccount inserts a service account unless its sub is taken; on a conflict nothing
// is written (no audit record either) and created is false. The conflict is the unique constraint
// on identity.users.oidc_sub (0002_identity.sql), one namespace for people and service accounts: a
// person's sub is taken too, and two concurrent creations of one name store one row.
func (r *pgUserRepository) CreateServiceAccount(ctx context.Context, in app.NewServiceAccount, audit app.AuditFor[domain.User]) (domain.User, bool, error) {
	return r.insertUnlessTaken(ctx, audit, `
      insert into identity.users (oidc_sub, name, email, groups, role, created_at, last_login_at, kind, owner_id)
      values ($1, $2, null, $3, 'member', $4, null, 'service', $5::uuid)
      on conflict (oidc_sub) do nothing
      returning `+userColumns,
		in.Sub, in.Name, domain.CopyGroups(in.Groups), us(in.At), in.OwnerID)
}

// CreateManagedAgent is CreateServiceAccount for an account the agents registry manages: no owner,
// no groups of its own, and the groups of the token that created it.
func (r *pgUserRepository) CreateManagedAgent(ctx context.Context, in app.NewManagedAgent, audit app.AuditFor[domain.User]) (domain.User, bool, error) {
	return r.insertUnlessTaken(ctx, audit, `
      insert into identity.users (oidc_sub, name, email, groups, role, created_at, last_login_at, kind, ecosystem_managed, ecosystem_groups)
      values ($1, $2, null, '{}', 'member', $3, null, 'service', true, $4)
      on conflict (oidc_sub) do nothing
      returning `+userColumns,
		in.Sub, in.Name, us(in.At), domain.CopyGroups(in.Groups))
}

// insertUnlessTaken runs an insert of one user that does nothing on a taken sub and returns
// userColumns, with the audit records of the stored row in its transaction.
func (r *pgUserRepository) insertUnlessTaken(ctx context.Context, audit app.AuditFor[domain.User], query string, args ...any) (domain.User, bool, error) {
	var u domain.User
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		u, err = scanUser(tx.QueryRow(ctx, query, args...))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNothingStored
		}
		if err != nil {
			return err
		}
		return appendAudit(ctx, tx, audit, u)
	})
	if errors.Is(err, errNothingStored) {
		return domain.User{}, false, nil
	}
	if err != nil {
		return domain.User{}, false, err
	}
	return u, true, nil
}

// SetEcosystemGroups writes the groups of an agent's token to its account and marks it managed; a
// disabled account, a person, an unknown id and an account that already agrees are not written,
// and nothing is recorded. The condition is part of the update, so of concurrent requests with the
// same groups one writes and one records.
func (r *pgUserRepository) SetEcosystemGroups(ctx context.Context, id string, groups []string, audit []kernel.AuditEntry) (*domain.User, error) {
	if !isUUID(id) {
		return nil, nil
	}
	var u domain.User
	err := writeTx(ctx, r.pool, audit, func(tx pgx.Tx) error {
		var err error
		u, err = scanUser(tx.QueryRow(ctx, `
      update identity.users set ecosystem_managed = true, ecosystem_groups = $2
      where id = $1 and kind = 'service' and not disabled
        and (not ecosystem_managed or ecosystem_groups is distinct from $2)
      returning `+userColumns, id, domain.CopyGroups(groups)))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// SetGroups replaces the groups of a service account; a person's row is never written (where kind
// = 'service'), so found is false for a person as for an unknown id, and no record is written.
func (r *pgUserRepository) SetGroups(ctx context.Context, id string, groups []string, audit []kernel.AuditEntry) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	return changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `update identity.users set groups = $2 where id = $1 and kind = 'service'`, id, domain.CopyGroups(groups))
	})
}

// Rekey sets a person's oidc_sub; the row id, and so everything that points at it, stays. A sub any
// row holds violates the unique oidc_sub inside the same statement: ErrSubTaken, nothing written.
func (r *pgUserRepository) Rekey(ctx context.Context, from, to string, audit []kernel.AuditEntry) (bool, error) {
	found, err := changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `update identity.users set oidc_sub = $2 where oidc_sub = $1 and kind = 'person'`, from, to)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return false, app.ErrSubTaken
	}
	return found, err
}

func (r *pgUserRepository) List(ctx context.Context) ([]domain.User, error) {
	// Only the list shows the agent's state: the service account named after the agent.
	rows, err := r.pool.Query(ctx, `select `+userColumns+`, coalesce(a.state, '')
    from identity.users
    left join identity.ecosystem_agents a on kind = 'service' and oidc_sub = $1 || a.agent_id::text
    order by created_at, name`, domain.CallTokenSubPrefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.User{}
	for rows.Next() {
		var state domain.AgentState
		u, err := scanUser(rows, &state)
		if err != nil {
			return nil, err
		}
		u.EcosystemState = state
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountEnabledPeople counts the rows domain.TakesASeat counts: enabled people who signed in.
func (r *pgUserRepository) CountEnabledPeople(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `select count(*) from identity.users where kind = 'person' and not disabled and last_login_at is not null`).Scan(&n)
	return n, err
}

// SetDisabled updates the flag and writes the audit records in one transaction; an unknown person
// writes neither. With directoryMode ($3) a person the directory linked after the caller read them
// (the use case blocks a person the directory owns through DirectoryRepository.SetBlocked) gets the
// flag as their block, so the directory never lifts it, with Disabled as
// domain.EffectiveDisabled. Without it a linked person's flag is the plain one, and the admin's
// enable also clears the directory's deactivation (directory_active true, blocked false).
func (r *pgUserRepository) SetDisabled(ctx context.Context, id string, disabled, directoryMode bool, audit []kernel.AuditEntry) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	return changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `
      update identity.users
      set disabled = case when $3::boolean and directory_managed then $1 or not directory_active else $1 end,
          blocked = case when directory_managed then $1 else blocked end,
          directory_active = case when directory_managed and not $3::boolean and not $1 then true else directory_active end
      where id = $2`, disabled, id, directoryMode)
	})
}

// DisableTx is the whole of disabling in one transaction: the flag, the person's sessions and login
// links, their live tokens (revoked_at of earlier revocations stays), their OAuth chains and codes
// (deleted), the identity.user_disabled event in platform.outbox and the audit records
// (user.disable) in platform.audit_log. An unknown
// person writes nothing; any failure (a failed audit insert included) rolls all of it back. The
// event's at is the database's now() of this transaction, the clock connections.created_at is
// written with, so connections compares the two on one clock (now, the process clock, dates the
// token revocations as before). A person the directory linked after the caller read them is
// blocked too (as SetDisabled), so the directory never lifts it.
func (r *pgUserRepository) DisableTx(ctx context.Context, id string, by string, now time.Time, audit []kernel.AuditEntry) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	errNotFound := errors.New("no such person")
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var at time.Time
		err := tx.QueryRow(ctx, `update identity.users set disabled = true, blocked = blocked or directory_managed where id = $1 returning now()`, id).Scan(&at)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if err := endAccess(ctx, tx, id, by, now, at); err != nil {
			return err
		}
		return auditlog.Append(ctx, tx, audit)
	})
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// endAccess is the rest of disabling the person id, on tx after the update that set the flag
// (which locked the row): their sessions and login links deleted, their live tokens revoked at now
// (revoked_at of earlier revocations stays), their OAuth chains and codes deleted, what the bridge keeps of them deleted, and the event
// identity.user_disabled (by, at: the database's now() of the transaction; an empty by is left out)
// appended to the outbox.
func endAccess(ctx context.Context, tx pgx.Tx, id, by string, now, at time.Time) error {
	if _, err := tx.Exec(ctx, `delete from identity.sessions where user_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from identity.login_links where user_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update identity.tokens set revoked_at = $1 where user_id = $2 and revoked_at is null`, us(now), id); err != nil {
		return err
	}
	// The person's OAuth chains (each chain's row, then its tokens by cascade), then their
	// unredeemed codes: the person's row is locked (by the update before) before either, the order
	// Redeem takes them in too. A Redeem that locked the person first has committed its chain by
	// now, so this delete sees it.
	if _, err := tx.Exec(ctx, `delete from identity.oauth_grants where user_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from identity.oauth_codes where user_id = $1`, id); err != nil {
		return err
	}
	// What the bridge keeps of them: the delegation, a waited-for consent, a sign-in under way.
	for _, q := range []string{
		`delete from identity.bridge_delegations where user_id = $1`,
		`delete from identity.bridge_consents where user_id = $1`,
		`delete from identity.bridge_logins where user_id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return err
		}
	}
	return outbox.Append(ctx, tx, []kernel.Event{domain.UserDisabledEvent(id, by, at)})
}

// TouchLastLogin records a sign-in and lifts a suspension in the same statement (not that of a
// person whose groups the directory set, with directoryMode, $3: only the directory lifts those), with the
// audit records in its transaction.
func (r *pgUserRepository) TouchLastLogin(ctx context.Context, id string, at time.Time, directoryMode bool, audit []kernel.AuditEntry) error {
	if !isUUID(id) {
		return nil
	}
	return writeTx(ctx, r.pool, audit, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
      update identity.users
      set last_login_at = $1,
          access_suspended_at = case when $3::boolean and directory_managed and directory_groups_set then access_suspended_at else null end
      where id = $2`, us(at), id, directoryMode)
		return err
	})
}

// SuspendAccess sets access_suspended_at only when it is not set yet, so a repeated refusal keeps
// the first time and reports changed=false; only the suspension that changed the row writes the
// audit records (auth.access_suspended), in its transaction.
func (r *pgUserRepository) SuspendAccess(ctx context.Context, id string, at time.Time, audit []kernel.AuditEntry) (bool, error) {
	if !isUUID(id) {
		return false, nil
	}
	return changeTx(ctx, r.pool, audit, func(tx pgx.Tx) (pgconn.CommandTag, error) {
		return tx.Exec(ctx, `update identity.users set access_suspended_at = $2 where id = $1 and access_suspended_at is null`, id, us(at))
	})
}
