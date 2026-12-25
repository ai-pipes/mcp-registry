// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"
	"errors"
	"sync"
	"time"

	sciminfra "github.com/ai-pipes/mcp-registry/ee/modules/scim/infra"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// scimPoolMax is the size of the SCIM stores' own pool: the extra connections per replica the
// enterprise edition with SCIM opens (README).
const scimPoolMax = 4

// scimOpenTimeout bounds opening the pool (the first statement of a SCIM request waits for it).
const scimOpenTimeout = 10 * time.Second

// errSCIMPoolClosed is what a statement gets once the pool was closed (the shutdown).
var errSCIMPoolClosed = errors.New("scim pool closed")

// scimPool is the SCIM stores' (ee_scim: tokens, users, groups) own connection pool, separate from
// the core's (Runtime.Pool), on the same database with the same address, password and statement
// timeout, at most scimPoolMax connections.
//
// Why its own: a group write holds an ee_scim transaction (the group's and its members' row locks)
// while it calls identity, which works on the core's pool. On one shared pool, concurrent group
// writes, and Users statements waiting in Postgres on those row locks, each held a connection
// while waiting for another, so the pool ran dry and the gateway (/mcp, /readyz) starved with it.
// The invariant that rules that out: a holder of a SCIM-pool connection may wait for a core-pool
// connection; a holder of a core-pool connection never waits on a SCIM lock (identity never calls
// back into the SCIM module, and the SCIM module never holds a core-pool connection while it asks
// the SCIM pool for one). Identity and the scim_auth limiter stay on the core's pool.
//
// It opens on first use (a module's constructor does no I/O and starts no goroutine: the CLI builds
// every module for every command) and implements sciminfra.DB; Close is the module's Closer.
type scimPool struct {
	open func(ctx context.Context) (*pgxpool.Pool, error)

	mu     sync.Mutex
	pool   *pgxpool.Pool
	closed bool
}

var _ sciminfra.DB = (*scimPool)(nil)

// newSCIMPool is the pool of cfg's database, not opened yet. Its statements are traced by tracer, as
// the core pool's are; kernel.NoTracer traces nothing.
func newSCIMPool(cfg config.Config, tracer kernel.Tracer) *scimPool {
	var queries pgx.QueryTracer
	if tracer != kernel.NoTracer {
		queries = tracing.PgxTracer(tracer)
	}
	return &scimPool{open: func(ctx context.Context) (*pgxpool.Pool, error) {
		var password *string
		if cfg.DatabasePassword.IsSet() {
			p := cfg.DatabasePassword.Reveal()
			password = &p
		}
		octx, cancel := context.WithTimeout(ctx, scimOpenTimeout)
		defer cancel()
		return db.Open(octx, cfg.DatabaseURL.Reveal(), password, db.Options{
			MaxConns:         scimPoolMax,
			StatementTimeout: time.Duration(cfg.DBStatementTimeoutMS) * time.Millisecond,
			Tracer:           queries,
		})
	}}
}

// get is the pool, opened now when it is not yet; a failed open is tried again on the next use.
func (p *scimPool) get(ctx context.Context) (*pgxpool.Pool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, errSCIMPoolClosed
	}
	if p.pool == nil {
		pool, err := p.open(ctx)
		if err != nil {
			return nil, err
		}
		p.pool = pool
	}
	return p.pool, nil
}

// Close closes the pool (when it was opened); later statements get errSCIMPoolClosed. It is the
// SCIM module's Closer, so it runs after the HTTP server stopped (the CLI: when the command
// returned).
func (p *scimPool) Close(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.pool != nil {
		p.pool.Close()
		p.pool = nil
	}
	return nil
}

// Query runs on the pool.
func (p *scimPool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	pool, err := p.get(ctx)
	if err != nil {
		return nil, err
	}
	return pool.Query(ctx, sql, args...)
}

// errRow is the row of a statement that could not run: Scan answers the error.
type errRow struct{ err error }

func (r errRow) Scan(...any) error { return r.err }

// QueryRow runs on the pool.
func (p *scimPool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	pool, err := p.get(ctx)
	if err != nil {
		return errRow{err}
	}
	return pool.QueryRow(ctx, sql, args...)
}

// Exec runs on the pool.
func (p *scimPool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	pool, err := p.get(ctx)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return pool.Exec(ctx, sql, args...)
}

// Begin begins a transaction on the pool.
func (p *scimPool) Begin(ctx context.Context) (pgx.Tx, error) {
	pool, err := p.get(ctx)
	if err != nil {
		return nil, err
	}
	return pool.Begin(ctx)
}
