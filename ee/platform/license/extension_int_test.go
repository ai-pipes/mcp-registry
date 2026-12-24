// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package license

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/migrations"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// syncBuf is a log sink the server writes to from its goroutines.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// stack is one database with the enterprise edition's configuration over it.
type stack struct {
	t    *testing.T
	cfg  config.Config
	ext  []app.Extension
	base string
	logs *syncBuf
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0") //nolint:gosec // G102: the server binds every interface; the port probe must match it
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

// newStack configures the edition with the licence key (unset when empty) over a fresh database.
func newStack(t *testing.T, key string) *stack {
	t.Helper()
	port := freePort(t)
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	cfg, err := config.Load(map[string]string{
		"DATABASE_URL": pgtest.StartURL(t), "PUBLIC_URL": base, "PORT": strconv.Itoa(port),
		"SECRETS_KEY": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "COOKIE_SECURE": "false",
		"LOG_LEVEL": "info", "MODEL_DIR": t.TempDir(),
	}, func(string) (string, error) { return "", io.EOF })
	if err != nil {
		t.Fatal(err)
	}
	var k kernel.Secret
	if key != "" {
		k = kernel.NewSecret(key)
	}
	return &stack{t: t, cfg: cfg, ext: []app.Extension{Extension(Config{Key: k}, testKeys(t))}, base: base, logs: &syncBuf{}}
}

var eeSets = []migrate.Set{{Name: migrate.EESet, Files: migrations.FS}}

// cli runs one command of the edition and returns its exit code and stdout.
func (s *stack) cli(args ...string) (int, string) {
	s.t.Helper()
	var out, errOut bytes.Buffer
	code := app.RunCLI(context.Background(), app.CLIOptions{
		Config: s.cfg, Version: "9.9.9-test", Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
		Extensions: s.ext, MigrationSets: eeSets,
	})
	if code != 0 {
		s.t.Logf("%v: exit %d, stderr %q", args, code, errOut.String())
	}
	return code, out.String()
}

// serve starts the server and waits until it answers; it stops with the test.
func (s *stack) serve() {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- app.Run(ctx, app.Options{
			Config: s.cfg, Version: "9.9.9-test", Edition: "ee", WebRoot: s.t.TempDir(),
			Logger: logging.New("info", s.logs), Extensions: s.ext, MigrationSets: eeSets,
		})
	}()
	s.t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(60 * time.Second)
	for {
		if res, err := http.Get(s.base + "/healthz"); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && strings.Contains(s.logs.String(), `"msg":"listening"`) {
				return
			}
		}
		select {
		case code := <-done:
			done <- code // for the cleanup
			s.t.Fatalf("the server stopped (exit %d): %s", code, s.logs.String())
		default:
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("the server did not start: %s", s.logs.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// person creates someone through the CLI and signs them in with a link; it returns the session
// cookie.
func (s *stack) person(sub, role string) *http.Cookie {
	s.t.Helper()
	if code, _ := s.cli("create-user", "--sub", sub, "--name", sub, role); code != 0 {
		s.t.Fatalf("create-user %s", sub)
	}
	code, link := s.cli("login-link", sub)
	_, linkCode, ok := strings.Cut(strings.TrimSpace(link), "#link=")
	if code != 0 || !ok {
		s.t.Fatalf("login-link %s: %q", sub, link)
	}
	body, _ := json.Marshal(map[string]string{"code": linkCode})
	req, _ := http.NewRequest(http.MethodPost, s.base+"/api/auth/link", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", s.base)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	_ = res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Value != "" {
			return c
		}
	}
	s.t.Fatalf("no session for %s (%d)", sub, res.StatusCode)
	return nil
}

func (s *stack) getLicense(cookie *http.Cookie) (int, map[string]any) {
	s.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, s.base+"/api/license", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var v map[string]any
	_ = json.NewDecoder(res.Body).Decode(&v)
	return res.StatusCode, v
}

// The route is the admins': without a session 401, a member 403, an admin 200.
func TestLicenseRouteIsAdminOnly(t *testing.T) {
	s := newStack(t, "")
	s.serve()
	admin, member := s.person("root", "--admin"), s.person("bob", "--member")
	if code, _ := s.getLicense(nil); code != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", code)
	}
	if code, body := s.getLicense(member); code != http.StatusForbidden {
		t.Errorf("member: %d %v", code, body)
	}
	if code, _ := s.getLicense(admin); code != http.StatusOK {
		t.Errorf("admin: %d", code)
	}
}

func TestLicenseRouteReportsTheStatus(t *testing.T) {
	t.Run("no key", func(t *testing.T) {
		s := newStack(t, "")
		s.serve()
		_, v := s.getLicense(s.person("root", "--admin"))
		want := map[string]any{
			// local-admin (the first start without OIDC provisions it) and root.
			"edition": "ee", "status": "none", "customer": nil, "seats": nil, "seatsUsed": float64(2),
			"expiresAt": nil, "graceEndsAt": nil, "trial": false, "features": []any{},
		}
		if !equalJSON(v, want) {
			t.Fatalf("%v\nwant %v", v, want)
		}
	})
	t.Run("the test key", func(t *testing.T) {
		p := validPayload()
		p.EXP = time.Now().Add(365 * 24 * time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)
		s := newStack(t, sign(t, p))
		s.serve()
		admin := s.person("root", "--admin")
		s.person("bob", "--member")
		if code, sub := s.cli("create-service-account", "--name", "ci"); code != 0 || sub == "" {
			t.Fatal("create-service-account")
		}
		_, v := s.getLicense(admin)
		want := map[string]any{
			// local-admin, root and bob; the service account takes no seat.
			"edition": "ee", "status": "valid", "customer": "Acme Corp", "seats": float64(25), "seatsUsed": float64(3),
			"expiresAt": p.EXP, "graceEndsAt": graceOf(t, p.EXP), "trial": false, "features": []any{"scim", "audit-export"},
		}
		if !equalJSON(v, want) {
			t.Fatalf("%v\nwant %v", v, want)
		}
		if !strings.Contains(s.logs.String(), `"msg":"licence valid"`) {
			t.Fatalf("no `licence valid` record: %s", s.logs.String())
		}
	})
}

func equalJSON(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// A broken key: the server starts as the core would, with one warn record naming the reason, and
// no piece of the key longer than 8 characters reaches the log (review point 4 of 2.5.0).
func TestFirstStartLogsOneRecordWithoutTheKey(t *testing.T) {
	key := sign(t, validPayload())
	parts := strings.Split(key, ".")
	p := validPayload()
	p.Customer = "Mallory"
	broken := parts[0] + "." + encode(t, p) + "." + parts[2] // a valid signature of another payload
	s := newStack(t, broken)
	s.serve()
	logs := s.logs.String()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var r map[string]any
		if json.Unmarshal([]byte(line), &r) == nil && strings.HasPrefix(r["msg"].(string), "licence") {
			records = append(records, r)
		}
	}
	if len(records) != 1 || records[0]["level"] != float64(40) || records[0]["msg"] != "licence invalid: running as the core edition" ||
		records[0]["reason"] != "bad_signature" {
		t.Fatalf("licence records %v", records)
	}
	for i := 0; i+9 <= len(broken); i++ {
		if piece := broken[i : i+9]; strings.Contains(logs, piece) {
			t.Fatalf("the log holds %q of the key", piece)
		}
	}
}

func TestLicenseCommandPrintsTheStatus(t *testing.T) {
	p := validPayload()
	p.EXP = time.Now().Add(-24 * time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339) // in its grace
	s := newStack(t, sign(t, p))
	if code, _ := s.cli("create-user", "--sub", "root", "--name", "root", "--admin"); code != 0 {
		t.Fatal("create-user")
	}
	code, out := s.cli("license")
	want := "edition: ee\nstatus: grace\ncustomer: Acme Corp\nseats: 1/25\nexpires: " + p.EXP + "\nfeatures: scim, audit-export\nreason: in_grace\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d\n%s\nwant\n%s", code, out, want)
	}

	s = newStack(t, "mrl1.garbage")
	code, out = s.cli("license")
	want = "edition: ee\nstatus: invalid\ncustomer: -\nseats: 0/-\nexpires: -\nfeatures: -\nreason: malformed\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d\n%s\nwant\n%s", code, out, want)
	}
	if code, _ := s.cli("license", "extra"); code != 2 {
		t.Fatalf("an argument: exit %d, want 2", code)
	}
}

// graceOf is the end of the 14 days of grace after an RFC 3339 expiry.
func graceOf(t *testing.T, exp string) string {
	t.Helper()
	at, err := time.Parse(time.RFC3339, exp)
	if err != nil {
		t.Fatal(err)
	}
	return at.Add(14 * 24 * time.Hour).UTC().Format(time.RFC3339)
}
