package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// TestNeverPublishedIsHiddenFromOthers: an artifact without a published version exists only for
// its author (of the pending, or of the last rejected version), the folder's reviewers and admins.
// Everyone else who sees the folder gets nothing: it is absent from listings, and every read by
// slug answers the not_found of a missing slug.
func TestNeverPublishedIsHiddenFromOthers(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	f := e.addFolder(t, "reviewed", reviewPolicy())
	e.addArtifact(t, domain.KindSkill, "published", f, false)
	e.addArtifact(t, domain.KindSkill, "waiting", f, true)
	rejected := e.addArtifact(t, domain.KindSkill, "refused", f, true)
	if _, err := rejected.Reject(domain.ReviewParams{VersionID: "v-refused", ReviewerID: "r", Now: t0}); err != nil {
		t.Fatal(err)
	}
	e.addArtifact(t, domain.KindSkill, "gone", f, true).Archive(t0)

	writer := app.Principal{UserID: "u", Role: identity.RoleMember} // BuildContent's author in addArtifact
	rev := app.Principal{UserID: "r", Role: identity.RoleMember, Groups: []string{"rev"}}
	for _, tc := range []struct {
		name string
		p    app.Principal
		sees []string
	}{
		{"member", member, []string{"published"}},
		{"author", writer, []string{"gone", "published", "refused", "waiting"}},
		{"reviewer", rev, []string{"gone", "published", "waiting"}},
		{"admin", admin, []string{"gone", "published", "refused", "waiting"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			all, err := list(e, tc.p, domain.KindSkill, "")
			if err != nil {
				t.Fatal(err)
			}
			if got := summarySlugs(all); !equal(got, tc.sees) {
				t.Fatalf("listing = %v, want %v", got, tc.sees)
			}
			inFolder, err := list(e, tc.p, domain.KindSkill, "reviewed")
			if err != nil || len(inFolder) != len(tc.sees) {
				t.Fatalf("folder listing = %d items, %v", len(inFolder), err)
			}
			for _, slug := range []string{"published", "waiting", "refused", "gone"} {
				visible := contains(tc.sees, slug)
				v, err := app.GetArtifact(ctx, e.deps, tc.p, domain.KindSkill, slug)
				if visible {
					if err != nil {
						t.Fatalf("get %s: %v", slug, err)
					}
					if slug == "waiting" && (v.Current != nil || v.Pending == nil) {
						t.Fatalf("get %s = %+v", slug, v)
					}
				} else {
					wantNotFoundLikeMissing(t, err, slug)
					_, err = app.History(ctx, e.deps, tc.p, domain.KindSkill, slug)
					wantNotFoundLikeMissing(t, err, slug)
				}
				a, _ := e.deps.Artifacts.FindBySlug(ctx, domain.KindSkill, slug)
				if ok, err := app.CanSee(ctx, e.deps, tc.p, a); err != nil || ok != visible {
					t.Fatalf("CanSee %s = %v, %v; want %v", slug, ok, err, visible)
				}
			}
		})
	}
}

func wantNotFoundLikeMissing(t *testing.T, err error, slug string) {
	t.Helper()
	de, ok := kernel.AsDomainError(err)
	if !ok || de.Code != domain.CodeNotFound || de.Message != `skill "`+slug+`" not found` {
		t.Fatalf("%s: got %v, want the not_found of a missing slug", slug, err)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func equal(a, b []string) bool { return slices.Equal(a, b) }

// TestRejectedOnlyStaysWithItsAuthor: after the only version is rejected, its author still finds
// the artifact and may resubmit on base 0; another publisher gets the not_found of a missing slug.
func TestRejectedOnlyStaysWithItsAuthor(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	e.addFolder(t, "general", reviewPolicy())
	v := create(t, e, author, "general", "draft")
	if _, err := app.RejectVersion(ctx, e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "draft", VersionID: v.ID}); err != nil {
		t.Fatal(err)
	}
	submit := func(p app.Principal) error {
		_, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{Principal: p, Kind: domain.KindSkill, Slug: "draft", BaseVersion: 0, Files: skillFiles("draft", "v2")})
		return err
	}
	wantNotFoundLikeMissing(t, submit(member), "draft")
	if _, err := app.GetArtifact(ctx, e.deps, reviewer, domain.KindSkill, "draft"); err == nil {
		t.Fatal("a reviewer sees an artifact with nothing to review")
	}
	if err := submit(author); err != nil {
		t.Fatalf("resubmit: %v", err)
	}
	// pending again: the reviewer sees it now
	if _, err := app.GetArtifact(ctx, e.deps, reviewer, domain.KindSkill, "draft"); err != nil {
		t.Fatal(err)
	}
}

// TestListingIsOneRepositoryRead: whatever a listing holds, it is one ListPage that names the
// visible folders, those the viewer reviews in, and the viewer; no aggregate is loaded and no
// authorship is asked about apart.
func TestListingIsOneRepositoryRead(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "reviewed", reviewPolicy())
	g := e.addFolder(t, "open", nil)
	e.addFolder(t, "secret", hiddenPolicy())
	e.addArtifact(t, domain.KindSkill, "waiting", f, true)
	rev := app.Principal{UserID: "r", Role: identity.RoleMember, Groups: []string{"rev"}}
	counter := &countingArtifacts{memArtifacts: e.artifacts}
	e.deps.Artifacts = counter
	for _, tc := range []struct {
		p        app.Principal
		folders  int
		reviewed []string
	}{{member, 2, nil}, {rev, 2, []string{f.ID()}}, {admin, 3, nil}} {
		e.artifacts.pages = nil
		if _, err := list(e, tc.p, domain.KindSkill, ""); err != nil {
			t.Fatal(err)
		}
		if len(e.artifacts.pages) != 1 || counter.byKind != 0 || counter.inFolder != 0 || len(e.artifacts.authoredCalls) != 0 {
			t.Fatalf("%s: %d pages, %+v", tc.p.UserID, len(e.artifacts.pages), counter)
		}
		q := e.artifacts.pages[0]
		isAdmin := tc.p.Role == identity.RoleAdmin
		if len(q.FolderIDs) != tc.folders || q.ViewerID != tc.p.UserID || q.KnowsAll != isAdmin {
			t.Fatalf("%s: query %+v", tc.p.UserID, q)
		}
		if isAdmin && len(q.ReviewFolderIDs) != 3 || !isAdmin && !equal(q.ReviewFolderIDs, tc.reviewed) {
			t.Fatalf("%s: reviews in %v", tc.p.UserID, q.ReviewFolderIDs)
		}
	}
	e.artifacts.pages = nil
	if _, err := list(e, member, domain.KindSkill, "open"); err != nil || !equal(e.artifacts.pages[0].FolderIDs, []string{g.ID()}) {
		t.Fatalf("one folder: %v, %+v", err, e.artifacts.pages)
	}
}

func TestKnowsArtifactLookupFailure(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	f := e.addFolder(t, "general", reviewPolicy())
	a := e.addArtifact(t, domain.KindSkill, "waiting", f, true)
	boom := errors.New("boom")
	e.artifacts.authorsErr = boom
	if _, err := app.GetArtifact(ctx, e.deps, member, domain.KindSkill, "waiting"); !errors.Is(err, boom) {
		t.Fatalf("get: %v", err)
	}
	e.artifacts.listErr = boom
	if _, err := list(e, member, domain.KindSkill, ""); !errors.Is(err, boom) {
		t.Fatalf("list: %v", err)
	}
	if _, err := app.CanSee(ctx, e.deps, member, a); !errors.Is(err, boom) {
		t.Fatalf("can see: %v", err)
	}
	// nobody signed in by id is never an author
	if ok, err := app.CanSee(ctx, e.deps, app.Principal{Role: identity.RoleMember}, a); ok || err != nil {
		t.Fatalf("anonymous: %v %v", ok, err)
	}
}
