//go:build integration

package db_test

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5"
)

// oddChars has the characters that break a naive connection string.
const oddChars = "p@ss:w/rd#1 %"

// roleURL creates a login role with oddChars in a fresh database and returns the address for
// that role with the given password percent-encoded into it.
func roleURL(t *testing.T, password string) string {
	t.Helper()
	ctx := context.Background()
	adminURL := pgtest.StartURL(t)
	u0, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	// Roles belong to the cluster, not the database: a unique name per test.
	role := "odd_" + strings.TrimPrefix(strings.TrimPrefix(u0.Path, "/"), "t_")
	if _, err := conn.Exec(ctx, `create role `+role+` login password '`+strings.ReplaceAll(oddChars, `'`, `''`)+`'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), adminURL)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		_, _ = c.Exec(context.Background(), `drop role if exists `+role)
	})
	u := *u0
	u.User = url.UserPassword(role, password)
	return u.String()
}

func TestOpenAndPing(t *testing.T) {
	pool, err := db.Open(context.Background(), pgtest.StartURL(t), nil, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if got := pool.Config().MaxConns; got != db.PoolMaxConns || db.PoolMaxConns != 10 {
		t.Fatalf("MaxConns = %d", got)
	}
	var one int
	if err := pool.QueryRow(context.Background(), `select 1`).Scan(&one); err != nil || one != 1 {
		t.Fatalf("%d %v", one, err)
	}
}

func TestOpenPasswordWithSpecialCharacters(t *testing.T) {
	pool, err := db.Open(context.Background(), roleURL(t, oddChars), nil, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
}

func TestOpenPasswordArgumentOverridesTheAddress(t *testing.T) {
	right := oddChars
	pool, err := db.Open(context.Background(), roleURL(t, "wrong"), &right, db.Options{})
	if err != nil {
		t.Fatalf("the argument must win over the address: %v", err)
	}
	pool.Close()

	wrong := "also-wrong"
	if pool, err := db.Open(context.Background(), roleURL(t, oddChars), &wrong, db.Options{}); err == nil {
		pool.Close()
		t.Fatal("a wrong argument must not fall back to the address's password")
	}
}

func TestOpenConnectionErrorHasNoAddressOrPassword(t *testing.T) {
	address := roleURL(t, "wrong-"+oddChars)
	_, err := db.Open(context.Background(), address, nil, db.Options{})
	if err == nil {
		t.Fatal("want an authentication error")
	}
	u, _ := url.Parse(address)
	encoded, _ := u.User.Password()
	for _, leak := range []string{oddChars, "wrong-p", url.QueryEscape(oddChars), encoded, address, u.Host, u.User.Username()} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error %q contains %q", err, leak)
		}
	}
	if !strings.Contains(err.Error(), "28P01") {
		t.Fatalf("the label should carry the SQLSTATE: %q", err)
	}
}

func TestOpenClassifiesARefusedConnection(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close() // nothing listens there now
	_, err = db.Open(context.Background(), fmt.Sprintf("postgres://hidden_user:hidden_pw@127.0.0.1:%d/hidden_db?sslmode=disable", port), nil, db.Options{})
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("want a refused classification, got %v", err)
	}
	for _, leak := range []string{"hidden_user", "hidden_pw", "hidden_db", "127.0.0.1", strconv.Itoa(port)} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error %q contains %q", err, leak)
		}
	}
}

func TestOpenClassifiesAnExceededDeadline(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := db.Open(ctx, pgtest.StartURL(t), nil, db.Options{})
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("want a timeout classification, got %v", err)
	}
}

// A URL written for the Node client: its own options must not reach the server (Postgres refuses
// an unknown parameter), and prepare=false must leave a pool that runs queries with arguments.
func TestOpenAcceptsTheNodeClientsOptions(t *testing.T) {
	address := pgtest.StartURL(t) + "&prepare=false&max=5&idle_timeout=20&max_lifetime=60&fetch_types=false&connect_timeout=10&application_name=node-url"
	pool, err := db.Open(context.Background(), address, nil, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if got := pool.Config().MaxConns; got != db.PoolMaxConns {
		t.Fatalf("pool size %d, want the constant %d", got, db.PoolMaxConns)
	}
	var sum int64
	var app string
	if err := pool.QueryRow(context.Background(), `select $1::bigint + $2::bigint, current_setting('application_name')`, int64(40), int64(2)).Scan(&sum, &app); err != nil {
		t.Fatal(err)
	}
	if sum != 42 || app != "node-url" {
		t.Fatalf("sum %d, application_name %q", sum, app)
	}
	// The same query twice: no prepared statement is left behind to collide or to be missing.
	if _, err := pool.Exec(context.Background(), `select $1::bigint`, int64(1)); err != nil {
		t.Fatal(err)
	}
}

func TestOpenAppliesPoolSizeAndStatementTimeout(t *testing.T) {
	address := pgtest.StartURL(t)
	pool, err := db.Open(context.Background(), address, nil, db.Options{MaxConns: 25, StatementTimeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if got := pool.Config().MaxConns; got != 25 {
		t.Fatalf("MaxConns = %d, want 25", got)
	}
	var shown string
	if err := pool.QueryRow(context.Background(), `show statement_timeout`).Scan(&shown); err != nil || shown != "30s" {
		t.Fatalf("statement_timeout = %q, %v", shown, err)
	}
	if _, err := pool.Exec(context.Background(), `select pg_sleep(0.05)`); err != nil {
		t.Fatal(err)
	}

	plain, err := db.Open(context.Background(), address, nil, db.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if got := plain.Config().MaxConns; got != 10 {
		t.Fatalf("default MaxConns = %d, want 10", got)
	}
	if err := plain.QueryRow(context.Background(), `show statement_timeout`).Scan(&shown); err != nil || shown != "0" {
		t.Fatalf("default statement_timeout = %q, %v", shown, err)
	}
}

func TestStatementTimeoutCutsASlowStatement(t *testing.T) {
	pool, err := db.Open(context.Background(), pgtest.StartURL(t), nil, db.Options{StatementTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(context.Background(), `select pg_sleep(5)`); err == nil {
		t.Fatal("a 5 s statement ran under a 100 ms timeout")
	}
}
