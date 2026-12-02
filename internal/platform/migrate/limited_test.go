package migrate

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Run sends `set statement_timeout` / `reset statement_timeout` only for a pool that starts with a
// statement_timeout: without one nothing may be sent (a session SET must not reach a pooler).
// A pool is created lazily, so this needs no database.
func TestHasStatementTimeoutOnlyForAPoolThatCarriesOne(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"postgres://u:p@127.0.0.1:1/db", false},
		{"postgres://u:p@127.0.0.1:1/db?statement_timeout=5000", true},
	} {
		cfg, err := pgxpool.ParseConfig(tc.url)
		if err != nil {
			t.Fatal(err)
		}
		pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasStatementTimeout(pool); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.url, got, tc.want)
		}
		pool.Close()
	}
}
