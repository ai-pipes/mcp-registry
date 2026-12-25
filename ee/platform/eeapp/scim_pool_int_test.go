// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	eemigrations "github.com/ai-pipes/mcp-registry/ee/migrations"
	scimapp "github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	scimhttp "github.com/ai-pipes/mcp-registry/ee/modules/scim/http"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// smallMainPool is a migrated database of its own and a pool of maxConns connections on it (the
// core's pool at DB_POOL_MAX), with the database's address.
func smallMainPool(t *testing.T, maxConns int32) (*pgxpool.Pool, string) {
	t.Helper()
	url := pgtest.StartURL(t)
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = maxConns
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := migrate.Run(context.Background(), pool,
		migrate.Set{Name: migrate.CoreSet, Files: migrations.FS},
		migrate.Set{Name: migrate.EESet, Files: eemigrations.FS}); err != nil {
		t.Fatal(err)
	}
	return pool, url
}

// withOwnPool are the SCIM ports on their own pool (newSCIMPool over the database's address),
// closed when the test ends.
func withOwnPool(t *testing.T, url string) func(app.Runtime) scimapp.Deps {
	return func(rt app.Runtime) scimapp.Deps {
		rt.Config = config.Config{DatabaseURL: config.NewSecret(url)}
		p := newSCIMPool(rt.Config, kernel.NoTracer)
		t.Cleanup(func() { _ = p.Close(context.Background()) })
		return scimDeps(rt, p)
	}
}

// A group write holds an ee_scim transaction (and row locks) while identity reads and writes the
// people: on one shared pool, three concurrent PATCHes sharing members and a Users list starved it
// (DB_POOL_MAX 2) and never finished. With the SCIM stores on their own pool, the core's pool
// holders never wait on a SCIM lock, so everything finishes.
func TestSCIMGroupWritesDoNotStarveTheMainPool(t *testing.T) {
	main, url := smallMainPool(t, 2)
	s := newSCIMUsersWith(t, main, withOwnPool(t, url))
	members := []string{s.scimUser(t, "a"), s.scimUser(t, "b"), s.scimUser(t, "c")}
	groups := make([]string, 3)
	for i := range groups {
		code, g := s.do(t, http.MethodPost, scimhttp.GroupsPath, groupJSON(fmt.Sprintf("g%d", i), ""))
		if code != 201 {
			t.Fatalf("create: %d %v", code, g)
		}
		groups[i] = g["id"].(string)
	}

	// Bounded well past the check, so a starved pool unwinds (and the pools close) instead of
	// hanging the test.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	began := time.Now()
	var wg sync.WaitGroup
	codes := make([]int, 4)
	start := make(chan struct{})
	for i, id := range groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i], _ = s.doCtx(ctx, t, http.MethodPatch, scimhttp.GroupsPath+"/"+id, patchJSON(membersOp("add", members...)))
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		codes[3], _ = s.doCtx(ctx, t, http.MethodGet, scimhttp.UsersPath, "")
	}()
	close(start)
	wg.Wait()
	if took := time.Since(began); took > 10*time.Second {
		t.Fatalf("took %s (codes %v)", took, codes)
	}
	if codes[0] != 200 || codes[1] != 200 || codes[2] != 200 || codes[3] != 200 {
		t.Fatalf("codes %v", codes)
	}
	for _, m := range members {
		s.wantPerson(t, m, "member", "g0", "g1", "g2")
	}
}
