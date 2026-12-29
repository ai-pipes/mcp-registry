//go:build integration

package app

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	idapp "github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// authenticate presents token as /mcp would, through the identity module over the same database.
func (e *cliEnv) authenticate(token string) error {
	e.t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, e.url)
	if err != nil {
		e.t.Fatal(err)
	}
	defer pool.Close()
	w := newIdentityWiring(Runtime{Config: e.cfg, Pool: pool, Clock: kernel.SystemClock{}, Audit: noAudit{}})
	_, err = idapp.AuthenticateToken(ctx, w.deps, token, "192.0.2.1")
	return err
}

type noAudit struct{}

func (noAudit) Record(context.Context, kernel.AuditEntry) error { return nil }

var stopLine = regexp.MustCompile(`^The earlier token\(s\) named "ci" stop working at (\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z)\.\n$`)

func TestCLIRotateToken(t *testing.T) {
	e := newCLIEnv(t)
	e.ok("create-user", "--sub", "rot-owner", "--name", "Rot Owner")
	uid := e.text(`select id::text from identity.users where oidc_sub = 'rot-owner'`)
	old := strings.SplitN(e.ok("create-token", "rot-owner", "--name", "ci").stdout, "\n", 2)[0]

	before := time.Now().UTC()
	r := e.run("rotate-token", "rot-owner", "--name", "ci", "--grace-hours", "2", "--days", "7")
	after := time.Now().UTC()
	if r.code != 0 || strings.Count(r.stdout, "\n") != 1 || !strings.HasPrefix(r.stdout, "sk_") {
		t.Fatalf("stdout must be the new token alone: %+v", r)
	}
	fresh := strings.TrimSuffix(r.stdout, "\n")
	m := stopLine.FindStringSubmatch(r.stderr)
	if m == nil {
		t.Fatalf("stderr = %q", r.stderr)
	}
	until, _ := time.Parse(time.RFC3339Nano, m[1])
	if until.Before(before.Add(2*time.Hour).Truncate(time.Millisecond)) || until.After(after.Add(2*time.Hour)) {
		t.Fatalf("stop time %v not within now+2h", until)
	}
	if n := e.count(`select count(*) from identity.tokens where user_id = $1::uuid and name = 'ci' and expires_at = created_at + interval '7 days' and prefix = $2`, uid, fresh[:10]); n != 1 {
		t.Errorf("the new token: %d rows", n)
	}
	if n := e.count(`select count(*) from platform.audit_log where action = 'token.rotate' and actor_id = $1::uuid and meta ->> 'name' = 'ci' and (meta ->> 'replaced')::int = 1 and (meta ->> 'graceHours')::int = 2`, uid); n != 1 {
		t.Errorf("token.rotate rows: %d", n)
	}
	if n := e.count(`select count(*) from platform.audit_log where position($1 in meta::text) > 0 or position($2 in meta::text) > 0`, fresh, old); n != 0 {
		t.Error("a token value is in the audit")
	}
	// The old token works within the window; moved past it, it is refused as expired.
	if err := e.authenticate(old); err != nil {
		t.Fatalf("old token within the window: %v", err)
	}
	if err := e.authenticate(fresh); err != nil {
		t.Fatalf("new token: %v", err)
	}
	exec(t, e.url, `update identity.tokens set expires_at = expires_at - interval '2 hours', created_at = created_at - interval '2 hours' where prefix = $1`, old[:10])
	err := e.authenticate(old)
	if de, ok := domain.AsError(err); !ok || de.Challenge != "token expired" {
		t.Fatalf("old token after the window: %v", err)
	}

	// Refusals: no live token of that name is exit 1; a window outside 0..720 is exit 2.
	if r := e.run("rotate-token", "rot-owner", "--name", "nope"); r.code != 1 || r.stderr != "error: not_found: no live token named \"nope\"\n" || r.stdout != "" {
		t.Errorf("no live token: %+v", r)
	}
	for _, bad := range []string{"721", "-1", "1.5", "x", ""} {
		r := e.run("rotate-token", "rot-owner", "--name", "ci", "--grace-hours="+bad)
		if r.code != 2 || !strings.HasPrefix(r.stderr, "error: --grace-hours must be an integer from 0 to 720\n") {
			t.Errorf("--grace-hours %q: %+v", bad, r)
		}
	}
	if r := e.run("rotate-token", "rot-owner", "--name", "ci", "--days", "91"); r.code != 2 {
		t.Errorf("--days 91: %+v", r)
	}
	if r := e.run("rotate-token", "rot-owner"); r.code != 2 || !strings.HasPrefix(r.stderr, "error: --name is required\n") {
		t.Errorf("no --name: %+v", r)
	}
	if r := e.run("rotate-token", "ghost", "--name", "ci"); r.code != 1 {
		t.Errorf("unknown sub: %+v", r)
	}
	// The default window is 24 hours; the usage names the command.
	before = time.Now().UTC()
	r = e.run("rotate-token", "rot-owner", "--name", "ci")
	after = time.Now().UTC()
	if r.code != 0 {
		t.Fatalf("default window: %+v", r)
	}
	// The command's clock sets the stop time, so not now() of the database: Docker's clock may lag behind.
	if n := e.count(`select count(*) from identity.tokens where user_id = $1::uuid and name = 'ci' and revoked_at is null and expires_at between $2 and $3`, uid, before.Add(24*time.Hour).Truncate(time.Millisecond), after.Add(24*time.Hour)); n != 1 {
		t.Errorf("the token the second rotation replaced: %d", n)
	}
	if r := e.run("rotate-token", "--bogus"); !strings.Contains(r.stderr, "rotate-token <sub> --name <name> [--days <days>] [--grace-hours <hours>]") {
		t.Errorf("usage: %s", r.stderr)
	}
	eventuallyNoConnections(t, e.url)
}

// A suspended owner still gets the rotation (the operator is trusted), with the warning line of
// create-token before the stop time.
func TestCLIRotateTokenWarnsForASuspendedOwner(t *testing.T) {
	e := newCLIEnv(t)
	e.ok("create-user", "--sub", "rot-susp", "--name", "Suspended")
	e.ok("create-token", "rot-susp", "--name", "ci")
	exec(t, e.url, `update identity.users set access_suspended_at = now() where oidc_sub = 'rot-susp'`)
	r := e.run("rotate-token", "rot-susp", "--name", "ci")
	const warning = "warning: rot-susp's access is suspended by a refused sign-in: this token is refused until they sign in again\n"
	if r.code != 0 || !strings.HasPrefix(r.stdout, "sk_") || strings.Count(r.stdout, "\n") != 1 ||
		!strings.HasPrefix(r.stderr, warning) || !stopLine.MatchString(strings.TrimPrefix(r.stderr, warning)) {
		t.Fatalf("rotate-token for a suspended person: %+v", r)
	}
	// Not suspended: no warning.
	exec(t, e.url, `update identity.users set access_suspended_at = null where oidc_sub = 'rot-susp'`)
	if r := e.run("rotate-token", "rot-susp", "--name", "ci"); r.code != 0 || strings.Contains(r.stderr, "warning:") {
		t.Fatalf("rotate-token for a person not suspended: %+v", r)
	}
	eventuallyNoConnections(t, e.url)
}

// An owner whose groups the identity provider sets gets access back from those groups, not from a
// sign-in: the warning says so, and stdout is still the token alone.
func TestCLIRotateTokenWarnsForAnOwnerTheDirectorySuspended(t *testing.T) {
	e := newCLIEnv(t)
	e.modules = withDirectoryMode
	e.ok("create-user", "--sub", "rot-dir", "--name", "Suspended")
	e.ok("create-token", "rot-dir", "--name", "ci")
	exec(t, e.url, `update identity.users set access_suspended_at = now(), directory_managed = true, directory_groups_set = true where oidc_sub = 'rot-dir'`)
	r := e.run("rotate-token", "rot-dir", "--name", "ci")
	const warning = "warning: rot-dir's access is suspended by the identity provider: this token is refused until their groups there give access again\n"
	if r.code != 0 || !strings.HasPrefix(r.stdout, "sk_") || strings.Count(r.stdout, "\n") != 1 ||
		!strings.HasPrefix(r.stderr, warning) || !stopLine.MatchString(strings.TrimPrefix(r.stderr, warning)) {
		t.Fatalf("exit %d, %d lines on stdout, stderr %q", r.code, strings.Count(r.stdout, "\n"), r.stderr)
	}
	eventuallyNoConnections(t, e.url)
}
