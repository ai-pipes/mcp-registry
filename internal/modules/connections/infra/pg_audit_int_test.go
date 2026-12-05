//go:build integration

package infra

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The audit records of a change are written by the store in the change's transaction
// (auditlog.Append on its tx): never through a second pool connection, never without the change.

type auditRow struct {
	ActorID *string
	Action  string
	Target  *string
	Meta    map[string]any
}

func auditRows(t *testing.T, pool *pgxpool.Pool) []auditRow {
	t.Helper()
	rows, err := pool.Query(context.Background(), `select actor_id::text, action, target, meta from platform.audit_log order by id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []auditRow{}
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.ActorID, &r.Action, &r.Target, &r.Meta); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func actionsOf(rows []auditRow) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Action+" "+*r.Target)
	}
	return out
}

func record(action, server string) kernel.AuditEntry {
	actor, target := userA, server
	return kernel.AuditEntry{ActorID: &actor, Action: action, Target: &target}
}

// onOneConnection is the stores over a pool of exactly one connection on the same database: a
// write that needed a second connection for its audit would wait for itself until its context ends.
func onOneConnection(t *testing.T, pool *pgxpool.Pool) (*pgxpool.Pool, Stores) {
	t.Helper()
	cfg := pool.Config()
	cfg.MaxConns, cfg.MinConns = 1, 0
	one, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(one.Close)
	return one, NewPg(one)
}

// within is a context that ends after two seconds: long enough for a write, short enough to fail
// fast if one waits for a second pool connection.
func within(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// failAuditInserts makes every insert into platform.audit_log raise, as a failing audit write would.
func failAuditInserts(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, sql := range []string{
		`create function test_fail_audit() returns trigger language plpgsql as $$
			begin raise exception 'audit insert refused by the test'; end $$`,
		`create trigger fail_audit before insert on platform.audit_log
			for each row execute function test_fail_audit()`,
	} {
		if _, err := pool.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
}

func rowCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `select count(*) from connections.connections`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestWithLockWritesItsAuditInTheSameTransaction(t *testing.T) {
	pool, _ := setup(t)
	_, one := onOneConnection(t, pool)
	err := one.Connections.WithLock(within(t), userA, "gitea", func(context.Context, *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
		return oauthConn(userA, "gitea", t0), []kernel.AuditEntry{record("connection.connect", "gitea")}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := auditRows(t, pool); len(got) != 1 || *got[0].ActorID != userA || got[0].Action != "connection.connect" || *got[0].Target != "gitea" {
		t.Fatalf("audit %+v", got)
	}
	if rowCount(t, pool) != 1 {
		t.Fatal("the connection was not written")
	}
}

func TestAFailedAuditInsertRollsTheLockedWriteBack(t *testing.T) {
	pool, s := setup(t)
	save(t, s, oauthConn(userA, "gitea", t0))
	failAuditInserts(t, pool)
	err := s.Connections.WithLock(ctxT(t), userA, "gitea", func(_ context.Context, cur *domain.Connection) (*domain.Connection, []kernel.AuditEntry, error) {
		cur.Expire(t0.Add(time.Minute))
		return cur, []kernel.AuditEntry{record("connection.expired", "gitea")}, nil
	})
	if err == nil {
		t.Fatal("the failed audit insert was swallowed")
	}
	got, _ := s.Connections.Get(ctxT(t), userA, "gitea")
	if got == nil || got.Status() != domain.StatusReady {
		t.Fatalf("the expiry survived its failed record: %+v", got)
	}
}

func TestDeleteAuditsOnlyWhatItRemoved(t *testing.T) {
	pool, _ := setup(t)
	_, one := onOneConnection(t, pool)
	ctx := within(t)
	save(t, one, oauthConn(userA, "gitea", t0))
	if c, err := one.Connections.Delete(ctx, userA, "missing", []kernel.AuditEntry{record("connection.disconnect", "missing")}); c != nil || err != nil {
		t.Fatalf("missing: %v %v", c, err)
	}
	stored, _ := one.Connections.Get(ctx, userA, "gitea")
	if c, err := one.Connections.DeleteIfCreatedAt(ctx, userA, "gitea", stored.CreatedAt().Add(time.Microsecond), []kernel.AuditEntry{record("connection.disconnect", "gitea")}); c != nil || err != nil {
		t.Fatalf("another creation time: %v %v", c, err)
	}
	if len(auditRows(t, pool)) != 0 {
		t.Fatal("a delete that removed nothing wrote a record")
	}
	if c, err := one.Connections.DeleteIfCreatedAt(ctx, userA, "gitea", stored.CreatedAt(), []kernel.AuditEntry{record("connection.disconnect", "gitea")}); c == nil || err != nil {
		t.Fatalf("own creation time: %v %v", c, err)
	}
	save(t, one, oauthConn(userA, "gitea", t0))
	if c, err := one.Connections.Delete(ctx, userA, "gitea", []kernel.AuditEntry{record("connection.disconnect", "gitea")}); c == nil || err != nil {
		t.Fatalf("delete: %v %v", c, err)
	}
	if got := actionsOf(auditRows(t, pool)); !reflect.DeepEqual(got, []string{"connection.disconnect gitea", "connection.disconnect gitea"}) {
		t.Fatalf("audit %v", got)
	}
}

func TestAFailedAuditInsertKeepsTheDeletedRow(t *testing.T) {
	pool, s := setup(t)
	save(t, s, oauthConn(userA, "gitea", t0))
	failAuditInserts(t, pool)
	if _, err := s.Connections.Delete(ctxT(t), userA, "gitea", []kernel.AuditEntry{record("connection.disconnect", "gitea")}); err == nil {
		t.Fatal("the failed audit insert was swallowed")
	}
	if rowCount(t, pool) != 1 {
		t.Fatal("deleted without its record")
	}
}

func TestDeleteForUserAuditsEachRowInItsTransaction(t *testing.T) {
	perRow := func(removed []*domain.Connection) []kernel.AuditEntry {
		out := []kernel.AuditEntry{}
		for _, c := range removed {
			out = append(out, record("connection.disconnect", c.Server()))
		}
		return out
	}
	t.Run("every row, one record each", func(t *testing.T) {
		pool, _ := setup(t)
		_, one := onOneConnection(t, pool)
		save(t, one, oauthConn(userA, "yt", t0))
		save(t, one, oauthConn(userA, "gitea", t0))
		save(t, one, oauthConn(userB, "gitea", t0))
		removed, err := one.Connections.DeleteForUser(within(t), userA, perRow)
		if err != nil || len(removed) != 2 {
			t.Fatalf("removed %v, %v", removed, err)
		}
		if got := actionsOf(auditRows(t, pool)); !reflect.DeepEqual(got, []string{"connection.disconnect gitea", "connection.disconnect yt"}) {
			t.Fatalf("audit %v", got)
		}
		// Nothing left: the builder is not called and nothing is written.
		called := false
		if _, err := one.Connections.DeleteForUser(within(t), userA, func([]*domain.Connection) []kernel.AuditEntry { called = true; return nil }); err != nil || called {
			t.Fatalf("again: called %v, %v", called, err)
		}
	})
	t.Run("up to a time", func(t *testing.T) {
		pool, _ := setup(t)
		_, one := onOneConnection(t, pool)
		save(t, one, oauthConn(userA, "gitea", t0))
		removed, err := one.Connections.DeleteCreatedUpTo(within(t), userA, time.Now().Add(time.Hour), perRow)
		if err != nil || len(removed) != 1 {
			t.Fatalf("removed %v, %v", removed, err)
		}
		if got := actionsOf(auditRows(t, pool)); !reflect.DeepEqual(got, []string{"connection.disconnect gitea"}) {
			t.Fatalf("audit %v", got)
		}
	})
	t.Run("a failed insert keeps every row", func(t *testing.T) {
		pool, s := setup(t)
		save(t, s, oauthConn(userA, "yt", t0))
		save(t, s, oauthConn(userA, "gitea", t0))
		failAuditInserts(t, pool)
		if _, err := s.Connections.DeleteForUser(ctxT(t), userA, perRow); err == nil {
			t.Fatal("the failed audit insert was swallowed")
		}
		if rowCount(t, pool) != 2 {
			t.Fatal("deleted without the records")
		}
	})
}

// patDir is a directory of one pat_user server open to everyone.
type patDir struct{}

func (patDir) PersonalServersFor(context.Context, app.Principal) ([]app.PersonalServer, error) {
	cfg := app.ServerConfig{Slug: "yt", URL: "https://mcp.example.com/yt", AuthKind: catalog.AuthPATUser}
	return []app.PersonalServer{{Slug: "yt", Name: "YouTrack", AuthKind: catalog.AuthPATUser, Config: cfg}}, nil
}

func (patDir) Config(context.Context, string) (*app.ServerConfig, error) {
	return nil, errors.New("not used")
}

func (patDir) ClientSecretFor(context.Context, app.ServerConfig) (app.ClientSecret, bool, error) {
	return app.ClientSecret{}, false, errors.New("not used")
}

// enabledPeople says everyone is enabled.
type enabledPeople struct{}

func (enabledPeople) IsUserEnabled(context.Context, string) (bool, error)     { return true, nil }
func (enabledPeople) IsUserActiveAdmin(context.Context, string) (bool, error) { return false, nil }

// refusingProvider answers every refresh with invalid_grant.
type refusingProvider struct{ *heldProvider }

func (refusingProvider) Refresh(context.Context, catalog.OAuthClientConfig, app.ClientSecret, kernel.Secret) (app.TokenSet, error) {
	return app.TokenSet{}, &app.TokenEndpointError{Status: 400, Code: "invalid_grant"}
}

// The use cases over the Postgres store on a pool of one connection: storeForEnabled's write with
// its connection.pat_saved, Disconnect's delete with its record and a refused renewal's expiry with
// connection.expired (the settling lock) each finish, so none asks for a second connection.
func TestTheUseCasesAuditOnAPoolOfOneConnection(t *testing.T) {
	pool, _ := setup(t)
	_, one := onOneConnection(t, pool)
	box := keyBox(1)
	who := app.Principal{UserID: userA, Name: "a"}
	d := app.Deps{
		Connections: one.Connections, Pending: one.Pending, Servers: patDir{}, Box: box,
		Flights: app.NewSingleFlight[app.CredentialResult](), Clock: fixedClock(t0), Secrets: ConstantTimeSecrets{},
		People: enabledPeople{},
	}
	if err := app.SavePAT(within(t), d, app.SavePATCommand{Principal: who, Server: "yt", Token: kernel.NewSecret("perm:x")}); err != nil {
		t.Fatal(err)
	}
	if err := app.Disconnect(within(t), d, app.DisconnectCommand{Principal: who, Server: "yt"}); err != nil {
		t.Fatal(err)
	}

	cfg := app.ServerConfig{
		Slug: "gitea", URL: "https://mcp.example.com/gitea", AuthKind: catalog.AuthOAuthUser,
		OAuth: &catalog.OAuthClientConfig{AuthorizeURL: "https://git.example.com/a", TokenURL: "https://git.example.com/t", ClientID: "cid"}, //nolint:gosec // G101: test data, no real credential
	}
	sealed := func(plain string) domain.Sealed {
		b, _ := box.Seal(plain)
		return domain.NewSealed(b)
	}
	soon := t0.Add(30 * time.Second)
	save(t, one, domain.ConnectOAuth(domain.OAuthConnect{
		UserID: userA, Server: "gitea", IssuedFor: fpOAuth, Now: t0,
		Tokens: domain.SealedTokens{Access: sealed("A1"), Refresh: sealed("R1"), ExpiresAt: &soon},
	}))
	d.Servers, d.OAuth = renewalDir{cfg}, refusingProvider{&heldProvider{}}
	r, err := app.ResolveForSending(within(t), d, app.ResolveQuery{UserID: userA}, cfg)
	if err != nil || r.Failure != app.FailureExpired {
		t.Fatalf("resolve: %v, %v", r.Failure, err)
	}
	got := auditRows(t, pool)
	if want := []string{"connection.pat_saved yt", "connection.disconnect yt", "connection.expired gitea"}; !reflect.DeepEqual(actionsOf(got), want) {
		t.Fatalf("audit %v, want %v", actionsOf(got), want)
	}
	if got[2].Meta["reason"] != "refresh_rejected" {
		t.Fatalf("expiry meta %v", got[2].Meta)
	}
}
