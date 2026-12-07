//go:build integration

package infra

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The audit records of an identity write are written by the repository in the write's own
// transaction (auditlog.Append on its tx): never through a second pool connection, never without
// the change, never for a write that changed nothing.

type auditRow struct {
	ActorID   *string
	Action    string
	Target    *string
	Meta      map[string]any
	IP        *string
	RequestID *string
	Via       *string
}

func auditRows(t *testing.T, pool *pgxpool.Pool) []auditRow {
	t.Helper()
	rows, err := pool.Query(context.Background(), `select actor_id::text, action, target, meta, host(ip), request_id, via
		from platform.audit_log order by id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []auditRow{}
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.ActorID, &r.Action, &r.Target, &r.Meta, &r.IP, &r.RequestID, &r.Via); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func auditActions(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	out := []string{}
	for _, r := range auditRows(t, pool) {
		out = append(out, r.Action)
	}
	return out
}

func sqlExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// auditEntry is a record of the action by actor (nil: none) about target (empty: none).
func auditEntry(actor *string, action, target string) kernel.AuditEntry {
	e := kernel.AuditEntry{ActorID: actor, Action: action}
	if target != "" {
		e.Target = &target
	}
	return e
}

func records(e ...kernel.AuditEntry) []kernel.AuditEntry { return e }

// recordsFor is an AuditFor that names what the store gave, as the use cases build theirs.
func userRecord(action string) app.AuditFor[domain.User] {
	return func(u domain.User) []kernel.AuditEntry { return records(auditEntry(nil, action, u.ID)) }
}

// loginRecord is userRecord for UpsertFromLogin.
func loginRecord(action string) app.AuditFor[app.UpsertedUser] {
	return func(s app.UpsertedUser) []kernel.AuditEntry { return userRecord(action)(s.User) }
}

// singleConnection is a pool of exactly one connection on the same database: a write that needed
// a second connection for its audit would wait for itself until the context ends.
func singleConnection(t *testing.T, pool *pgxpool.Pool) Adapters {
	t.Helper()
	cfg := pool.Config()
	cfg.MaxConns, cfg.MinConns = 1, 0
	one, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(one.Close)
	return NewPg(one, kernel.SystemClock{})
}

// failAuditInserts makes every insert into platform.audit_log raise, as a failing audit write would.
func failAuditInserts(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	sqlExec(t, pool, `create function test_fail_audit() returns trigger language plpgsql as $$
		begin raise exception 'audit insert refused by the test'; end $$`)
	sqlExec(t, pool, `create trigger fail_audit before insert on platform.audit_log
		for each row execute function test_fail_audit()`)
}

// Every write of the identity repositories writes its records on its own transaction: on a pool of
// one connection each finishes within the bound, and the records carry the request's context.
func TestIdentityWritesAuditInTheSameTransaction(t *testing.T) {
	pool, setupA := setup(t)
	a := singleConnection(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctx = kernel.WithAuditContext(ctx, kernel.AuditContext{IP: "203.0.113.7", RequestID: "req-1", Via: kernel.AuditViaSession})
	h := func(c string) string { return strings.Repeat(c, 64) }

	admin := newUser(t, setupA, "audit-admin")
	u := must(a.Users.UpsertFromLogin(ctx, app.UpsertLogin{Claims: domain.OIDCClaims{Sub: "audit-u", Name: "U", Groups: []string{}}, Role: domain.RoleMember, At: t0},
		loginRecord("auth.access_restored"))).User
	svc, created, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-audit", Name: "audit", Groups: []string{}, At: t0},
		userRecord("user.service_account_create"))
	if err != nil || !created {
		t.Fatalf("service account: %v %v", created, err)
	}
	if found := must(a.Users.SetGroups(ctx, svc.ID, []string{"ops"}, records(auditEntry(&admin.ID, "user.groups_set", svc.ID)))); !found {
		t.Fatal("groups")
	}
	if changed := must(a.Users.SuspendAccess(ctx, u.ID, t0, records(auditEntry(nil, "auth.access_suspended", u.ID)))); !changed {
		t.Fatal("suspend")
	}
	if err := a.Users.TouchLastLogin(ctx, u.ID, t0, false, records(auditEntry(&u.ID, "auth.access_restored", ""))); err != nil {
		t.Fatal(err)
	}
	if err := a.Sessions.Insert(ctx, app.SessionRecord{IDHash: h("s"), UserID: u.ID, CreatedAt: t0, LastSeenAt: t0, ExpiresAt: t0.Add(time.Hour)},
		records(auditEntry(&u.ID, "auth.login", ""))); err != nil {
		t.Fatal(err)
	}
	if err := a.Sessions.Delete(ctx, h("s"), records(auditEntry(&u.ID, "auth.logout", ""))); err != nil {
		t.Fatal(err)
	}
	if err := a.LoginLinks.Issue(ctx, app.LoginLinkRecord{CodeHash: h("l"), UserID: u.ID, CreatedAt: t0, ExpiresAt: t0.Add(time.Hour)},
		records(auditEntry(nil, "auth.link_issued", u.ID))); err != nil {
		t.Fatal(err)
	}
	if err := a.Sessions.LogoutAll(ctx, u.ID, records(auditEntry(&u.ID, "auth.logout_all", ""))); err != nil {
		t.Fatal(err)
	}
	tok := must(a.Tokens.Insert(ctx, app.NewToken{UserID: u.ID, Name: "ci", Prefix: "sk_a", Hash: h("a"), CreatedAt: t0, ExpiresAt: t0.Add(90 * day)},
		func(r app.TokenRecord) []kernel.AuditEntry { return records(auditEntry(&u.ID, "token.create", r.ID)) }))
	rot := must(a.Tokens.Rotate(ctx, rotation(u.ID, "ci", "b", t0.Add(time.Hour), time.Hour),
		func(r app.RotatedTokens) []kernel.AuditEntry {
			return records(auditEntry(&u.ID, "token.rotate", r.Record.ID))
		}))
	if err := a.Tokens.Revoke(ctx, rot.Record.ID, t0.Add(2*time.Hour), records(auditEntry(&u.ID, "token.revoke", rot.Record.ID))); err != nil {
		t.Fatal(err)
	}
	if found := must(a.Users.SetDisabled(ctx, u.ID, false, false, records(auditEntry(&admin.ID, "user.disable", u.ID)))); !found {
		t.Fatal("enable")
	}
	if found := must(a.Users.DisableTx(ctx, u.ID, admin.ID, t0.Add(3*time.Hour), records(auditEntry(&admin.ID, "user.disable", u.ID)))); !found {
		t.Fatal("disable")
	}

	want := []string{
		"auth.access_restored", "user.service_account_create", "user.groups_set", "auth.access_suspended",
		"auth.access_restored", "auth.login", "auth.logout", "auth.link_issued", "auth.logout_all",
		"token.create", "token.rotate", "token.revoke", "user.disable", "user.disable",
	}
	got := auditRows(t, pool)
	if acts := auditActions(t, pool); !reflect.DeepEqual(acts, want) {
		t.Fatalf("actions = %q, want %q", acts, want)
	}
	ip, req, via := "203.0.113.7", "req-1", "session"
	if r := got[9]; *r.Target != tok.ID || *r.ActorID != u.ID || *r.IP != ip || *r.RequestID != req || *r.Via != via {
		t.Fatalf("token.create row = %+v", r)
	}
	if r := got[0]; *r.Target != u.ID || got[1].Target == nil || *got[1].Target != svc.ID {
		t.Fatalf("records built from the stored rows: %+v %+v", got[0], got[1])
	}

	t.Run("the records are visible only after the commit", func(t *testing.T) {
		sqlExec(t, pool, `truncate platform.audit_log`)
		// A blocker holds the person's row: the disable waits inside its transaction after nothing
		// yet, and the audit log stays empty for other connections until it commits.
		blocker, err := pool.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := blocker.Exec(context.Background(), `select 1 from identity.users where id = $1 for update`, svc.ID); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := a.Users.DisableTx(ctx, svc.ID, admin.ID, t0, records(auditEntry(&admin.ID, "user.disable", svc.ID)))
			done <- err
		}()
		waitForALockWait(t, pool)
		if n := len(auditRows(t, pool)); n != 0 {
			t.Fatalf("%d records before the commit", n)
		}
		if err := blocker.Rollback(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if acts := auditActions(t, pool); !reflect.DeepEqual(acts, []string{"user.disable"}) {
			t.Fatalf("after the commit: %q", acts)
		}
	})
}

func TestDisableTxWritesTheEventAndTheAuditTogether(t *testing.T) {
	f := newDisableFixture(t)
	ctx := context.Background()
	if found := must(f.a.Users.DisableTx(ctx, f.u.ID, f.o.ID, t0.Add(time.Hour), records(auditEntry(&f.o.ID, "user.disable", f.u.ID)))); !found {
		t.Fatal("not found")
	}
	if n := len(f.events(t)); n != 1 {
		t.Fatalf("events = %d", n)
	}
	rows := auditRows(t, f.pool)
	if len(rows) != 1 || rows[0].Action != "user.disable" || *rows[0].ActorID != f.o.ID || *rows[0].Target != f.u.ID {
		t.Fatalf("audit = %+v", rows)
	}

	t.Run("an unknown person writes neither", func(t *testing.T) {
		if found := must(f.a.Users.DisableTx(ctx, noSuchID, f.o.ID, t0, records(auditEntry(&f.o.ID, "user.disable", noSuchID)))); found {
			t.Fatal("found")
		}
		if len(f.events(t)) != 1 || len(auditRows(t, f.pool)) != 1 {
			t.Fatal("something was written for an unknown person")
		}
	})

	t.Run("a failed audit insert rolls the whole disable back", func(t *testing.T) {
		failAuditInserts(t, f.pool)
		if _, err := f.a.Users.DisableTx(ctx, f.o.ID, f.u.ID, t0, records(auditEntry(&f.u.ID, "user.disable", f.o.ID))); err == nil {
			t.Fatal("disabled without its record")
		}
		disabled, sessions, links, live := f.state(t, f.o.ID)
		if disabled || sessions != 1 || links != 1 || live != 1 || len(f.events(t)) != 1 {
			t.Fatalf("disabled %v sessions %d links %d live %d events %d", disabled, sessions, links, live, len(f.events(t)))
		}
	})
}

func TestRotateWritesTokenRotateInItsTransaction(t *testing.T) {
	pool, a := setup(t)
	ctx := context.Background()
	owner := newUser(t, a, "rot-audit")
	old := insertToken(t, a, owner.ID, "ci", "a", t0.Add(90*day))
	now := t0.Add(time.Hour)
	audit := func(r app.RotatedTokens) []kernel.AuditEntry {
		e := auditEntry(&owner.ID, "token.rotate", r.Record.ID)
		e.Meta = map[string]any{"replaced": r.Replaced}
		return records(e)
	}

	t.Run("a refused audit insert leaves neither the new token nor the cut", func(t *testing.T) {
		failAuditInserts(t, pool)
		if _, err := a.Tokens.Rotate(ctx, rotation(owner.ID, "ci", "b", now, time.Hour), audit); err == nil {
			t.Fatal("rotated without its record")
		}
		got := must(a.Tokens.FindByID(ctx, old.ID))
		if !got.ExpiresAt.Equal(old.ExpiresAt) || countTokens(t, pool, owner.ID, false) != 1 || len(auditRows(t, pool)) != 0 {
			t.Fatalf("old expiry %v, tokens %d", got.ExpiresAt, countTokens(t, pool, owner.ID, false))
		}
		sqlExec(t, pool, `drop trigger fail_audit on platform.audit_log`)
	})

	rot := must(a.Tokens.Rotate(ctx, rotation(owner.ID, "ci", "c", now, time.Hour), audit))
	rows := auditRows(t, pool)
	if len(rows) != 1 || *rows[0].Target != rot.Record.ID || rows[0].Meta["replaced"] != float64(1) {
		t.Fatalf("audit = %+v", rows)
	}

	t.Run("no live token: nothing stored, no record", func(t *testing.T) {
		got := must(a.Tokens.Rotate(ctx, rotation(owner.ID, "nope", "d", now, time.Hour), audit))
		if got.Record != nil || len(auditRows(t, pool)) != 1 {
			t.Fatalf("rotation %+v", got)
		}
	})
}

// A write that changes nothing writes no record, and a refused audit insert undoes each write.
func TestIdentityWritesWithoutAChangeOrWithAFailedAuditStoreNothing(t *testing.T) {
	pool, a := setup(t)
	ctx := context.Background()
	h := func(c string) string { return strings.Repeat(c, 64) }
	u := newUser(t, a, "nochange")
	svc, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-nochange", Name: "n", Groups: []string{}, At: t0}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tok := insertToken(t, a, u.ID, "t", "a", t0.Add(90*day))
	if err := a.Tokens.Revoke(ctx, tok.ID, t0, nil); err != nil {
		t.Fatal(err)
	}
	if must(a.Users.SuspendAccess(ctx, u.ID, t0, nil)) != true {
		t.Fatal("suspend")
	}

	rec := records(auditEntry(nil, "x", ""))
	_, created, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-nochange", Name: "n", At: t0}, userRecord("x"))
	if err != nil || created {
		t.Fatalf("taken sub: %v %v", created, err)
	}
	if found := must(a.Users.SetGroups(ctx, u.ID, []string{"x"}, rec)); found {
		t.Fatal("a person's groups were set")
	}
	if found := must(a.Users.SetDisabled(ctx, noSuchID, true, false, rec)); found {
		t.Fatal("found")
	}
	if changed := must(a.Users.SuspendAccess(ctx, u.ID, t0.Add(time.Hour), rec)); changed {
		t.Fatal("suspended twice")
	}
	if err := a.Tokens.Revoke(ctx, tok.ID, t0.Add(time.Hour), rec); err != nil {
		t.Fatal(err)
	}
	if err := a.Sessions.Delete(ctx, h("none"), rec); err != nil {
		t.Fatal(err)
	}
	if got := must(a.Tokens.Insert(ctx, app.NewToken{UserID: noSuchID, Name: "x", Prefix: "p", Hash: h("x"), CreatedAt: t0, ExpiresAt: t0.Add(day)},
		func(app.TokenRecord) []kernel.AuditEntry { return rec })); got != nil {
		t.Fatal("stored for an unknown owner")
	}
	if n := len(auditRows(t, pool)); n != 0 {
		t.Fatalf("%d records for writes that changed nothing", n)
	}

	failAuditInserts(t, pool)
	checks := map[string]func() error{
		"UpsertFromLogin": func() error {
			_, err := a.Users.UpsertFromLogin(ctx, app.UpsertLogin{Claims: domain.OIDCClaims{Sub: "nochange", Name: "Changed", Groups: []string{}}, Role: domain.RoleAdmin, At: t0.Add(day)}, loginRecord("x"))
			return err
		},
		"CreateServiceAccount": func() error {
			_, _, err := a.Users.CreateServiceAccount(ctx, app.NewServiceAccount{Sub: "svc-new", Name: "new", Groups: []string{}, At: t0}, userRecord("x"))
			return err
		},
		"SetGroups":      func() error { _, err := a.Users.SetGroups(ctx, svc.ID, []string{"changed"}, rec); return err },
		"SetDisabled":    func() error { _, err := a.Users.SetDisabled(ctx, u.ID, true, false, rec); return err },
		"TouchLastLogin": func() error { return a.Users.TouchLastLogin(ctx, u.ID, t0.Add(day), false, rec) },
		"Insert": func() error {
			_, err := a.Tokens.Insert(ctx, app.NewToken{UserID: u.ID, Name: "new", Prefix: "p", Hash: h("n"), CreatedAt: t0, ExpiresAt: t0.Add(day)},
				func(app.TokenRecord) []kernel.AuditEntry { return rec })
			return err
		},
		"Session.Insert": func() error {
			return a.Sessions.Insert(ctx, app.SessionRecord{IDHash: h("s"), UserID: u.ID, CreatedAt: t0, LastSeenAt: t0, ExpiresAt: t0.Add(day)}, rec)
		},
		"Issue": func() error {
			return a.LoginLinks.Issue(ctx, app.LoginLinkRecord{CodeHash: h("l"), UserID: u.ID, CreatedAt: t0, ExpiresAt: t0.Add(day)}, rec)
		},
	}
	for name, fn := range checks {
		if fn() == nil {
			t.Errorf("%s succeeded without its record", name)
		}
	}
	got := must(a.Users.FindByID(ctx, u.ID))
	if got.Name != "N nochange" || got.Role != domain.RoleMember || got.Disabled || got.AccessSuspendedAt == nil {
		t.Fatalf("the person changed: %+v", got)
	}
	if s := must(a.Users.FindByID(ctx, svc.ID)); len(s.Groups) != 0 {
		t.Fatalf("groups changed: %v", s.Groups)
	}
	if must(a.Users.FindBySub(ctx, "svc-new")) != nil || countTokens(t, pool, u.ID, false) != 1 ||
		must(a.Sessions.FindByHash(ctx, h("s"))) != nil || must(a.LoginLinks.Consume(ctx, h("l"))) != nil {
		t.Fatal("a write stayed without its record")
	}
}

// UpsertFromLogin tells an insert from an update ((xmax = 0) of the returned row), hands that to the
// audit callback and writes what the callback returns in the upsert's transaction, on one
// connection; a failed audit insert leaves the row as it was.
func TestUpsertFromLoginTellsAnInsertFromAnUpdate(t *testing.T) {
	pool, _ := setup(t)
	a := singleConnection(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var seen []bool
	audit := func(s app.UpsertedUser) []kernel.AuditEntry {
		seen = append(seen, s.Inserted)
		action := "user.groups_changed"
		if s.Inserted {
			action = "user.create"
		}
		return records(auditEntry(&s.User.ID, action, s.User.ID))
	}
	login := func(groups ...string) (app.UpsertedUser, error) {
		return a.Users.UpsertFromLogin(ctx, app.UpsertLogin{
			Claims: domain.OIDCClaims{Sub: "inserted-or-not", Name: "N", Groups: groups}, Role: domain.RoleMember, At: t0,
		}, audit)
	}

	first := must(login("a"))
	second := must(login("b"))
	if !first.Inserted || second.Inserted || first.User.ID != second.User.ID {
		t.Fatalf("first %+v, second %+v: want an insert, then an update of the same row", first, second)
	}
	if !reflect.DeepEqual(seen, []bool{true, false}) {
		t.Fatalf("the callback saw inserted = %v, want [true false]", seen)
	}
	rows := auditRows(t, pool)
	if len(rows) != 2 || rows[0].Action != "user.create" || rows[1].Action != "user.groups_changed" ||
		rows[0].Target == nil || *rows[0].Target != first.User.ID {
		t.Fatalf("audit rows = %+v", rows)
	}

	failAuditInserts(t, pool)
	if _, err := login("c"); err == nil {
		t.Fatal("the upsert succeeded although its audit insert failed")
	}
	if u := must(a.Users.FindBySub(ctx, "inserted-or-not")); u == nil || !reflect.DeepEqual(u.Groups, []string{"b"}) {
		t.Fatalf("after the failed upsert: %+v, want the groups of the last committed sign-in", u)
	}
}
