package app_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

func strPtr(s string) *string { return &s }

// importFile is a file as the source recorded it: its bytes and their digest.
func importFile(path, content string) app.ImportFile {
	return app.ImportFile{Path: path, Bytes: []byte(content), SHA256: sha{}.SHA256([]byte(content))}
}

// importSkill is the import of skill slug (id "src-<slug>", in the folder) with n versions, each a
// SKILL.md and an a.txt, written by user u1 an hour apart.
func importSkill(slug, folderID string, n int) app.ImportArtifactCommand {
	cmd := app.ImportArtifactCommand{
		ID: "src-" + slug, Kind: domain.KindSkill, Slug: slug, FolderID: folderID, Status: domain.StatusActive,
		CreatedAt: t0, UpdatedAt: t0.Add(time.Duration(n) * time.Hour),
	}
	for i := 1; i <= n; i++ {
		cmd.Versions = append(cmd.Versions, app.ImportVersion{
			Number: i, AuthorID: "u1", Message: strPtr("v" + string(rune('0'+i))),
			Files: []app.ImportFile{
				importFile("SKILL.md", "---\nname: "+slug+"\ndescription: d\n---\nbody "+string(rune('0'+i))),
				importFile("a.txt", "a"),
			},
			CreatedAt: t0.Add(time.Duration(i-1) * time.Hour),
		})
	}
	return cmd
}

func TestImportArtifactStoresTheHistory(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	res, err := app.ImportArtifact(context.Background(), e.deps, importSkill("deploy", f.ID(), 2))
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != app.ImportImported || res.Versions != 2 || len(res.Differences) != 0 {
		t.Fatalf("result: %+v", res)
	}
	a := e.artifacts.byID["src-deploy"]
	if a == nil || a.Current().Number != 2 || a.FolderID() != f.ID() || a.Slug() != "deploy" {
		t.Fatalf("stored: %+v", a)
	}
	if len(e.artifacts.imports) != 1 {
		t.Fatalf("imports: %d", len(e.artifacts.imports))
	}
	call := e.artifacts.imports[0]
	if len(call.history) != 2 || call.history[0].State != domain.StatePublished || call.history[1].State != domain.StatePublished ||
		call.history[0].ID == call.history[1].ID || !call.createdAt.Equal(t0) {
		t.Fatalf("history: %+v", call)
	}
	if len(call.eff.Audit) != 1 {
		t.Fatalf("audit: %+v", call.eff.Audit)
	}
	au := call.eff.Audit[0]
	if au.ActorID != nil || au.Action != "artifact.import" || au.Target == nil || *au.Target != "skill/deploy" ||
		au.Meta["versions"] != 2 || au.Meta["from"] != "skills-registry" {
		t.Fatalf("audit: %+v", au)
	}
	if len(call.eff.Events) != 1 || call.eff.Events[0].Type != domain.EventVersionPublished {
		t.Fatalf("events: %+v", call.eff.Events)
	}
	if string(e.artifacts.blobs.byHash[sha{}.SHA256([]byte("a"))]) != "a" {
		t.Fatal("blob of a.txt not stored")
	}
}

func TestImportArtifactRefusesAHashMismatch(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	cmd := importSkill("deploy", f.ID(), 2)
	cmd.Versions[1].Files[1].SHA256 = "0000"
	_, err := app.ImportArtifact(context.Background(), e.deps, cmd)
	if err == nil || code(t, err) != domain.CodeInvalidImport ||
		err.Error() != `version 2 file "a.txt": content does not match its sha256` {
		t.Fatalf("err %v", err)
	}
	if len(e.artifacts.imports) != 0 || len(e.artifacts.byID) != 0 {
		t.Fatal("stored")
	}
}

func TestImportArtifactRunsTheKindRules(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	cmd := app.ImportArtifactCommand{
		ID: "src-rev", Kind: domain.KindSubagent, Slug: "reviewer", FolderID: f.ID(), Status: domain.StatusActive,
		CreatedAt: t0, UpdatedAt: t0,
		Versions: []app.ImportVersion{{
			Number: 1, AuthorID: "u1", CreatedAt: t0,
			Files: []app.ImportFile{importFile("SUBAGENT.md", "---\nname: reviewer\ndescription: d\ncolor: red\n---\nbody")},
		}},
	}
	if _, err := app.ImportArtifact(context.Background(), e.deps, cmd); err == nil || code(t, err) != domain.CodeInvalidFrontmatter {
		t.Fatalf("err %v", err)
	}
	cmd.Kind = "tool"
	if _, err := app.ImportArtifact(context.Background(), e.deps, cmd); err == nil || code(t, err) != domain.CodeUnknownKind {
		t.Fatalf("err %v", err)
	}
	if len(e.artifacts.imports) != 0 || len(e.artifacts.byID) != 0 {
		t.Fatal("stored")
	}
}

func TestImportArtifactRefusesAnInvalidHistory(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	cmd := importSkill("deploy", f.ID(), 2)
	cmd.Versions[1].Number = 3
	if _, err := app.ImportArtifact(context.Background(), e.deps, cmd); err == nil || code(t, err) != domain.CodeInvalidImport {
		t.Fatalf("err %v", err)
	}
	if len(e.artifacts.imports) != 0 {
		t.Fatal("stored")
	}
}

func TestImportArtifactAgainIsUnchanged(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	cmd := importSkill("deploy", f.ID(), 2)
	cmd.Versions[0].RestoredFrom = nil
	cmd.Versions[1].RestoredFrom = intPtr(1)
	ctx := context.Background()
	if _, err := app.ImportArtifact(ctx, e.deps, cmd); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{false, true} {
		cmd.DryRun = dry
		res, err := app.ImportArtifact(ctx, e.deps, cmd)
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != app.ImportUnchanged || res.Versions != 2 || len(res.Differences) != 0 {
			t.Fatalf("dry %v: %+v", dry, res)
		}
	}
	if len(e.artifacts.imports) != 1 {
		t.Fatalf("imports: %d", len(e.artifacts.imports))
	}
}

func intPtr(n int) *int { return &n }

func TestImportArtifactReportsDifferences(t *testing.T) {
	cases := []struct {
		name string
		edit func(cmd *app.ImportArtifactCommand, other *domain.Folder)
		want []string
	}{
		{"more versions", func(cmd *app.ImportArtifactCommand, _ *domain.Folder) {
			more := importSkill("deploy", "f-ops", 3)
			cmd.Versions = append(cmd.Versions, more.Versions[2])
		}, []string{"versions: registry 1-2, skills-registry 1-3"}},
		{"message", func(cmd *app.ImportArtifactCommand, _ *domain.Folder) {
			cmd.Versions[0].Message = strPtr("changed")
		}, []string{"version 1: message differs"}},
		{"files", func(cmd *app.ImportArtifactCommand, _ *domain.Folder) {
			cmd.Versions[1].Files[1] = importFile("a.txt", "b")
		}, []string{"version 2: files differ"}},
		{"restored from", func(cmd *app.ImportArtifactCommand, _ *domain.Folder) {
			cmd.Versions[1].RestoredFrom = intPtr(1)
		}, []string{"version 2: restored-from differs"}},
		{"author id", func(cmd *app.ImportArtifactCommand, _ *domain.Folder) {
			cmd.Versions[0].AuthorID = "u2"
		}, []string{"version 1: author differs"}},
		{"recorded instead of user", func(cmd *app.ImportArtifactCommand, _ *domain.Folder) {
			cmd.Versions[0].AuthorID, cmd.Versions[0].RecordedAuthor = "", strPtr("u1")
		}, []string{"version 1: author differs"}},
		{"status and folder", func(cmd *app.ImportArtifactCommand, other *domain.Folder) {
			cmd.Status = domain.StatusArchived
			cmd.FolderID = other.ID()
		}, []string{"status: registry active, skills-registry archived", "folder: registry f-ops, skills-registry f-dev"}},
		{"slug", func(cmd *app.ImportArtifactCommand, _ *domain.Folder) {
			renamed := importSkill("release", "f-ops", 2)
			renamed.ID, renamed.FolderID = cmd.ID, cmd.FolderID
			*cmd = renamed
		}, []string{"kind or slug: registry skill/deploy", "version 1: files differ", "version 2: files differ"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv()
			f := e.addFolder(t, "ops", nil)
			other := e.addFolder(t, "dev", nil)
			ctx := context.Background()
			if _, err := app.ImportArtifact(ctx, e.deps, importSkill("deploy", f.ID(), 2)); err != nil {
				t.Fatal(err)
			}
			cmd := importSkill("deploy", f.ID(), 2)
			c.edit(&cmd, other)
			res, err := app.ImportArtifact(ctx, e.deps, cmd)
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != app.ImportDiffers || !slices.Equal(res.Differences, c.want) {
				t.Fatalf("result %+v, want %q", res, c.want)
			}
			if len(e.artifacts.imports) != 1 {
				t.Fatal("written again")
			}
		})
	}
}

// C5: a version recorded by name stays the same author once that person is a user of the
// registry; only a different recorded name or a different user id differs.
func TestImportArtifactRecordedAuthorMatchesALaterUser(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	ctx := context.Background()
	cmd := importSkill("deploy", f.ID(), 1)
	cmd.Versions[0].AuthorID, cmd.Versions[0].RecordedAuthor = "", strPtr("admin")
	if _, err := app.ImportArtifact(ctx, e.deps, cmd); err != nil {
		t.Fatal(err)
	}
	stored := e.artifacts.imports[0].history[0]
	if stored.AuthorID != "" || stored.RecordedAuthor == nil || *stored.RecordedAuthor != "admin" {
		t.Fatalf("stored: %+v", stored)
	}

	cmd.Versions[0].AuthorID = "u-admin" // admin signed in since; the source login comes along
	res, err := app.ImportArtifact(ctx, e.deps, cmd)
	if err != nil || res.Outcome != app.ImportUnchanged {
		t.Fatalf("matched later: %+v %v", res, err)
	}
	cmd.Versions[0].RecordedAuthor = strPtr("root")
	res, err = app.ImportArtifact(ctx, e.deps, cmd)
	if err != nil || !slices.Equal(res.Differences, []string{"version 1: author differs"}) {
		t.Fatalf("other name: %+v %v", res, err)
	}
	cmd.Versions[0].RecordedAuthor = nil
	res, err = app.ImportArtifact(ctx, e.deps, cmd)
	if err != nil || !slices.Equal(res.Differences, []string{"version 1: author differs"}) {
		t.Fatalf("no name: %+v %v", res, err)
	}
}

func TestImportArtifactKeepsOnlyAnUnmatchedRecordedAuthor(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	cmd := importSkill("deploy", f.ID(), 1)
	cmd.Versions[0].RecordedAuthor = strPtr("alice") // the source login next to the matched user
	if _, err := app.ImportArtifact(context.Background(), e.deps, cmd); err != nil {
		t.Fatal(err)
	}
	if v := e.artifacts.imports[0].history[0]; v.AuthorID != "u1" || v.RecordedAuthor != nil {
		t.Fatalf("stored: %+v", v)
	}
}

func TestImportArtifactRefusesATakenSlug(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	e.addSkill(t, "deploy", f)
	_, err := app.ImportArtifact(context.Background(), e.deps, importSkill("deploy", f.ID(), 1))
	if err == nil || code(t, err) != domain.CodeExists ||
		err.Error() != `skill "deploy" already exists in this registry with another id` {
		t.Fatalf("err %v", err)
	}
	if len(e.artifacts.imports) != 0 {
		t.Fatal("stored")
	}
}

// racingImports is a repository whose Import finds the slug taken by a write that landed after
// the use case looked.
type racingImports struct{}

func (racingImports) Import(context.Context, *domain.Artifact, []domain.Version, time.Time, map[string][]byte, kernel.Effects) error {
	return kernel.NewDomainError(domain.CodeExists, "exists")
}

func TestImportArtifactReportsALateExists(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	e.deps.Imports = racingImports{}
	_, err := app.ImportArtifact(context.Background(), e.deps, importSkill("deploy", f.ID(), 1))
	if err == nil || code(t, err) != domain.CodeExists ||
		err.Error() != `skill "deploy" already exists in this registry with another id` {
		t.Fatalf("err %v", err)
	}
}

func TestImportArtifactComparesTimesAndSources(t *testing.T) {
	commit := strings.Repeat("a", 40)
	withSource := func(cmd *app.ImportArtifactCommand) {
		cmd.Source = &domain.Source{SourceRef: domain.SourceRef{Host: "github.com", Repo: "acme/skills", Path: "deploy"}, SyncedVersion: 2}
		cmd.Versions[1].SourceCommit = strPtr(commit)
	}
	cases := []struct {
		name string
		edit func(cmd *app.ImportArtifactCommand)
		want []string
	}{
		{"same to the microsecond", func(cmd *app.ImportArtifactCommand) {
			cmd.Versions[0].CreatedAt = cmd.Versions[0].CreatedAt.Add(999 * time.Nanosecond).In(time.FixedZone("x", 3600))
			cmd.CreatedAt = cmd.CreatedAt.Add(500 * time.Nanosecond)
		}, nil},
		{"version created at", func(cmd *app.ImportArtifactCommand) {
			cmd.Versions[1].CreatedAt = cmd.Versions[1].CreatedAt.Add(time.Microsecond)
		}, []string{"version 2: created-at differs"}},
		{"source commit", func(cmd *app.ImportArtifactCommand) {
			cmd.Versions[1].SourceCommit = strPtr(strings.Repeat("b", 40))
		}, []string{"version 2: source commit differs"}},
		{"source ref", func(cmd *app.ImportArtifactCommand) {
			cmd.Source.Ref = strPtr("main")
		}, []string{"source differs"}},
		{"synced version", func(cmd *app.ImportArtifactCommand) {
			cmd.Source.SyncedVersion = 1
		}, []string{"source differs"}},
		{"no source", func(cmd *app.ImportArtifactCommand) {
			cmd.Source, cmd.Versions[1].SourceCommit = nil, nil
		}, []string{"version 2: source commit differs", "source differs"}},
		{"created at", func(cmd *app.ImportArtifactCommand) {
			cmd.CreatedAt = cmd.CreatedAt.Add(-time.Second)
		}, []string{"times differ"}},
		{"updated at", func(cmd *app.ImportArtifactCommand) {
			cmd.UpdatedAt = cmd.UpdatedAt.Add(time.Second)
		}, []string{"times differ"}},
		{"in order", func(cmd *app.ImportArtifactCommand) {
			cmd.UpdatedAt = cmd.UpdatedAt.Add(time.Second)
			cmd.Source.Path = "other"
			cmd.Versions[0].CreatedAt = cmd.Versions[0].CreatedAt.Add(time.Second)
			cmd.Versions[1].SourceCommit = strPtr(strings.Repeat("b", 40))
			cmd.Versions[1].Message = strPtr("changed")
			cmd.Status = domain.StatusArchived
		}, []string{
			"status: registry active, skills-registry archived", "version 1: created-at differs",
			"version 2: message differs", "version 2: source commit differs", "source differs", "times differ",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv()
			f := e.addFolder(t, "ops", nil)
			ctx := context.Background()
			base := importSkill("deploy", f.ID(), 2)
			withSource(&base)
			if _, err := app.ImportArtifact(ctx, e.deps, base); err != nil {
				t.Fatal(err)
			}
			cmd := importSkill("deploy", f.ID(), 2)
			withSource(&cmd)
			c.edit(&cmd)
			res, err := app.ImportArtifact(ctx, e.deps, cmd)
			if err != nil {
				t.Fatal(err)
			}
			want := app.ImportDiffers
			if c.want == nil {
				want = app.ImportUnchanged
			}
			if res.Outcome != want || !slices.Equal(res.Differences, c.want) {
				t.Fatalf("result %+v, want %q", res, c.want)
			}
		})
	}
}

func TestImportArtifactNeedsItsFolderAndCreationTime(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	for _, dry := range []bool{true, false} {
		cmd := importSkill("deploy", "f-nope", 1)
		cmd.DryRun = dry
		_, err := app.ImportArtifact(ctx, e.deps, cmd)
		if err == nil || code(t, err) != domain.CodeInvalidImport || err.Error() != `folder "f-nope" does not exist` {
			t.Fatalf("dry %v: err %v", dry, err)
		}
	}
	f := e.addFolder(t, "ops", nil)
	cmd := importSkill("deploy", f.ID(), 1)
	cmd.CreatedAt = time.Time{}
	if _, err := app.ImportArtifact(ctx, e.deps, cmd); err == nil || code(t, err) != domain.CodeInvalidImport {
		t.Fatalf("no creation time: %v", err)
	}
	if len(e.artifacts.imports) != 0 {
		t.Fatal("stored")
	}
}

func TestImportIntoAnArchivedFolderSaysSo(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	f := e.addFolder(t, "old", nil)
	f.Archive(t0)
	f.PullEvents()
	active := e.addFolder(t, "ops", nil)

	// An active artifact is refused in an archived folder, as the store refuses it: a dry run too.
	for _, dry := range []bool{true, false} {
		cmd := importSkill("deploy", f.ID(), 1)
		cmd.DryRun = dry
		_, err := app.ImportArtifact(ctx, e.deps, cmd)
		if err == nil || code(t, err) != domain.CodeArchived || err.Error() != `folder "old" is archived` {
			t.Fatalf("active, dry %v: err %v", dry, err)
		}
	}
	if len(e.artifacts.imports) != 0 {
		t.Fatal("stored")
	}
	archived := func() app.ImportArtifactCommand {
		cmd := importSkill("deploy", f.ID(), 1)
		cmd.Status = domain.StatusArchived
		return cmd
	}
	res, err := app.ImportArtifact(ctx, e.deps, archived())
	if err != nil || res.Outcome != app.ImportImported || !res.FolderArchived {
		t.Fatalf("archived: %+v %v", res, err)
	}
	res, err = app.ImportArtifact(ctx, e.deps, archived())
	if err != nil || res.Outcome != app.ImportUnchanged || !res.FolderArchived {
		t.Fatalf("again: %+v %v", res, err)
	}
	// A pending (dry-run) archived folder refuses an active artifact too.
	fresh := importSkill("fresh", "f-pending", 1)
	fresh.DryRun, fresh.PendingFolder = true, &app.PendingFolder{Slug: "gone", Status: domain.FolderArchived}
	if _, err := app.ImportArtifact(ctx, e.deps, fresh); err == nil || code(t, err) != domain.CodeArchived ||
		err.Error() != `folder "gone" is archived` {
		t.Fatalf("pending: %v", err)
	}
	res, err = app.ImportArtifact(ctx, e.deps, importSkill("other", active.ID(), 1))
	if err != nil || res.FolderArchived {
		t.Fatalf("active: %+v %v", res, err)
	}

	merged, err := app.ImportFolder(ctx, e.deps, importFolder("src-old", "old", "Old"))
	if err != nil || merged.Outcome != app.FolderMerged || merged.Status != domain.FolderArchived {
		t.Fatalf("merged: %+v %v", merged, err)
	}
	exists, err := app.ImportFolder(ctx, e.deps, importFolder(active.ID(), "ops", "ops"))
	if err != nil || exists.Outcome != app.FolderExists || exists.Status != domain.FolderActive {
		t.Fatalf("exists: %+v %v", exists, err)
	}
	cmd := importFolder("src-gone", "gone", "Gone")
	cmd.Status = domain.FolderArchived
	imported, err := app.ImportFolder(ctx, e.deps, cmd)
	if err != nil || imported.Outcome != app.FolderImported || imported.Status != domain.FolderArchived {
		t.Fatalf("imported: %+v %v", imported, err)
	}
}

func TestImportArtifactPassesStoreFailures(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	boom := errors.New("boom")
	e.artifacts.findByIDErr = boom
	if _, err := app.ImportArtifact(context.Background(), e.deps, importSkill("deploy", f.ID(), 1)); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
}

func TestImportArtifactDryRunWritesNothing(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	cmd := importSkill("deploy", f.ID(), 3)
	cmd.DryRun = true
	res, err := app.ImportArtifact(context.Background(), e.deps, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != app.ImportImported || res.Versions != 3 {
		t.Fatalf("result: %+v", res)
	}
	if len(e.artifacts.imports) != 0 || len(e.artifacts.byID) != 0 || len(e.artifacts.blobs.byHash) != 0 {
		t.Fatal("dry run wrote")
	}
}

func importFolder(id, slug, name string) app.ImportFolderCommand {
	return app.ImportFolderCommand{
		ID: id, Slug: slug, Name: name, Description: "d " + slug, Status: domain.FolderActive,
		CreatedAt: t0, UpdatedAt: t0.Add(time.Hour),
	}
}

func TestImportFolderOutcomes(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	cmd := importFolder("src-ops", "ops", "Ops")

	dry := cmd
	dry.DryRun = true
	res, err := app.ImportFolder(ctx, e.deps, dry)
	if err != nil || res.Outcome != app.FolderImported || res.FolderID != "src-ops" || len(e.folders.byID) != 0 {
		t.Fatalf("dry run: %+v %v (%d stored)", res, err, len(e.folders.byID))
	}

	res, err = app.ImportFolder(ctx, e.deps, cmd)
	if err != nil || res.Outcome != app.FolderImported || res.FolderID != "src-ops" {
		t.Fatalf("imported: %+v %v", res, err)
	}
	stored := e.folders.byID["src-ops"]
	if stored == nil || stored.HasOwnPolicy() || stored.Name() != "Ops" || !stored.State().CreatedAt.Equal(t0) {
		t.Fatalf("stored: %+v", stored)
	}
	if len(e.folders.writes) != 1 || len(e.folders.writes[0].eff.Audit) != 1 {
		t.Fatalf("writes: %+v", e.folders.writes)
	}
	au := e.folders.writes[0].eff.Audit[0]
	if au.ActorID != nil || au.Action != "folder.import" || *au.Target != "ops" || au.Meta["from"] != "skills-registry" {
		t.Fatalf("audit: %+v", au)
	}

	same := cmd
	same.Name = "Operations"
	res, err = app.ImportFolder(ctx, e.deps, same)
	if err != nil || res.Outcome != app.FolderExists || res.FolderID != "src-ops" || !slices.Equal(res.Differences, []string{"name"}) {
		t.Fatalf("exists: %+v %v", res, err)
	}
	all := cmd
	all.Slug, all.Name, all.Description, all.Status = "ops2", " Ops ", "other", domain.FolderArchived
	res, err = app.ImportFolder(ctx, e.deps, all)
	if err != nil || !slices.Equal(res.Differences, []string{"slug", "description", "status"}) {
		t.Fatalf("exists: %+v %v", res, err)
	}

	review := e.addFolder(t, "team", reviewPolicy())
	res, err = app.ImportFolder(ctx, e.deps, importFolder("src-team", "team", "Team"))
	if err != nil || res.Outcome != app.FolderMerged || res.FolderID != review.ID() {
		t.Fatalf("merged: %+v %v", res, err)
	}
	kept := e.folders.byID[review.ID()]
	if !kept.HasOwnPolicy() || kept.Policy().Review != domain.ReviewRequired || kept.Name() != "team" {
		t.Fatalf("merged folder changed: %+v", kept.State())
	}
	if len(e.folders.writes) != 1 || e.folders.byID["src-team"] != nil {
		t.Fatalf("writes: %+v", e.folders.writes)
	}
}

// The source's default folder `general` lands in this registry's `general`: as exists when the
// source used the same fixed id, as merged otherwise; it is never created again.
func TestImportFolderGeneralIsNeverRecreated(t *testing.T) {
	const generalID = "00000000-0000-4000-8000-000000000001"
	for _, id := range []string{generalID, "src-general"} {
		e := newEnv()
		g, err := domain.NewFolder(domain.NewFolderParams{ID: generalID, Slug: "general", Name: "General", Description: "Default", Now: t0})
		if err != nil {
			t.Fatal(err)
		}
		e.folders.byID[g.ID()] = g
		res, err := app.ImportFolder(context.Background(), e.deps, importFolder(id, "general", "General"))
		if err != nil {
			t.Fatal(err)
		}
		want := app.FolderMerged
		if id == generalID {
			want = app.FolderExists
		}
		if res.Outcome != want || res.FolderID != generalID || len(e.folders.writes) != 0 || len(e.folders.byID) != 1 {
			t.Fatalf("id %s: %+v, %d writes", id, res, len(e.folders.writes))
		}
	}
}

func TestImportFolderRefusesAnInvalidFolder(t *testing.T) {
	e := newEnv()
	bad := importFolder("src-x", "new", "X")
	if _, err := app.ImportFolder(context.Background(), e.deps, bad); err == nil || code(t, err) != domain.CodeInvalidSlug {
		t.Fatalf("err %v", err)
	}
	bad = importFolder("src-x", "x", "X")
	bad.Status = "gone"
	if _, err := app.ImportFolder(context.Background(), e.deps, bad); err == nil || code(t, err) != domain.CodeInvalidImport {
		t.Fatalf("err %v", err)
	}
	if len(e.folders.byID) != 0 {
		t.Fatal("stored")
	}
}

func TestRecordedAuthorIsTheViewsAuthorName(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "ops", nil)
	e.people.names["u1"] = "Una"
	ctx := context.Background()
	cmd := importSkill("deploy", f.ID(), 2)
	cmd.Versions[0].AuthorID, cmd.Versions[0].RecordedAuthor = "", strPtr("admin")
	if _, err := app.ImportArtifact(ctx, e.deps, cmd); err != nil {
		t.Fatal(err)
	}
	h, err := app.History(ctx, e.deps, member, domain.KindSkill, "deploy")
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 2 || h[1].Number != 1 || h[1].AuthorID != "" || h[1].AuthorName == nil || *h[1].AuthorName != "admin" {
		t.Fatalf("v1: %+v", h[1])
	}
	if h[0].AuthorName == nil || *h[0].AuthorName != "Una" {
		t.Fatalf("v2: %+v", h[0])
	}
	for _, call := range e.people.namesCalls {
		if slices.Contains(call, "") {
			t.Fatalf("Names asked for an empty id: %q", call)
		}
	}
	if !slices.ContainsFunc(e.people.namesCalls, func(c []string) bool { return strings.Join(c, ",") == "u1" }) {
		t.Fatalf("names calls: %q", e.people.namesCalls)
	}
}

// A dry run of a folder import stores nothing, so the dry run of an artifact in that folder names
// the folder the folder import would create (PendingFolder). The real run ignores it: the folder
// must be stored.
func TestImportArtifactDryRunIntoAPendingFolder(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	cmd := importSkill("deploy", "f-pending", 2)
	cmd.Status = domain.StatusArchived
	cmd.DryRun, cmd.PendingFolder = true, &app.PendingFolder{Slug: "gone", Status: domain.FolderArchived}
	res, err := app.ImportArtifact(ctx, e.deps, cmd)
	if err != nil || res.Outcome != app.ImportImported || res.Versions != 2 || !res.FolderArchived {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	cmd.DryRun = false
	if _, err := app.ImportArtifact(ctx, e.deps, cmd); err == nil || code(t, err) != domain.CodeInvalidImport {
		t.Fatalf("real run: %v", err)
	}
	if len(e.artifacts.imports) != 0 {
		t.Fatal("stored")
	}
}

// The columns the source derived from a version's entry file must be what the kind's rules derive
// here: a mismatch names the version and the field.
func TestImportArtifactCrossChecksTheStoredDerivedColumns(t *testing.T) {
	ctx := context.Background()
	skill := func(d app.ImportDerived) app.ImportArtifactCommand {
		cmd := importSkill("deploy", "", 2)
		cmd.Versions[1].Derived = &d
		return cmd
	}
	subagent := func(d app.ImportDerived) app.ImportArtifactCommand {
		return app.ImportArtifactCommand{
			ID: "src-rev", Kind: domain.KindSubagent, Slug: "reviewer", Status: domain.StatusActive, CreatedAt: t0, UpdatedAt: t0,
			Versions: []app.ImportVersion{{
				Number: 1, AuthorID: "u1", CreatedAt: t0, Derived: &d,
				Files: []app.ImportFile{importFile("SUBAGENT.md", "---\nname: reviewer\ndescription: Reviews\ntools: [Read, Grep]\nmodel: sonnet\nskills: [deploy]\n---\nbody")},
			}},
		}
	}
	inherit := func(d app.ImportDerived) app.ImportArtifactCommand {
		cmd := subagent(d)
		cmd.Versions[0].Files = []app.ImportFile{importFile("SUBAGENT.md", "---\nname: reviewer\ndescription: Reviews\n---\nbody")}
		return cmd
	}
	good := app.ImportDerived{Name: "reviewer", Description: "Reviews", Tools: []string{"Read", "Grep"}, Model: "sonnet", Skills: []string{"deploy"}}
	with := func(f func(*app.ImportDerived)) app.ImportDerived {
		d := good
		f(&d)
		return d
	}
	for _, tc := range []struct {
		name string
		cmd  app.ImportArtifactCommand
		want string // "" = imported
	}{
		{"skill matches", skill(app.ImportDerived{Name: "deploy", Description: "d"}), ""},
		{"skill name", skill(app.ImportDerived{Name: "deploy2", Description: "d"}), `version 2: the stored name does not match SKILL.md`},
		{"skill description", skill(app.ImportDerived{Name: "deploy", Description: "e"}), `version 2: the stored description does not match SKILL.md`},
		{"subagent matches", subagent(good), ""},
		{"subagent tools", subagent(with(func(d *app.ImportDerived) { d.Tools = []string{"Read"} })), `version 1: the stored tools do not match SUBAGENT.md`},
		{"subagent tools inherit", subagent(with(func(d *app.ImportDerived) { d.Tools = nil })), `version 1: the stored tools do not match SUBAGENT.md`},
		{"subagent model", subagent(with(func(d *app.ImportDerived) { d.Model = "opus" })), `version 1: the stored model does not match SUBAGENT.md`},
		{"subagent skills", subagent(with(func(d *app.ImportDerived) { d.Skills = []string{} })), `version 1: the stored skills do not match SUBAGENT.md`},
		{"subagent description", subagent(with(func(d *app.ImportDerived) { d.Description = "x" })), `version 1: the stored description does not match SUBAGENT.md`},
		{"subagent inherits", inherit(app.ImportDerived{Name: "reviewer", Description: "Reviews", Model: "inherit", Skills: []string{}}), ""},
		{"subagent inherits, stored tools", inherit(app.ImportDerived{Name: "reviewer", Description: "Reviews", Tools: []string{}, Model: "inherit"}), `version 1: the stored tools do not match SUBAGENT.md`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv()
			f := e.addFolder(t, "ops", nil)
			tc.cmd.FolderID = f.ID()
			res, err := app.ImportArtifact(ctx, e.deps, tc.cmd)
			if tc.want == "" {
				if err != nil || res.Outcome != app.ImportImported {
					t.Fatalf("%+v %v", res, err)
				}
				return
			}
			if err == nil || code(t, err) != domain.CodeInvalidImport || err.Error() != tc.want {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
			if len(e.artifacts.imports) != 0 {
				t.Fatal("stored")
			}
		})
	}
}
