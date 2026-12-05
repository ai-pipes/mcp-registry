package app_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// A use case that writes hands its audit records to the repository with the change, so both
// commit (or roll back) in one transaction; Deps.Audit.Record stays for records that go with no
// write (auth.login_failed). These tests read what each write carried.

// writesSince are the writes committed after the first n, as "op:action,action".
func writesSince(f *fixture, n int) []string {
	out := []string{}
	for _, w := range f.Store.writes[n:] {
		actions := []string{}
		for _, e := range w.Audit {
			actions = append(actions, e.Action)
		}
		label := w.Op
		if len(actions) > 0 {
			label += ":" + strings.Join(actions, ",")
		}
		out = append(out, label)
	}
	return out
}

func wantWrites(t *testing.T, f *fixture, n int, want ...string) {
	t.Helper()
	if got := writesSince(f, n); !slices.Equal(got, want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
}

func noRecordOutsideAWrite(t *testing.T, f *fixture) {
	t.Helper()
	if got := f.Audit.recordedActions(); len(got) != 0 {
		t.Fatalf("Deps.Audit.Record wrote %v", got)
	}
}

func TestDisableHandsUserDisableToTheTransaction(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	bob, _ := signIn(t, f, "bob", []string{"mcp-users"})
	n := len(f.Store.writes)
	if err := app.SetDisabled(ctx, f.Deps, app.SetDisabledInput{Principal: root, UserID: bob.UserID, Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetDisabled(ctx, f.Deps, app.SetDisabledInput{Principal: root, UserID: bob.UserID, Disabled: false}); err != nil {
		t.Fatal(err)
	}
	wantWrites(t, f, n, "users.disableTx:user.disable", "users.setDisabled:user.disable")
	want := kernel.AuditEntry{ActorID: ptr(root.UserID), Action: "user.disable", Target: ptr(bob.UserID), Meta: map[string]any{"disabled": false}}
	if got := f.lastWrite(t).Audit; !reflect.DeepEqual(got, []kernel.AuditEntry{want}) {
		t.Fatalf("enable record = %+v", got)
	}
	noRecordOutsideAWrite(t, f)
}

func TestTokenWritesCarryTheirRecords(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	bob, _ := signIn(t, f, "bob", []string{"mcp-users"})
	n := len(f.Store.writes)
	tok, err := app.CreateToken(ctx, f.Deps, bob, app.CreateTokenInput{Name: "ci"})
	if err != nil {
		t.Fatal(err)
	}
	created := f.lastWrite(t).Audit
	want := []kernel.AuditEntry{{ActorID: ptr(bob.UserID), Action: "token.create", Target: ptr(tok.ID), Meta: map[string]any{
		"name": "ci", "prefix": tok.Prefix, "expiresAt": tok.ExpiresAt.UTC().Format("2006-01-02T15:04:05.000Z"),
	}}}
	if !reflect.DeepEqual(created, want) {
		t.Fatalf("token.create = %+v", created)
	}
	rotated, err := app.RotateTokenByName(ctx, f.Deps, bob, app.RotateTokenInput{Name: "ci", Grace: 2 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	wantRotate := []kernel.AuditEntry{{ActorID: ptr(bob.UserID), Action: "token.rotate", Target: ptr(rotated.ID), Meta: map[string]any{
		"name": "ci", "prefix": rotated.Prefix, "replaced": 1, "graceHours": 2,
	}}}
	if got := f.lastWrite(t).Audit; !reflect.DeepEqual(got, wantRotate) {
		t.Fatalf("token.rotate = %+v", got)
	}
	if err := app.RevokeToken(ctx, f.Deps, root, rotated.ID); err != nil {
		t.Fatal(err)
	}
	wantWrites(t, f, n, "tokens.insert:token.create", "tokens.rotate:token.rotate", "tokens.revoke:token.revoke")
	if got := f.lastWrite(t).Audit; *got[0].ActorID != root.UserID || *got[0].Target != rotated.ID {
		t.Fatalf("token.revoke = %+v", got)
	}

	t.Run("a revoke that finds the token revoked meanwhile writes no second record", func(t *testing.T) {
		n := len(f.Store.writes)
		if err := f.Deps.Tokens.Revoke(ctx, rotated.ID, f.Clock.Now(), []kernel.AuditEntry{{Action: "token.revoke"}}); err != nil {
			t.Fatal(err)
		}
		wantWrites(t, f, n)
	})
	noRecordOutsideAWrite(t, f)
}

func TestServiceAccountWritesCarryTheirRecords(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	n := len(f.Store.writes)
	svc, err := app.CreateServiceAccountAsAdmin(ctx, f.Deps, root, "CI Bot", []string{"ops"})
	if err != nil {
		t.Fatal(err)
	}
	want := []kernel.AuditEntry{{
		ActorID: ptr(root.UserID), Action: "user.service_account_create", Target: ptr(svc.ID),
		Meta: map[string]any{"sub": "svc-ci-bot", "groups": []string{"ops"}},
	}}
	if got := f.lastWrite(t).Audit; !reflect.DeepEqual(got, want) {
		t.Fatalf("user.service_account_create = %+v", got)
	}
	if err := app.SetServiceAccountGroups(ctx, f.Deps, root, svc.ID, []string{"dev"}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.CreateServiceAccountToken(ctx, f.Deps, root, svc.ID, app.CreateTokenInput{Name: "deploy"}); err != nil {
		t.Fatal(err)
	}
	wantWrites(t, f, n, "users.createServiceAccount:user.service_account_create", "users.setGroups:user.groups_set", "tokens.insert:token.create")

	t.Run("a taken name writes nothing", func(t *testing.T) {
		n := len(f.Store.writes)
		if _, err := app.CreateServiceAccount(ctx, f.Deps, app.CreateServiceAccountInput{Name: "CI Bot"}); err == nil {
			t.Fatal("created twice")
		}
		wantWrites(t, f, n)
	})
	noRecordOutsideAWrite(t, f)
}

func TestSignInWritesCarryTheirRecords(t *testing.T) {
	t.Run("link: auth.login with the session, the lift with the sign-in time", func(t *testing.T) {
		f := newFixture()
		person(t, f, "alice", false)
		f.Store.users[0].AccessSuspendedAt = ptr(f.Clock.Now())
		link := issue(t, f, "alice")
		n := len(f.Store.writes)
		if _, err := redeem(f, link.Code.Reveal(), "1.1.1.1"); err != nil {
			t.Fatal(err)
		}
		wantWrites(t, f, n, "sessions.insert:auth.login", "users.touchLastLogin:auth.access_restored")
		noRecordOutsideAWrite(t, f)
	})
	t.Run("oidc: the lift with the upsert, auth.login with the session", func(t *testing.T) {
		f := newFixture()
		if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
			t.Fatal(err)
		}
		f.Store.users[0].AccessSuspendedAt = ptr(f.Clock.Now())
		n := len(f.Store.writes)
		if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
			t.Fatal(err)
		}
		wantWrites(t, f, n, "users.upsertFromLogin:auth.access_restored", "sessions.insert:auth.login")
		if got := f.lastWrite(t).Audit[0]; *got.ActorID != f.Store.users[0].ID || got.Meta["via"] != "oidc" {
			t.Fatalf("auth.login = %+v", got)
		}
		noRecordOutsideAWrite(t, f)
	})
	t.Run("a new person's record names the id the store gave", func(t *testing.T) {
		f := newFixture()
		res, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "new", Name: "New", Role: app.RoleMember})
		if err != nil {
			t.Fatal(err)
		}
		want := []kernel.AuditEntry{{Action: "user.provision", Target: ptr(res.ID), Meta: map[string]any{"via": "cli", "role": "member", "created": true}}}
		if w := f.lastWrite(t); w.Op != "users.upsertFromLogin" || !reflect.DeepEqual(w.Audit, want) {
			t.Fatalf("write = %+v", w)
		}
		noRecordOutsideAWrite(t, f)
	})
}

// A refused sign-in suspends a known person once: auth.access_suspended goes with that write,
// auth.login_failed (no write of its own) stays on Record.
func TestSuspensionGoesWithItsWriteAndTheRefusalStaysOnRecord(t *testing.T) {
	f := newFixture()
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, err := oidcLogin(t, f, claims("family"), "/"); err == nil {
			t.Fatal("signed in")
		}
	}
	suspensions := 0
	for _, w := range f.Store.writes {
		if w.Op == "users.suspendAccess" {
			suspensions++
			if len(w.Audit) != 1 || w.Audit[0].Action != "auth.access_suspended" {
				t.Fatalf("suspension write = %+v", w)
			}
		}
	}
	if suspensions != 1 {
		t.Fatalf("suspension writes = %d, want 1", suspensions)
	}
	if got := f.Audit.recordedActions(); !slices.Equal(got, []string{"auth.login_failed", "auth.login_failed"}) {
		t.Fatalf("recorded = %v", got)
	}
}

func TestSessionAndLinkWritesCarryTheirRecords(t *testing.T) {
	f := newFixture()
	person(t, f, "alice", false)
	n := len(f.Store.writes)
	issue(t, f, "alice")
	want := []kernel.AuditEntry{{Action: "auth.link_issued", Target: ptr(f.Store.users[0].ID)}}
	if got := f.lastWrite(t).Audit; !reflect.DeepEqual(got, want) {
		t.Fatalf("auth.link_issued = %+v", got)
	}
	p, sid := signIn(t, f, "alice", []string{"mcp-users"})
	if err := app.Logout(ctx, f.Deps, sid); err != nil {
		t.Fatal(err)
	}
	if err := app.LogoutAll(ctx, f.Deps, p); err != nil {
		t.Fatal(err)
	}
	wantWrites(t, f, n, "links.issue:auth.link_issued", "users.upsertFromLogin", "sessions.insert",
		"sessions.delete:auth.logout", "sessions.logoutAll:auth.logout_all")
	if got := f.lastWrite(t).Audit; *got[0].ActorID != p.UserID {
		t.Fatalf("auth.logout_all = %+v", got)
	}

	t.Run("a dead session is deleted without a record", func(t *testing.T) {
		_, sid := signIn(t, f, "alice", []string{"mcp-users"})
		n := len(f.Store.writes)
		f.Clock.Advance(domain.DefaultSessionPolicy.Absolute + time.Hour)
		if got, err := app.AuthenticateSession(ctx, f.Deps, sid); got != nil || err != nil {
			t.Fatalf("%v %v", got, err)
		}
		wantWrites(t, f, n, "sessions.delete")
	})
	noRecordOutsideAWrite(t, f)
}
