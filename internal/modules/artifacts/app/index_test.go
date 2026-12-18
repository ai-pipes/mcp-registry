package app_test

import (
	"context"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// publish creates a skill through the use case, so its blobs are really stored.
func publish(t *testing.T, e *env, p app.Principal, slug, body string) {
	t.Helper()
	_, err := app.CreateArtifact(context.Background(), e.deps, app.CreateArtifactCommand{
		Principal: p, Kind: domain.KindSkill, Slug: slug, Files: skillFiles(slug, body),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func idOf(e *env, kind domain.Kind, slug string) string {
	a, _ := e.artifacts.FindBySlug(context.Background(), kind, slug)
	return a.ID()
}

func TestIndexSourceOfPublishedSkill(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", nil)
	publish(t, e, admin, "alpha", "\n  body \n")
	got, err := app.IndexSourceOf(context.Background(), e.deps, idOf(e, domain.KindSkill, "alpha"))
	if err != nil || got == nil {
		t.Fatalf("source = %+v, %v", got, err)
	}
	want := app.IndexSource{ID: got.ID, Kind: domain.KindSkill, Slug: "alpha", FolderID: f.ID(), Name: "alpha", Description: "d", Body: "body"}
	if *got != want {
		t.Fatalf("source = %+v, want %+v", *got, want)
	}
}

func TestIndexSourceOfSubagent(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	md := "---\nname: helper\ndescription: sd\ntools: [Read]\n---\n\nsub body\n"
	if _, err := app.CreateArtifact(context.Background(), e.deps, app.CreateArtifactCommand{
		Principal: admin, Kind: domain.KindSubagent, Slug: "helper",
		Files: []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte(md)}},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := app.IndexSourceOf(context.Background(), e.deps, idOf(e, domain.KindSubagent, "helper"))
	if err != nil || got == nil || got.Kind != domain.KindSubagent || got.Description != "sd" || got.Body != "sub body" {
		t.Fatalf("source = %+v, %v", got, err)
	}
}

func TestIndexSourceIgnoresAPendingOnlyArtifact(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", reviewPolicy())
	publish(t, e, author, "alpha", "one")
	got, err := app.IndexSourceOf(context.Background(), e.deps, idOf(e, domain.KindSkill, "alpha"))
	if err != nil || got != nil {
		t.Fatalf("source = %+v, %v", got, err)
	}
}

func TestIndexSourceUsesTheCurrentVersionNotThePending(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", nil)
	publish(t, e, author, "alpha", "one")
	if _, err := f.SetPolicy(*reviewPolicy(), t0); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SubmitVersion(context.Background(), e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "two"),
	}); err != nil {
		t.Fatal(err)
	}
	id := idOf(e, domain.KindSkill, "alpha")
	if e.artifacts.byID[id].Pending() == nil {
		t.Fatal("the submit was not pending")
	}
	got, err := app.IndexSourceOf(context.Background(), e.deps, id)
	if err != nil || got == nil || got.Body != "one" {
		t.Fatalf("source = %+v, %v", got, err)
	}
}

func TestIndexSourceIsNilForArchivedOrUnknown(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "general", nil)
	publish(t, e, admin, "alpha", "x")
	publish(t, e, admin, "beta", "y")
	ctx := context.Background()
	if err := app.ArchiveArtifact(ctx, e.deps, app.ArtifactCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{idOf(e, domain.KindSkill, "alpha"), "nope"} {
		if got, err := app.IndexSourceOf(ctx, e.deps, id); got != nil || err != nil {
			t.Fatalf("source(%s) = %+v, %v", id, got, err)
		}
	}
	// the folder is archived: its active artifacts drop out too
	beta := idOf(e, domain.KindSkill, "beta")
	if got, _ := app.IndexSourceOf(ctx, e.deps, beta); got == nil {
		t.Fatal("beta should be indexed")
	}
	f.Archive(t0)
	if got, err := app.IndexSourceOf(ctx, e.deps, beta); got != nil || err != nil {
		t.Fatalf("source in an archived folder = %+v, %v", got, err)
	}
	// a missing folder too
	delete(e.folders.byID, f.ID())
	if got, err := app.IndexSourceOf(ctx, e.deps, beta); got != nil || err != nil {
		t.Fatalf("source in a missing folder = %+v, %v", got, err)
	}
}

func TestIndexIDsListsActivePublishedOfEveryKind(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	ctx := context.Background()
	publish(t, e, admin, "zeta", "z")
	publish(t, e, admin, "archived", "a")
	if err := app.ArchiveArtifact(ctx, e.deps, app.ArtifactCommand{Principal: admin, Kind: domain.KindSkill, Slug: "archived"}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{
		Principal: admin, Kind: domain.KindSubagent, Slug: "helper",
		Files: []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: helper\ndescription: d\n---\nb")}},
	}); err != nil {
		t.Fatal(err)
	}
	// a pending-only skill: a review folder
	e.addFolder(t, "rev", reviewPolicy())
	if _, err := app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "pending", FolderSlug: "rev", Files: skillFiles("pending", "p"),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := app.IndexIDs(ctx, e.deps)
	want := []string{idOf(e, domain.KindSkill, "zeta"), idOf(e, domain.KindSubagent, "helper")}
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v (%v)", got, want, err)
	}
}

// Ruling (Task 9): IndexIDs lists by state and reads no content, so one artifact whose entry file
// cannot be read does not fail the whole list; IndexSourceOf reports that artifact alone, with a
// domain error.
func TestIndexIDsListsAnArtifactWhoseContentCannotBeRead(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	ctx := context.Background()
	publish(t, e, admin, "alpha", "a")
	publish(t, e, admin, "beta", "b")
	clear(e.blobs().byHash)
	got, err := app.IndexIDs(ctx, e.deps)
	want := []string{idOf(e, domain.KindSkill, "alpha"), idOf(e, domain.KindSkill, "beta")}
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v (%v)", got, want, err)
	}
	src, err := app.IndexSourceOf(ctx, e.deps, want[0])
	if _, ok := kernel.AsDomainError(err); !ok || src != nil {
		t.Fatalf("source = %+v, err = %v; want a domain error", src, err)
	}
}
