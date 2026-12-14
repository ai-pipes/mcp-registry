package app_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

func TestPendingVisibleOnlyToAuthorAndReviewers(t *testing.T) {
	e, v := pendingEnv(t)
	ctx := context.Background()
	other := app.Principal{UserID: "other", Role: identity.RoleMember}
	for who, want := range map[string]struct {
		p       app.Principal
		pending bool
	}{
		"author": {author, true}, "reviewer": {reviewer, true}, "admin": {admin, true}, "other": {other, false},
	} {
		got, err := app.GetArtifact(ctx, e.deps, want.p, domain.KindSkill, "alpha")
		if err != nil {
			t.Fatal(err)
		}
		if (got.Pending != nil) != want.pending {
			t.Errorf("%s: pending = %+v", who, got.Pending)
		}
		if got.Current == nil || got.Current.Number != 1 || got.FolderSlug != "general" || got.Status != domain.StatusActive {
			t.Errorf("%s: current = %+v", who, got)
		}
		if got.Pending != nil && got.Pending.ID != v.ID {
			t.Errorf("%s: pending id", who)
		}
	}
}

func TestGetArtifactWithoutCurrent(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", reviewPolicy())
	v := create(t, e, author, "general", "fresh")
	got, err := app.GetArtifact(context.Background(), e.deps, author, domain.KindSkill, "fresh")
	if err != nil || got.Current != nil || got.Pending == nil || got.Pending.ID != v.ID {
		t.Fatalf("view = %+v, %v", got, err)
	}
}

func TestListArtifacts(t *testing.T) {
	e := newEnv()
	open := e.addFolder(t, "open", nil)
	secret := e.addFolder(t, "secret", hiddenPolicy())
	e.addSkill(t, "b-skill", open)
	e.addSkill(t, "a-skill", open)
	e.addSkill(t, "hidden-skill", secret)
	arch := e.addSkill(t, "old-skill", open)
	arch.Archive(t0)
	ctx := context.Background()
	slugs := func(vs []app.ArtifactView) []string {
		var out []string
		for _, v := range vs {
			out = append(out, v.Slug)
		}
		return out
	}
	all, err := app.ListArtifacts(ctx, e.deps, member, domain.KindSkill, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := slugs(all); len(got) != 3 || got[0] != "a-skill" || got[1] != "b-skill" || got[2] != "old-skill" {
		t.Fatalf("all = %v", got)
	}
	if all[2].Status != domain.StatusArchived {
		t.Fatalf("status = %s", all[2].Status)
	}
	adm, _ := app.ListArtifacts(ctx, e.deps, admin, domain.KindSkill, "")
	if len(adm) != 4 {
		t.Fatalf("admin sees %d", len(adm))
	}
	in, err := app.ListArtifacts(ctx, e.deps, member, domain.KindSkill, "open")
	if err != nil || len(in) != 3 {
		t.Fatalf("in folder = %v, %v", slugs(in), err)
	}
	if _, err := app.ListArtifacts(ctx, e.deps, member, domain.KindSkill, "secret"); code(t, err) != domain.CodeNotFound {
		t.Fatal("hidden folder listed")
	}
	if _, err := app.ListArtifacts(ctx, e.deps, member, domain.KindSkill, "ghost"); code(t, err) != domain.CodeNotFound {
		t.Fatal("missing folder listed")
	}
	if none, _ := app.ListArtifacts(ctx, e.deps, member, domain.KindSubagent, "open"); len(none) != 0 {
		t.Fatal("kind ignored")
	}
}

func TestHistoryAndGetFile(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	create(t, e, author, "", "alpha")
	ctx := context.Background()
	if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "second"),
	}); err != nil {
		t.Fatal(err)
	}
	h, err := app.History(ctx, e.deps, member, domain.KindSkill, "alpha")
	if err != nil || len(h) != 2 || h[0].Number != 2 || h[1].Number != 1 {
		t.Fatalf("history = %+v, %v", h, err)
	}
	b, entry, err := app.GetFile(ctx, e.deps, member, domain.KindSkill, "alpha", 0, "SKILL.md")
	if err != nil || entry.Path != "SKILL.md" || string(b) != "---\nname: alpha\ndescription: d\n---\nsecond" {
		t.Fatalf("current file = %q %+v %v", b, entry, err)
	}
	b, _, err = app.GetFile(ctx, e.deps, member, domain.KindSkill, "alpha", 1, "./SKILL.md")
	if err != nil || string(b) != "---\nname: alpha\ndescription: d\n---\nv1" {
		t.Fatalf("v1 file = %q %v", b, err)
	}
	for name, tc := range map[string]struct {
		version int
		path    string
		want    string
	}{
		"missing file":    {0, "nope.md", domain.CodeNotFound},
		"missing version": {7, "SKILL.md", domain.CodeNotFound},
		"bad path":        {0, "../x", domain.CodeInvalidPath},
	} {
		_, _, err := app.GetFile(ctx, e.deps, member, domain.KindSkill, "alpha", tc.version, tc.path)
		if got := code(t, err); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

func TestGetFileWithoutPublishedVersion(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", reviewPolicy())
	create(t, e, author, "general", "fresh")
	_, _, err := app.GetFile(context.Background(), e.deps, author, domain.KindSkill, "fresh", 0, "SKILL.md")
	if code(t, err) != domain.CodeNotFound || err.Error() != `skill "fresh" has no published version` {
		t.Fatalf("err = %v", err)
	}
	h, err := app.History(context.Background(), e.deps, author, domain.KindSkill, "fresh")
	if err != nil || len(h) != 0 {
		t.Fatalf("history = %+v, %v", h, err)
	}
}

func TestPendingReviewsScope(t *testing.T) {
	e := newEnv()
	rev := e.addFolder(t, "reviewed", reviewPolicy())
	open := e.addFolder(t, "open", nil)
	other := domain.DefaultPolicy()
	other.Review = domain.ReviewRequired
	other.Reviewers = reviewPolicy().Reviewers
	other.Reviewers.Groups = []string{"someone-else"}
	closed := e.addFolder(t, "other-review", &other)
	e.addSkill(t, "in-rev", rev)
	e.addSkill(t, "in-open", open)
	e.addSkill(t, "in-closed", closed)
	e.addSkill(t, "in-archived", rev).Archive(t0)
	ctx := context.Background()
	for _, slug := range []string{"in-rev", "in-closed", "in-archived"} {
		a := e.artifacts.byID["a-"+slug]
		spec, _ := domain.SpecFor(domain.KindSkill)
		c, _, _ := app.BuildContent(e.deps, spec, skillFiles(slug, "next"), "author", nil)
		if _, err := a.Submit(domain.SubmitParams{VersionID: "p-" + slug, Content: c, BaseVersion: 1, Review: true, Now: t0}); err != nil && slug != "in-archived" {
			t.Fatal(err)
		}
	}
	items, err := app.PendingReviews(ctx, e.deps, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Artifact.Slug != "in-rev" || items[0].Pending.ID != "p-in-rev" || items[0].Artifact.Pending == nil {
		t.Fatalf("reviewer items = %+v", items)
	}
	if none, _ := app.PendingReviews(ctx, e.deps, author); len(none) != 0 {
		t.Fatalf("author sees %d", len(none))
	}
	if all, _ := app.PendingReviews(ctx, e.deps, admin); len(all) != 2 {
		t.Fatalf("admin sees %d", len(all))
	}
}

func TestCanSee(t *testing.T) {
	e := newEnv()
	open := e.addFolder(t, "open", nil)
	secret := e.addFolder(t, "secret", hiddenPolicy())
	a, b := e.addSkill(t, "a", open), e.addSkill(t, "b", secret)
	ctx := context.Background()
	for _, tc := range []struct {
		p    app.Principal
		a    *domain.Artifact
		want bool
	}{{member, a, true}, {member, b, false}, {admin, b, true}} {
		got, err := app.CanSee(ctx, e.deps, tc.p, tc.a)
		if err != nil || got != tc.want {
			t.Errorf("CanSee(%s, %s) = %v, %v", tc.p.UserID, tc.a.Slug(), got, err)
		}
	}
	orphan := domain.RehydrateArtifact(domain.ArtifactState{ID: "o", Kind: domain.KindSkill, Slug: "o", FolderID: "gone", Status: domain.StatusActive})
	if got, err := app.CanSee(ctx, e.deps, admin, orphan); err != nil || got {
		t.Errorf("artifact without folder: %v, %v", got, err)
	}
}

func TestCanSeeNilArtifact(t *testing.T) {
	if ok, err := app.CanSee(context.Background(), newEnv().deps, member, nil); ok || err != nil {
		t.Fatalf("nil = %v, %v", ok, err)
	}
}

func TestPendingReviewsExcludesOwnVersions(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "reviewed", reviewPolicy())
	ctx := context.Background()
	for slug, authorID := range map[string]string{"mine": "rev", "theirs": "author"} {
		a := e.addSkill(t, slug, f)
		spec, _ := domain.SpecFor(domain.KindSkill)
		c, _, _ := app.BuildContent(e.deps, spec, skillFiles(slug, "next"), authorID, nil)
		if _, err := a.Submit(domain.SubmitParams{VersionID: "p-" + slug, Content: c, BaseVersion: 1, Review: true, Now: t0}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := app.PendingReviews(ctx, e.deps, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Artifact.Slug != "theirs" {
		t.Fatalf("reviewer items = %+v", items)
	}
	selfAdmin := admin
	selfAdmin.UserID = "rev"
	if all, _ := app.PendingReviews(ctx, e.deps, selfAdmin); len(all) != 2 {
		t.Fatalf("an admin sees their own pending versions too: %d", len(all))
	}
}

func TestProviderOwnedPersonIgnoresGrantsByName(t *testing.T) {
	e := newEnv()
	named := domain.DefaultPolicy()
	named.Visibility = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"x"}, Users: []string{u1}}
	e.addSkill(t, "alpha", e.addFolder(t, "docs", &named))
	p := app.Principal{UserID: u1, Role: identity.RoleMember, Groups: []string{"y"}, ProviderOwned: true}
	if _, err := app.GetArtifact(context.Background(), e.deps, p, domain.KindSkill, "alpha"); code(t, err) != domain.CodeNotFound {
		t.Fatalf("provider-owned: %v", err)
	}
	p.ProviderOwned = false
	if _, err := app.GetArtifact(context.Background(), e.deps, p, domain.KindSkill, "alpha"); err != nil {
		t.Fatalf("local: %v", err)
	}
}

// nameOf is the version's author name, "" without a version or a name (no nil dereference).
func nameOf(v *app.VersionView) string {
	if v == nil || v.AuthorName == nil {
		return ""
	}
	return *v.AuthorName
}

func TestViewsCarryAuthorNames(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", nil)
	e.people.names["author"] = "Ann"
	create(t, e, author, "", "alpha")
	create(t, e, member, "", "beta")
	ctx := context.Background()

	h, err := app.History(ctx, e.deps, member, domain.KindSkill, "alpha")
	if err != nil || len(h) != 1 || h[0].AuthorName == nil || *h[0].AuthorName != "Ann" {
		t.Fatalf("known author: %+v, %v", h, err)
	}
	if len(e.people.namesCalls) != 1 {
		t.Fatalf("names calls = %v", e.people.namesCalls)
	}
	if h, err := app.History(ctx, e.deps, member, domain.KindSkill, "beta"); err != nil || len(h) != 1 || h[0].AuthorName != nil {
		t.Fatalf("unknown author: %+v, %v", h, err)
	}

	if _, err := app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "general", Policy: reviewPolicy()}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: member, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: 1, Files: skillFiles("alpha", "v2"),
	}); err != nil {
		t.Fatal(err)
	}
	e.people.names["member"] = "Max"
	e.people.namesCalls = nil
	v, err := app.GetArtifact(ctx, e.deps, reviewer, domain.KindSkill, "alpha")
	if err != nil || nameOf(v.Current) != "Ann" || nameOf(v.Pending) != "Max" || len(e.people.namesCalls) != 1 {
		t.Fatalf("artifact: %+v, %v, calls %v", v, err, e.people.namesCalls)
	}
	e.people.namesCalls = nil
	items, err := app.PendingReviews(ctx, e.deps, reviewer)
	if err != nil || len(items) != 1 || nameOf(&items[0].Pending) != "Max" ||
		nameOf(items[0].Artifact.Current) != "Ann" || nameOf(items[0].Artifact.Pending) != "Max" || len(e.people.namesCalls) != 1 {
		t.Fatalf("reviews: %+v, %v, calls %v", items, err, e.people.namesCalls)
	}

	approved, err := app.ApproveVersion(ctx, e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v.Pending.ID, Note: str("ok")})
	if err != nil || approved.ReviewerID == nil || *approved.ReviewerID != "rev" || approved.ReviewNote == nil || *approved.ReviewNote != "ok" {
		t.Fatalf("approved view: %+v, %v", approved, err)
	}
}
