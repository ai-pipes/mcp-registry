//go:build integration

package infra

import (
	"context"
	"fmt"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

var closedPolicy = domain.Policy{
	Visibility: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}},
	Publishers: kernel.Access{Kind: kernel.AccessAll}, Review: domain.ReviewNone,
}

// seenSetup is the skill demo in general, and the closed folder ops at revision 2.
func seenSetup(t *testing.T) (*pgxpool.Pool, Repos) {
	t.Helper()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	mustOK(t, savePolicy(r.Folders, loadFolder(t, r, "ops"), &closedPolicy))
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "x"), false)
	createArtifact(t, r, a, blobs)
	return pool, r
}

// savePolicy stores the policy (nil clears it) of a folder loaded earlier.
func savePolicy(folders app.FolderRepository, f *domain.Folder, p *domain.Policy) error {
	action := "folder.policy_clear"
	if p == nil {
		f.ClearPolicy(t1)
	} else {
		action = "folder.policy_set"
		if _, err := f.SetPolicy(*p, t1); err != nil {
			return err
		}
	}
	return folders.Save(context.Background(), f, kernel.Effects{Events: f.PullEvents(), Audit: []kernel.AuditEntry{auditEntry(action, f.Slug())}})
}

// moveTo moves a loaded artifact as the use case does.
func moveTo(r Repos, a *domain.Artifact, folderID, slug string, seen ...app.FolderRevision) error {
	if _, err := a.MoveTo(folderID, slug, t1); err != nil {
		return err
	}
	return r.Artifacts.Move(context.Background(), a, seen, kernel.Effects{Events: a.PullEvents(), Audit: []kernel.AuditEntry{auditEntry("artifact.move", "skill/"+a.Slug())}})
}

func wantNoMove(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, typ := range eventTypes(t, pool) {
		if typ == domain.EventMoved {
			t.Fatal("the refused move left its event")
		}
	}
	for _, row := range auditRows(t, pool) {
		if row.Action == "artifact.move" {
			t.Fatal("the refused move left its audit record")
		}
	}
}

func TestMoveIsStoredWhenTheFoldersAreAsSeen(t *testing.T) {
	_, r := seenSetup(t)
	seen := []app.FolderRevision{{ID: GeneralFolderID, Revision: 1}, {ID: folderID1, Revision: 2}}
	mustOK(t, moveTo(r, loadArtifact(t, r, artifactID1), folderID1, "ops", seen...))
	wantArtifact(t, r, artifactID1, domain.StatusActive, folderID1, 2)
	// Without what was seen nothing is compared.
	mustOK(t, moveTo(r, loadArtifact(t, r, artifactID1), GeneralFolderID, "general"))
	wantArtifact(t, r, artifactID1, domain.StatusActive, GeneralFolderID, 3)
}

// A folder is changed after the move has read it and before the move is written: the change holds
// the row, so the move waits for it, and then finds another revision than was seen.
func TestAMoveWaitsForAChangeOfItsFoldersAndIsRefused(t *testing.T) {
	seen := []app.FolderRevision{{ID: GeneralFolderID, Revision: 1}, {ID: folderID1, Revision: 2}}
	for _, tc := range []struct {
		name, slug string
		policy     *domain.Policy
	}{{"the target is opened", "ops", nil}, {"the source is closed", "general", &closedPolicy}} {
		t.Run(tc.name, func(t *testing.T) {
			pool, r := seenSetup(t)
			moving, f := loadArtifact(t, r, artifactID1), loadFolder(t, r, tc.slug)
			p := newPause(t)
			changed := run(func() error { return savePolicy(&pgFolders{pool: pool, afterEvents: p.hook}, f, tc.policy) })
			waitPaused(t, p, changed)
			moved := run(func() error { return moveTo(r, moving, folderID1, "ops", seen...) })
			waitBlocked(t, pool, moved)
			p.resume()
			mustOK(t, <-changed)
			wantCode(t, <-moved, domain.CodeVersionConflict, `folder "`+tc.slug+`" was changed meanwhile; reload it and try again`)
			wantArtifact(t, r, artifactID1, domain.StatusActive, GeneralFolderID, 1)
			wantNoMove(t, pool)
		})
	}
}

// The other way round: the change of the folder waits until the move is stored.
func TestAChangeOfAFolderWaitsForTheMoveIntoIt(t *testing.T) {
	pool, r := seenSetup(t)
	moving, f := loadArtifact(t, r, artifactID1), loadFolder(t, r, "ops")
	p := newPause(t)
	mover := Repos{Artifacts: &pgArtifacts{pool: pool, afterEvents: p.hook}}
	moved := run(func() error {
		return moveTo(mover, moving, folderID1, "ops", app.FolderRevision{ID: folderID1, Revision: 2})
	})
	waitPaused(t, p, moved)
	changed := run(func() error { return savePolicy(r.Folders, f, nil) })
	waitBlocked(t, pool, changed)
	p.resume()
	mustOK(t, <-moved)
	mustOK(t, <-changed)
	wantArtifact(t, r, artifactID1, domain.StatusActive, folderID1, 2)
}

// The archive is told as what it is to who has seen the folder: changed.
func TestAMoveSeenIntoAFolderBeingArchivedIsAConflict(t *testing.T) {
	pool, r := seenSetup(t)
	f := loadFolder(t, r, "ops")
	mustOK(t, r.Folders.ArchiveWithContents(context.Background(), f, nil, archiveEffects(f)))
	err := moveTo(r, loadArtifact(t, r, artifactID1), folderID1, "ops", app.FolderRevision{ID: folderID1, Revision: 2})
	wantCode(t, err, domain.CodeVersionConflict, "")
	wantNoMove(t, pool)
}

// Two administrators have the same rules on the screen and save at once, each over the whole use
// case: one is stored, the other is told, and the first one's rules stay.
func TestTwoSavesOfTheRulesThatWereSeenExactlyOneWins(t *testing.T) {
	ctx := context.Background()
	pool, r := seenSetup(t)
	deps := app.Deps{Artifacts: r.Artifacts, Folders: r.Folders, Clock: kernel.FixedClock{T: t1}}
	admin := app.Principal{UserID: adminA, Role: "admin", Via: "session"}
	for round := range 10 {
		seen := loadFolder(t, r, "ops").LoadedRevision()
		audits := len(auditRows(t, pool))
		rules := []domain.Policy{closedPolicy, closedPolicy}
		rules[0].Visibility.Groups, rules[1].Visibility.Groups = []string{fmt.Sprintf("a%d", round)}, []string{fmt.Sprintf("b%d", round)}
		errs := make([]error, 2)
		save := func(i int) func() {
			return func() {
				_, errs[i] = app.SetFolderPolicy(ctx, deps, app.SetFolderPolicyCommand{Principal: admin, Slug: "ops", Policy: &rules[i], SeenRevision: seen})
			}
		}
		if round%2 == 0 {
			gate(save(0), save(1))
		} else { // one after the other: the second has loaded what the first stored
			save(0)()
			save(1)()
		}
		won := 0
		if errs[0] != nil {
			won = 1
		}
		if errs[won] != nil || errs[1-won] == nil {
			t.Fatalf("round %d: errors %v: exactly one must succeed", round, errs)
		}
		wantCode(t, errs[1-won], domain.CodeVersionConflict, "")
		if got := loadFolder(t, r, "ops"); !got.Policy().Visibility.Equal(rules[won].Visibility) || got.LoadedRevision() != seen+1 {
			t.Fatalf("round %d: stored %+v at %d", round, got.Policy(), got.LoadedRevision())
		}
		if n := len(auditRows(t, pool)); n != audits+1 {
			t.Fatalf("round %d: %d audit records were added", round, n-audits)
		}
	}
}

// Opposite moves, changes of the rules of both folders and an archive at once: every one is stored
// or refused as a conflict or as archived, and the order of the locks never deadlocks.
func TestRaceOppositeMovesAndFolderChanges(t *testing.T) {
	ctx := context.Background()
	pool, r := seenSetup(t)
	ids := NewUUIDs()
	for round := range 25 {
		one, two := ids.New(), ids.New()
		slug := func(s string) string { return fmt.Sprintf("%s-%d", s, round) }
		createFolder(t, r, newFolder(t, one, slug("one")))
		createFolder(t, r, newFolder(t, two, slug("two")))
		seen := []app.FolderRevision{{ID: one, Revision: 1}, {ID: two, Revision: 1}}
		add := func(name, folder string) *domain.Artifact {
			a, blobs := newSkillIn(t, ids.New(), slug(name), folder, skillFiles(slug(name), "x"), false)
			createArtifact(t, r, a, blobs)
			return loadArtifact(t, r, a.ID())
		}
		left, right := add("left", one), add("right", two)
		f, g, dying := loadFolder(t, r, slug("one")), loadFolder(t, r, slug("two")), loadFolder(t, r, slug("two"))
		doomed := loadArtifact(t, r, right.ID())
		eff := archiveEffects(dying, doomed)
		errs := make([]error, 5)
		gate(
			func() { errs[0] = moveTo(r, left, two, slug("two"), seen...) },
			func() { errs[1] = moveTo(r, right, one, slug("one"), seen...) },
			func() { errs[2] = savePolicy(r.Folders, f, &closedPolicy) },
			func() { errs[3] = savePolicy(r.Folders, g, &closedPolicy) },
			func() { errs[4] = r.Folders.ArchiveWithContents(ctx, dying, []*domain.Artifact{doomed}, eff) },
		)
		for i, err := range errs {
			if err == nil {
				continue
			}
			if de, ok := kernel.AsDomainError(err); !ok || (de.Code != domain.CodeVersionConflict && de.Code != domain.CodeArchived) {
				t.Fatalf("round %d, write %d: %v", round, i, err)
			}
		}
		if n := count(t, pool, `select count(*) from artifacts.artifacts a join artifacts.folders f on f.id = a.folder_id
          where a.status = 'active' and f.status = 'archived'`); n != 0 {
			t.Fatalf("round %d: %d artifacts are active in an archived folder (errors %v)", round, n, errs)
		}
	}
}
