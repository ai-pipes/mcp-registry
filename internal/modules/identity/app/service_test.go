package app_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func serviceAccount(t *testing.T, f *fixture, name string, groups ...string) domain.User {
	t.Helper()
	u, err := app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{Name: name, Groups: groups})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestCreateServiceAccount(t *testing.T) {
	f := newFixture()
	owner := "admin-1"
	u, err := app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{
		Name: "  CI Bot ", Groups: []string{"ops", " ops", "dev"}, OwnerID: &owner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if u.OIDCSub != "svc-ci-bot" || u.Name != "CI Bot" || u.Role != domain.RoleMember || u.Kind != domain.KindService ||
		!slices.Equal(u.Groups, []string{"ops", "dev"}) || u.LastLoginAt != nil || u.OwnerID == nil || *u.OwnerID != owner ||
		!u.CreatedAt.Equal(f.Clock.Now()) || u.Email != nil {
		t.Fatalf("service account = %+v", u)
	}
	a := f.Audit.Actions("user.service_account_create")
	if len(a) != 1 || a[0].ActorID == nil || *a[0].ActorID != owner || a[0].Target == nil || *a[0].Target != u.ID ||
		len(a[0].Meta) != 2 || a[0].Meta["sub"] != "svc-ci-bot" || !slices.Equal(a[0].Meta["groups"].([]string), []string{"ops", "dev"}) {
		t.Fatalf("audit = %+v", a)
	}
	if len(f.Audit.Entries) != 1 {
		t.Fatalf("audit entries = %+v", f.Audit.Entries)
	}
	// From the CLI: no owner, no actor, no groups.
	cli := serviceAccount(t, f, "deploy")
	if cli.OwnerID != nil || cli.Groups == nil || len(cli.Groups) != 0 {
		t.Fatalf("cli account = %+v", cli)
	}
	if e := f.Audit.Actions("user.service_account_create")[1]; e.ActorID != nil || len(e.Meta["groups"].([]string)) != 0 {
		t.Fatalf("cli audit = %+v", e)
	}
}

func TestCreateServiceAccountTwiceIsAConflict(t *testing.T) {
	f := newFixture()
	serviceAccount(t, f, "CI Bot")
	f.Audit.Entries = nil
	_, err := app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{Name: "ci bot"})
	e := wantCode(t, err, domain.CodeServiceAccountExists)
	if e.Message != `a service account named "ci bot" already exists` {
		t.Fatalf("message = %q", e.Message)
	}
	if len(f.Store.users) != 1 || len(f.Audit.Entries) != 0 {
		t.Fatalf("users = %d, audit = %+v", len(f.Store.users), f.Audit.Entries)
	}
	// A person holding that sub is a conflict as well, and stays a person.
	// The text then names no service account (there is none): it says the sub is in use.
	person(t, f, "svc-other", false)
	f.Audit.Entries = nil
	_, err = app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{Name: "Other"})
	e = wantCode(t, err, domain.CodeServiceAccountExists)
	if e.Message != `the name "Other" is taken: its sub "svc-other" is already in use` {
		t.Fatalf("message = %q", e.Message)
	}
	if got := f.Store.users[1]; got.Kind != domain.KindPerson || len(f.Audit.Entries) != 0 {
		t.Fatalf("person = %+v, audit = %+v", got, f.Audit.Entries)
	}
}

// hiddenSubs is a store whose FindBySub does not see the service account a race creates right
// after the read: the upsert that follows is the first to meet it.
type hiddenSubs struct{ app.UserRepository }

func (hiddenSubs) FindBySub(context.Context, string) (*domain.User, error) { return nil, nil }

func TestOIDCLoginRacingAServiceAccountCreationIsNotAllowed(t *testing.T) {
	f := newFixture()
	svc := serviceAccount(t, f, "CI Bot")
	f.Deps.Users = hiddenSubs{f.Deps.Users}
	f.Audit.Entries = nil
	f.OIDC.Next = &domain.OIDCClaims{Sub: "svc-ci-bot", Name: "Mallory", Groups: []string{"mcp-users"}}
	state := start(t, f, "/").Query().Get("state")
	_, err := callback(f, state, "1.1.1.1")
	e := wantCode(t, err, domain.CodeNotAllowed)
	if e.Message != "service accounts cannot sign in" {
		t.Fatalf("message = %q", e.Message)
	}
	failed := f.Audit.Actions("auth.login_failed")
	if len(failed) != 1 || failed[0].ActorID != nil || failed[0].Target != nil ||
		len(failed[0].Meta) != 2 || failed[0].Meta["reason"] != "service_account" || failed[0].Meta["sub"] != "svc-ci-bot" {
		t.Fatalf("audit = %+v", failed)
	}
	if len(f.Audit.Entries) != 1 || len(f.Store.sessions) != 0 {
		t.Fatalf("audit = %+v, sessions = %d", f.Audit.Entries, len(f.Store.sessions))
	}
	if got := f.Store.users[0]; got.ID != svc.ID || got.Name != "CI Bot" || got.LastLoginAt != nil {
		t.Fatalf("service account changed: %+v", got)
	}
}

func TestTheFakeUpsertNeverChangesAServiceAccount(t *testing.T) {
	f := newFixture()
	serviceAccount(t, f, "CI Bot")
	_, err := f.Deps.Users.UpsertFromLogin(ctx, app.UpsertLogin{
		Claims: domain.OIDCClaims{Sub: "svc-ci-bot", Name: "Mallory"}, Role: domain.RoleAdmin, At: f.Clock.Now(),
	}, nil)
	_ = wantCode(t, err, domain.CodeServiceAccount)
	if got := f.Store.users[0]; got.Name != "CI Bot" || got.Role != domain.RoleMember || got.LastLoginAt != nil {
		t.Fatalf("service account changed: %+v", got)
	}
}

func TestCreateServiceAccountRefusesABadNameOrGroups(t *testing.T) {
	f := newFixture()
	seq := f.record()
	_, err := app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{Name: "!!!"})
	_ = wantCode(t, err, domain.CodeInvalidInput)
	_, err = app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{Name: "ok", Groups: []string{strings.Repeat("g", 201)}})
	_ = wantCode(t, err, domain.CodeInvalidInput)
	if len(seq.Calls) != 0 || len(f.Store.users) != 0 {
		t.Fatalf("calls = %v", seq.Calls)
	}
}

func TestCreateServiceAccountStoreAndAuditFailures(t *testing.T) {
	f := newFixture()
	f.Deps.Users = faultyUsers{UserRepository: f.Deps.Users, f: faults{"users.CreateServiceAccount": true}}
	if _, err := app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{Name: "x"}); !errors.Is(err, errBoom) {
		t.Fatalf("store: %v", err)
	}
	f = newFixture()
	f.Audit.Fail = errBoom
	if _, err := app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{Name: "x"}); !errors.Is(err, errBoom) {
		t.Fatalf("audit: %v", err)
	}
}

func TestServiceAccountGetsNoLoginLink(t *testing.T) {
	f := newFixture()
	serviceAccount(t, f, "CI Bot")
	f.Audit.Entries = nil
	_, err := app.IssueLoginLink(ctx, f.Deps, app.IssueLoginLinkInput{Sub: "svc-ci-bot"})
	e := wantCode(t, err, domain.CodeServiceAccount)
	if e.Message != "service accounts cannot sign in" {
		t.Fatalf("message = %q", e.Message)
	}
	if len(f.Store.links) != 0 || len(f.Audit.Entries) != 0 {
		t.Fatalf("links = %d, audit = %+v", len(f.Store.links), f.Audit.Entries)
	}
}

func TestOIDCLoginRefusesAServiceAccountSub(t *testing.T) {
	for _, groups := range [][]string{{"mcp-admins"}, {"family"}, nil} {
		f := newFixture()
		svc := serviceAccount(t, f, "CI Bot")
		f.Audit.Entries = nil
		f.OIDC.Next = &domain.OIDCClaims{Sub: "svc-ci-bot", Name: "Mallory", Groups: groups}
		state := start(t, f, "/").Query().Get("state")
		seq := f.record()
		_, err := callback(f, state, "1.1.1.1")
		e := wantCode(t, err, domain.CodeNotAllowed)
		if e.Message != "service accounts cannot sign in" {
			t.Fatalf("message = %q", e.Message)
		}
		// Refused before the group check: no upsert, no suspension, no session.
		want := []string{"pending.consume", "oidc.exchange", "users.findBySub", "audit:auth.login_failed:service_account"}
		if !slices.Equal(seq.Calls, want) {
			t.Fatalf("groups %v: calls = %v, want %v", groups, seq.Calls, want)
		}
		failed := f.Audit.Actions("auth.login_failed")
		if len(failed) != 1 || failed[0].ActorID != nil || failed[0].Target == nil || *failed[0].Target != svc.ID ||
			len(failed[0].Meta) != 1 || failed[0].Meta["reason"] != "service_account" {
			t.Fatalf("audit = %+v", failed)
		}
		got := onlyUser(t, f)
		if got.Name != "CI Bot" || got.AccessSuspendedAt != nil || got.LastLoginAt != nil || got.Role != domain.RoleMember || len(f.Store.sessions) != 0 {
			t.Fatalf("service account changed: %+v", got)
		}
	}
}

func TestOIDCLoginRefusalOfAServiceAccountFailsWithTheAudit(t *testing.T) {
	f := newFixture()
	serviceAccount(t, f, "CI Bot")
	f.OIDC.Next = &domain.OIDCClaims{Sub: "svc-ci-bot", Name: "x", Groups: []string{"mcp-users"}}
	state := start(t, f, "/").Query().Get("state")
	f.Audit.Fail = errBoom
	if _, err := callback(f, state, "ip"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateUserRefusesAServiceAccountSub(t *testing.T) {
	f := newFixture()
	serviceAccount(t, f, "CI Bot", "ops")
	f.Audit.Entries = nil
	for _, role := range []app.RoleChoice{app.RoleKeep, app.RoleAdmin, app.RoleMember} {
		_, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "svc-ci-bot", Name: "Mallory", Role: role})
		e := wantCode(t, err, domain.CodeServiceAccount)
		if e.Message != `"svc-ci-bot" is a service account, not a person` {
			t.Fatalf("message = %q", e.Message)
		}
	}
	got := onlyUser(t, f)
	if got.Name != "CI Bot" || got.Role != domain.RoleMember || !slices.Equal(got.Groups, []string{"ops"}) || got.LastLoginAt != nil ||
		len(f.Audit.Entries) != 0 {
		t.Fatalf("service account changed: %+v, audit %+v", got, f.Audit.Entries)
	}
}

func TestBootstrapIgnoresServiceAccounts(t *testing.T) {
	f := newFixture()
	serviceAccount(t, f, "CI Bot")
	code, issued, err := app.BootstrapLocalAdmin(ctx, f.Deps)
	if err != nil || !issued || code == "" {
		t.Fatalf("code = %q, issued = %v, err = %v", code, issued, err)
	}
	admin, _ := f.Deps.Users.FindBySub(ctx, app.LocalAdminSub)
	if admin == nil || admin.Role != domain.RoleAdmin {
		t.Fatalf("local-admin = %+v", admin)
	}
	// With local-admin unused and the bot beside it, the next start reissues.
	if _, issued, err := app.BootstrapLocalAdmin(ctx, f.Deps); err != nil || !issued {
		t.Fatalf("reissue: issued = %v, err = %v", issued, err)
	}
}

func TestServiceAccountTokenIgnoresLoginAgeAndSuspension(t *testing.T) {
	f := newFixture()
	f.Deps.MaxLoginAge = 24 * time.Hour
	svc := serviceAccount(t, f, "CI Bot")
	tok, err := app.CreateToken(ctx, f.Deps, domain.PrincipalOf(svc, domain.ViaToken, ""), app.CreateTokenInput{Name: "ci"})
	if err != nil {
		t.Fatal(err)
	}
	suspended := f.Clock.Now()
	f.Store.users[0].AccessSuspendedAt = &suspended // as no code path does: the rule alone must hold
	f.Clock.Advance(30 * 24 * time.Hour)
	p, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip")
	if err != nil || p.UserID != svc.ID || p.Via != domain.ViaToken {
		t.Fatalf("principal = %+v, err = %v", p, err)
	}
	// A person in the same state is refused, so the exemption is what lets the token through.
	f.Store.users[0].Kind = domain.KindPerson
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err == nil {
		t.Fatal("a suspended person's token was accepted")
	}
	f.Store.users[0].AccessSuspendedAt = nil
	_ = wantCode(t, func() error { _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); return err }(), domain.CodeInvalidToken)
}

func TestServiceAccountTokenIsStillRefusedWhenDisabledOrExpired(t *testing.T) {
	f := newFixture()
	svc := serviceAccount(t, f, "CI Bot")
	tok, err := app.CreateToken(ctx, f.Deps, domain.PrincipalOf(svc, domain.ViaToken, ""), app.CreateTokenInput{Name: "ci", Days: 1})
	if err != nil {
		t.Fatal(err)
	}
	f.Clock.Advance(25 * time.Hour)
	_ = wantCode(t, func() error { _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); return err }(), domain.CodeInvalidToken)
}

func TestListUsersShowsTheKind(t *testing.T) {
	f := newFixture()
	admin := person(t, f, "root", true)
	serviceAccount(t, f, "CI Bot")
	rows, err := app.ListUsers(ctx, f.Deps, domain.Principal{UserID: admin.ID, Role: domain.RoleAdmin})
	if err != nil || len(rows) != 2 || rows[0].Kind != domain.KindPerson || rows[1].Kind != domain.KindService {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
}
