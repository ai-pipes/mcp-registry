package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const suspendedText = "access suspended: sign in to the web UI to restore it"

// refuseLogin runs an OIDC sign-in of sub-1 that the group policy refuses.
func refuseLogin(t *testing.T, f *fixture) {
	t.Helper()
	if _, _, err := oidcLogin(t, f, claims("family"), "/"); err == nil {
		t.Fatal("a login without an allowed group was accepted")
	} else {
		_ = wantCode(t, err, domain.CodeNotAllowed)
	}
}

// memberWithToken signs sub-1 in through OIDC and creates a token for them.
func memberWithToken(t *testing.T, f *fixture) (domain.User, app.CreatedToken) {
	t.Helper()
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	u := *onlyUser(t, f)
	tok, err := app.CreateToken(ctx, f.Deps, domain.PrincipalOf(u, domain.ViaSession, ""), app.CreateTokenInput{Name: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	return u, tok
}

func TestNotAllowedSuspendsAnExistingPerson(t *testing.T) {
	f := newFixture()
	u, _ := memberWithToken(t, f)
	f.Audit.Entries = nil
	f.OIDC.Next = claims("family")
	state := start(t, f, "/").Query().Get("state")
	seq := f.record()
	_, err := callback(f, state, "1.1.1.1")
	e := wantCode(t, err, domain.CodeNotAllowed)
	if e.Message != "your account is not in an allowed group" {
		t.Fatalf("message = %q", e.Message)
	}
	want := []string{
		"pending.consume", "oidc.exchange", "users.findBySub", "users.suspendAccess",
		"tx:auth.access_suspended:not_allowed", "audit:auth.login_failed:not_allowed",
	}
	if !slices.Equal(seq.Calls, want) {
		t.Fatalf("calls = %v, want %v", seq.Calls, want)
	}
	got := onlyUser(t, f)
	if got.AccessSuspendedAt == nil || !got.AccessSuspendedAt.Equal(f.Clock.Now()) {
		t.Fatalf("accessSuspendedAt = %v", got.AccessSuspendedAt)
	}
	suspended := f.Audit.Actions("auth.access_suspended")
	if len(suspended) != 1 || suspended[0].ActorID != nil || suspended[0].Target == nil || *suspended[0].Target != u.ID ||
		len(suspended[0].Meta) != 1 || suspended[0].Meta["reason"] != "not_allowed" {
		t.Fatalf("suspension audit = %+v", suspended)
	}
	failed := f.Audit.Actions("auth.login_failed")
	if len(failed) != 1 || failed[0].Meta["reason"] != "not_allowed" || failed[0].Meta["sub"] != "sub-1" {
		t.Fatalf("login_failed audit = %+v", failed)
	}
}

func TestNotAllowedForAnUnknownSubSuspendsNobody(t *testing.T) {
	f := newFixture()
	f.OIDC.Next = claims("family")
	state := start(t, f, "/").Query().Get("state")
	seq := f.record()
	_, err := callback(f, state, "1.1.1.1")
	_ = wantCode(t, err, domain.CodeNotAllowed)
	want := []string{"pending.consume", "oidc.exchange", "users.findBySub", "audit:auth.login_failed:not_allowed"}
	if !slices.Equal(seq.Calls, want) {
		t.Fatalf("calls = %v, want %v", seq.Calls, want)
	}
	if len(f.Store.users) != 0 || len(f.Audit.Actions("auth.access_suspended")) != 0 {
		t.Fatal("somebody was created or suspended")
	}
}

func TestSecondRefusalWritesNoSecondSuspension(t *testing.T) {
	f := newFixture()
	memberWithToken(t, f)
	refuseLogin(t, f)
	first := *onlyUser(t, f).AccessSuspendedAt
	f.Clock.Advance(time.Hour)
	refuseLogin(t, f)
	if got := onlyUser(t, f).AccessSuspendedAt; got == nil || !got.Equal(first) {
		t.Fatalf("accessSuspendedAt = %v, want the first refusal's %v", got, first)
	}
	if n := len(f.Audit.Actions("auth.access_suspended")); n != 1 {
		t.Fatalf("auth.access_suspended records = %d, want 1", n)
	}
	if n := len(f.Audit.Actions("auth.login_failed")); n != 2 {
		t.Fatalf("auth.login_failed records = %d, want 2", n)
	}
}

func TestAuthenticateTokenRefusesASuspendedOwner(t *testing.T) {
	f := newFixture()
	_, tok := memberWithToken(t, f)
	refuseLogin(t, f)
	_, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip")
	e := wantCode(t, err, domain.CodeInvalidToken)
	if e.Challenge != suspendedText || e.Message != suspendedText {
		t.Fatalf("error = %+v", e)
	}
	if len(f.TokenLimiter.Hits) != 1 {
		t.Fatalf("limiter hits = %d, want 1", len(f.TokenLimiter.Hits))
	}
	if f.Store.tokens[0].LastUsedAt != nil {
		t.Fatal("the token of a suspended person was touched")
	}
	if f.Store.tokens[0].RevokedAt != nil {
		t.Fatal("a suspension revoked the token")
	}
}

func TestAuthenticateSessionRefusesASuspendedPerson(t *testing.T) {
	f := newFixture()
	_, res, err := oidcLogin(t, f, claims("mcp-users"), "/")
	if err != nil {
		t.Fatal(err)
	}
	refuseLogin(t, f)
	p, err := app.AuthenticateSession(ctx, f.Deps, res.SessionID.Reveal())
	if p != nil || err != nil {
		t.Fatalf("principal = %v, err = %v", p, err)
	}
	if len(f.Store.sessions) != 1 {
		t.Fatalf("sessions = %d, want the row kept", len(f.Store.sessions))
	}
}

func TestSuspensionIsLiftedByTheNextLoginAndTheTokenWorksAgain(t *testing.T) {
	f := newFixture()
	u, tok := memberWithToken(t, f)
	refuseLogin(t, f)
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err == nil {
		t.Fatal("the token of a suspended person was accepted")
	}
	f.Audit.Entries = nil
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	if got := onlyUser(t, f).AccessSuspendedAt; got != nil {
		t.Fatalf("accessSuspendedAt = %v after a sign-in", got)
	}
	p, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip")
	if err != nil || p.UserID != u.ID {
		t.Fatalf("principal = %+v, err = %v", p, err)
	}
	if f.Store.tokens[0].RevokedAt != nil {
		t.Fatal("the token was revoked")
	}
	restored := f.Audit.Actions("auth.access_restored")
	if len(restored) != 1 || restored[0].ActorID == nil || *restored[0].ActorID != u.ID ||
		len(restored[0].Meta) != 1 || restored[0].Meta["via"] != "oidc" {
		t.Fatalf("restore audit = %+v", restored)
	}
	// A later ordinary sign-in restores nothing and records nothing more.
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Audit.Actions("auth.access_restored")); n != 1 {
		t.Fatalf("auth.access_restored records = %d, want 1", n)
	}
}

func TestALinkSignInLiftsTheSuspension(t *testing.T) {
	f := newFixture()
	u, tok := memberWithToken(t, f)
	refuseLogin(t, f)
	f.Audit.Entries = nil
	link := issue(t, f, "sub-1")
	if _, err := redeem(f, link.Code.Reveal(), "ip"); err != nil {
		t.Fatal(err)
	}
	if got := onlyUser(t, f).AccessSuspendedAt; got != nil {
		t.Fatalf("accessSuspendedAt = %v after a link sign-in", got)
	}
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatal(err)
	}
	restored := f.Audit.Actions("auth.access_restored")
	if len(restored) != 1 || *restored[0].ActorID != u.ID || restored[0].Meta["via"] != "link" {
		t.Fatalf("restore audit = %+v", restored)
	}
	// Without a suspension a link sign-in records no restore.
	link = issue(t, f, "sub-1")
	if _, err := redeem(f, link.Code.Reveal(), "ip"); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Audit.Actions("auth.access_restored")); n != 1 {
		t.Fatalf("auth.access_restored records = %d, want 1", n)
	}
}

func TestProvisioningASuspendedPersonLiftsTheSuspension(t *testing.T) {
	f := newFixture()
	_, tok := memberWithToken(t, f)
	refuseLogin(t, f)
	f.Audit.Entries = nil
	provision(t, f, "sub-1", "Anna", app.RoleKeep)
	if got := onlyUser(t, f).AccessSuspendedAt; got != nil {
		t.Fatalf("accessSuspendedAt = %v after create-user", got)
	}
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatal(err)
	}
	// The lift is recorded as a sign-in's is, by the operator (no actor), for the person.
	restored := f.Audit.Actions("auth.access_restored")
	if len(restored) != 1 || restored[0].ActorID != nil || restored[0].Target == nil ||
		*restored[0].Target != onlyUser(t, f).ID || len(restored[0].Meta) != 1 || restored[0].Meta["via"] != "cli" {
		t.Fatalf("restore audit = %+v", restored)
	}
	// create-user again restores nothing and records nothing more.
	provision(t, f, "sub-1", "Anna", app.RoleKeep)
	if n := len(f.Audit.Actions("auth.access_restored")); n != 1 {
		t.Fatalf("auth.access_restored records = %d, want 1", n)
	}
}

func TestASuspendedAdminIsNotAnActiveAdminUntilTheNextSignIn(t *testing.T) {
	f := newFixture()
	if _, _, err := oidcLogin(t, f, claims("mcp-admins"), "/"); err != nil {
		t.Fatal(err)
	}
	id := onlyUser(t, f).ID
	active := func() bool {
		t.Helper()
		ok, err := app.IsUserActiveAdmin(ctx, f.Deps, id)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !active() {
		t.Fatal("a signed-in admin is not active")
	}
	refuseLogin(t, f)
	if active() {
		t.Fatal("a suspended admin is still active: scheduled sync would lend their credential")
	}
	if _, _, err := oidcLogin(t, f, claims("mcp-admins"), "/"); err != nil {
		t.Fatal(err)
	}
	if !active() {
		t.Fatal("the admin is not active again after the next sign-in")
	}
}

func TestADisabledPersonRefusedByGroupsIsSuspendedToo(t *testing.T) {
	f := newFixture()
	memberWithToken(t, f)
	onlyUser(t, f).Disabled = true
	f.Audit.Entries = nil
	_, _, err := oidcLogin(t, f, claims("family"), "/")
	_ = wantCode(t, err, domain.CodeNotAllowed)
	if onlyUser(t, f).AccessSuspendedAt == nil {
		t.Fatal("a disabled person refused by groups was not suspended")
	}
	if n := len(f.Audit.Actions("auth.access_suspended")); n != 1 {
		t.Fatalf("auth.access_suspended records = %d", n)
	}
	// Enabling them again does not lift it: only their next sign-in does.
	onlyUser(t, f).Disabled = false
	if !domain.IsAccessSuspended(onlyUser(t, f)) {
		t.Fatal("re-enabling lifted the suspension")
	}
	suspended, _, err := app.AccessSuspension(ctx, f.Deps, onlyUser(t, f).ID)
	if err != nil || !suspended {
		t.Fatalf("AccessSuspension = %v, %v", suspended, err)
	}
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	if suspended, _, err := app.AccessSuspension(ctx, f.Deps, onlyUser(t, f).ID); err != nil || suspended {
		t.Fatalf("AccessSuspension after a sign-in = %v, %v", suspended, err)
	}
}

// Whose suspension it is, and so what lifts it: the directory's only once it has set the person's
// groups and while its mode is on; before that, and for anyone else, a sign-in still helps.
func TestAccessSuspension(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, c := range map[string]struct {
		user                   domain.User
		modeOff                bool
		suspended, byDirectory bool
	}{
		"not suspended": {user: domain.User{}},
		"not suspended, groups from the directory": {
			user: domain.User{DirectoryManaged: true, DirectoryGroupsSet: true},
		},
		"by a sign-in": {user: domain.User{AccessSuspendedAt: &at}, suspended: true},
		"linked, groups from the directory": {
			user:      domain.User{DirectoryManaged: true, DirectoryGroupsSet: true, AccessSuspendedAt: &at},
			suspended: true, byDirectory: true,
		},
		"linked, no groups from the directory yet": {
			user:      domain.User{DirectoryManaged: true, AccessSuspendedAt: &at},
			suspended: true,
		},
		"linked, groups from the directory, the mode off": {
			user:    domain.User{DirectoryManaged: true, DirectoryGroupsSet: true, AccessSuspendedAt: &at},
			modeOff: true, suspended: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			if !c.modeOff {
				f.directoryModeOn()
			}
			c.user.ID, c.user.OIDCSub, c.user.Name, c.user.Role = "u", "sub-u", "u", domain.RoleMember
			f.seed(c.user)
			suspended, byDirectory, err := app.AccessSuspension(ctx, f.Deps, "u")
			if err != nil || suspended != c.suspended || byDirectory != c.byDirectory {
				t.Fatalf("AccessSuspension = %v, %v, %v; want %v, %v", suspended, byDirectory, err, c.suspended, c.byDirectory)
			}
		})
	}
}

func TestAccessSuspensionOfNobodyAndAFailingStore(t *testing.T) {
	f := newFixture().directoryModeOn()
	if suspended, byDirectory, err := app.AccessSuspension(ctx, f.Deps, "ghost"); err != nil || suspended || byDirectory {
		t.Fatalf("unknown person: %v, %v, %v", suspended, byDirectory, err)
	}
	f.Deps.Users = faultyUsers{f.Deps.Users, faults{"users.FindByID": true}}
	if _, _, err := app.AccessSuspension(ctx, f.Deps, "ghost"); err != errBoom {
		t.Fatalf("err = %v", err)
	}
}

func TestListUsersShowsTheSuspension(t *testing.T) {
	f := newFixture()
	memberWithToken(t, f)
	admin, _ := signIn(t, f, "boss", []string{"mcp-admins"})
	refuseLogin(t, f)
	rows, err := app.ListUsers(ctx, f.Deps, admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].AccessSuspendedAt == nil || !rows[0].AccessSuspendedAt.Equal(f.Clock.Now()) ||
		rows[1].AccessSuspendedAt != nil {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestSuspensionFailuresPropagate(t *testing.T) {
	for _, fault := range []string{"users.FindBySub", "users.SuspendAccess"} {
		t.Run(fault, func(t *testing.T) {
			f := newFixture()
			memberWithToken(t, f)
			f.Deps.Users = faultyUsers{f.Deps.Users, faults{fault: true}}
			_, _, err := oidcLogin(t, f, claims("family"), "/")
			if err != errBoom {
				t.Fatalf("err = %v", err)
			}
			if len(f.Audit.Actions("auth.login_failed")) != 0 {
				t.Fatal("the refusal was audited although the store failed")
			}
		})
	}
	t.Run("audit of the suspension", func(t *testing.T) {
		f := newFixture()
		memberWithToken(t, f)
		f.Audit.Fail = errBoom
		if _, _, err := oidcLogin(t, f, claims("family"), "/"); err != errBoom {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("audit of the restore", func(t *testing.T) {
		for _, via := range []string{"oidc", "link"} {
			f := newFixture()
			memberWithToken(t, f)
			refuseLogin(t, f)
			var link app.IssuedLink
			if via == "link" {
				link = issue(t, f, "sub-1")
			}
			f.Audit.FailAction = "auth.access_restored"
			var err error
			if via == "oidc" {
				_, _, err = oidcLogin(t, f, claims("mcp-users"), "/")
			} else {
				_, err = redeem(f, link.Code.Reveal(), "ip")
			}
			if err != errBoom {
				t.Fatalf("%s: err = %v", via, err)
			}
		}
	})
}

const loginTooOldText = "sign in to the web UI to keep your tokens working"

func TestAuthenticateTokenRefusesWhenTheLastLoginIsTooOld(t *testing.T) {
	f := newFixture()
	f.Deps.MaxLoginAge = 24 * time.Hour
	_, tok := memberWithToken(t, f)
	f.Clock.Advance(24 * time.Hour) // exactly the limit still works
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	f.Clock.Advance(time.Second)
	_, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip")
	e := wantCode(t, err, domain.CodeInvalidToken)
	if e.Challenge != loginTooOldText || e.Message != loginTooOldText {
		t.Fatalf("error = %+v", e)
	}
	if len(f.TokenLimiter.Hits) != 1 {
		t.Fatalf("limiter hits = %d, want 1", len(f.TokenLimiter.Hits))
	}
	if f.Store.tokens[0].RevokedAt != nil {
		t.Fatal("the rule revoked the token")
	}
	// A sign-in brings it back.
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatalf("after a sign-in: %v", err)
	}
}

func TestAuthenticateTokenAcceptsAnOldLoginWithoutTheSetting(t *testing.T) {
	f := newFixture()
	_, tok := memberWithToken(t, f)
	f.Clock.Advance(60 * 24 * time.Hour)
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatalf("err = %v", err)
	}
}

// A suspended owner whose last sign-in is also too old: the suspension is what the token's caller
// is told (it is the one a sign-in lifts first and the more specific one); a sign-in lifts both.
func TestASuspendedOwnerWhoseLoginIsTooOldIsToldAboutTheSuspension(t *testing.T) {
	f := newFixture()
	f.Deps.MaxLoginAge = 24 * time.Hour
	_, tok := memberWithToken(t, f)
	refuseLogin(t, f)
	f.Clock.Advance(48 * time.Hour)
	_, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip")
	if e := wantCode(t, err, domain.CodeInvalidToken); e.Challenge != suspendedText || e.Message != suspendedText {
		t.Fatalf("error = %+v", e)
	}
	if _, _, err := oidcLogin(t, f, claims("mcp-users"), "/"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatalf("after a sign-in: %v", err)
	}
}

// A sign-in link counts as a sign-in for OIDC_MAX_LOGIN_AGE_DAYS: it renews the last sign-in, so a
// token refused as too old works again.
func TestALinkSignInLiftsTheLoginAgeRefusal(t *testing.T) {
	f := newFixture()
	f.Deps.MaxLoginAge = 24 * time.Hour
	_, tok := memberWithToken(t, f)
	f.Clock.Advance(25 * time.Hour)
	_, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip")
	if e := wantCode(t, err, domain.CodeInvalidToken); e.Challenge != loginTooOldText {
		t.Fatalf("error = %+v", e)
	}
	link := issue(t, f, "sub-1")
	if _, err := redeem(f, link.Code.Reveal(), "ip"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatalf("after a link sign-in: %v", err)
	}
}

// create-user renews the last sign-in too (the upsert writes last_login_at), so it lifts the
// login-age refusal as it lifts a suspension.
func TestProvisioningRenewsTheLoginAge(t *testing.T) {
	f := newFixture()
	f.Deps.MaxLoginAge = 24 * time.Hour
	_, tok := memberWithToken(t, f)
	f.Clock.Advance(25 * time.Hour)
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err == nil {
		t.Fatal("a token of a too old sign-in was accepted")
	}
	provision(t, f, "sub-1", "Anna", app.RoleKeep)
	if _, err := app.AuthenticateToken(ctx, f.Deps, tok.Token.Reveal(), "ip"); err != nil {
		t.Fatalf("after create-user: %v", err)
	}
}
