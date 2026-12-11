// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	eemigrations "github.com/ai-pipes/mcp-registry/ee/migrations"
	scimapp "github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The SCIM module's infra is tested from the edition's composition: only it may apply the ee set.
func eeDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := pgtest.Start(t)
	if _, err := migrate.Run(context.Background(), pool,
		migrate.Set{Name: migrate.CoreSet, Files: migrations.FS},
		migrate.Set{Name: migrate.EESet, Files: eemigrations.FS}); err != nil {
		t.Fatal(err)
	}
	return pool
}

type movableClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *movableClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *movableClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestSCIMTokensOnPostgres(t *testing.T) {
	pool := eeDatabase(t)
	clock := &movableClock{t: time.Now().UTC().Truncate(time.Second)}
	d := scimDeps(app.Runtime{Pool: pool, Clock: clock, Metrics: kernel.NoMetrics}, pool)
	ctx := kernel.WithAuditVia(context.Background(), kernel.AuditViaCLI)

	tok, err := scimapp.CreateToken(ctx, d, "entra")
	if err != nil {
		t.Fatal(err)
	}
	value := tok.Reveal()
	var id, hash string
	if err := pool.QueryRow(ctx, `select id::text, hash from ee_scim.tokens where name = 'entra'`).Scan(&id, &hash); err != nil {
		t.Fatal(err)
	}
	if hash != d.Hasher.Hex(value) || len(value) != len("scim_")+43 {
		t.Fatalf("stored hash %s for a token of %d characters", hash, len(value))
	}
	var leaks int
	if err := pool.QueryRow(ctx, `select (select count(*) from ee_scim.tokens t where t::text like '%' || $1 || '%')
		+ (select count(*) from platform.audit_log a where a::text like '%' || $1 || '%')`, value[len("scim_"):]).Scan(&leaks); err != nil {
		t.Fatal(err)
	}
	if leaks != 0 {
		t.Fatal("the token's value is stored")
	}
	assertAudit(t, pool, "scim.token_create", id, 1)

	if _, err := scimapp.CreateToken(ctx, d, "entra"); err == nil {
		t.Fatal("a taken name was accepted")
	} else if de, _ := kernel.AsDomainError(err); de == nil || de.Code != domain.CodeTokenExists {
		t.Fatalf("taken name: %v", err)
	}
	assertAudit(t, pool, "scim.token_create", id, 1)

	// A live token authenticates; its last use is written at most once a minute.
	c, err := scimapp.Authenticate(ctx, d, tok, "2001:db8::1")
	if err != nil || c.TokenID != id || c.Name != "entra" {
		t.Fatalf("Authenticate = %+v, %v", c, err)
	}
	first := lastUsed(t, pool, id)
	clock.add(30 * time.Second)
	_, _ = scimapp.Authenticate(ctx, d, tok, "2001:db8::1")
	if got := lastUsed(t, pool, id); !got.Equal(first) {
		t.Errorf("touched within the minute: %v then %v", first, got)
	}
	clock.add(30 * time.Second)
	_, _ = scimapp.Authenticate(ctx, d, tok, "2001:db8::1")
	if got := lastUsed(t, pool, id); !got.Equal(first.Add(time.Minute)) {
		t.Errorf("not touched after a minute: %v then %v", first, got)
	}

	list, err := scimapp.ListTokens(ctx, d)
	if err != nil || len(list) != 1 || list[0].ID != id || list[0].LastUsedAt == nil || list[0].RevokedAt != nil {
		t.Fatalf("ListTokens = %+v, %v", list, err)
	}

	// Revoked: refused at once, and a second revoke finds nothing.
	if err := scimapp.RevokeToken(ctx, d, "entra"); err != nil {
		t.Fatal(err)
	}
	assertAudit(t, pool, "scim.token_revoke", id, 1)
	var e domain.Error
	if _, err := scimapp.Authenticate(ctx, d, tok, "2001:db8::2"); !errors.As(err, &e) || e.Status != 401 {
		t.Fatalf("revoked token: %v", err)
	}
	if err := scimapp.RevokeToken(ctx, d, "entra"); err == nil {
		t.Fatal("revoked twice")
	}
	assertAudit(t, pool, "scim.token_revoke", id, 1)
	if list, _ := scimapp.ListTokens(ctx, d); len(list) != 1 || list[0].RevokedAt == nil {
		t.Fatalf("after revoke: %+v", list)
	}

	// The name is unique among the live tokens only: it can be used again, the old token stays
	// refused, and revoking the name now revokes the new one.
	tok2, err := scimapp.CreateToken(ctx, d, "entra")
	if err != nil {
		t.Fatalf("name of a revoked token: %v", err)
	}
	if _, err := scimapp.CreateToken(ctx, d, "entra"); err == nil {
		t.Fatal("a second live token of one name")
	}
	c2, err := scimapp.Authenticate(ctx, d, tok2, "2001:db8::3")
	if err != nil || c2.TokenID == id {
		t.Fatalf("new token: %+v, %v", c2, err)
	}
	if _, err := scimapp.Authenticate(ctx, d, tok, "2001:db8::3"); !errors.As(err, &e) || e.Status != 401 {
		t.Fatalf("old token after reuse of its name: %v", err)
	}
	if err := scimapp.RevokeToken(ctx, d, "entra"); err != nil {
		t.Fatal(err)
	}
	assertAudit(t, pool, "scim.token_revoke", c2.TokenID, 1)
	if _, err := scimapp.Authenticate(ctx, d, tok2, "2001:db8::3"); !errors.As(err, &e) || e.Status != 401 {
		t.Fatalf("new token after revoke: %v", err)
	}
	// Two tokens of one name are listed oldest first.
	if list, _ := scimapp.ListTokens(ctx, d); len(list) != 2 || list[0].RevokedAt == nil || list[1].RevokedAt == nil ||
		list[0].ID != id || list[1].ID != c2.TokenID {
		t.Fatalf("both revoked, oldest first: %+v", list)
	}
}

// Failed checks are counted per address in identity.rate_limits under scim_auth: the 31st within
// the minute is refused with the lock's delay and records scim.token_ip_locked once (the address
// as its IP), and nothing is counted under token_auth.
func TestSCIMAuthFailuresAreLimitedInPostgres(t *testing.T) {
	pool := eeDatabase(t)
	clock := &movableClock{t: time.Now().UTC().Truncate(time.Second)}
	d := scimDeps(app.Runtime{Pool: pool, Clock: clock, Metrics: kernel.NoMetrics, Audit: audit.NewPgAuditLog(pool)}, pool)
	ctx := context.Background()
	bad := kernel.NewSecret("sk_not-a-scim-token")
	for i := 1; i <= 31; i++ {
		_, err := scimapp.Authenticate(ctx, d, bad, "2001:db8::9")
		var e domain.Error
		if !errors.As(err, &e) {
			t.Fatalf("attempt %d: %v", i, err)
		}
		want := 401
		if i == 31 {
			want = 429
		}
		if e.Status != want {
			t.Fatalf("attempt %d: %+v", i, e)
		}
		if i == 31 && (e.RetryAfterSec < 1 || e.RetryAfterSec > 60) {
			t.Fatalf("retry after %d", e.RetryAfterSec)
		}
	}
	var scim, token int
	if err := pool.QueryRow(ctx, `select count(*) filter (where name = 'scim_auth' and key = '2001:db8::9' and locked_until is not null),
		count(*) filter (where name = 'token_auth') from identity.rate_limits`).Scan(&scim, &token); err != nil {
		t.Fatal(err)
	}
	if scim != 1 || token != 0 {
		t.Fatalf("rate_limits: scim_auth locked %d, token_auth %d", scim, token)
	}
	var locks int
	if err := pool.QueryRow(ctx, `select count(*) from platform.audit_log where action = 'scim.token_ip_locked'
		and ip = '2001:db8::9' and actor_id is null and target is null and (meta->>'retryAfterSec')::int between 1 and 60`).Scan(&locks); err != nil {
		t.Fatal(err)
	}
	if locks != 1 {
		t.Fatalf("scim.token_ip_locked records: %d", locks)
	}
}

func assertAudit(t *testing.T, pool *pgxpool.Pool, action, target string, want int) {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `select count(*) from platform.audit_log
		where action = $1 and target = $2 and actor_id is null and via = 'cli' and meta = '{"name":"entra"}'::jsonb`, action, target).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != want {
		t.Fatalf("%s records for %s: %d, want %d", action, target, n, want)
	}
}

func lastUsed(t *testing.T, pool *pgxpool.Pool, id string) time.Time {
	t.Helper()
	var at *time.Time
	if err := pool.QueryRow(context.Background(), `select last_used_at from ee_scim.tokens where id = $1`, id).Scan(&at); err != nil || at == nil {
		t.Fatalf("last_used_at: %v %v", at, err)
	}
	return *at
}
