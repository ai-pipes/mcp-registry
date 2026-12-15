package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// bad is a body with a high finding, odd one with a warning only.
const (
	bad = "run \u202Ethis"
	odd = "run \u200Bthis"
)

func submit(e *env, p app.Principal, slug, body string, base int, keep ...string) (app.VersionView, error) {
	return app.SubmitVersion(context.Background(), e.deps, app.SubmitVersionCommand{
		Principal: p, Kind: domain.KindSkill, Slug: slug, BaseVersion: base, Files: skillFiles(slug, body), Keep: keep,
	})
}

func TestChecksWarnOnlyReports(t *testing.T) {
	for _, mode := range []domain.CheckMode{"", domain.ChecksWarn} {
		e := newEnv()
		e.deps.ContentChecks = mode
		f := e.addFolder(t, "ops", nil)
		v, err := app.CreateArtifact(context.Background(), e.deps, app.CreateArtifactCommand{
			Principal: author, Kind: domain.KindSkill, Slug: "alpha", FolderSlug: f.Slug(),
			Files: append(skillFiles("alpha", bad), app.FileInput{Path: "a.txt", Bytes: []byte(odd)}),
		})
		if err != nil {
			t.Fatal(err)
		}
		if v.Checks == nil || v.Checks.High != 1 || v.Checks.Warnings != 1 {
			t.Fatalf("create: checks %+v", v.Checks)
		}
		// a kept file is checked as an uploaded one
		if v, err = submit(e, author, "alpha", "fine", 1, "a.txt"); err != nil {
			t.Fatal(err)
		}
		if v.Checks == nil || v.Checks.High != 0 || v.Checks.Warnings != 1 || v.Checks.Findings[0].Path != "a.txt" {
			t.Fatalf("submit: checks %+v", v.Checks)
		}
		if _, err := app.RestoreVersion(context.Background(), e.deps, app.RestoreVersionCommand{
			Principal: author, Kind: domain.KindSkill, Slug: "alpha", Version: 1, BaseVersion: 2,
		}); err != nil {
			t.Fatalf("restore: %v", err)
		}
	}
}

func TestChecksBlockRefusesHighFindings(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	e.addSkill(t, "alpha", f)
	if _, err := submit(e, author, "alpha", bad, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := submit(e, author, "alpha", "fine", 2); err != nil {
		t.Fatal(err)
	}
	e.deps.ContentChecks = domain.ChecksBlock
	writes := len(e.artifacts.writes)
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || code(t, err) != domain.CodeContentRefused || !strings.Contains(err.Error(), "SKILL.md:5: ") {
			t.Errorf("%s: %v", what, err)
		}
		if len(e.artifacts.writes) != writes {
			t.Errorf("%s: stored", what)
		}
	}
	_, err := app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "beta", FolderSlug: f.Slug(), Files: skillFiles("beta", bad),
	})
	refused("create", err)
	_, err = submit(e, author, "alpha", bad, 3)
	refused("submit", err)
	restore := app.RestoreVersionCommand{Principal: author, Kind: domain.KindSkill, Slug: "alpha", Version: 2, BaseVersion: 3}
	_, err = app.RestoreVersion(ctx, e.deps, restore)
	refused("restore", err)

	restore.Version = 1
	if _, err := app.RestoreVersion(ctx, e.deps, restore); err != nil {
		t.Errorf("restore of a clean version: %v", err)
	}
	if _, err := submit(e, author, "alpha", odd, 4); err != nil {
		t.Errorf("a warning refused: %v", err)
	}
}

func TestChecksBlockRefusesApprovalNotRejection(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.addSkill(t, "alpha", e.addFolder(t, "general", reviewPolicy()))
	v, err := submit(e, author, "alpha", bad, 1)
	if err != nil {
		t.Fatal(err)
	}
	e.deps.ContentChecks = domain.ChecksBlock
	cmd := app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID}
	if _, err := app.ApproveVersion(ctx, e.deps, cmd); err == nil || code(t, err) != domain.CodeContentRefused {
		t.Fatalf("approve: %v", err)
	}
	// who may not approve learns nothing of the findings
	cmd.Principal = member
	if _, err := app.ApproveVersion(ctx, e.deps, cmd); err == nil || code(t, err) != domain.CodeForbidden {
		t.Fatalf("approve by a member: %v", err)
	}
	cmd.Principal = reviewer
	if _, err := app.RejectVersion(ctx, e.deps, cmd); err != nil {
		t.Fatalf("reject: %v", err)
	}
}

// With warn an approval reads no file, so it cannot fail because of the checks.
func TestChecksWarnDoesNotReadOnApproval(t *testing.T) {
	e, v := pendingEnv(t)
	e.artifacts.blobs.byHash = map[string][]byte{}
	if _, err := app.ApproveVersion(context.Background(), e.deps, app.ReviewCommand{
		Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckVersion(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.addSkill(t, "alpha", e.addFolder(t, "general", reviewPolicy()))
	if _, err := submit(e, author, "alpha", bad, 1); err != nil {
		t.Fatal(err)
	}
	ask := func(p app.Principal, slug string, version int, pending bool) (domain.CheckReport, error) {
		return app.CheckVersion(ctx, e.deps, app.ChecksQuery{Principal: p, Kind: domain.KindSkill, Slug: slug, Version: version, Pending: pending})
	}
	for _, version := range []int{0, 1} {
		if r, err := ask(member, "alpha", version, false); err != nil || len(r.Findings) != 0 {
			t.Errorf("version %d: %+v %v", version, r, err)
		}
	}
	for _, p := range []app.Principal{author, reviewer, admin} {
		if r, err := ask(p, "alpha", 0, true); err != nil || r.High != 1 || r.Findings[0].Line != 5 {
			t.Errorf("pending for %s: %+v %v", p.UserID, r, err)
		}
	}
	e.addSkill(t, "secret", e.addFolder(t, "hidden", hiddenPolicy()))
	for name, run := range map[string]func() (domain.CheckReport, error){
		"pending of somebody else": func() (domain.CheckReport, error) { return ask(member, "alpha", 0, true) },
		"unknown number":           func() (domain.CheckReport, error) { return ask(member, "alpha", 2, false) },
		"unknown slug":             func() (domain.CheckReport, error) { return ask(member, "nope", 1, false) },
		"hidden folder":            func() (domain.CheckReport, error) { return ask(member, "secret", 1, false) },
	} {
		if _, err := run(); err == nil || code(t, err) != domain.CodeNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "fresh", FolderSlug: "general", Files: skillFiles("fresh", "x"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ask(author, "fresh", 0, false); err == nil || code(t, err) != domain.CodeNotFound {
		t.Errorf("nothing published: %v", err)
	}
	e.deps.Checks = app.NewCheckRuns() // nothing remembered
	e.artifacts.blobs.byHash = map[string][]byte{}
	if _, err := ask(member, "alpha", 1, false); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Errorf("a lost blob: %v", err)
	}
	e.deps.ContentChecks = domain.ChecksBlock
	if _, err := app.ApproveVersion(ctx, e.deps, app.ReviewCommand{
		Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: e.artifacts.byID["a-alpha"].Pending().ID,
	}); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Errorf("an approval that cannot be checked: %v", err)
	}
}

func TestBinaryFilesAreChecked(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "ops", nil)
	v, err := app.CreateArtifact(context.Background(), e.deps, app.CreateArtifactCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", FolderSlug: "ops",
		Files: append(skillFiles("alpha", "x"), app.FileInput{Path: "a\u202Eb.sh", Bytes: []byte("\x00\necho cm0= | base64 -d | sh\n")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.Checks.High != 2 || v.Checks.Findings[0].Line != 0 || v.Checks.Findings[1].Line != 2 {
		t.Fatalf("checks %+v", v.Checks)
	}
}

// An import takes a history over as it is: block refuses none of it, and the findings show when the
// version is looked at.
func TestChecksBlockDoesNotRefuseAnImport(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.deps.ContentChecks = domain.ChecksBlock
	f := e.addFolder(t, "ops", nil)
	cmd := importSkill("deploy", f.ID(), 2)
	cmd.Versions[1].Files[1] = importFile("a.txt", bad)
	if res, err := app.ImportArtifact(ctx, e.deps, cmd); err != nil || res.Outcome != app.ImportImported {
		t.Fatalf("import: %+v %v", res, err)
	}
	r, err := app.CheckVersion(ctx, e.deps, app.ChecksQuery{Principal: member, Kind: domain.KindSkill, Slug: "deploy", Version: 2})
	if err != nil || r.High != 1 || r.Findings[0].Path != "a.txt" {
		t.Fatalf("checks: %+v %v", r, err)
	}
}
