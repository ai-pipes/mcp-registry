//go:build integration

// Package pgtest is the support of integration tests: a throwaway Postgres and a free port.
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/url"
	"sync"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// image is the same pinned pgvector image as dbImage in compat/harness/stack.go (that package is
// behind the compat build tag and cannot be imported here). TestImageMatchesCompatHarness fails
// when the two differ: bump both together.
const image = "pgvector/pgvector:pg17@sha256:5b07d56d9dff59b4dcfa6bb385f1870c9c4a2f30389bab4444e8d361e0739061"

const (
	adminUser     = "postgres"
	adminPassword = "pgtest"
	adminDB       = "postgres"
)

var (
	once      sync.Once
	adminURL  string
	startErr  error
	container *postgres.PostgresContainer
)

// server starts the container once per test binary; the reaper removes it when the binary exits.
func server(t *testing.T) string {
	t.Helper()
	once.Do(func() {
		ctx := context.Background()
		c, err := postgres.Run(ctx, image,
			postgres.WithDatabase(adminDB),
			postgres.WithUsername(adminUser),
			postgres.WithPassword(adminPassword),
			postgres.BasicWaitStrategies(),
		)
		if err != nil {
			startErr = err
			return
		}
		container = c
		adminURL, startErr = c.ConnectionString(ctx, "sslmode=disable")
	})
	if startErr != nil {
		t.Fatalf("pgtest: cannot start Postgres (is Docker running?): %v", startErr)
	}
	return adminURL
}

// Exec runs cmd inside the shared Postgres container (as its default user, with the server's client
// tools such as pg_dump and pg_restore at hand) and returns its exit code and combined output. A
// test uses it to run a documented operator command exactly as an operator would.
func Exec(t *testing.T, cmd ...string) (int, string) {
	t.Helper()
	server(t)
	code, r, err := container.Exec(context.Background(), cmd, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("pgtest: exec %v: %v", cmd, err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("pgtest: exec %v output: %v", cmd, err)
	}
	return code, string(out)
}

// StartURL gives the test its own empty database on the shared container and returns its
// connection string. The database is dropped when the test ends.
func StartURL(t *testing.T) string {
	t.Helper()
	base := server(t)
	ctx := context.Background()

	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	name := "t_" + hex.EncodeToString(b[:])

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("pgtest: admin connection: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, `create database `+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("pgtest: create database: %v", err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			t.Logf("pgtest: cannot drop %s: %v", name, err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if _, err := c.Exec(context.Background(), `drop database if exists `+pgx.Identifier{name}.Sanitize()+` with (force)`); err != nil {
			t.Logf("pgtest: cannot drop %s: %v", name, err)
		}
	})

	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// Start gives the test its own empty database and a pool on it, closed when the test ends.
func Start(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), StartURL(t))
	if err != nil {
		t.Fatalf("pgtest: pool: %v", err)
	}
	t.Cleanup(pool.Close) // runs before the drop registered inside StartURL
	return pool
}

// StartMigrated is Start with every migration applied: the schema the application runs on. A test
// of a module's or a leaf's SQL uses it instead of importing the migration packages itself.
func StartMigrated(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := Start(t)
	if _, err := migrate.Run(context.Background(), pool, migrate.Set{Name: migrate.CoreSet, Files: migrations.FS}); err != nil {
		t.Fatalf("pgtest: migrations: %v", err)
	}
	return pool
}
