package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

var (
	author   = app.Principal{UserID: "author", Role: identity.RoleMember}
	reviewer = app.Principal{UserID: "rev", Role: identity.RoleMember, Groups: []string{"rev"}, Via: identity.ViaSession}
)

func str(s string) *string { return &s }

func create(t *testing.T, e *env, p app.Principal, folder, slug string) app.VersionView {
	t.Helper()
	v, err := app.CreateArtifact(context.Background(), e.deps, app.CreateArtifactCommand{
		Principal: p, Kind: domain.KindSkill, Slug: slug, FolderSlug: folder, Files: skillFiles(slug, "v1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func lastAudit(t *testing.T, e *env) kernel.AuditEntry {
	t.Helper()
	w := e.artifacts.writes[len(e.artifacts.writes)-1]
	if len(w.eff.Audit) != 1 {
		t.Fatalf("audit = %+v", w.eff.Audit)
	}
	return w.eff.Audit[0]
}

func TestCreateArtifactOpenFolderPublishes(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	v := create(t, e, author, "", "alpha")
	if v.State != domain.StatePublished || v.Number != 1 || v.Name != "alpha" || v.AuthorID != "author" || len(v.Files) != 1 {
		t.Fatalf("view = %+v", v)
	}
	w := e.artifacts.writes[0]
	a := w.eff.Audit[0]
	if a.Action != "artifact.create" || *a.Target != "skill/alpha" || *a.ActorID != "author" || a.Meta["version"] != 1 {
		t.Fatalf("audit = %+v", a)
	}
	if len(w.eff.Events) != 1 || w.eff.Events[0].Type != domain.EventVersionPublished {
		t.Fatalf("events = %+v", w.eff.Events)
	}
	if len(e.blobs().byHash) != 1 {
		t.Fatalf("blobs not stored")
	}
}

func (e *env) blobs() *memBlobs { return e.artifacts.blobs }

func TestCreateArtifactReviewFolderIsPending(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", reviewPolicy())
	v := create(t, e, author, "general", "alpha")
	if v.State != domain.StatePending || v.Number != 0 {
		t.Fatalf("view = %+v", v)
	}
	a := lastAudit(t, e)
	if a.Action != "artifact.create" || a.Meta["versionId"] != v.ID {
		t.Fatalf("audit = %+v", a)
	}
	if ev := e.artifacts.writes[0].eff.Events; len(ev) != 1 || ev[0].Type != domain.EventVersionSubmitted {
		t.Fatalf("events = %+v", ev)
	}
}

func TestCreateArtifactFolderRules(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	e.addFolder(t, "general", nil)
	e.addFolder(t, "secret", hiddenPolicy())
	pub := domain.DefaultPolicy()
	pub.Publishers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"pubs"}}
	e.addFolder(t, "readonly", &pub)
	arch := e.addFolder(t, "old", nil)
	arch.Archive(t0)
	try := func(p app.Principal, folder, slug string) error {
		_, err := app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{
			Principal: p, Kind: domain.KindSkill, Slug: slug, FolderSlug: folder, Files: skillFiles(slug, "x"),
		})
		return err
	}
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"missing folder":  {try(member, "nope", "a1"), domain.CodeNotFound},
		"hidden folder":   {try(member, "secret", "a2"), domain.CodeNotFound},
		"not a publisher": {try(member, "readonly", "a3"), domain.CodeForbidden},
		"archived folder": {try(member, "old", "a4"), domain.CodeArchived},
		"reserved slug":   {try(member, "", "new"), domain.CodeInvalidSlug},
		"bad slug":        {try(member, "", "Bad Slug"), domain.CodeInvalidSlug},
	} {
		if got := code(t, tc.err); got != tc.want {
			t.Errorf("%s: code = %s, want %s", name, got, tc.want)
		}
	}
	if err := try(admin, "secret", "a5"); err != nil {
		t.Fatalf("admin: %v", err)
	}
	if len(e.artifacts.writes) != 1 {
		t.Fatalf("refused calls wrote: %+v", e.artifacts.writes)
	}
}

func TestCreateArtifactUnknownKindAndBadContent(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	ctx := context.Background()
	_, err := app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{Principal: member, Kind: "widget", Slug: "x", Files: skillFiles("x", "")})
	if got := code(t, err); got != domain.CodeUnknownKind {
		t.Fatalf("unknown kind: %s", got)
	}
	_, err = app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "x", Files: skillFiles("y", "")})
	if got := code(t, err); got != domain.CodeNameMismatch {
		t.Fatalf("name mismatch: %s", got)
	}
	_, err = app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "x"})
	if got := code(t, err); got != domain.CodeMissingEntryFile {
		t.Fatalf("no files: %s", got)
	}
}

func TestCreateArtifactSource(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	ctx := context.Background()
	commit := strings.Repeat("a", 40)
	cmd := func(slug string, src *domain.SourceRef, c *string) app.CreateArtifactCommand {
		return app.CreateArtifactCommand{
			Principal: member, Kind: domain.KindSkill, Slug: slug, Files: skillFiles(slug, ""), Source: src, SourceCommit: c,
		}
	}
	good := &domain.SourceRef{Host: "github.com", Repo: "o/r", Path: "skills/x"}
	if _, err := app.CreateArtifact(ctx, e.deps, cmd("bad-host", &domain.SourceRef{Host: "gitlab.com", Repo: "o/r"}, &commit)); code(t, err) != domain.CodeInvalidSource {
		t.Fatal("host not checked")
	}
	if _, err := app.CreateArtifact(ctx, e.deps, cmd("bad-commit", good, str("xyz"))); code(t, err) != domain.CodeInvalidSource {
		t.Fatal("commit not checked")
	}
	if _, err := app.CreateArtifact(ctx, e.deps, cmd("lonely", good, nil)); code(t, err) != domain.CodeInvalidSource {
		t.Fatal("source without commit accepted")
	}
	if _, err := app.CreateArtifact(ctx, e.deps, cmd("lonely-commit", nil, &commit)); code(t, err) != domain.CodeInvalidSource {
		t.Fatal("commit without source accepted")
	}
	if v, err := app.CreateArtifact(ctx, e.deps, cmd("imported", good, &commit)); err != nil || v.SourceCommit == nil || *v.SourceCommit != commit {
		t.Fatalf("imported: %+v, %v", v, err)
	}
	imported, _ := e.artifacts.FindBySlug(ctx, domain.KindSkill, "imported")
	if s := imported.Source(); s == nil || s.Repo != "o/r" || s.SyncedVersion != 1 {
		t.Fatalf("source = %+v", s)
	}
}

func TestSlugTakenInHiddenFolder(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	secret := e.addFolder(t, "classified", hiddenPolicy())
	e.addSkill(t, "taken", secret)
	_, err := app.CreateArtifact(context.Background(), e.deps, app.CreateArtifactCommand{
		Principal: member, Kind: domain.KindSkill, Slug: "taken", Files: skillFiles("taken", ""),
	})
	if got := code(t, err); got != domain.CodeExists {
		t.Fatalf("code = %s", got)
	}
	if msg := err.Error(); strings.Contains(msg, "classified") || !strings.Contains(msg, `skill "taken" already exists`) {
		t.Fatalf("message = %q", msg)
	}
}

type racingArtifacts struct {
	*memArtifacts
}

func (r racingArtifacts) FindBySlug(context.Context, domain.Kind, string) (*domain.Artifact, error) {
	return nil, nil
}

func (r racingArtifacts) Create(context.Context, *domain.Artifact, map[string][]byte, kernel.Effects) error {
	return kernel.NewDomainError(domain.CodeExists, "duplicate key in folder classified")
}

func TestCreateRaceKeepsFolderOutOfMessage(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	e.deps.Artifacts = racingArtifacts{e.artifacts}
	_, err := app.CreateArtifact(context.Background(), e.deps, app.CreateArtifactCommand{
		Principal: member, Kind: domain.KindSkill, Slug: "x", Files: skillFiles("x", ""),
	})
	if code(t, err) != domain.CodeExists || strings.Contains(err.Error(), "classified") {
		t.Fatalf("err = %v", err)
	}
}

func TestSubmitVersion(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	create(t, e, author, "", "alpha")
	ctx := context.Background()
	submit := func(base int) (app.VersionView, error) {
		return app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
			Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: base,
			Files: skillFiles("alpha", "v2"), Message: str("more"),
		})
	}
	v, err := submit(1)
	if err != nil {
		t.Fatal(err)
	}
	if v.Number != 2 || v.State != domain.StatePublished || *v.Message != "more" {
		t.Fatalf("view = %+v", v)
	}
	if a := lastAudit(t, e); a.Action != "artifact.publish" || a.Meta["version"] != 2 || *a.Target != "skill/alpha" {
		t.Fatalf("audit = %+v", a)
	}
	if _, err := submit(1); code(t, err) != domain.CodeVersionConflict {
		t.Fatal("stale base accepted")
	}
	// A source-driven submit needs an imported artifact and a valid commit.
	_, err = app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 2,
		Files: skillFiles("alpha", "v3"), SourceCommit: str("nope"),
	})
	if code(t, err) != domain.CodeInvalidSource {
		t.Fatalf("commit: %v", err)
	}
	_, err = app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 2,
		Files: skillFiles("alpha", "v3"), SourceCommit: str(strings.Repeat("b", 40)),
	})
	if code(t, err) != domain.CodeNotImported {
		t.Fatalf("not imported: %v", err)
	}
	if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 2, Files: nil,
	}); code(t, err) != domain.CodeMissingEntryFile {
		t.Fatal("bad files accepted")
	}
}

func TestSubmitVersionKeepsFiles(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	ctx := context.Background()
	v1, err := app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha",
		Files: append(skillFiles("alpha", "v1"), app.FileInput{Path: "a.txt", Bytes: []byte("kept bytes")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	submit := func(base int, files []app.FileInput, keep []string) (app.VersionView, error) {
		return app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
			Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: base, Files: files, Keep: keep,
		})
	}
	hashOf := func(v app.VersionView, path string) string {
		for _, f := range v.Files {
			if f.Path == path {
				return f.SHA256
			}
		}
		return ""
	}

	v2, err := submit(1, skillFiles("alpha", "v2"), []string{"./a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(v2.Files) != 2 || hashOf(v2, "a.txt") == "" || hashOf(v2, "a.txt") != hashOf(v1, "a.txt") || hashOf(v2, "SKILL.md") == hashOf(v1, "SKILL.md") {
		t.Fatalf("v2 files = %+v (v1 %+v)", v2.Files, v1.Files)
	}
	b, _, err := app.GetFile(ctx, e.deps, author, domain.KindSkill, "alpha", 2, "a.txt")
	if err != nil || string(b) != "kept bytes" {
		t.Fatalf("kept file = %q, %v", b, err)
	}

	_, err = submit(2, skillFiles("alpha", "v3"), []string{"nope"})
	if de, _ := kernel.AsDomainError(err); de == nil || de.Code != domain.CodeNotFound || de.Message != `file "nope" not found in version 2` {
		t.Fatalf("missing kept path: %v", err)
	}
	if _, err := submit(2, skillFiles("alpha", "v3"), []string{"SKILL.md"}); code(t, err) != domain.CodeDuplicatePath {
		t.Fatalf("kept and uploaded: %v", err)
	}
	if _, err := submit(2, skillFiles("alpha", "v3"), []string{"../x"}); code(t, err) != domain.CodeInvalidPath {
		t.Fatalf("bad kept path: %v", err)
	}
	if _, err := submit(2, skillFiles("alpha", "v3"), make([]string, 501)); code(t, err) != domain.CodeLimitExceeded {
		t.Fatalf("501 kept paths: %v", err)
	}
	// a kept entry file supplies the frontmatter
	v3, err := submit(2, nil, []string{"SKILL.md", "a.txt"})
	if err != nil || v3.Number != 3 || hashOf(v3, "SKILL.md") != hashOf(v2, "SKILL.md") {
		t.Fatalf("v3 = %+v, %v", v3, err)
	}
	// a stale base resolves against that version, then the write is refused as stale
	if _, err := submit(1, skillFiles("alpha", "v4"), []string{"a.txt"}); code(t, err) != domain.CodeVersionConflict {
		t.Fatalf("stale base: %v", err)
	}
	// a base that was never published has no files to keep
	if _, err := submit(7, skillFiles("alpha", "v4"), []string{"a.txt"}); code(t, err) != domain.CodeNotFound {
		t.Fatalf("unknown base: %v", err)
	}
	// a blob the store lost is an unexpected failure, not an empty file
	e.blobs().byHash = map[string][]byte{}
	if _, err := submit(3, skillFiles("alpha", "v4"), []string{"a.txt"}); err == nil {
		t.Fatal("missing blob accepted")
	} else if _, ok := kernel.AsDomainError(err); ok {
		t.Fatalf("missing blob is a domain error: %v", err)
	}
}

func TestSubmitInReviewFolderIsPending(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", nil)
	e.addSkill(t, "alpha", f)
	if _, err := app.SetFolderPolicy(context.Background(), e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "general", Policy: reviewPolicy()}); err != nil {
		t.Fatal(err)
	}
	v, err := app.SubmitVersion(context.Background(), e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "v2"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.State != domain.StatePending || v.BaseVersion != 1 {
		t.Fatalf("view = %+v", v)
	}
	if a := lastAudit(t, e); a.Action != "artifact.submit" || a.Meta["versionId"] != v.ID {
		t.Fatalf("audit = %+v", a)
	}
}

func TestRestoreVersion(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	create(t, e, author, "", "alpha")
	ctx := context.Background()
	if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "v2"),
	}); err != nil {
		t.Fatal(err)
	}
	restore := func(from, base int) (app.VersionView, error) {
		return app.RestoreVersion(ctx, e.deps, app.RestoreVersionCommand{
			Principal: author, Kind: domain.KindSkill, Slug: "alpha", Version: from, BaseVersion: base,
		})
	}
	v, err := restore(1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if v.Number != 3 || v.RestoredFrom == nil || *v.RestoredFrom != 1 {
		t.Fatalf("view = %+v", v)
	}
	if a := lastAudit(t, e); a.Action != "artifact.restore" || a.Meta["version"] != 3 {
		t.Fatalf("audit = %+v", a)
	}
	if _, err := restore(9, 3); code(t, err) != domain.CodeNotFound {
		t.Fatal("missing number")
	}
	if _, err := restore(1, 1); code(t, err) != domain.CodeVersionConflict {
		t.Fatal("stale base")
	}
}

type pendingFinder struct{ *memArtifacts }

// FindVersion hands out a pending version, as a repository bug would.
func (p pendingFinder) FindVersion(context.Context, string, int) (*domain.Version, error) {
	return &domain.Version{ID: "v", State: domain.StatePending}, nil
}

func TestRestoreOnlyPublishedVersions(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", nil)
	e.addSkill(t, "alpha", f)
	e.deps.Artifacts = pendingFinder{e.artifacts}
	_, err := app.RestoreVersion(context.Background(), e.deps, app.RestoreVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", Version: 1, BaseVersion: 1,
	})
	if code(t, err) != domain.CodeNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestRestoreInReviewFolderIsPending(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", nil)
	e.addSkill(t, "alpha", f)
	if _, err := app.SetFolderPolicy(context.Background(), e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "general", Policy: reviewPolicy()}); err != nil {
		t.Fatal(err)
	}
	v, err := app.RestoreVersion(context.Background(), e.deps, app.RestoreVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", Version: 1, BaseVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.State != domain.StatePending || v.RestoredFrom == nil || *v.RestoredFrom != 1 {
		t.Fatalf("view = %+v", v)
	}
	if a := lastAudit(t, e); a.Action != "artifact.restore" || a.Meta["versionId"] != v.ID {
		t.Fatalf("audit = %+v", a)
	}
}

func TestHiddenFolderLooksMissing(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "classified", hiddenPolicy())
	e.addSkill(t, "alpha", f)
	ctx := context.Background()
	calls := map[string]func() error{
		"get": func() error { _, err := app.GetArtifact(ctx, e.deps, member, domain.KindSkill, "alpha"); return err },
		"submit": func() error {
			_, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "")})
			return err
		},
		"restore": func() error {
			_, err := app.RestoreVersion(ctx, e.deps, app.RestoreVersionCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", Version: 1, BaseVersion: 1})
			return err
		},
		"history": func() error { _, err := app.History(ctx, e.deps, member, domain.KindSkill, "alpha"); return err },
		"file": func() error {
			_, _, err := app.GetFile(ctx, e.deps, member, domain.KindSkill, "alpha", 0, "SKILL.md")
			return err
		},
		"archive": func() error {
			return app.ArchiveArtifact(ctx, e.deps, app.ArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha"})
		},
		"unarchive": func() error {
			return app.UnarchiveArtifact(ctx, e.deps, app.ArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha"})
		},
		"move": func() error {
			return app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", ToFolder: "classified"})
		},
		"approve": func() error {
			_, err := app.ApproveVersion(ctx, e.deps, app.ReviewCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", VersionID: "x"})
			return err
		},
		"reject": func() error {
			_, err := app.RejectVersion(ctx, e.deps, app.ReviewCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", VersionID: "x"})
			return err
		},
		"missing": func() error { _, err := app.GetArtifact(ctx, e.deps, member, domain.KindSkill, "ghost"); return err },
	}
	for name, call := range calls {
		if got := code(t, call()); got != domain.CodeNotFound {
			t.Errorf("%s: code = %s, want not_found", name, got)
		}
	}
	if _, err := app.GetArtifact(ctx, e.deps, admin, domain.KindSkill, "alpha"); err != nil {
		t.Fatalf("admin: %v", err)
	}
	// the same slug as another kind is a different artifact
	if _, err := app.GetArtifact(ctx, e.deps, admin, domain.KindSubagent, "alpha"); code(t, err) != domain.CodeNotFound {
		t.Fatal("kind ignored")
	}
}

func TestPublisherWithoutRightGetsForbidden(t *testing.T) {
	e := newEnv()
	p := domain.DefaultPolicy()
	p.Publishers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"pubs"}}
	f := e.addFolder(t, "general", &p)
	e.addSkill(t, "alpha", f)
	e.addFolder(t, "open", nil)
	ctx := context.Background()
	calls := map[string]func() error{
		"submit": func() error {
			_, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "")})
			return err
		},
		"restore": func() error {
			_, err := app.RestoreVersion(ctx, e.deps, app.RestoreVersionCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", Version: 1, BaseVersion: 1})
			return err
		},
		"archive": func() error {
			return app.ArchiveArtifact(ctx, e.deps, app.ArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha"})
		},
		"unarchive": func() error {
			return app.UnarchiveArtifact(ctx, e.deps, app.ArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha"})
		},
		"move": func() error {
			return app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", ToFolder: "open"})
		},
	}
	for name, call := range calls {
		if got := code(t, call()); got != domain.CodeForbidden {
			t.Errorf("%s: code = %s, want forbidden", name, got)
		}
	}
	if len(e.artifacts.writes) != 0 {
		t.Fatalf("refused calls wrote")
	}
}

func TestArchiveDoesNotNeedReview(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", reviewPolicy())
	e.addSkill(t, "alpha", f)
	ctx := context.Background()
	cmd := app.ArtifactCommand{Principal: author, Kind: domain.KindSkill, Slug: "alpha"}
	if err := app.ArchiveArtifact(ctx, e.deps, cmd); err != nil {
		t.Fatal(err)
	}
	if a := lastAudit(t, e); a.Action != "artifact.archive" || *a.Target != "skill/alpha" {
		t.Fatalf("audit = %+v", a)
	}
	if ev := e.artifacts.writes[0].eff.Events; len(ev) != 1 || ev[0].Type != domain.EventArchived {
		t.Fatalf("events = %+v", ev)
	}
	if err := app.ArchiveArtifact(ctx, e.deps, cmd); err != nil || len(e.artifacts.writes) != 1 {
		t.Fatalf("second archive wrote or failed: %v", err)
	}
	if err := app.UnarchiveArtifact(ctx, e.deps, cmd); err != nil {
		t.Fatal(err)
	}
	if a := lastAudit(t, e); a.Action != "artifact.unarchive" {
		t.Fatalf("audit = %+v", a)
	}
	if err := app.UnarchiveArtifact(ctx, e.deps, cmd); err != nil || len(e.artifacts.writes) != 2 {
		t.Fatalf("second unarchive wrote or failed: %v", err)
	}
	if e.artifacts.byID["a-alpha"].Pending() != nil {
		t.Fatal("archive made a pending version")
	}
}

func TestUnarchiveInArchivedFolder(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", nil)
	e.addSkill(t, "alpha", f)
	ctx := context.Background()
	cmd := app.ArtifactCommand{Principal: author, Kind: domain.KindSkill, Slug: "alpha"}
	if err := app.ArchiveArtifact(ctx, e.deps, cmd); err != nil {
		t.Fatal(err)
	}
	f.Archive(t0)
	if code(t, app.UnarchiveArtifact(ctx, e.deps, cmd)) != domain.CodeArchived {
		t.Fatal("unarchived into an archived folder")
	}
}

func TestMoveRequiresBothFolders(t *testing.T) {
	e := newEnv()
	src := e.addFolder(t, "src", nil)
	e.addFolder(t, "dst", nil)
	ro := domain.DefaultPolicy()
	ro.Publishers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"pubs"}}
	e.addFolder(t, "readonly", &ro)
	e.addFolder(t, "secret", hiddenPolicy())
	arch := e.addFolder(t, "old", nil)
	arch.Archive(t0)
	e.addSkill(t, "alpha", src)
	ctx := context.Background()
	move := func(to string) error {
		return app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", ToFolder: to})
	}
	for to, want := range map[string]string{
		"readonly": domain.CodeForbidden, "secret": domain.CodeNotFound, "ghost": domain.CodeNotFound, "old": domain.CodeArchived,
	} {
		if got := code(t, move(to)); got != want {
			t.Errorf("move to %s: %s, want %s", to, got, want)
		}
	}
	if err := move("src"); err != nil || len(e.artifacts.writes) != 0 {
		t.Fatalf("move to the same folder: %v", err)
	}
	if err := move("dst"); err != nil {
		t.Fatal(err)
	}
	if a := lastAudit(t, e); a.Action != "artifact.move" || *a.Target != "skill/alpha" || a.Meta["folder"] != "dst" {
		t.Fatalf("audit = %+v", a)
	}
	if e.artifacts.byID["a-alpha"].FolderID() != "f-dst" {
		t.Fatal("not moved")
	}
	// out of a folder the member cannot publish into
	f2 := e.addFolder(t, "locked", &ro)
	e.addSkill(t, "beta", f2)
	err := app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "beta", ToFolder: "dst"})
	if code(t, err) != domain.CodeForbidden {
		t.Fatalf("move out of locked: %v", err)
	}
}

func TestMoveIntoReviewFolder(t *testing.T) {
	e := newEnv()
	src := e.addFolder(t, "src", nil)
	e.addFolder(t, "reviewed", reviewPolicy())
	e.addSkill(t, "alpha", src)
	ctx := context.Background()
	move := func(p app.Principal) error {
		return app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: p, Kind: domain.KindSkill, Slug: "alpha", ToFolder: "reviewed"})
	}
	if code(t, move(member)) != domain.CodeForbidden || len(e.artifacts.writes) != 0 {
		t.Fatal("member moved into a review folder")
	}
	if err := move(reviewer); err != nil {
		t.Fatalf("reviewer: %v", err)
	}
	e2 := newEnv()
	e2.addFolder(t, "src", nil)
	e2.addFolder(t, "reviewed", reviewPolicy())
	e2.addSkill(t, "alpha", e2.folders.byID["f-src"])
	if err := app.MoveArtifact(ctx, e2.deps, app.MoveArtifactCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha", ToFolder: "reviewed"}); err != nil {
		t.Fatalf("admin: %v", err)
	}
}

// A move into a folder that requires review is a reviewer's act: it needs a signed-in session, so
// an `sk_` token (or an OAuth one), even an admin's or a reviewer's, is refused with forbidden.
func TestMoveIntoReviewFolderNeedsSession(t *testing.T) {
	ctx := context.Background()
	for name, p := range map[string]app.Principal{
		"admin token":    {UserID: "admin", Role: identity.RoleAdmin, Via: identity.ViaToken},
		"reviewer token": {UserID: "rev", Role: identity.RoleMember, Groups: []string{"rev"}, Via: identity.ViaToken},
		"admin oauth":    {UserID: "admin", Role: identity.RoleAdmin, Via: identity.ViaOAuth},
	} {
		e := newEnv()
		src := e.addFolder(t, "src", nil)
		e.addFolder(t, "reviewed", reviewPolicy())
		e.addSkill(t, "alpha", src)
		err := app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: p, Kind: domain.KindSkill, Slug: "alpha", ToFolder: "reviewed"})
		if code(t, err) != domain.CodeForbidden || err.Error() != "this action needs a signed-in session" || len(e.artifacts.writes) != 0 {
			t.Errorf("%s: %v", name, err)
		}
		// a token still moves into a folder without review
		e.addFolder(t, "open", nil)
		if err := app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: p, Kind: domain.KindSkill, Slug: "alpha", ToFolder: "open"}); err != nil {
			t.Errorf("%s into an open folder: %v", name, err)
		}
	}
	e := newEnv()
	src := e.addFolder(t, "src", nil)
	e.addFolder(t, "reviewed", reviewPolicy())
	e.addSkill(t, "alpha", src)
	session := app.Principal{UserID: "admin", Role: identity.RoleAdmin, Via: identity.ViaSession}
	if err := app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: session, Kind: domain.KindSkill, Slug: "alpha", ToFolder: "reviewed"}); err != nil {
		t.Fatalf("session admin: %v", err)
	}
}

func TestMoveOwnVersionIntoReviewFolder(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	e.addFolder(t, "a", reviewPolicy())
	ctx := context.Background()
	move := func(p app.Principal, slug string) error {
		return app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: p, Kind: domain.KindSkill, Slug: slug, ToFolder: "a"})
	}
	// a reviewer publishes in the open folder, then tries to move the unreviewed version under review
	create(t, e, reviewer, "general", "mine")
	err := move(reviewer, "mine")
	if code(t, err) != domain.CodeForbidden || err.Error() != "you cannot move your own version into a folder that requires review" {
		t.Fatalf("self move: %v", err)
	}
	if e.artifacts.byID["id-1"].FolderID() != "f-general" {
		t.Fatal("moved")
	}
	// an admin may move it, and may move their own
	if err := move(admin, "mine"); err != nil {
		t.Fatalf("admin moves the reviewer's skill: %v", err)
	}
	create(t, e, admin, "general", "admins")
	if err := move(admin, "admins"); err != nil {
		t.Fatalf("admin moves their own skill: %v", err)
	}
	// a reviewer may move somebody else's skill
	create(t, e, author, "general", "theirs")
	if err := move(reviewer, "theirs"); err != nil {
		t.Fatalf("reviewer moves another author's skill: %v", err)
	}
}

func TestWritesInArchivedFolderRefused(t *testing.T) {
	e, v := pendingEnv(t)
	e.addFolder(t, "dst", nil)
	e.folders.byID["f-general"].Archive(t0)
	ctx := context.Background()
	writes := len(e.artifacts.writes)
	ref := app.ArtifactCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha"}
	review := app.ReviewCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID}
	for name, run := range map[string]func() error{
		"submit": func() error {
			_, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "x")})
			return err
		},
		"restore": func() error {
			_, err := app.RestoreVersion(ctx, e.deps, app.RestoreVersionCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha", Version: 1, BaseVersion: 1})
			return err
		},
		"approve": func() error { _, err := app.ApproveVersion(ctx, e.deps, review); return err },
		"reject":  func() error { _, err := app.RejectVersion(ctx, e.deps, review); return err },
		"archive": func() error { return app.ArchiveArtifact(ctx, e.deps, ref) },
		"move": func() error {
			return app.MoveArtifact(ctx, e.deps, app.MoveArtifactCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha", ToFolder: "dst"})
		},
	} {
		err := run()
		if code(t, err) != domain.CodeArchived || err.Error() != `folder "general" is archived` {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(e.artifacts.writes) != writes {
		t.Fatal("a refused write changed the artifact")
	}
	// queries still read it
	if _, err := app.GetArtifact(ctx, e.deps, admin, domain.KindSkill, "alpha"); err != nil {
		t.Fatalf("get: %v", err)
	}
}
