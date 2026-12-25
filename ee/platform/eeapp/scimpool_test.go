// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The SCIM pool opens on first use: building it does nothing, a failed open is every statement's
// error and is tried again next time, and after Close nothing opens.
func TestTheSCIMPoolOpensOnFirstUse(t *testing.T) {
	ctx := context.Background()
	down := errors.New("down")
	opens := 0
	p := &scimPool{open: func(context.Context) (*pgxpool.Pool, error) { opens++; return nil, down }}
	if opens != 0 {
		t.Fatal("opened when built")
	}
	if _, err := p.Query(ctx, "select 1"); !errors.Is(err, down) {
		t.Errorf("Query: %v", err)
	}
	var n int
	if err := p.QueryRow(ctx, "select 1").Scan(&n); !errors.Is(err, down) {
		t.Errorf("QueryRow: %v", err)
	}
	if _, err := p.Exec(ctx, "select 1"); !errors.Is(err, down) {
		t.Errorf("Exec: %v", err)
	}
	if _, err := p.Begin(ctx); !errors.Is(err, down) {
		t.Errorf("Begin: %v", err)
	}
	if opens != 4 {
		t.Errorf("opens %d, want one per statement while it fails", opens)
	}
	if err := p.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(ctx, "select 1"); !errors.Is(err, errSCIMPoolClosed) || opens != 4 {
		t.Errorf("after Close: %v, opens %d", err, opens)
	}
}

// newSCIMPool opens the configured database through db.Open (whose errors never quote the address).
func TestNewSCIMPoolOpensTheConfiguredDatabase(t *testing.T) {
	cfg := config.Config{
		DatabaseURL:      config.NewSecret("postgres://u@127.0.0.1:1/db?sslmode=disable&connect_timeout=1"),
		DatabasePassword: config.NewSecret("pw"),
	}
	p := newSCIMPool(cfg, kernel.NoTracer)
	defer func() { _ = p.Close(context.Background()) }()
	_, err := p.Exec(context.Background(), "select 1")
	if err == nil {
		t.Fatal("opened a database that is not there")
	}
	if msg := err.Error(); msg == "" || strings.Contains(msg, "127.0.0.1") || strings.Contains(msg, "pw") {
		t.Errorf("error %q", msg)
	}
}
