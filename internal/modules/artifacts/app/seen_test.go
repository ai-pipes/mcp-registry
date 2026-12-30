package app_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// folderAt puts the stored folder at the revision.
func (e *env) folderAt(t *testing.T, slug string, revision int) {
	t.Helper()
	st := e.folders.byID["f-"+slug].State()
	st.Revision = revision
	e.folders.byID["f-"+slug] = domain.RehydrateFolder(st)
}

// seenEnv is the skill alpha (revision 7) in src (revision 3), and the folder dst (revision 5).
func seenEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv()
	a := e.addSkill(t, "alpha", e.addFolder(t, "src", nil)).State()
	a.Revision = 7
	e.artifacts.byID[a.ID] = domain.RehydrateArtifact(a)
	e.addFolder(t, "dst", nil)
	e.folderAt(t, "src", 3)
	e.folderAt(t, "dst", 5)
	return e
}

func moveSeen(e *env, p app.Principal, to string, seen *app.MoveSeen) error {
	return app.MoveArtifact(context.Background(), e.deps, app.MoveArtifactCommand{Principal: p, Kind: domain.KindSkill, Slug: "alpha", ToFolder: to, Seen: seen})
}

func notMoved(t *testing.T, e *env, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("moved")
	}
	if got := code(t, err); got != domain.CodeVersionConflict {
		t.Fatalf("code = %s (%v)", got, err)
	}
	if e.artifacts.byID["a-alpha"].FolderID() != "f-src" || len(e.artifacts.writes) != 0 {
		t.Fatalf("a refused move was written: %+v", e.artifacts.writes)
	}
}

func TestMoveComparesWhatWasSeen(t *testing.T) {
	token := member
	token.Via = identity.ViaToken
	for name, p := range map[string]app.Principal{"session": admin, "member": member, "token": token} {
		for _, seen := range []*app.MoveSeen{nil, {Artifact: 7, From: 3, To: 5}} {
			e := seenEnv(t)
			if err := moveSeen(e, p, "dst", seen); err != nil || e.artifacts.byID["a-alpha"].FolderID() != "f-dst" {
				t.Errorf("%s, seen %+v: %v", name, seen, err)
			}
		}
	}
	for name, seen := range map[string]app.MoveSeen{
		"the artifact": {Artifact: 6, From: 3, To: 5}, "the source": {Artifact: 7, From: 2, To: 5}, "the target": {Artifact: 7, From: 3, To: 4},
	} {
		t.Run(name, func(t *testing.T) {
			e := seenEnv(t)
			notMoved(t, e, moveSeen(e, admin, "dst", &seen))
		})
	}
}

// Somebody else made the same move: what the person saw has changed all the same.
func TestMoveToWhereItAlreadyIsComparesToo(t *testing.T) {
	e := seenEnv(t)
	if err := moveSeen(e, admin, "src", nil); err != nil {
		t.Fatal(err)
	}
	notMoved(t, e, moveSeen(e, admin, "src", &app.MoveSeen{Artifact: 6, From: 5, To: 3}))
}

// What changes between the read and the write of the move is caught by the repository.
func TestMoveRacingAChangeOfAFolder(t *testing.T) {
	seen := &app.MoveSeen{Artifact: 7, From: 3, To: 5}
	for _, slug := range []string{"src", "dst"} {
		t.Run(slug, func(t *testing.T) {
			change := func(e *env) func() {
				return func() {
					if _, err := app.SetFolderPolicy(context.Background(), e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: slug, Policy: reviewPolicy()}); err != nil {
						t.Fatal(err)
					}
				}
			}
			e := seenEnv(t)
			e.artifacts.beforeWrite = change(e)
			notMoved(t, e, moveSeen(e, admin, "dst", seen))
			// Not told, it is not compared.
			e = seenEnv(t)
			e.artifacts.beforeWrite = change(e)
			if err := moveSeen(e, admin, "dst", nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Who may not move there learns nothing about the revisions.
func TestMoveSeenIsComparedOnlyForWhoMayMove(t *testing.T) {
	stale := &app.MoveSeen{Artifact: 1, From: 1, To: 1}
	pubs := domain.DefaultPolicy()
	pubs.Publishers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"pubs"}}
	for want, policy := range map[string]*domain.Policy{domain.CodeNotFound: hiddenPolicy(), domain.CodeForbidden: &pubs} {
		e := seenEnv(t)
		e.addFolder(t, "other", policy)
		if err := moveSeen(e, member, "other", stale); code(t, err) != want {
			t.Errorf("want %s, got %v", want, err)
		}
	}
}

func TestSetFolderPolicyComparesTheSeenRevision(t *testing.T) {
	ctx := context.Background()
	own := groupPolicy()
	for name, policy := range map[string]*domain.Policy{"set": reviewPolicy(), "set the same": own, "clear": nil} {
		t.Run(name, func(t *testing.T) {
			fresh := func() *env {
				e := newEnv()
				e.addFolder(t, "docs", own)
				e.folderAt(t, "docs", 5)
				return e
			}
			set := func(e *env, seen int) error {
				return mustErr(app.SetFolderPolicy(ctx, e.deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: policy, SeenRevision: seen}))
			}
			for _, seen := range []int{0, 5} {
				if err := set(fresh(), seen); err != nil {
					t.Errorf("seen %d: %v", seen, err)
				}
			}
			e := fresh()
			err := set(e, 4)
			if err == nil {
				t.Fatal("a folder changed since was written")
			}
			if code(t, err) != domain.CodeVersionConflict || len(e.folders.writes) != 0 {
				t.Fatalf("err %v, writes %+v", err, e.folders.writes)
			}
		})
	}
}

// The answer to a change has the revision the next one is compared with.
func TestFolderChangesAnswerTheStoredRevision(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	cmd := app.FolderCommand{Principal: admin, Slug: "docs"}
	want := 0
	for _, step := range []struct {
		name    string
		changes bool
		run     func() (app.FolderListing, error)
	}{
		{"create", true, func() (app.FolderListing, error) {
			return app.CreateFolder(ctx, e.deps, app.CreateFolderCommand{Principal: admin, Slug: "docs", Name: "Docs", Description: "d"})
		}},
		{"edit", true, func() (app.FolderListing, error) {
			return app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "docs", Name: "New", Description: "d"})
		}},
		{"the same edit", false, func() (app.FolderListing, error) {
			return app.EditFolder(ctx, e.deps, app.EditFolderCommand{Principal: admin, Slug: "docs", Name: "New", Description: "d"})
		}},
		{"archive", true, func() (app.FolderListing, error) { return app.ArchiveFolder(ctx, e.deps, cmd) }},
		{"archive again", false, func() (app.FolderListing, error) { return app.ArchiveFolder(ctx, e.deps, cmd) }},
		{"unarchive", true, func() (app.FolderListing, error) { return app.UnarchiveFolder(ctx, e.deps, cmd) }},
	} {
		if step.changes {
			want++
		}
		l, err := step.run()
		if err != nil || l.Revision != want {
			t.Fatalf("%s: revision %d, want %d (%v)", step.name, l.Revision, want, err)
		}
		list, err := app.ListFolders(ctx, e.deps, admin, "all")
		if err != nil || list[0].Revision != want {
			t.Fatalf("listed after %s: %+v, %v", step.name, list, err)
		}
	}
}

func TestArtifactRevisionIsToldToPublishersOnly(t *testing.T) {
	e := seenEnv(t)
	revision := func(p app.Principal) int {
		v, err := app.GetArtifact(context.Background(), e.deps, p, domain.KindSkill, "alpha")
		if err != nil {
			t.Fatal(err)
		}
		return v.Revision
	}
	if got := revision(member); got != 7 {
		t.Fatalf("a publisher is told %d", got)
	}
	pubs := domain.DefaultPolicy()
	pubs.Publishers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"pubs"}}
	e.addFolder(t, "src", &pubs)
	if got := revision(member); got != 0 {
		t.Fatalf("who may not publish is told %d", got)
	}
	if got := revision(admin); got != 7 {
		t.Fatalf("an administrator is told %d", got)
	}
}
