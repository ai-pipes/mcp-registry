package app_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

func groupPolicy() *domain.Policy {
	p := domain.DefaultPolicy()
	p.Visibility = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}}
	return &p
}

func TestFolderUseCasesAdminOnly(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "docs", nil)
	ctx := context.Background()
	calls := map[string]func() error{
		"create": func() error {
			_, err := app.CreateFolder(ctx, e.deps, app.CreateFolderCommand{Principal: member, Slug: "x", Name: "x", Description: "x"})
			return err
		},
		"edit": func() error {
			_, err := app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: member, Slug: "docs", Name: "n", Description: "d"})
			return err
		},
		"policy": func() error {
			_, err := app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: member, Slug: "docs", Policy: groupPolicy()})
			return err
		},
		"archive": func() error {
			_, err := app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: member, Slug: "docs"})
			return err
		},
		"unarchive": func() error {
			_, err := app.UnarchiveFolder(ctx, e.deps, app.FolderCommand{Principal: member, Slug: "docs"})
			return err
		},
		"set baseline": func() error {
			return app.SetBaseline(ctx, e.deps, app.SetBaselineCommand{Principal: member, Slug: "s"})
		},
		"remove baseline": func() error {
			return app.RemoveBaseline(ctx, e.deps, app.BaselineCommand{Principal: member, Slug: "s"})
		},
	}
	for name, call := range calls {
		if got := code(t, call()); got != domain.CodeForbidden {
			t.Errorf("%s: code = %s, want forbidden", name, got)
		}
	}
	if len(e.folders.writes) != 0 {
		t.Fatalf("a refused call wrote: %+v", e.folders.writes)
	}
}

func TestCreateAndEditFolder(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	v, err := app.CreateFolder(ctx, e.deps, app.CreateFolderCommand{Principal: admin, Slug: "docs", Name: " Docs ", Description: "All docs"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Slug != "docs" || v.Name != "Docs" || v.Status != domain.FolderActive || v.OwnPolicy || v.Policy.Review != domain.ReviewNone {
		t.Fatalf("view = %+v", v)
	}
	a := e.folders.writes[0].eff.Audit
	if len(a) != 1 || a[0].Action != "folder.create" || *a[0].Target != "docs" || *a[0].ActorID != "admin" {
		t.Fatalf("audit = %+v", a)
	}
	if got := code(t, mustErr(app.CreateFolder(ctx, e.deps, app.CreateFolderCommand{Principal: admin, Slug: "docs", Name: "n", Description: "d"}))); got != domain.CodeExists {
		t.Fatalf("duplicate: %s", got)
	}
	if got := code(t, mustErr(app.CreateFolder(ctx, e.deps, app.CreateFolderCommand{Principal: admin, Slug: "new", Name: "n", Description: "d"}))); got != domain.CodeInvalidSlug {
		t.Fatalf("reserved: %s", got)
	}

	v, err = app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "docs", Name: "Documents", Description: "All docs"})
	if err != nil || v.Name != "Documents" {
		t.Fatalf("edit: %+v, %v", v, err)
	}
	if w := e.folders.writes[len(e.folders.writes)-1]; w.eff.Audit[0].Action != "folder.edit" {
		t.Fatalf("write = %+v", w)
	}
	n := len(e.folders.writes)
	if _, err := app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "docs", Name: "Documents", Description: "All docs"}); err != nil || len(e.folders.writes) != n {
		t.Fatalf("an unchanged edit must not write: %v", err)
	}
	if got := code(t, mustErr(app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "nope", Name: "n", Description: "d"}))); got != domain.CodeNotFound {
		t.Fatalf("missing: %s", got)
	}
	if got := code(t, mustErr(app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "docs", Name: "", Description: "d"}))); got != domain.CodeInvalidFolder {
		t.Fatalf("empty name: %s", got)
	}
}

func mustErr[T any](_ T, err error) error { return err }

func TestSetFolderPolicyAudit(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "docs", nil)
	ctx := context.Background()

	v, err := app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: groupPolicy()})
	if err != nil || !v.OwnPolicy {
		t.Fatalf("set: %+v, %v", v, err)
	}
	w := e.folders.writes[0]
	if len(w.eff.Audit) != 1 || w.eff.Audit[0].Action != "folder.policy_set" || *w.eff.Audit[0].Target != "docs" {
		t.Fatalf("audit = %+v", w.eff.Audit)
	}
	if len(w.eff.Events) != 1 || w.eff.Events[0].Type != domain.EventFolderPolicyChanged {
		t.Fatalf("events = %+v", w.eff.Events)
	}

	if _, err := app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: groupPolicy()}); err != nil || len(e.folders.writes) != 1 {
		t.Fatalf("an identical policy must not write: %v", err)
	}
	bad := domain.DefaultPolicy()
	bad.Review = domain.ReviewRequired
	if got := code(t, mustErr(app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: &bad}))); got != domain.CodeInvalidPolicy {
		t.Fatalf("bad policy: %s", got)
	}

	v, err = app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs"})
	if err != nil || v.OwnPolicy {
		t.Fatalf("clear: %+v, %v", v, err)
	}
	w = e.folders.writes[1]
	if w.eff.Audit[0].Action != "folder.policy_clear" || w.eff.Events[0].Type != domain.EventFolderPolicyChanged {
		t.Fatalf("write = %+v", w)
	}
}

func TestArchiveFolderArchivesArtifacts(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "docs", nil)
	other := e.addFolder(t, "other", nil)
	a1, a2 := e.addSkill(t, "one", f), e.addSkill(t, "two", f)
	a3 := e.addSkill(t, "three", other)
	a2.Archive(t0)
	a2.PullEvents()
	ctx := context.Background()

	v, err := app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"})
	if err != nil || v.Status != domain.FolderArchived {
		t.Fatalf("archive: %+v, %v", v, err)
	}
	// the repository holds its own copies: read the stored state
	if s1, s3 := e.artifacts.byID[a1.ID()].Status(), e.artifacts.byID[a3.ID()].Status(); s1 != domain.StatusArchived || s3 != domain.StatusActive {
		t.Fatalf("statuses: a1=%s a3=%s", s1, s3)
	}
	w := e.folders.writes[0]
	if w.what != "archive docs with 1" {
		t.Fatalf("write = %q", w.what)
	}
	var types []string
	for _, ev := range w.eff.Events {
		types = append(types, ev.Type)
	}
	if len(types) != 2 || types[0] != domain.EventFolderArchived || types[1] != domain.EventArchived {
		t.Fatalf("events = %v", types)
	}
	if w.eff.Audit[0].Action != "folder.archive" {
		t.Fatalf("audit = %+v", w.eff.Audit)
	}

	// archiving again changes nothing
	if _, err := app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"}); err != nil || len(e.folders.writes) != 1 {
		t.Fatalf("second archive wrote: %v", err)
	}
	if got := code(t, mustErr(app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "nope"}))); got != domain.CodeNotFound {
		t.Fatalf("missing: %s", got)
	}

	v, err = app.UnarchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"})
	if err != nil || v.Status != domain.FolderActive {
		t.Fatalf("unarchive: %+v, %v", v, err)
	}
	if w := e.folders.writes[1]; w.eff.Audit[0].Action != "folder.unarchive" || w.eff.Events[0].Type != domain.EventFolderUnarchived {
		t.Fatalf("write = %+v", w)
	}
	if e.artifacts.byID[a1.ID()].Status() != domain.StatusArchived {
		t.Fatal("unarchiving a folder must not unarchive its artifacts")
	}
}

const (
	u1 = "00000000-0000-4000-8000-000000000001"
	u2 = "00000000-0000-4000-8000-000000000002"
)

func TestSetFolderPolicyChecksNamedPeople(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "docs", nil)
	e.people.names[u2] = "Two"
	ctx := context.Background()
	named := domain.DefaultPolicy()
	named.Visibility = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}, Users: []string{u1}}

	err := mustErr(app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: &named}))
	if code(t, err) != domain.CodeInvalidAccess || err.Error() != "unknown user "+u1 {
		t.Fatalf("unknown person: %v", err)
	}
	if e.folders.byID[f.ID()].HasOwnPolicy() || len(e.folders.writes) != 0 {
		t.Fatalf("a refused policy was written: %+v", e.folders.writes)
	}

	e.people.names[u1] = "One"
	if v, err := app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: &named}); err != nil || !v.OwnPolicy {
		t.Fatalf("known person: %+v, %v", v, err)
	}

	// u1 is granted already: an edit that keeps them and names nobody new does not look anybody up.
	delete(e.people.names, u1)
	e.people.existingCalls = nil
	named.Publishers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}}
	if _, err := app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: &named}); err != nil || len(e.folders.writes) != 2 {
		t.Fatalf("kept person: %v, writes %d", err, len(e.folders.writes))
	}
	if len(e.people.existingCalls) != 0 {
		t.Fatalf("looked up %v", e.people.existingCalls)
	}

	// A person named in any stored access counts as granted; only new ones are looked up, in one call.
	named.Reviewers = kernel.Access{Kind: kernel.AccessGroups, Users: []string{u2, u1}}
	named.Review = domain.ReviewRequired
	if _, err := app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: &named}); err != nil {
		t.Fatal(err)
	}
	if len(e.people.existingCalls) != 1 || len(e.people.existingCalls[0]) != 1 || e.people.existingCalls[0][0] != u2 {
		t.Fatalf("looked up %v", e.people.existingCalls)
	}
}

func TestTheDefaultFolderCannotBeArchived(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", nil)
	s := e.addSkill(t, "alpha", f)
	err := mustErr(app.ArchiveFolder(context.Background(), e.deps, app.FolderCommand{Principal: admin, Slug: "general"}))
	if code(t, err) != domain.CodeInvalidFolder || err.Error() != `the default folder "general" cannot be archived` {
		t.Fatalf("archive general: %v", err)
	}
	if e.folders.byID[f.ID()].Status() != domain.FolderActive || e.artifacts.byID[s.ID()].Status() != domain.StatusActive || len(e.folders.writes) != 0 {
		t.Fatalf("the refusal wrote: %+v", e.folders.writes)
	}
}
