package app_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// Each test lets a use case load its aggregate, then runs a competing write just before the use
// case writes (the fakes' beforeWrite hook): the use case's write comes second and must be refused
// with version_conflict, whatever the competing write changed.

func TestRejectThenApproveConflicts(t *testing.T) {
	e, v := pendingEnv(t)
	ctx := context.Background()
	e.artifacts.beforeWrite = func() {
		if _, err := app.RejectVersion(ctx, e.deps, app.ReviewCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID}); err != nil {
			t.Fatalf("competing reject: %v", err)
		}
	}
	_, err := app.ApproveVersion(ctx, e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID})
	if code(t, err) != domain.CodeVersionConflict {
		t.Fatalf("approve after a reject: %v", err)
	}
	if a := e.artifacts.byID["a-alpha"]; a.CurrentNumber() != 1 || a.Pending() != nil {
		t.Fatalf("the rejected version was published: %+v", a.State())
	}
}

func TestApproveReplacedPendingConflicts(t *testing.T) {
	e, p1 := pendingEnv(t)
	ctx := context.Background()
	e.artifacts.beforeWrite = func() {
		if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
			Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "p2"),
		}); err != nil {
			t.Fatalf("competing submit: %v", err)
		}
	}
	_, err := app.ApproveVersion(ctx, e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: p1.ID})
	if code(t, err) != domain.CodeVersionConflict {
		t.Fatalf("approve of a replaced pending version: %v", err)
	}
	if a := e.artifacts.byID["a-alpha"]; a.CurrentNumber() != 1 || a.Pending() == nil || a.Pending().ID == p1.ID {
		t.Fatalf("stored = %+v", a.State())
	}
}

func TestArchiveRacingSubmitConflicts(t *testing.T) {
	e := newEnv()
	e.addSkill(t, "alpha", e.addFolder(t, "general", nil))
	ctx := context.Background()
	e.artifacts.beforeWrite = func() {
		if err := app.ArchiveArtifact(ctx, e.deps, app.ArtifactCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha"}); err != nil {
			t.Fatalf("competing archive: %v", err)
		}
	}
	_, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "v2"),
	})
	if code(t, err) != domain.CodeVersionConflict {
		t.Fatalf("submit after an archive: %v", err)
	}
	if a := e.artifacts.byID["a-alpha"]; a.Status() != domain.StatusArchived || a.CurrentNumber() != 1 {
		t.Fatalf("stored = %+v", a.State())
	}
}

func TestArchiveFolderRacingSubmitConflicts(t *testing.T) {
	e := newEnv()
	e.addSkill(t, "alpha", e.addFolder(t, "docs", nil))
	ctx := context.Background()
	e.folders.beforeWrite = func() {
		if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
			Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "v2"),
		}); err != nil {
			t.Fatalf("competing submit: %v", err)
		}
	}
	_, err := app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"})
	if code(t, err) != domain.CodeVersionConflict {
		t.Fatalf("archive folder after a submit: %v", err)
	}
	if e.folders.byID["f-docs"].Status() != domain.FolderActive || e.artifacts.byID["a-alpha"].Status() != domain.StatusActive {
		t.Fatal("a refused archive changed the store")
	}
}

func TestFolderEditRacingArchiveFolderConflicts(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "docs", nil)
	ctx := context.Background()
	// the edit loads first, the archive writes in between
	e.folders.beforeWrite = func() {
		if _, err := app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "docs"}); err != nil {
			t.Fatalf("competing archive: %v", err)
		}
	}
	_, err := app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "docs", Name: "New", Description: "d"})
	if code(t, err) != domain.CodeVersionConflict {
		t.Fatalf("edit after an archive: %v", err)
	}
	// and the other way round: the archive loads first, the edit writes in between
	e.addFolder(t, "more", nil)
	e.folders.beforeWrite = func() {
		if _, err := app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "more", Name: "New", Description: "d"}); err != nil {
			t.Fatalf("competing edit: %v", err)
		}
	}
	_, err = app.ArchiveFolder(ctx, e.deps, app.FolderCommand{Principal: admin, Slug: "more"})
	if code(t, err) != domain.CodeVersionConflict {
		t.Fatalf("archive after an edit: %v", err)
	}
	if e.folders.byID["f-more"].Status() != domain.FolderActive || e.folders.byID["f-more"].Name() != "New" {
		t.Fatal("stored folder")
	}
}
