package db

import (
	"crypto/tls"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	testUser = "app"
	testWord = "ZZ-pw"
)

var base = "postgres://" + testUser + ":" + testWord + "@db.example:5433/appdb"

// tlsShape describes how pgx will try TLS for a parsed configuration.
func tlsShape(t *testing.T, url string) string {
	t.Helper()
	cfg, err := parseConfig(url, Options{})
	if err != nil {
		t.Fatalf("%v", err)
	}
	c := cfg.ConnConfig
	verified := func(t *tls.Config) bool { return t != nil && !t.InsecureSkipVerify }
	switch {
	case c.TLSConfig == nil && len(c.Fallbacks) == 0:
		return "plain"
	case c.TLSConfig == nil:
		return "plain, then tls"
	case len(c.Fallbacks) > 0 && c.Fallbacks[len(c.Fallbacks)-1].TLSConfig == nil:
		return "tls unverified, then plain"
	case verified(c.TLSConfig):
		return "tls verified"
	default:
		return "tls unverified"
	}
}

func TestParseConfigTranslatesWhatTheNodeClientAccepts(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		check       func(t *testing.T, c *pgx.ConnConfig)
	}{
		{"prepare=false is the unnamed-statement mode", "?prepare=false", func(t *testing.T, c *pgx.ConnConfig) {
			if c.DefaultQueryExecMode != pgx.QueryExecModeExec {
				t.Fatalf("mode %v", c.DefaultQueryExecMode)
			}
		}},
		{"prepare=disable too", "?prepare=disable", func(t *testing.T, c *pgx.ConnConfig) {
			if c.DefaultQueryExecMode != pgx.QueryExecModeExec {
				t.Fatalf("mode %v", c.DefaultQueryExecMode)
			}
		}},
		{"prepare=true keeps the default", "?prepare=true", func(t *testing.T, c *pgx.ConnConfig) {
			if c.DefaultQueryExecMode != pgx.QueryExecModeCacheStatement {
				t.Fatalf("mode %v", c.DefaultQueryExecMode)
			}
		}},
		{"connect_timeout in seconds", "?connect_timeout=7", func(t *testing.T, c *pgx.ConnConfig) {
			if c.ConnectTimeout != 7*time.Second {
				t.Fatalf("timeout %v", c.ConnectTimeout)
			}
		}},
		{"a fractional connect_timeout is rounded down", "?connect_timeout=2.9", func(t *testing.T, c *pgx.ConnConfig) {
			if c.ConnectTimeout != 2*time.Second {
				t.Fatalf("timeout %v", c.ConnectTimeout)
			}
		}},
		{"a server parameter stays a server parameter", "?application_name=mine&prepare=false", func(t *testing.T, c *pgx.ConnConfig) {
			if c.RuntimeParams["application_name"] != "mine" {
				t.Fatalf("params %v", c.RuntimeParams)
			}
		}},
		{"the address is untouched", "?max=5&idle_timeout=20", func(t *testing.T, c *pgx.ConnConfig) {
			if c.Host != "db.example" || c.Port != 5433 || c.User != testUser || c.Password != testWord || c.Database != "appdb" {
				t.Fatalf("connection: %s:%d %s %s", c.Host, c.Port, c.User, c.Database)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := parseConfig(base+tc.query, Options{})
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, cfg.ConnConfig)
		})
	}
}

func TestParseConfigDropsEveryClientOnlyParameter(t *testing.T) {
	for k := range droppedByName {
		cfg, err := parseConfig(base+"?"+k+"=5&application_name=mine", Options{})
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if _, leaked := cfg.ConnConfig.RuntimeParams[k]; leaked {
			t.Errorf("%s would be sent to the server as a runtime parameter", k)
		}
		if cfg.ConnConfig.RuntimeParams["application_name"] != "mine" {
			t.Errorf("%s: the other parameters must survive: %v", k, cfg.ConnConfig.RuntimeParams)
		}
	}
	// The usual combination from a PgBouncer setup, whole.
	cfg, err := parseConfig(base+"?prepare=false&max=5&idle_timeout=20&max_lifetime=1800&fetch_types=false&keep_alive=30&backoff=1&connect_timeout=10&sslmode=disable", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ConnConfig.RuntimeParams) != 0 {
		t.Fatalf("runtime parameters left: %v", cfg.ConnConfig.RuntimeParams)
	}
}

func TestParseConfigSSLValuesOfTheNodeClient(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{"", "tls unverified, then plain"}, // pgx's own default: prefer
		{"?ssl=false", "plain"},
		{"?ssl=disable", "plain"},
		{"?sslmode=disable", "plain"},
		{"?ssl=", "plain"},
		{"?ssl=prefer", "tls unverified, then plain"},
		{"?sslmode=prefer", "tls unverified, then plain"},
		{"?ssl=allow", "tls unverified, then plain"}, // the Node client tries TLS first for allow too
		{"?ssl=require", "tls unverified"},
		{"?sslmode=require", "tls unverified"},
		{"?ssl=true", "tls verified"},
		{"?ssl=verify-full", "tls verified"},
		{"?sslmode=verify-ca", "tls verified"},
		{"?ssl=disable&sslmode=require", "tls unverified"}, // sslmode wins, as in the Node client
		{"?ssl=require&sslmode=", "tls unverified"},
		{"?sslrootcert=system", "tls verified"},
	} {
		if got := tlsShape(t, base+tc.query); got != tc.want {
			t.Errorf("%q: %s, want %s", tc.query, got, tc.want)
		}
	}
}

func TestParseConfigAppliesOptions(t *testing.T) {
	for _, q := range []string{"", "?max=3", "?pool_max_conns=3"} {
		cfg, err := parseConfig(base+q, Options{MaxConns: 25, StatementTimeout: 30 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.MaxConns != 25 || cfg.ConnConfig.RuntimeParams["statement_timeout"] != "30000" {
			t.Errorf("%q: pool size %d, statement_timeout %q", q, cfg.MaxConns, cfg.ConnConfig.RuntimeParams["statement_timeout"])
		}
	}
	cfg, err := parseConfig(base, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, set := cfg.ConnConfig.RuntimeParams["statement_timeout"]; set || cfg.MaxConns != PoolMaxConns {
		t.Errorf("zero options: pool size %d, params %v", cfg.MaxConns, cfg.ConnConfig.RuntimeParams)
	}
	// A timeout below one millisecond would round to 0 (no limit): it is at least 1 ms.
	cfg, _ = parseConfig(base, Options{StatementTimeout: time.Microsecond})
	if cfg.ConnConfig.RuntimeParams["statement_timeout"] != "1" {
		t.Errorf("sub-millisecond timeout: %q", cfg.ConnConfig.RuntimeParams["statement_timeout"])
	}
}

func TestParseConfigPoolSizeWithoutOptionsIsTheDefault(t *testing.T) {
	for _, q := range []string{"", "?max=3", "?pool_max_conns=3", "?max=3&pool_max_conns=4"} {
		cfg, err := parseConfig(base+q, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.MaxConns != PoolMaxConns {
			t.Errorf("%q: pool size %d", q, cfg.MaxConns)
		}
	}
}

func TestParseConfigLeavesOtherFormsAlone(t *testing.T) {
	for _, s := range []string{base, base + "?application_name=x", "host=h user=u dbname=d"} {
		if out, noPrepare := translateQuery(s); out != s || noPrepare {
			t.Errorf("%q became %q", s, out)
		}
	}
	// An unreadable segment is left for pgx to refuse; the others are still processed.
	out, _ := translateQuery(base + "?x=%zz&max=5")
	if out != base+"?x=%zz" {
		t.Errorf("got %q", out)
	}
}

// A new connection is bounded even when the address says nothing; connect_timeout wins.
func TestConnectTimeout(t *testing.T) {
	for query, want := range map[string]time.Duration{"": defaultConnectTimeout, "?connect_timeout=3": 3 * time.Second, "?connect_timeout=60": time.Minute} {
		cfg, err := parseConfig(base+query, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.ConnConfig.ConnectTimeout; got != want {
			t.Errorf("%q: %v, want %v", query, got, want)
		}
	}
}
