package app_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestCreateGroup(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	n := len(f.Store.writes)
	g, err := app.CreateGroup(ctx, f.Deps, root, " LOCAL:Ops ")
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "local:ops" || g.ID == "" || !g.CreatedAt.Equal(f.Clock.Now()) || g.Members == nil || len(g.Members) != 0 {
		t.Fatalf("group = %+v", g)
	}
	wantWrites(t, f, n, "groups.create:group.create")
	w := f.lastWrite(t)
	if len(w.Audit) != 1 || w.Audit[0].Action != "group.create" || !ptrIs(w.Audit[0].ActorID, root.UserID) ||
		!ptrIs(w.Audit[0].Target, g.ID) || w.Audit[0].Meta["name"] != "local:ops" {
		t.Fatalf("audit = %+v", w.Audit)
	}

	_, err = app.CreateGroup(ctx, f.Deps, root, "local:ops")
	if e := wantCode(t, err, domain.CodeGroupExists); e.Message != `a group named "local:ops" already exists` {
		t.Fatalf("message %q", e.Message)
	}
	_, err = app.CreateGroup(ctx, f.Deps, root, "local:Ops Team")
	if e := wantCode(t, err, domain.CodeInvalidInput); e.Message != "group name must be local:<lowercase-words-with-dashes>" {
		t.Fatalf("message %q", e.Message)
	}
	if len(f.Store.groups) != 1 {
		t.Fatalf("%d groups stored", len(f.Store.groups))
	}
	noRecordOutsideAWrite(t, f)
}

func TestGroupUseCasesAreForAdminsOnly(t *testing.T) {
	f := newFixture()
	mia, _ := signIn(t, f, "mia", []string{"mcp-users"})
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	g, err := app.CreateGroup(ctx, f.Deps, root, "local:ops")
	if err != nil {
		t.Fatal(err)
	}
	n := len(f.Store.writes)
	checks := map[string]error{}
	_, checks["create"] = app.CreateGroup(ctx, f.Deps, mia, "local:dev")
	checks["delete"] = app.DeleteGroup(ctx, f.Deps, mia, g.ID)
	checks["members"] = app.SetGroupMembers(ctx, f.Deps, mia, g.ID, []string{mia.UserID})
	_, checks["list"] = app.ListGroups(ctx, f.Deps, mia)
	_, checks["known"] = app.KnownGroups(ctx, f.Deps, mia)
	for name, err := range checks {
		if e := wantCode(t, err, domain.CodeForbidden); e.Message != "admin only" {
			t.Fatalf("%s: message %q", name, e.Message)
		}
	}
	wantWrites(t, f, n)
}

func TestDeleteGroup(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	g, _ := app.CreateGroup(ctx, f.Deps, root, "local:ops")
	if err := app.DeleteGroup(ctx, f.Deps, root, g.ID); err != nil {
		t.Fatal(err)
	}
	w := f.lastWrite(t)
	if w.Op != "groups.delete" || len(w.Audit) != 1 || w.Audit[0].Action != "group.delete" ||
		!ptrIs(w.Audit[0].Target, g.ID) || w.Audit[0].Meta["name"] != "local:ops" || !ptrIs(w.Audit[0].ActorID, root.UserID) {
		t.Fatalf("write = %+v", w)
	}
	n := len(f.Store.writes)
	if e := wantCode(t, app.DeleteGroup(ctx, f.Deps, root, g.ID), domain.CodeNotFound); e.Message != "group not found" {
		t.Fatalf("message %q", e.Message)
	}
	wantWrites(t, f, n)
}

func TestSetGroupMembers(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	mia, _ := signIn(t, f, "mia", []string{"mcp-users"})
	bob, _ := signIn(t, f, "bob", []string{"mcp-users"})
	svc := serviceAccount(t, f, "CI Bot")
	g, _ := app.CreateGroup(ctx, f.Deps, root, "local:ops")

	if err := app.SetGroupMembers(ctx, f.Deps, root, g.ID, []string{mia.UserID, svc.ID, mia.UserID}); err != nil {
		t.Fatal(err)
	}
	w := f.lastWrite(t)
	want := []string{mia.UserID, svc.ID}
	slices.Sort(want)
	if w.Op != "groups.setMembers" || len(w.Audit) != 1 || w.Audit[0].Action != "group.members" || !ptrIs(w.Audit[0].Target, g.ID) {
		t.Fatalf("write = %+v", w)
	}
	if m := w.Audit[0].Meta; m["name"] != "local:ops" || !slices.Equal(m["added"].([]string), want) || len(m["removed"].([]string)) != 0 {
		t.Fatalf("meta = %+v", m)
	}

	// Replaced whole: bob in, mia and the bot out.
	if err := app.SetGroupMembers(ctx, f.Deps, root, g.ID, []string{bob.UserID}); err != nil {
		t.Fatal(err)
	}
	if m := f.lastWrite(t).Audit[0].Meta; !slices.Equal(m["added"].([]string), []string{bob.UserID}) || !slices.Equal(m["removed"].([]string), want) {
		t.Fatalf("meta = %+v", m)
	}
	groups, err := app.ListGroups(ctx, f.Deps, root)
	if err != nil || len(groups) != 1 || len(groups[0].Members) != 1 || groups[0].Members[0].ID != bob.UserID || groups[0].Members[0].Kind != domain.KindPerson {
		t.Fatalf("groups = %+v, %v", groups, err)
	}

	n := len(f.Store.writes)
	err = app.SetGroupMembers(ctx, f.Deps, root, g.ID, []string{bob.UserID, "nobody"})
	if e := wantCode(t, err, domain.CodeInvalidInput); e.Message != "members: unknown user nobody" {
		t.Fatalf("message %q", e.Message)
	}
	err = app.SetGroupMembers(ctx, f.Deps, root, "group-404", nil)
	if e := wantCode(t, err, domain.CodeNotFound); e.Message != "group not found" {
		t.Fatalf("message %q", e.Message)
	}
	many := make([]string, domain.LocalGroupMembersMax+1)
	for i := range many {
		many[i] = string(rune('a'+i%26)) + string(rune(i))
	}
	_ = wantCode(t, app.SetGroupMembers(ctx, f.Deps, root, g.ID, many), domain.CodeInvalidInput)
	wantWrites(t, f, n)
	noRecordOutsideAWrite(t, f)
}

func TestKnownGroups(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins", "eng"})
	gone, _ := signIn(t, f, "gone", []string{"mcp-users", "secret-team"})
	serviceAccount(t, f, "CI Bot", "ci", "eng")
	f.Store.userByID(gone.UserID).Disabled = true
	// A row stored before the rule may hold a local: name; it is not a provider group.
	f.Store.userByID(root.UserID).Groups = append(f.Store.userByID(root.UserID).Groups, "local:forged")
	if _, err := app.CreateGroup(ctx, f.Deps, root, "local:ops"); err != nil {
		t.Fatal(err)
	}
	got, err := app.KnownGroups(ctx, f.Deps, root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"ci", "eng", "local:ops", "mcp-admins"}; !slices.Equal(got, want) {
		t.Fatalf("known = %v, want %v", got, want)
	}
}

func TestGroupUseCasesPassStoreFailures(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	boom := errors.New("boom")
	f.Store.groupsErr = boom
	checks := map[string]error{}
	_, checks["create"] = app.CreateGroup(ctx, f.Deps, root, "local:ops")
	checks["delete"] = app.DeleteGroup(ctx, f.Deps, root, "g")
	checks["members"] = app.SetGroupMembers(ctx, f.Deps, root, "g", nil)
	_, checks["list"] = app.ListGroups(ctx, f.Deps, root)
	_, checks["known"] = app.KnownGroups(ctx, f.Deps, root)
	_, checks["provision"] = app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "x", Name: "X", LocalGroups: []string{"local:ops"}})
	for name, err := range checks {
		if !errors.Is(err, boom) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestProvisionUserJoinsLocalGroups(t *testing.T) {
	f := newFixture()
	root, _ := signIn(t, f, "root", []string{"mcp-admins"})
	existing, _ := app.CreateGroup(ctx, f.Deps, root, "local:dev")
	n := len(f.Store.writes)
	r, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "ann", Name: "Ann", LocalGroups: []string{"LOCAL:Ops", "local:dev", "local:ops"}})
	if err != nil {
		t.Fatal(err)
	}
	wantWrites(t, f, n, "users.upsertFromLogin:user.provision", "groups.addMember:group.create,group.members", "groups.addMember:group.members")
	var groupAudit []kernel.AuditEntry
	for _, w := range f.Store.writes[n+1:] {
		groupAudit = append(groupAudit, w.Audit...)
	}
	if got := actionsOf(groupAudit); !slices.Equal(got, []string{"group.create", "group.members", "group.members"}) {
		t.Fatalf("actions = %v", got)
	}
	for _, e := range groupAudit {
		if e.ActorID != nil || e.Target == nil {
			t.Fatalf("a CLI record has an actor or no target: %+v", e)
		}
		if e.Action == "group.members" && !slices.Equal(e.Meta["added"].([]string), []string{r.ID}) {
			t.Fatalf("meta = %+v", e.Meta)
		}
	}
	if !ptrIs(groupAudit[2].Target, existing.ID) {
		t.Fatalf("the existing group's record targets %v", groupAudit[2].Target)
	}

	// A repeat changes nothing in the groups (no record), and a person stays in the other groups.
	n = len(f.Store.writes)
	if _, err := app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "ann", Name: "Ann", LocalGroups: []string{"local:ops"}}); err != nil {
		t.Fatal(err)
	}
	wantWrites(t, f, n, "users.upsertFromLogin:user.provision", "groups.addMember")
	if a := f.lastWrite(t).Audit; len(a) != 0 {
		t.Fatalf("a repeat recorded %+v", a)
	}
	groups, _ := app.ListGroups(ctx, f.Deps, root)
	for _, g := range groups {
		if len(g.Members) != 1 || g.Members[0].ID != r.ID {
			t.Fatalf("group %s members %+v", g.Name, g.Members)
		}
	}

	// A bad name is refused before anything is written.
	n = len(f.Store.writes)
	_, err = app.ProvisionUser(ctx, f.Deps, app.ProvisionInput{Sub: "bea", Name: "Bea", LocalGroups: []string{"ops"}})
	if e := wantCode(t, err, domain.CodeInvalidInput); e.Message != "group name must be local:<lowercase-words-with-dashes>" {
		t.Fatalf("message %q", e.Message)
	}
	wantWrites(t, f, n)
}

// A sign-in drops the claim's local: names before it judges and stores the groups, records no
// change for them, and the principal gets local groups only from the membership.
func TestPrincipalsCarryLocalGroups(t *testing.T) {
	f := newFixture()
	if _, _, err := oidcLogin(t, f, claims("mcp-users", "local:admins"), "/"); err != nil {
		t.Fatal(err)
	}
	u := onlyUser(t, f)
	if !slices.Equal(u.Groups, []string{"mcp-users"}) {
		t.Fatalf("stored groups = %v", u.Groups)
	}
	// A local: name alone opens no door.
	if _, _, err := oidcLogin(t, f, claims("local:admins", "LOCAL:mcp-users"), "/"); err == nil {
		t.Fatal("a sign-in with only local: names was let in")
	}
	u.AccessSuspendedAt = nil
	n := len(f.Audit.Actions("user.groups_changed"))
	_, res, err := oidcLogin(t, f, claims("mcp-users", "local:other"), "/")
	if err != nil {
		t.Fatal(err)
	}
	u.LocalGroups = []string{"local:ops"}
	p, err := app.AuthenticateSession(ctx, f.Deps, res.SessionID.Reveal())
	if err != nil || p == nil || !slices.Equal(p.Groups, []string{"mcp-users", "local:ops"}) {
		t.Fatalf("principal = %+v, %v", p, err)
	}
	if got := f.Audit.Actions("user.groups_changed"); len(got) != n {
		t.Fatalf("a local: name in the claim recorded a groups change: %+v", got[n:])
	}
}

// Owner decision of 2026-12-12: under the directory mode a linked person's session gets only the
// provider's groups; unlinked (or with the mode off) the same membership counts again.
func TestALinkedPersonsSessionIgnoresLocalGroups(t *testing.T) {
	f := newFixture()
	_, res, err := oidcLogin(t, f, claims("mcp-users"), "/")
	if err != nil {
		t.Fatal(err)
	}
	u := onlyUser(t, f)
	u.LocalGroups = []string{"local:ops"}
	u.DirectoryManaged = true
	session := func() []string {
		t.Helper()
		p, err := app.AuthenticateSession(ctx, f.Deps, res.SessionID.Reveal())
		if err != nil || p == nil {
			t.Fatalf("principal = %+v, %v", p, err)
		}
		return p.Groups
	}
	if got := session(); !slices.Equal(got, []string{"mcp-users", "local:ops"}) {
		t.Fatalf("mode off: groups = %v", got)
	}
	f.directoryModeOn()
	if got := session(); !slices.Equal(got, []string{"mcp-users"}) {
		t.Fatalf("mode on, linked: groups = %v", got)
	}
	u.DirectoryManaged = false
	if got := session(); !slices.Equal(got, []string{"mcp-users", "local:ops"}) {
		t.Fatalf("mode on, unlinked: groups = %v", got)
	}
}

func ptrIs(p *string, want string) bool { return p != nil && *p == want }
