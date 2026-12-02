//go:build integration

package app

import (
	"bytes"
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// The server's pool takes DB_POOL_MAX and DB_STATEMENT_TIMEOUT_MS.
func TestTheServerPoolFollowsTheDatabaseSettings(t *testing.T) {
	cfg := baseConfig(pgtest.StartURL(t), newKey(t))
	cfg.DBPoolMax, cfg.DBStatementTimeoutMS = 7, 30000
	var rt Runtime
	startInstance(t, cfg, func(o *Options) {
		o.modules = func(r Runtime) []Module { rt = r; return nil }
	})
	if got := rt.Pool.Config().MaxConns; got != 7 {
		t.Fatalf("pool size %d, want 7", got)
	}
	var shown string
	if err := rt.Pool.QueryRow(context.Background(), `show statement_timeout`).Scan(&shown); err != nil || shown != "30s" {
		t.Fatalf("statement_timeout %q, %v", shown, err)
	}
}

// The CLI takes the pool size but never the statement timeout: reindex and rotate-secrets-key
// are long on purpose.
func TestTheCLIPoolHasNoStatementTimeout(t *testing.T) {
	cfg := baseConfig(pgtest.StartURL(t), newKey(t))
	cfg.DBPoolMax, cfg.DBStatementTimeoutMS = 5, 1
	var size int32
	var shown string
	var out, errOut bytes.Buffer
	code := RunCLI(context.Background(), CLIOptions{
		Config: cfg, Version: "9.9.9-test", Args: []string{"probe"}, Stdout: &out, Stderr: &errOut,
		modules: func(rt Runtime) []Module {
			return []Module{{Commands: []CLICommand{{Name: "probe", Guard: GuardNone, Run: func(ctx context.Context, _ CLIIO, _ []string) error {
				size = rt.Pool.Config().MaxConns
				if err := rt.Pool.QueryRow(ctx, `show statement_timeout`).Scan(&shown); err != nil {
					return err
				}
				_, err := rt.Pool.Exec(ctx, `select pg_sleep(0.05)`)
				return err
			}}}}}
		},
	})
	if code != 0 || size != 5 || shown != "0" {
		t.Fatalf("code %d, pool size %d, statement_timeout %q, stderr %q", code, size, shown, errOut.String())
	}
}
