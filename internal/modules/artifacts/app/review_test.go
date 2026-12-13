package app_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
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
	other := app.ReviewCommand{Principal: member, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID}
	if _, err := app.RejectVersion(ctx, e.deps, other); code(t, err) != domain.CodeForbidden {
		t.Fatalf("reject by a member who is neither author nor reviewer: %v", err)
	}
	if e.artifacts.byID["a-alpha"].Pending() == nil || len(e.artifacts.writes) != 1 {
		t.Fatal("a refused review changed the artifact")
	}
}

func TestAuthorWithdrawsOwnPending(t *testing.T) {
	e, v := pendingEnv(t)
	ctx := context.Background()
	got, err := app.RejectVersion(ctx, e.deps, app.ReviewCommand{Principal: author, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.ID})
	if err != nil || got.State != domain.StateRejected {
		t.Fatalf("withdraw: %+v, %v", got, err)
	}
	if a := lastAudit(t, e); a.Action != "artifact.reject" || *a.ActorID != "author" {
		t.Fatalf("audit = %+v", a)
	}

	// a pending version left stuck after the folder switched review off can still be withdrawn
	e2, v2 := pendingEnv(t)
	if !e2.folders.byID["f-general"].ClearPolicy(t0) {
		t.Fatal("policy not cleared")
	}
	if _, err := app.RejectVersion(ctx, e2.deps, app.ReviewCommand{Principal: author, Kind: domain.KindSkill, Slug: "alpha", VersionID: v2.ID}); err != nil {
		t.Fatalf("withdraw after review was switched off: %v", err)
	}
	if e2.artifacts.byID["a-alpha"].Pending() != nil {
		t.Fatal("still pending")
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

func TestSelfApprovalRefused(t *testing.T) {
	ctx := context.Background()
	// a reviewer who is also the author may withdraw (reject) but not approve
	e, _ := pendingEnv(t)
	selfRev := app.Principal{UserID: "rev", Role: identity.RoleMember, Groups: []string{"rev"}}
	e.artifacts.byID["a-alpha"] = withPendingAuthor(t, e, "rev")
	pv := e.artifacts.byID["a-alpha"].Pending()
	cmd := app.ReviewCommand{Principal: selfRev, Kind: domain.KindSkill, Slug: "alpha", VersionID: pv.ID}
	_, err := app.ApproveVersion(ctx, e.deps, cmd)
	if code(t, err) != domain.CodeForbidden || err.Error() != "you cannot approve your own version" {
		t.Fatalf("self approve: %v", err)
	}
	if _, err := app.RejectVersion(ctx, e.deps, cmd); err != nil {
		t.Fatalf("withdraw: %v", err)
	}

	// an admin may approve their own version
	e2, _ := pendingEnv(t)
	e2.artifacts.byID["a-alpha"] = withPendingAuthor(t, e2, "admin")
	pv2 := e2.artifacts.byID["a-alpha"].Pending()
	got, err := app.ApproveVersion(ctx, e2.deps, app.ReviewCommand{Principal: admin, Kind: domain.KindSkill, Slug: "alpha", VersionID: pv2.ID})
	if err != nil || got.Number != 2 {
		t.Fatalf("admin self approve: %+v, %v", got, err)
	}
}

// withPendingAuthor replaces the stored artifact by one whose pending version is by authorID.
func withPendingAuthor(t *testing.T, e *env, authorID string) *domain.Artifact {
	t.Helper()
	st := e.artifacts.byID["a-alpha"].State()
	p := *st.Pending
	p.AuthorID = authorID
	st.Pending = &p
	return domain.RehydrateArtifact(st)
}

// A kept file is taken only from a published base: another author's pending version (which a
// repository does return by number) answers not_found, and nothing of it leaks.
func TestSubmitKeepAgainstPendingBaseIsNotFound(t *testing.T) {
	e, _ := pendingEnv(t)
	// as a real repository does, FindVersion also finds the pending version, by its number
	pendingV := *e.artifacts.byID["a-alpha"].Pending()
	pendingV.Number = 2
	e.artifacts.versions["a-alpha"] = append(e.artifacts.versions["a-alpha"], pendingV)
	other := app.Principal{UserID: "other", Role: identity.RoleMember}
	_, err := app.SubmitVersion(context.Background(), e.deps, app.SubmitVersionCommand{
		Principal: other, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 2,
		Files: skillFiles("alpha", "v3"), Keep: []string{"SKILL.md"},
	})
	de, ok := kernel.AsDomainError(err)
	if !ok || de.Code != domain.CodeNotFound || de.Message != `file "SKILL.md" not found in version 2` {
		t.Fatalf("keep against a pending base: %v", err)
	}
}
