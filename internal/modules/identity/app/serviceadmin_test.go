package app_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestCreateServiceAccountAsAdmin(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	f.Audit.Entries = nil
	got, err := app.CreateServiceAccountAsAdmin(ctx, f.Deps, root, " CI Bot ", []string{"ops"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != domain.KindService || got.Sub != "svc-ci-bot" || got.Name != "CI Bot" || got.Role != domain.RoleMember ||
		!slices.Equal(got.Groups, []string{"ops"}) || got.LastLoginAt != nil || got.Disabled {
		t.Fatalf("summary = %+v", got)
	}
	stored := f.Store.userByID(got.ID)
	if stored == nil || stored.OwnerID == nil || *stored.OwnerID != root.UserID {
		t.Fatalf("owner of the stored row = %+v", stored)
	}
	a := f.Audit.Actions("user.service_account_create")
	if len(a) != 1 || a[0].ActorID == nil || *a[0].ActorID != root.UserID {
		t.Fatalf("audit = %+v", a)
	}
	_, err = app.CreateServiceAccountAsAdmin(ctx, f.Deps, root, "ci bot", nil)
	_ = wantCode(t, err, domain.CodeServiceAccountExists)
}

func TestCreateServiceAccountAsAdminRefusals(t *testing.T) {
	f := newFixture()
	mia, _ := signIn(t, f, "mia", []string{"mcp-users"})
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	n := len(f.Store.users)
	_, err := app.CreateServiceAccountAsAdmin(ctx, f.Deps, mia, "x", nil)
	if e := wantCode(t, err, domain.CodeForbidden); e.Message != "admin only" {
		t.Fatalf("message %q", e.Message)
	}
	_, err = app.CreateServiceAccountAsAdmin(ctx, f.Deps, root, strings.Repeat("a", 101), nil)
	if e := wantCode(t, err, domain.CodeInvalidInput); e.Message != "service account name must be from 1 to 100 characters" {
		t.Fatalf("message %q", e.Message)
	}
	if len(f.Store.users) != n {
		t.Fatal("a refused creation stored a row")
	}
}

func TestSetServiceAccountGroups(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	svc := serviceAccount(t, f, "CI Bot", "ops")
	f.Audit.Entries = nil
	if err := app.SetServiceAccountGroups(ctx, f.Deps, root, svc.ID, []string{" dev ", "qa", "dev"}); err != nil {
		t.Fatal(err)
	}
	if got := f.Store.userByID(svc.ID).Groups; !slices.Equal(got, []string{"dev", "qa"}) {
		t.Fatalf("groups = %v", got)
	}
	a := f.Audit.Actions("user.groups_set")
	if len(a) != 1 || a[0].ActorID == nil || *a[0].ActorID != root.UserID || a[0].Target == nil || *a[0].Target != svc.ID ||
		len(a[0].Meta) != 1 || !slices.Equal(a[0].Meta["groups"].([]string), []string{"dev", "qa"}) {
		t.Fatalf("audit = %+v", a)
	}
	// An empty list clears them.
	if err := app.SetServiceAccountGroups(ctx, f.Deps, root, svc.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.Store.userByID(svc.ID).Groups; got == nil || len(got) != 0 {
		t.Fatalf("groups = %#v", got)
	}
}

func TestSetServiceAccountGroupsRefusals(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	mia, _ := signIn(t, f, "mia", []string{"mcp-users"})
	svc := serviceAccount(t, f, "CI Bot", "ops")
	f.Audit.Entries = nil
	err := app.SetServiceAccountGroups(ctx, f.Deps, mia, svc.ID, []string{"x"})
	_ = wantCode(t, err, domain.CodeForbidden)
	for _, id := range []string{mia.UserID, "00000000-0000-4000-8000-999999999999"} {
		err = app.SetServiceAccountGroups(ctx, f.Deps, root, id, []string{"x"})
		if e := wantCode(t, err, domain.CodeNotFound); e.Message != "service account not found" {
			t.Fatalf("message %q", e.Message)
		}
	}
	err = app.SetServiceAccountGroups(ctx, f.Deps, root, svc.ID, []string{strings.Repeat("g", 201)})
	_ = wantCode(t, err, domain.CodeInvalidInput)
	if got := f.Store.userByID(svc.ID).Groups; !slices.Equal(got, []string{"ops"}) || len(f.Audit.Entries) != 0 {
		t.Fatalf("groups = %v, audit = %+v", got, f.Audit.Entries)
	}
	if got := f.Store.userByID(mia.UserID).Groups; !slices.Equal(got, []string{"mcp-users"}) {
		t.Fatalf("a person's groups changed: %v", got)
	}
}

func TestSetServiceAccountGroupsStoreFailures(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	svc := serviceAccount(t, f, "CI Bot")
	for _, at := range []string{"users.FindByID", "users.SetGroups"} {
		d := withFaults(f.Deps, faults{at: true})
		if err := app.SetServiceAccountGroups(ctx, d, root, svc.ID, nil); !errors.Is(err, errBoom) {
			t.Fatalf("%s: %v", at, err)
		}
	}
	// The row stopped being a service account between the lookup and the write: not found.
	f.Deps.Users = vanishingGroups{f.Deps.Users}
	err := app.SetServiceAccountGroups(ctx, f.Deps, root, svc.ID, nil)
	_ = wantCode(t, err, domain.CodeNotFound)
	f = newFixture()
	root, _ = signIn(t, f, "root", []string{"mcp-admins"})
	svc = serviceAccount(t, f, "CI Bot")
	f.Audit.Fail = errBoom
	if err := app.SetServiceAccountGroups(ctx, f.Deps, root, svc.ID, nil); !errors.Is(err, errBoom) {
		t.Fatalf("audit: %v", err)
	}
}

func TestCreateServiceAccountToken(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	svc := serviceAccount(t, f, "CI Bot")
	f.Audit.Entries = nil
	tok, err := app.CreateServiceAccountToken(ctx, f.Deps, root, svc.ID, app.CreateTokenInput{Name: "ci", Days: 30})
	if err != nil {
		t.Fatal(err)
	}
	rec := f.Store.tokens[len(f.Store.tokens)-1]
	if rec.UserID != svc.ID || rec.ID != tok.ID || !strings.HasPrefix(tok.Token.Reveal(), "sk_") ||
		!tok.ExpiresAt.Equal(f.Clock.Now().AddDate(0, 0, 30)) {
		t.Fatalf("token %+v, record %+v", tok, rec)
	}
	a := f.Audit.Actions("token.create")
	if len(a) != 1 || a[0].ActorID == nil || *a[0].ActorID != root.UserID || a[0].Meta["for"] != svc.ID || a[0].Meta["name"] != "ci" {
		t.Fatalf("audit = %+v", a)
	}
	// The token opens /mcp as the service account.
	p, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip")
	if err != nil || p.UserID != svc.ID {
		t.Fatalf("authenticate: %+v, %v", p, err)
	}
}

func TestCreateServiceAccountTokenRefusals(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	mia, _ := signIn(t, f, "mia", []string{"mcp-users"})
	svc := serviceAccount(t, f, "CI Bot")
	n := len(f.Store.tokens)
	_, err := app.CreateServiceAccountToken(ctx, f.Deps, mia, svc.ID, app.CreateTokenInput{Name: "x"})
	_ = wantCode(t, err, domain.CodeForbidden)
	for _, id := range []string{mia.UserID, "00000000-0000-4000-8000-999999999999"} {
		_, err = app.CreateServiceAccountToken(ctx, f.Deps, root, id, app.CreateTokenInput{Name: "x"})
		if e := wantCode(t, err, domain.CodeNotFound); e.Message != "service account not found" {
			t.Fatalf("message %q", e.Message)
		}
	}
	if err := app.SetDisabled(ctx, f.Deps, app.SetDisabledInput{Principal: root, UserID: svc.ID, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	_, err = app.CreateServiceAccountToken(ctx, f.Deps, root, svc.ID, app.CreateTokenInput{Name: "x"})
	_ = wantCode(t, err, domain.CodeForbidden)
	if len(f.Store.tokens) != n {
		t.Fatal("a refused request stored a token")
	}
	d := withFaults(f.Deps, faults{"users.FindByID": true})
	if _, err := app.CreateServiceAccountToken(ctx, d, root, svc.ID, app.CreateTokenInput{Name: "x"}); !errors.Is(err, errBoom) {
		t.Fatalf("lookup: %v", err)
	}
}

func TestListUsersShowsTheSub(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	serviceAccount(t, f, "CI Bot")
	rows, err := app.ListUsers(ctx, f.Deps, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Sub != "root" || rows[1].Sub != "svc-ci-bot" {
		t.Fatalf("rows = %+v", rows)
	}
}

// vanishingGroups answers SetGroups with "no such service account", as the store does for a row
// that is not (or no longer) a service account when the write runs.
type vanishingGroups struct{ app.UserRepository }

func (vanishingGroups) SetGroups(context.Context, string, []string, []kernel.AuditEntry) (bool, error) {
	return false, nil
}

// ServiceAccountPrincipal is the principal connections judges a service account's servers by,
// when an admin connects one for it: only an enabled service account has one.
func TestServiceAccountPrincipal(t *testing.T) {
	f := newFixture()
	mia, _ := signIn(t, f, "mia", []string{"mcp-users"})
	svc := serviceAccount(t, f, "CI Bot", "ops", "dev")
	p, err := app.ServiceAccountPrincipal(ctx, f.Deps, svc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.UserID != svc.ID || p.Name != "CI Bot" || p.Role != domain.RoleMember || !slices.Equal(p.Groups, []string{"ops", "dev"}) || p.Via != domain.ViaSession || p.TokenID != "" {
		t.Fatalf("principal = %+v", p)
	}
	for name, id := range map[string]string{"a person": mia.UserID, "an unknown id": "nobody"} {
		_, err := app.ServiceAccountPrincipal(ctx, f.Deps, id)
		if e := wantCode(t, err, domain.CodeNotFound); e.Message != "service account not found" {
			t.Fatalf("%s: message %q", name, e.Message)
		}
	}
	f.Store.userByID(svc.ID).Disabled = true
	_, err = app.ServiceAccountPrincipal(ctx, f.Deps, svc.ID)
	_ = wantCode(t, err, domain.CodeNotFound)

	boom := errors.New("store down")
	f.Deps.Users = failingFindByID{f.Deps.Users, boom}
	if _, err := app.ServiceAccountPrincipal(ctx, f.Deps, svc.ID); !errors.Is(err, boom) {
		t.Fatalf("a failed read: %v", err)
	}
}

type failingFindByID struct {
	app.UserRepository
	err error
}

func (f failingFindByID) FindByID(context.Context, string) (*domain.User, error) { return nil, f.err }
