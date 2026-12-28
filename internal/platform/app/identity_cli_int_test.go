//go:build integration

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5"
)

var (
	goldUsage = regexp.MustCompile(`(?s)\nUsage: .*$`)
	goldToken = regexp.MustCompile(`\bsk_[A-Za-z0-9_-]+`)
	goldCode  = regexp.MustCompile(`\bll_[A-Za-z0-9_-]+`)
	goldUUID  = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

// render is the form of compat/golden/cli/*.txt (compat's cliRender and cliNormalize, which sit
// behind the compat tag): subs are (value, placeholder) pairs.
func render(r cliRun, subs ...string) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "exit: %d\n--- stdout ---\n", r.code)
	section := func(text string) {
		text = goldUsage.ReplaceAllString(text, "\n<USAGE>\n")
		text = strings.ReplaceAll(text, "http://localhost:3000", "http://localhost:<PORT>")
		for i := 0; i+1 < len(subs); i += 2 {
			text = strings.ReplaceAll(text, subs[i], subs[i+1])
		}
		text = goldToken.ReplaceAllString(text, "sk_<TOKEN>")
		text = goldCode.ReplaceAllString(text, "ll_<CODE>")
		text = goldUUID.ReplaceAllString(text, "<UUID>")
		b.WriteString(text)
		if text != "" && !strings.HasSuffix(text, "\n") {
			b.WriteString("\n<no newline at the end>\n")
		}
	}
	section(r.stdout)
	b.WriteString("--- stderr ---\n")
	section(r.stderr)
	return b.String()
}

func golden(t *testing.T, name string, r cliRun, subs ...string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "compat", "golden", "cli", name+".txt")) //nolint:gosec // G304: a fixed directory, names from the tests
	if err != nil {
		t.Fatal(err)
	}
	if got := render(r, subs...); got != string(raw) {
		t.Errorf("%s differs from the golden:\n--- got\n%s--- want\n%s", name, got, raw)
	}
}

type cliEnv struct {
	t   *testing.T
	url string
	key []byte
	cfg config.Config
	// modules replaces the core's module list (withDirectoryMode); nil is the core's.
	modules func(Runtime) []Module
}

func newCLIEnv(t *testing.T) *cliEnv {
	t.Helper()
	url := pgtest.StartURL(t)
	key := newKey(t)
	cfg := baseConfig(url, key)
	cfg.OIDCLoginGroup, cfg.OIDCAdminGroup = "mcp-users", "mcp-admins"
	return &cliEnv{t: t, url: url, key: key, cfg: cfg}
}

// run is RunCLI over the real module list, the entry point the binary uses.
func (e *cliEnv) run(args ...string) cliRun {
	e.t.Helper()
	var out, errOut bytes.Buffer
	code := RunCLI(context.Background(), CLIOptions{
		Config: e.cfg, Version: "9.9.9-test", Args: args, Stdin: strings.NewReader(""),
		Stdout: &out, Stderr: &errOut, Env: map[string]string{}, modules: e.modules,
	})
	return cliRun{code, out.String(), errOut.String()}
}

func (e *cliEnv) ok(args ...string) cliRun {
	e.t.Helper()
	r := e.run(args...)
	if r.code != 0 {
		e.t.Fatalf("%v: %+v", args, r)
	}
	return r
}

func (e *cliEnv) text(sql string, args ...any) string {
	e.t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, e.url)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	var s string
	if err := c.QueryRow(ctx, sql, args...).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *cliEnv) count(sql string, args ...any) int {
	e.t.Helper()
	return queryInt(e.t, e.url, sql, args...)
}

func (e *cliEnv) role(sub string) string {
	e.t.Helper()
	return e.text(`select role from identity.users where oidc_sub = $1`, sub)
}

func TestCLICreateUser(t *testing.T) {
	e := newCLIEnv(t)
	subs := func(sub string) []string { return []string{sub, "<SUB>"} }

	r := e.run("create-user", "--sub", "ann", "--name", "Ann Example")
	golden(t, "create-user-member", r, subs("ann")...)
	id := e.text(`select id::text from identity.users where oidc_sub = 'ann'`)
	if want := fmt.Sprintf("created member \"Ann Example\" (sub ann, id %s)\n", id); r.stdout != want || r.stderr != "" {
		t.Fatalf("%+v, want %q", r, want)
	}
	// user.provision: actor empty, meta says how.
	if n := e.count(`select count(*) from platform.audit_log where action = 'user.provision' and actor_id is null and target = $1 and meta = '{"via":"cli","role":"member","created":true}'::jsonb`, id); n != 1 {
		t.Errorf("user.provision rows: %d", n)
	}

	golden(t, "create-user-again", e.run("create-user", "--sub", "ann", "--name", "Ann Example"), subs("ann")...)
	golden(t, "create-user-rename", e.run("create-user", "--sub", "ann", "--name", "Ann Renamed"), subs("ann")...)
	if e.count(`select count(*) from identity.users where oidc_sub = 'ann'`) != 1 || e.text(`select name from identity.users where oidc_sub = 'ann'`) != "Ann Renamed" {
		t.Error("the person was duplicated or not renamed")
	}
	golden(t, "create-user-promote", e.run("create-user", "--sub", "ann", "--name", "Ann Renamed", "--admin"), subs("ann")...)
	if e.role("ann") != "admin" {
		t.Fatal("--admin did not promote")
	}

	// Decided: without a flag the role of an existing person stays; --member demotes.
	r = e.run("create-user", "--sub", "ann", "--name", "Ann Renamed")
	if r.code != 0 || r.stdout != fmt.Sprintf("updated admin \"Ann Renamed\" (sub ann, id %s)\n", id) || e.role("ann") != "admin" {
		t.Errorf("flagless run on an admin: %+v, role %s", r, e.role("ann"))
	}
	r = e.run("create-user", "--sub", "ann", "--name", "Ann Renamed", "--member")
	if r.code != 0 || r.stdout != fmt.Sprintf("updated member \"Ann Renamed\" (sub ann, id %s)\n", id) || e.role("ann") != "member" {
		t.Errorf("--member: %+v, role %s", r, e.role("ann"))
	}
	if r := e.run("create-user", "--sub", "ann", "--name", "Ann Renamed"); r.code != 0 || e.role("ann") != "member" || !strings.HasPrefix(r.stdout, "updated member ") {
		t.Errorf("flagless run on a member: %+v", r)
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'user.provision' and target = $1 and meta @> '{"created":false,"role":"member"}'`, id); n != 4 {
		t.Errorf("audit rows with role member and created false: %d", n)
	}

	// A new person with --member is a member; with --admin an admin.
	if r := e.run("create-user", "--sub", "newbie", "--name", "N", "--member"); r.stdout != fmt.Sprintf("created member \"N\" (sub newbie, id %s)\n", e.text(`select id::text from identity.users where oidc_sub = 'newbie'`)) {
		t.Errorf("--member on a new person: %+v", r)
	}
	golden(t, "create-user-admin", e.run("create-user", "--sub", "root", "--name", "Root Example", "--admin"), "root", "<ADMIN-SUB>")

	// The name is printed raw between double quotes (TypeScript's template string), not escaped.
	r = e.ok("create-user", "--sub", "quoted", "--name", `  Ann "Q" \ B `)
	if !strings.HasPrefix(r.stdout, `created member "Ann "Q" \ B" (sub quoted, id `) {
		t.Errorf("quoted name: %q", r.stdout)
	}

	// sub and name are trimmed (JavaScript trim).
	r = e.ok("create-user", "--sub", "  pad ", "--name", "  Padded Name ")
	if !strings.HasPrefix(r.stdout, `created member "Padded Name" (sub pad, id `) || e.count(`select count(*) from identity.users where oidc_sub = 'pad'`) != 1 {
		t.Errorf("trim: %+v", r)
	}

	// Refusals: the order of the argument errors is the reference's.
	before := e.count(`select count(*) from identity.users`)
	for _, c := range []struct {
		golden string
		args   []string
	}{
		{"create-user-missing-sub", []string{"create-user", "--name", "x"}},
		{"create-user-missing-name", []string{"create-user", "--sub", "gone"}},
		{"create-user-empty-name", []string{"create-user", "--sub", "gone", "--name", ""}},
		{"create-user-stray-argument", []string{"create-user", "stray", "--sub", "gone", "--name", "x"}},
	} {
		golden(t, c.golden, e.run(c.args...), "gone", "<SUB>")
	}
	// The positional count comes before the required options; an empty --sub is a missing one.
	if r := e.run("create-user", "stray"); r.code != 2 || !strings.HasPrefix(r.stderr, "error: expected 0 argument(s), got 1\n") {
		t.Errorf("stray before required: %+v", r)
	}
	if r := e.run("create-user", "--sub", "", "--name", "x"); r.code != 2 || !strings.HasPrefix(r.stderr, "error: --sub is required\n") {
		t.Errorf("empty sub: %+v", r)
	}
	for _, args := range [][]string{
		{"create-user", "--sub", "gone", "--name", "x", "--bogus"},
		{"create-user", "--sub", "gone", "--name", "x", "--admin", "--member"},
		{"create-user", "--sub"},
	} {
		r := e.run(args...)
		if r.code != 2 || r.stdout != "" || !strings.HasPrefix(r.stderr, "error: ") || !strings.Contains(r.stderr, "\nUsage: ") {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if r := e.run("create-user", "--sub", "gone", "--name", "x", "--admin", "--member"); !strings.HasPrefix(r.stderr, "error: --admin and --member cannot be used together\n") {
		t.Errorf("both flags: %q", r.stderr)
	}
	if r := e.run("create-user", "--sub", "  ", "--name", "x"); r.code != 1 || r.stdout != "" || r.stderr != "error: invalid_input: sub and name must not be blank\n" {
		t.Errorf("blank sub: %+v", r)
	}
	if n := e.count(`select count(*) from identity.users`); n != before {
		t.Errorf("a refused invocation changed the number of people: %d -> %d", before, n)
	}
	// Control: the same arguments, complete.
	e.ok("create-user", "--sub", "gone", "--name", "x")

	// A disabled person is refused and left as they were.
	e.ok("create-user", "--sub", "dis", "--name", "Gone Example")
	exec(t, e.url, `update identity.users set disabled = true where oidc_sub = 'dis'`)
	golden(t, "create-user-disabled", e.run("create-user", "--sub", "dis", "--name", "Changed Name"))
	if e.text(`select name from identity.users where oidc_sub = 'dis'`) != "Gone Example" {
		t.Error("a refused run changed the person")
	}
	eventuallyNoConnections(t, e.url)
}

// create-user --group adds the person to local groups, creating the missing ones; a repeat
// duplicates nothing and the person stays in every other local group. A bad name is a usage error
// that writes nothing.
func TestCLICreateUserJoinsLocalGroups(t *testing.T) {
	e := newCLIEnv(t)
	r := e.ok("create-user", "--sub", "ann", "--name", "Ann", "--group", "local:ops", "--group", "LOCAL:Dev")
	id := e.text(`select id::text from identity.users where oidc_sub = 'ann'`)
	if want := fmt.Sprintf("created member \"Ann\" (sub ann, id %s)\n", id); r.stdout != want || r.stderr != "" {
		t.Fatalf("output %+v, want %q", r, want)
	}
	members := func() string {
		return e.text(`select coalesce(string_agg(g.name, ',' order by g.name), '') from identity.local_group_members m
			join identity.local_groups g on g.id = m.group_id where m.user_id = $1::uuid`, id)
	}
	if got := members(); got != "local:dev,local:ops" {
		t.Fatalf("groups %q", got)
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'group.create' and actor_id is null and via = 'cli'`); n != 2 {
		t.Fatalf("%d group.create records", n)
	}
	e.ok("create-user", "--sub", "ann", "--name", "Ann", "--group", "local:ops")
	if got := members(); got != "local:dev,local:ops" {
		t.Fatalf("after a repeat: groups %q", got)
	}
	if n := e.count(`select count(*) from identity.local_groups`); n != 2 {
		t.Fatalf("%d groups", n)
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'group.members'`); n != 2 {
		t.Fatalf("%d group.members records, want 2 (a repeat adds none)", n)
	}

	before := e.count(`select count(*) from identity.users`)
	for _, bad := range []string{"ops", "local:Ops Team", "local:"} {
		r := e.run("create-user", "--sub", "bea", "--name", "Bea", "--group", "local:ok", "--group", bad)
		if r.code != 2 || r.stdout != "" || !strings.HasPrefix(r.stderr, "error: --group must be local:<lowercase-words-with-dashes>\n") || !strings.Contains(r.stderr, "\nUsage: ") {
			t.Fatalf("--group %q: %+v", bad, r)
		}
	}
	if n := e.count(`select count(*) from identity.users`); n != before {
		t.Fatalf("a refused invocation created a person")
	}
	if n := e.count(`select count(*) from identity.local_groups where name = 'local:ok'`); n != 0 {
		t.Fatalf("a refused invocation created a group")
	}
}

func TestCLILoginLink(t *testing.T) {
	e := newCLIEnv(t)
	e.ok("create-user", "--sub", "link-person", "--name", "Link Person")
	uid := e.text(`select id::text from identity.users where oidc_sub = 'link-person'`)

	r := e.run("login-link", "link-person")
	golden(t, "login-link", r, "link-person", "<SUB>")
	m := regexp.MustCompile(`^http://localhost:3000/login#link=(ll_[A-Za-z0-9_-]{43})\n$`).FindStringSubmatch(r.stdout)
	if m == nil || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	sum := sha256.Sum256([]byte(m[1]))
	if e.count(`select count(*) from identity.login_links where user_id = $1::uuid and code_hash = $2`, uid, hex.EncodeToString(sum[:])) != 1 ||
		e.count(`select count(*) from identity.login_links l where position($1 in l::text) > 0`, m[1]) != 0 {
		t.Error("only the hash of the code must be stored")
	}
	// A second run replaces the first link.
	r2 := e.ok("login-link", "link-person")
	if r2.stdout == r.stdout || e.count(`select count(*) from identity.login_links where user_id = $1::uuid`, uid) != 1 {
		t.Error("a second link did not replace the first")
	}
	// Audit: no actor, the person as target, the code nowhere.
	if n := e.count(`select count(*) from platform.audit_log where action = 'auth.link_issued' and actor_id is null and target = $1`, uid); n != 2 {
		t.Errorf("auth.link_issued rows: %d", n)
	}
	if n := e.count(`select count(*) from platform.audit_log where position($1 in meta::text || coalesce(target, '')) > 0`, m[1]); n != 0 {
		t.Error("the code is in the audit")
	}

	if r := e.run("login-link", "ghost"); r.stdout != "" {
		t.Errorf("stdout of a refused login-link: %q", r.stdout)
	} else {
		golden(t, "login-link-unknown", r, "ghost", "<SUB>")
	}
	e.ok("create-user", "--sub", "linkdis", "--name", "Gone")
	exec(t, e.url, `update identity.users set disabled = true where oidc_sub = 'linkdis'`)
	golden(t, "login-link-disabled", e.run("login-link", "linkdis"))
	golden(t, "login-link-missing-sub", e.run("login-link"))
	golden(t, "login-link-two-arguments", e.run("login-link", "link-person", "extra"), "link-person", "<SUB>")

	// With OIDC configured the command works too.
	e.cfg.OIDC = &config.OIDCClient{Issuer: "http://127.0.0.1:1", ClientID: "id", ClientSecret: config.NewSecret("s")}
	e.cfg.OIDCScopes = "openid"
	golden(t, "login-link-oidc", e.run("login-link", "link-person"), "link-person", "<SUB>")
	eventuallyNoConnections(t, e.url)
}

func TestCLICreateToken(t *testing.T) {
	e := newCLIEnv(t)
	e.cfg.PublicURL = "http://localhost:3000/some/prefix/" // the path of PUBLIC_URL is replaced, like new URL('/mcp', ...)
	e.ok("create-user", "--sub", "token-owner", "--name", "Token Owner")
	uid := e.text(`select id::text from identity.users where oidc_sub = 'token-owner'`)

	r := e.run("create-token", "token-owner", "--name", "laptop")
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "sk_") || r.stderr != "The token is shown only once; store it now.\n" {
		t.Fatalf("%+v", r)
	}
	token := lines[0]
	if want := fmt.Sprintf(`claude mcp add --transport http mcp-registry http://localhost:3000/mcp --header "Authorization: Bearer %s"`, token); lines[1] != want {
		t.Errorf("connect command %q", lines[1])
	}
	sum := sha256.Sum256([]byte(token))
	if e.count(`select count(*) from identity.tokens where user_id = $1::uuid and hash = $2 and name = 'laptop' and prefix = $3`, uid, hex.EncodeToString(sum[:]), token[:10]) != 1 ||
		e.count(`select count(*) from identity.tokens t where position($1 in t::text) > 0`, token) != 0 {
		t.Error("stored token row")
	}
	// The actor of token.create is the OWNER.
	if n := e.count(`select count(*) from platform.audit_log where action = 'token.create' and actor_id = $1::uuid and meta ->> 'name' = 'laptop' and meta ->> 'prefix' = $2`, uid, token[:10]); n != 1 {
		t.Errorf("token.create rows with the owner as actor: %d", n)
	}
	if n := e.count(`select count(*) from platform.audit_log where position($1 in meta::text) > 0`, token); n != 0 {
		t.Error("the token is in the audit")
	}

	e.cfg.PublicURL = "http://localhost:3000"
	golden(t, "create-token", e.run("create-token", "token-owner", "--name", "laptop"), "token-owner", "<SUB>")
	if e.count(`select count(*) from identity.tokens where user_id = $1::uuid`, uid) != 2 {
		t.Error("a second token is another token")
	}

	// A suspended person still gets a token (the operator is trusted), with one warning line.
	exec(t, e.url, `update identity.users set access_suspended_at = now() where oidc_sub = 'token-owner'`)
	r = e.run("create-token", "token-owner", "--name", "suspended")
	const warning = "warning: token-owner's access is suspended by a refused sign-in: this token is refused until they sign in again\n"
	if r.code != 0 || len(strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")) != 2 ||
		r.stderr != warning+"The token is shown only once; store it now.\n" {
		t.Fatalf("create-token for a suspended person: %+v", r)
	}
	exec(t, e.url, `update identity.users set access_suspended_at = null where oidc_sub = 'token-owner'`)

	before := e.count(`select count(*) from identity.tokens`)
	golden(t, "create-token-unknown", e.run("create-token", "ghost", "--name", "x"), "ghost", "<SUB>")
	e.ok("create-user", "--sub", "tokdis", "--name", "Gone")
	exec(t, e.url, `update identity.users set disabled = true where oidc_sub = 'tokdis'`)
	golden(t, "create-token-disabled", e.run("create-token", "tokdis", "--name", "x"))
	golden(t, "create-token-missing-name", e.run("create-token", "token-owner"))
	golden(t, "create-token-missing-sub", e.run("create-token", "--name", "x"))
	// The name is checked before the person is looked up: an unknown person without a name is a bad invocation.
	if r := e.run("create-token", "ghost"); r.code != 2 || !strings.HasPrefix(r.stderr, "error: --name is required\n") {
		t.Errorf("unknown sub without a name: %+v", r)
	}
	if n := e.count(`select count(*) from identity.tokens`); n != before {
		t.Errorf("refused runs created tokens: %d -> %d", before, n)
	}
	eventuallyNoConnections(t, e.url)
}

// With the directory mode on, the warning of create-token names what gives access back: the groups
// at the identity provider once it has set them, a sign-in for everyone else.
func TestCLICreateTokenWarnsWhoSuspended(t *testing.T) {
	e := newCLIEnv(t)
	e.modules = withDirectoryMode
	const bySignIn = "'s access is suspended by a refused sign-in: this token is refused until they sign in again\n"
	for _, c := range []struct{ sub, set, want string }{
		{"dir", "directory_managed = true, directory_groups_set = true", "'s access is suspended by the identity provider: this token is refused until their groups there give access again\n"},
		{"adopted", "directory_managed = true, directory_groups_set = false", bySignIn},
		{"plain", "directory_managed = false", bySignIn},
	} {
		e.ok("create-user", "--sub", c.sub, "--name", c.sub)
		exec(t, e.url, `update identity.users set access_suspended_at = now(), `+c.set+` where oidc_sub = $1`, c.sub)
		r := e.run("create-token", c.sub, "--name", "laptop")
		lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
		if r.code != 0 || len(lines) != 2 || !strings.HasPrefix(lines[0], "sk_") || !strings.HasPrefix(lines[1], "claude mcp add ") ||
			r.stderr != "warning: "+c.sub+c.want+"The token is shown only once; store it now.\n" {
			t.Errorf("%s: exit %d, %d lines on stdout, stderr %q", c.sub, r.code, len(lines), r.stderr)
		}
	}
	eventuallyNoConnections(t, e.url)
}

func TestCLICreateTokenDays(t *testing.T) {
	e := newCLIEnv(t)
	e.cfg.APITokenMaxDays = 30
	e.ok("create-user", "--sub", "days-owner", "--name", "Days Owner")
	uid := e.text(`select id::text from identity.users where oidc_sub = 'days-owner'`)

	if r := e.run("create-token", "days-owner", "--name", "week", "--days", "7"); r.code != 0 {
		t.Fatalf("--days 7: %+v", r)
	}
	if n := e.count(`select count(*) from identity.tokens where user_id = $1::uuid and name = 'week' and expires_at = created_at + interval '7 days'`, uid); n != 1 {
		t.Errorf("a 7-day token: %d rows", n)
	}
	if r := e.run("create-token", "days-owner", "--name", "default"); r.code != 0 {
		t.Fatalf("no --days: %+v", r)
	}
	if n := e.count(`select count(*) from identity.tokens where user_id = $1::uuid and name = 'default' and expires_at = created_at + interval '30 days'`, uid); n != 1 {
		t.Errorf("a default token: %d rows", n)
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'token.create' and meta ? 'expiresAt'`); n != 2 {
		t.Errorf("token.create with expiresAt: %d", n)
	}

	before := e.count(`select count(*) from identity.tokens`)
	for _, bad := range []string{"0", "31", "-1", "1.5", "seven", "", "7 "} {
		r := e.run("create-token", "days-owner", "--name", "x", "--days="+bad)
		if r.code != 2 || !strings.HasPrefix(r.stderr, "error: --days must be an integer from 1 to 30\n") {
			t.Errorf("--days %q: %+v", bad, r)
		}
	}
	// The usage names the option.
	if r := e.run("create-token", "days-owner", "--name", "x", "--days", "0"); !strings.Contains(r.stderr, "create-token <sub> --name <name> [--days <days>]") ||
		!strings.Contains(r.stderr, "The token expires after <days> days (default and maximum: API_TOKEN_MAX_DAYS).") {
		t.Errorf("usage: %s", r.stderr)
	}
	if n := e.count(`select count(*) from identity.tokens`); n != before {
		t.Errorf("refused runs created tokens: %d -> %d", before, n)
	}
	eventuallyNoConnections(t, e.url)
}

// GuardWarn: on a key mismatch the three commands warn and still run (golden key-guard-warning).
func TestCLIIdentityCommandsWarnOnAKeyMismatch(t *testing.T) {
	e := newCLIEnv(t)
	startInstance(t, e.cfg, nil).stop("SIGTERM") // records the check with the right key
	wrong := newCLIEnv(t)
	wrong.url, wrong.cfg = e.url, e.cfg
	wrong.cfg.SecretsKey = config.NewSecretBytes(newKey(t))

	r := wrong.run("create-user", "--sub", "wk", "--name", "Wrong Key")
	golden(t, "key-guard-warning", r, "wk", "<SUB>")
	for _, args := range [][]string{{"login-link", "wk"}, {"create-token", "wk", "--name", "x"}} {
		r := wrong.run(args...)
		if r.code != 0 || !strings.HasPrefix(r.stderr, warningLine) {
			t.Errorf("%v: %+v", args, r)
		}
	}
	// The warning comes before the argument errors.
	if r := wrong.run("create-user"); r.code != 2 || !strings.HasPrefix(r.stderr, warningLine+"error: --sub is required\n") {
		t.Errorf("%+v", r)
	}
}

// provisionUser stamps last_login_at on every run, an existing person too: that is what stops the
// first-start link from being reissued for local-admin (a side effect of the reference).
func TestCLICreateUserOnAnExistingPersonSetsLastLogin(t *testing.T) {
	e := newCLIEnv(t)
	e.ok("create-user", "--sub", "stamped", "--name", "S")
	exec(t, e.url, `update identity.users set last_login_at = null where oidc_sub = 'stamped'`)
	e.ok("create-user", "--sub", "stamped", "--name", "S")
	if n := e.count(`select count(*) from identity.users where oidc_sub = 'stamped' and last_login_at is not null`); n != 1 {
		t.Error("last_login_at was not set")
	}
}

// create-user on a linked person in the CLI, whose identity runs without the directory mode (the
// core): the person is the operator's as anyone (a role flag is taken).
func TestCLICreateUserOfALinkedPersonWithoutTheDirectoryMode(t *testing.T) {
	e := newCLIEnv(t)
	e.ok("create-user", "--sub", "linked", "--name", "Directory Name")
	exec(t, e.url, `update identity.users set directory_managed = true where oidc_sub = 'linked'`)
	e.ok("create-user", "--sub", "linked", "--name", "Other", "--admin")
	if got := e.text(`select concat_ws('|', name, role, directory_managed) from identity.users where oidc_sub = 'linked'`); got != "Other|admin|t" {
		t.Fatalf("row = %s", got)
	}
}

// unlink-user <sub>: the mark dropped with user.directory_unlinked {sub, via: cli} and no actor;
// an unknown sub and an unlinked person are exit 1, a missing sub exit 2. Listed after rekey-user.
func TestCLIUnlinkUser(t *testing.T) {
	e := newCLIEnv(t)
	e.ok("create-user", "--sub", "linked", "--name", "Ann")
	e.ok("create-user", "--sub", "plain", "--name", "Bob")
	exec(t, e.url, `update identity.users set directory_managed = true, blocked = true, directory_active = false, disabled = true where oidc_sub = 'linked'`)
	r := e.run("unlink-user", " linked ")
	if r.code != 0 || r.stdout != "unlinked linked\n" || r.stderr != "" {
		t.Fatalf("unlink: %+v", r)
	}
	if got := e.text(`select concat_ws('|', directory_managed, blocked, directory_active, disabled) from identity.users where oidc_sub = 'linked'`); got != "f|f|t|t" {
		t.Fatalf("row = %s", got)
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'user.directory_unlinked' and actor_id is null and via = 'cli' and meta = '{"sub":"linked","via":"cli"}'::jsonb`); n != 1 {
		t.Fatalf("audit rows %d", n)
	}
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"unlink-user", "linked"}, 1, "error: not_found: user is not linked to the identity provider\n"},
		{[]string{"unlink-user", "plain"}, 1, "error: not_found: user is not linked to the identity provider\n"},
		{[]string{"unlink-user", "ghost"}, 1, "error: not_found: user not found\n"},
		{[]string{"unlink-user"}, 2, "error: expected 1 argument(s), got 0\n"},
	} {
		r := e.run(c.args...)
		if r.code != c.code || r.stdout != "" || !strings.HasPrefix(r.stderr, c.want) {
			t.Errorf("%v: %+v", c.args, r)
		}
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'user.directory_unlinked'`); n != 1 {
		t.Fatalf("a refusal wrote: %d", n)
	}
	usage := e.run("no-such-command").stderr
	i := strings.Index(usage, "  rekey-user --from <sub> --to <sub>")
	j := strings.Index(usage, "  unlink-user <sub>")
	k := strings.Index(usage, "  create-token <sub>")
	if i < 0 || j < i || k < j {
		t.Errorf("usage order: %s", usage)
	}
}

func TestCLICreateServiceAccount(t *testing.T) {
	e := newCLIEnv(t)
	r := e.run("create-service-account", "--name", "CI Bot", "--group", "ops", "--group", "dev", "--group", "ops")
	if r.code != 0 || r.stdout != "svc-ci-bot\n" || r.stderr != "" {
		t.Fatalf("create: %+v", r)
	}
	id := e.text(`select id::text from identity.users where oidc_sub = 'svc-ci-bot'`)
	if got := e.text(`select concat_ws('|', kind, role, name, array_to_string(groups, ','), coalesce(owner_id::text, 'null'), coalesce(last_login_at::text, 'null')) from identity.users where id = $1`, id); got != "service|member|CI Bot|ops,dev|null|null" {
		t.Fatalf("row = %s", got)
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'user.service_account_create' and actor_id is null and target = $1 and meta = '{"sub":"svc-ci-bot","groups":["ops","dev"]}'::jsonb`, id); n != 1 {
		t.Errorf("audit rows: %d", n)
	}

	// A repeat of the name is an error, nothing is written.
	r = e.run("create-service-account", "--name", "ci bot")
	if r.code != 1 || r.stdout != "" || r.stderr != "error: service_account_exists: a service account named \"ci bot\" already exists\n" {
		t.Fatalf("repeat: %+v", r)
	}
	if n := e.count(`select count(*) from identity.users`); n != 1 {
		t.Fatalf("users = %d", n)
	}

	// Its first token through create-token.
	r = e.ok("create-token", "svc-ci-bot", "--name", "ci")
	if !goldToken.MatchString(r.stdout) || strings.Contains(r.stderr, "warning:") {
		t.Fatalf("create-token: %+v", r)
	}
	if n := e.count(`select count(*) from identity.tokens where user_id = $1 and name = 'ci' and revoked_at is null`, id); n != 1 {
		t.Fatalf("tokens = %d", n)
	}

	// It never signs in: no link, and create-user does not take its sub over.
	r = e.run("login-link", "svc-ci-bot")
	if r.code != 1 || r.stdout != "" || r.stderr != "error: service_account: service accounts cannot sign in\n" {
		t.Fatalf("login-link: %+v", r)
	}
	r = e.run("create-user", "--sub", "svc-ci-bot", "--name", "Mallory", "--admin")
	if r.code != 1 || r.stderr != "error: service_account: \"svc-ci-bot\" is a service account, not a person\n" || e.role("svc-ci-bot") != "member" {
		t.Fatalf("create-user: %+v", r)
	}
	if n := e.count(`select count(*) from identity.login_links`); n != 0 {
		t.Fatalf("links = %d", n)
	}

	// Refusals of the invocation (exit 2) and of the name (exit 1).
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"create-service-account"}, 2, "error: --name is required\n"},
		{[]string{"create-service-account", "--name", ""}, 2, "error: --name is required\n"},
		{[]string{"create-service-account", "stray", "--name", "x"}, 2, "error: expected 0 argument(s), got 1\n"},
		{[]string{"create-service-account", "--name", "x", "--group"}, 2, "error: Option '--group <value>' argument missing\n"},
		{[]string{"create-service-account", "--name", "!!!"}, 1, "error: invalid_input: service account name must contain a letter or digit\n"},
		{[]string{"create-service-account", "--name", "x", "--group", strings.Repeat("g", 201)}, 1, "error: invalid_input: a group name has at most 200 characters\n"},
	} {
		r := e.run(c.args...)
		if r.code != c.code || r.stdout != "" || !strings.HasPrefix(r.stderr, c.want) {
			t.Errorf("%v: %+v", c.args, r)
		}
	}
	if n := e.count(`select count(*) from identity.users`); n != 1 {
		t.Fatalf("users after refusals = %d", n)
	}
	// The usage names it right after login-link.
	usage := e.run("no-such-command").stderr
	i := strings.Index(usage, "  login-link <sub>")
	j := strings.Index(usage, "  create-service-account --name <name> [--group <group> ...]")
	k := strings.Index(usage, "  create-server ")
	if i < 0 || j < i || k < j {
		t.Errorf("usage order: %s", usage)
	}
}

func TestCLILoginLinkRefusedWhenLinksAreOff(t *testing.T) {
	e := newCLIEnv(t)
	e.cfg.LoginLinks = "off"
	for _, sub := range []string{"someone", "ghost"} { // the setting is judged before the lookup
		r := e.run("login-link", sub)
		if r.code != 1 || r.stdout != "" || r.stderr != "error: login links are disabled (LOGIN_LINKS=off)\n" {
			t.Errorf("login-link %s: %+v", sub, r)
		}
	}
}

func TestCLIRekeyUser(t *testing.T) {
	e := newCLIEnv(t)
	e.ok("create-user", "--sub", "old-sub", "--name", "Ann")
	e.ok("create-user", "--sub", "other", "--name", "Bob")
	id := e.text(`select id::text from identity.users where oidc_sub = 'old-sub'`)
	token := strings.SplitN(e.ok("create-token", "old-sub", "--name", "t").stdout, "\n", 2)[0]
	e.ok("create-service-account", "--name", "CI Bot")

	r := e.run("rekey-user", "--from", " old-sub ", "--to", " new-sub ")
	if r.code != 0 || r.stdout != "rekeyed old-sub -> new-sub\n" || r.stderr != "" {
		t.Fatalf("rekey: %+v", r)
	}
	if e.text(`select oidc_sub from identity.users where id = $1`, id) != "new-sub" {
		t.Fatal("sub not changed")
	}
	// The token (a row owned by the unchanged id) is still live for the same person.
	if n := e.count(`select count(*) from identity.tokens t join identity.users u on u.id = t.user_id where u.oidc_sub = 'new-sub' and t.revoked_at is null`); n != 1 || token == "" {
		t.Fatalf("token rows %d", n)
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'user.rekey' and target = $1 and meta = '{"from":"old-sub","to":"new-sub","via":"cli"}'::jsonb`, id); n != 1 {
		t.Fatalf("audit rows %d", n)
	}

	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"rekey-user", "--from", "new-sub", "--to", "other"}, 1, "error: conflict: the sub other is already in use\n"},
		{[]string{"rekey-user", "--from", "ghost", "--to", "x"}, 1, "error: not_found: user not found\n"},
		{[]string{"rekey-user", "--from", "svc-ci-bot", "--to", "x"}, 1, "error: service_account: "},
		{[]string{"rekey-user", "--from", "new-sub", "--to", "svc-ci-bot"}, 1, "error: conflict: the sub svc-ci-bot is already in use\n"},
		{[]string{"rekey-user", "--to", "x"}, 2, "error: --from is required\n"},
		{[]string{"rekey-user", "--from", "x"}, 2, "error: --to is required\n"},
		{[]string{"rekey-user", "--from", "x", "--to", "x"}, 2, "error: --from and --to must differ\n"},
		{[]string{"rekey-user", "--from", " ", "--to", "x"}, 2, "error: --from and --to must not be blank\n"},
	} {
		r := e.run(c.args...)
		if r.code != c.code || r.stdout != "" || !strings.HasPrefix(r.stderr, c.want) {
			t.Errorf("%v: %+v", c.args, r)
		}
	}
	if e.text(`select oidc_sub from identity.users where id = $1`, id) != "new-sub" || e.count(`select count(*) from platform.audit_log where action = 'user.rekey'`) != 1 {
		t.Fatal("a refusal wrote")
	}
}
