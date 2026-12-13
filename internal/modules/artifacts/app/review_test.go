package app_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// pendingEnv has a review folder with the published skill alpha (v1) and a pending version by author.
func pendingEnv(t *testing.T) (*env, app.VersionView) {
	t.Helper()
	e := newEnv()
	f := e.addFolder(t, "general", reviewPolicy())
	e.addSkill(t, "alpha", f)
	v, err := app.SubmitVersion(context.Background(), e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "v2"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return e, v
}

func TestApproveRequiresReviewer(t *testing.T) {
	e, v := pendingEnv(t)
	ctx := context.Background()
	cmd := app.ReviewCommand{Principal: author, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID}
	if _, err := app.ApproveVersion(ctx, e.deps, cmd); code(t, err) != domain.CodeForbidden {
		t.Fatalf("approve by author: %v", err)
	}
	if _, err := app.RejectVersion(ctx, e.deps, cmd); code(t, err) != domain.CodeForbidden {
		t.Fatalf("reject by author: %v", err)
	}
	if e.artifacts.byID["a-alpha"].Pending() == nil || len(e.artifacts.writes) != 1 {
		t.Fatal("a refused review changed the artifact")
	}
}

func TestApproveFlow(t *testing.T) {
	e, v := pendingEnv(t)
	ctx := context.Background()
	got, err := app.ApproveVersion(ctx, e.deps, app.ReviewCommand{
		Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID, Note: str("ok"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Number != 2 || got.State != domain.StatePublished || got.AuthorID != "author" {
		t.Fatalf("view = %+v", got)
	}
	if n := e.artifacts.byID["a-alpha"].CurrentNumber(); n != 2 {
		t.Fatalf("current = %d", n)
	}
	w := e.artifacts.writes[len(e.artifacts.writes)-1]
	if len(w.eff.Events) != 1 || w.eff.Events[0].Type != domain.EventVersionPublished {
		t.Fatalf("events = %+v", w.eff.Events)
	}
	if a := w.eff.Audit[0]; a.Action != "artifact.approve" || *a.Target != "skill/alpha" || *a.ActorID != "rev" || a.Meta["version"] != 2 {
		t.Fatalf("audit = %+v", a)
	}
	if _, err := app.ApproveVersion(ctx, e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID}); code(t, err) != domain.CodeNoPending {
		t.Fatalf("second approve: %v", err)
	}
}

func TestAdminApprovesAndRejectFlow(t *testing.T) {
	e, v := pendingEnv(t)
	ctx := context.Background()
	got, err := app.RejectVersion(ctx, e.deps, app.ReviewCommand{
		Principal: admin, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID, Note: str("no"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.StateRejected || got.Number != 0 {
		t.Fatalf("view = %+v", got)
	}
	w := e.artifacts.writes[len(e.artifacts.writes)-1]
	if len(w.eff.Events) != 1 || w.eff.Events[0].Type != domain.EventVersionRejected {
		t.Fatalf("events = %+v", w.eff.Events)
	}
	if a := w.eff.Audit[0]; a.Action != "artifact.reject" || a.Meta["versionId"] != v.ID {
		t.Fatalf("audit = %+v", a)
	}
	if e.artifacts.byID["a-alpha"].Pending() != nil || e.artifacts.byID["a-alpha"].CurrentNumber() != 1 {
		t.Fatal("reject changed the current version")
	}
}

func TestApproveStaleBase(t *testing.T) {
	e, v := pendingEnv(t)
	// someone publishes meanwhile (the folder allowed it before review was switched on)
	a := e.artifacts.byID["a-alpha"]
	spec, _ := domain.SpecFor(domain.KindSkill)
	c, _, err := app.BuildContent(e.deps, spec, skillFiles("alpha", "other"), "x", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Submit(domain.SubmitParams{VersionID: "z", Content: c, BaseVersion: 1, Now: t0}); err != nil {
		t.Fatal(err)
	}
	_, err = app.ApproveVersion(context.Background(), e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID})
	if code(t, err) != domain.CodeVersionConflict {
		t.Fatalf("err = %v", err)
	}
}
