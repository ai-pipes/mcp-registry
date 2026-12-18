//go:build integration

package infra

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pause is an afterEvents hook that holds its transaction open (with every lock it took) until
// released: reached gets a value when the transaction is paused. A failed test releases it, so
// the pool can close.
type pause struct {
	reached, release chan struct{}
	once             sync.Once
}

func newPause(t *testing.T) *pause {
	p := &pause{reached: make(chan struct{}, 1), release: make(chan struct{})}
	t.Cleanup(p.resume)
	return p
}

func (p *pause) hook() error {
	p.reached <- struct{}{}
	<-p.release
	return nil
}

func (p *pause) resume() { p.once.Do(func() { close(p.release) }) }

// waitPaused waits for the paused write to reach its hook; the write ending first fails the test.
func waitPaused(t *testing.T, p *pause, result <-chan error) {
	t.Helper()
	select {
	case <-p.reached:
	case err := <-result:
		t.Fatalf("the paused write ended before its hook: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for the paused write")
	}
}

// waitBlocked waits for another session to block on a lock and checks the write has not ended.
func waitBlocked(t *testing.T, pool *pgxpool.Pool, result <-chan error) {
	t.Helper()
	eventually(t, "a write to block on the folder lock", func() bool {
		select {
		case err := <-result:
			t.Fatalf("the write finished while the folder was locked: %v", err)
		default:
		}
		return blockedBackends(pool) >= 1
	})
}

func run(f func() error) <-chan error {
	out := make(chan error, 1)
	go func() { out <- f() }()
	return out
}

// archiveEffects archives f and the given artifacts in memory, like the use case: the events of
// all of them and one audit record.
func archiveEffects(f *domain.Folder, artifacts ...*domain.Artifact) kernel.Effects {
	f.Archive(t1)
	eff := kernel.Effects{Events: f.PullEvents(), Audit: []kernel.AuditEntry{auditEntry("folder.archive", f.Slug())}}
	for _, a := range artifacts {
		a.Archive(t1)
		eff.Events = append(eff.Events, a.PullEvents()...)
	}
	return eff
}

func saveArtifact(r Repos, a *domain.Artifact) error {
	return r.Artifacts.Save(context.Background(), a, nil, kernel.Effects{Events: a.PullEvents()})
}

func eventTypes(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	out := []string{}
	for _, row := range outboxRows(t, pool) {
		out = append(out, row.Type)
	}
	return out
}

func wantFolder(t *testing.T, r Repos, slug string, status domain.FolderStatus, revision int) {
	t.Helper()
	f := loadFolder(t, r, slug)
	if f.Status() != status || f.LoadedRevision() != revision {
		t.Fatalf("folder %s is %s at revision %d, want %s at %d", slug, f.Status(), f.LoadedRevision(), status, revision)
	}
}

func wantArtifact(t *testing.T, r Repos, id string, status domain.Status, folderID string, revision int) {
	t.Helper()
	a := loadArtifact(t, r, id)
	if a.Status() != status || a.FolderID() != folderID || a.LoadedRevision() != revision {
		t.Fatalf("artifact %s is %s in %s at revision %d, want %s in %s at %d",
			a.Slug(), a.Status(), a.FolderID(), a.LoadedRevision(), status, folderID, revision)
	}
}

func TestArchiveWithContentsArchivesTheFolderAndItsArtifacts(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	for i, id := range []string{artifactID1, artifactID2} {
		a, blobs := newSkillIn(t, id, fmt.Sprintf("skill-%d", i), folderID1, skillFiles(fmt.Sprintf("skill-%d", i), "x"), false)
		createArtifact(t, r, a, blobs)
	}
	before := len(outboxRows(t, pool))

	f := loadFolder(t, r, "ops")
	one, two := loadArtifact(t, r, artifactID1), loadArtifact(t, r, artifactID2)
	mustOK(t, r.Folders.ArchiveWithContents(ctx, f, []*domain.Artifact{two, one}, archiveEffects(f, two, one)))

	wantFolder(t, r, "ops", domain.FolderArchived, 2)
	wantArtifact(t, r, artifactID1, domain.StatusArchived, folderID1, 2)
	wantArtifact(t, r, artifactID2, domain.StatusArchived, folderID1, 2)
	if got := eventTypes(t, pool)[before:]; fmt.Sprint(got) != fmt.Sprint([]string{domain.EventFolderArchived, domain.EventArchived, domain.EventArchived}) {
		t.Fatalf("events = %v", got)
	}
	if audit := auditRows(t, pool); len(audit) != 1 || audit[0].Action != "folder.archive" {
		t.Fatalf("audit = %+v", audit)
	}
}

func TestArchiveOfAMissingFolderIsNotFound(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	f := newFolder(t, folderID1, "ops")
	f.PullEvents()
	err := r.Folders.ArchiveWithContents(ctx, f, nil, archiveEffects(f))
	wantCode(t, err, domain.CodeNotFound, `folder "ops" not found`)

	a, blobs := newSkillIn(t, artifactID1, "demo", folderID1, skillFiles("demo", "x"), false)
	err = r.Artifacts.Create(ctx, a, blobs, kernel.Effects{Events: a.PullEvents()})
	wantCode(t, err, domain.CodeNotFound, "")
	if len(outboxRows(t, pool)) != 0 || len(auditRows(t, pool)) != 0 {
		t.Fatal("a refused write left effects")
	}
}

func TestCreateInAFolderBeingArchivedIsRefused(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	f := loadFolder(t, r, "ops")
	p := newPause(t)
	archiver := &pgFolders{pool: pool, afterEvents: p.hook}
	archived := run(func() error { return archiver.ArchiveWithContents(ctx, f, nil, archiveEffects(f)) })
	waitPaused(t, p, archived)

	a, blobs := newSkillIn(t, artifactID1, "demo", folderID1, skillFiles("demo", "x"), false)
	created := run(func() error { return r.Artifacts.Create(ctx, a, blobs, kernel.Effects{Events: a.PullEvents()}) })
	waitBlocked(t, pool, created)
	p.resume()

	mustOK(t, <-archived)
	wantCode(t, <-created, domain.CodeArchived, `folder "ops" is archived`)
	wantFolder(t, r, "ops", domain.FolderArchived, 2)
	if n := count(t, pool, `select count(*) from artifacts.artifacts where folder_id = $1::uuid`, folderID1); n != 0 {
		t.Fatalf("the archived folder holds %d artifacts", n)
	}
}

func TestMoveIntoAFolderBeingArchivedIsRefused(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "x"), false)
	createArtifact(t, r, a, blobs)

	f := loadFolder(t, r, "ops")
	p := newPause(t)
	archiver := &pgFolders{pool: pool, afterEvents: p.hook}
	archived := run(func() error { return archiver.ArchiveWithContents(ctx, f, nil, archiveEffects(f)) })
	waitPaused(t, p, archived)

	moving := loadArtifact(t, r, artifactID1)
	_, err := moving.MoveTo(folderID1, "ops", t1)
	mustOK(t, err)
	moved := run(func() error { return saveArtifact(r, moving) })
	waitBlocked(t, pool, moved)
	p.resume()

	mustOK(t, <-archived)
	wantCode(t, <-moved, domain.CodeArchived, `folder "ops" is archived`)
	wantArtifact(t, r, artifactID1, domain.StatusActive, GeneralFolderID, 1)
}

// TestAMoveOutOfAFolderBeingArchivedWaits: a move locks both folders, so the move out of a
// folder being archived waits for the archive and then meets the artifact it archived.
func TestAMoveOutOfAFolderBeingArchivedWaits(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	a, blobs := newSkillIn(t, artifactID1, "demo", folderID1, skillFiles("demo", "x"), false)
	createArtifact(t, r, a, blobs)

	f := loadFolder(t, r, "ops")
	inFolder := loadArtifact(t, r, artifactID1)
	p := newPause(t)
	archiver := &pgFolders{pool: pool, afterEvents: p.hook}
	archived := run(func() error {
		return archiver.ArchiveWithContents(ctx, f, []*domain.Artifact{inFolder}, archiveEffects(f, inFolder))
	})
	waitPaused(t, p, archived)

	moving := loadArtifact(t, r, artifactID1)
	_, err := moving.MoveTo(GeneralFolderID, "general", t1)
	mustOK(t, err)
	moved := run(func() error { return saveArtifact(r, moving) })
	waitBlocked(t, pool, moved)
	p.resume()

	mustOK(t, <-archived)
	wantCode(t, <-moved, domain.CodeVersionConflict, "")
	wantArtifact(t, r, artifactID1, domain.StatusArchived, folderID1, 2)
}

func TestAnUnarchiveCommittedFirstMakesTheArchiveConflict(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	a, blobs := newSkillIn(t, artifactID1, "demo", folderID1, skillFiles("demo", "x"), false)
	createArtifact(t, r, a, blobs)
	stored := loadArtifact(t, r, artifactID1)
	stored.Archive(t1)
	mustOK(t, saveArtifact(r, stored))

	unarchiving := loadArtifact(t, r, artifactID1)
	unarchiving.Unarchive(t1)
	p := newPause(t)
	writer := &pgArtifacts{pool: pool, afterEvents: p.hook}
	unarchived := run(func() error {
		return writer.Save(ctx, unarchiving, nil, kernel.Effects{Events: unarchiving.PullEvents()})
	})
	waitPaused(t, p, unarchived)

	f := loadFolder(t, r, "ops")
	archived := run(func() error { return r.Folders.ArchiveWithContents(ctx, f, nil, archiveEffects(f)) })
	waitBlocked(t, pool, archived)
	p.resume()

	mustOK(t, <-unarchived)
	wantCode(t, <-archived, domain.CodeVersionConflict, `folder "ops" was changed meanwhile; reload it and try again`)
	wantFolder(t, r, "ops", domain.FolderActive, 1)
	wantArtifact(t, r, artifactID1, domain.StatusActive, folderID1, 3)
	for _, typ := range eventTypes(t, pool) {
		if typ == domain.EventFolderArchived {
			t.Fatal("the refused archive left its event")
		}
	}
	if audit := auditRows(t, pool); len(audit) != 0 {
		t.Fatalf("the refused archive left audit records: %+v", audit)
	}
}

func TestArchiveWithAStaleListConflicts(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	f := loadFolder(t, r, "ops")
	a, blobs := newSkillIn(t, artifactID1, "demo", folderID1, skillFiles("demo", "x"), false)
	createArtifact(t, r, a, blobs)
	before := len(outboxRows(t, pool))

	err := r.Folders.ArchiveWithContents(ctx, f, nil, archiveEffects(f))
	wantCode(t, err, domain.CodeVersionConflict, `folder "ops" was changed meanwhile; reload it and try again`)
	wantFolder(t, r, "ops", domain.FolderActive, 1)
	wantArtifact(t, r, artifactID1, domain.StatusActive, folderID1, 1)
	if len(outboxRows(t, pool)) != before || len(auditRows(t, pool)) != 0 {
		t.Fatal("a refused archive left effects")
	}
}

func TestArchiveWithAStaleArtifactConflicts(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	a, blobs := newSkillIn(t, artifactID1, "demo", folderID1, skillFiles("demo", "x"), false)
	createArtifact(t, r, a, blobs)
	f := loadFolder(t, r, "ops")
	stale := loadArtifact(t, r, artifactID1)
	elsewhere := loadArtifact(t, r, artifactID1)
	elsewhere.Archive(t1)
	mustOK(t, saveArtifact(r, elsewhere))
	before := len(outboxRows(t, pool))

	err := r.Folders.ArchiveWithContents(ctx, f, []*domain.Artifact{stale}, archiveEffects(f, stale))
	wantCode(t, err, domain.CodeVersionConflict, `skill "demo" was changed meanwhile; reload it and try again`)
	wantFolder(t, r, "ops", domain.FolderActive, 1)
	wantArtifact(t, r, artifactID1, domain.StatusArchived, folderID1, 2)
	if len(outboxRows(t, pool)) != before || len(auditRows(t, pool)) != 0 {
		t.Fatal("a refused archive left effects")
	}
}

// TestArchiveWithAnArtifactOfAnotherFolderConflicts: an artifact passed by mistake that belongs to
// another folder is a version conflict and nothing is written.
func TestArchiveWithAnArtifactOfAnotherFolderConflicts(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	createFolder(t, r, newFolder(t, folderID2, "docs"))
	a, blobs := newSkillIn(t, artifactID1, "demo", folderID2, skillFiles("demo", "x"), false)
	createArtifact(t, r, a, blobs)
	f := loadFolder(t, r, "ops")
	foreign := loadArtifact(t, r, artifactID1)
	before := len(outboxRows(t, pool))

	err := r.Folders.ArchiveWithContents(ctx, f, []*domain.Artifact{foreign}, archiveEffects(f, foreign))
	wantCode(t, err, domain.CodeVersionConflict, `skill "demo" was changed meanwhile; reload it and try again`)
	wantFolder(t, r, "ops", domain.FolderActive, 1)
	wantArtifact(t, r, artifactID1, domain.StatusActive, folderID2, 1)
	if len(outboxRows(t, pool)) != before || len(auditRows(t, pool)) != 0 {
		t.Fatal("a refused archive left effects")
	}
}

// TestArchivingAnArtifactInAnArchivedFolderIsAllowed: only a write whose result is active is
// refused in an archived folder. The folder is archived with plain SQL, leaving an active
// artifact behind (as data written before the folder lock existed could; Save refuses to do it).
func TestArchivingAnArtifactInAnArchivedFolderIsAllowed(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "ops"))
	a, blobs := newSkillIn(t, artifactID1, "demo", folderID1, skillFiles("demo", "x"), false)
	createArtifact(t, r, a, blobs)
	_, err0 := pool.Exec(ctx, `update artifacts.folders set status = 'archived' where id = $1::uuid`, folderID1)
	mustOK(t, err0)

	active := loadArtifact(t, r, artifactID1)
	c, blobs2 := buildContent(t, domain.KindSkill, skillFiles("demo", "two"))
	_, err := active.Submit(domain.SubmitParams{VersionID: versionID(nextVersion()), Content: c, BaseVersion: 1, Now: t1})
	mustOK(t, err)
	err = r.Artifacts.Save(ctx, active, blobs2, kernel.Effects{Events: active.PullEvents()})
	wantCode(t, err, domain.CodeArchived, `folder "ops" is archived`)

	archiving := loadArtifact(t, r, artifactID1)
	archiving.Archive(t1)
	mustOK(t, saveArtifact(r, archiving))
	wantArtifact(t, r, artifactID1, domain.StatusArchived, folderID1, 2)
}

// TestRaceNoArtifactEndsUpActiveInAnArchivedFolder runs an archive of a folder at once with a
// create in it, an unarchive in it and a move into it, many times: whatever wins, no artifact is
// left active in an archived folder, every loser fails with archived or version_conflict, and
// the lock order never deadlocks.
func TestRaceNoArtifactEndsUpActiveInAnArchivedFolder(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	ids := NewUUIDs()
	allowed := func(err error) error {
		if err == nil {
			return nil
		}
		if de, ok := kernel.AsDomainError(err); ok && (de.Code == domain.CodeArchived || de.Code == domain.CodeVersionConflict) {
			return nil
		}
		return err
	}
	for round := range 25 {
		folderID := ids.New()
		slug := fmt.Sprintf("race-%d", round)
		createFolder(t, r, newFolder(t, folderID, slug))
		resident, blobs := newSkillIn(t, ids.New(), slug+"-resident", folderID, skillFiles(slug+"-resident", "x"), false)
		createArtifact(t, r, resident, blobs)
		sleeper, blobs := newSkillIn(t, ids.New(), slug+"-sleeper", folderID, skillFiles(slug+"-sleeper", "x"), false)
		createArtifact(t, r, sleeper, blobs)
		sleeper = loadArtifact(t, r, sleeper.ID())
		sleeper.Archive(t0)
		mustOK(t, saveArtifact(r, sleeper))
		mover, blobs := newSkill(t, ids.New(), slug+"-mover", skillFiles(slug+"-mover", "x"), false)
		createArtifact(t, r, mover, blobs)
		newcomer, newcomerBlobs := newSkillIn(t, ids.New(), slug+"-newcomer", folderID, skillFiles(slug+"-newcomer", "x"), false)

		f := loadFolder(t, r, slug)
		inFolder, err := r.Artifacts.ListInFolder(ctx, folderID)
		mustOK(t, err)
		var toArchive []*domain.Artifact
		for _, a := range inFolder {
			if a.Status() == domain.StatusActive {
				toArchive = append(toArchive, a)
			}
		}
		eff := archiveEffects(f, toArchive...)
		waking := loadArtifact(t, r, sleeper.ID())
		waking.Unarchive(t1)
		moving := loadArtifact(t, r, mover.ID())
		_, err = moving.MoveTo(folderID, slug, t1)
		mustOK(t, err)

		errs := make([]error, 4)
		gate(
			func() { errs[0] = r.Folders.ArchiveWithContents(ctx, f, toArchive, eff) },
			func() {
				errs[1] = r.Artifacts.Create(ctx, newcomer, newcomerBlobs, kernel.Effects{Events: newcomer.PullEvents()})
			},
			func() { errs[2] = saveArtifact(r, waking) },
			func() { errs[3] = saveArtifact(r, moving) },
		)
		for i, err := range errs {
			if err := allowed(err); err != nil {
				t.Fatalf("round %d, write %d: %v", round, i, err)
			}
		}
		if n := count(t, pool, `select count(*) from artifacts.artifacts a join artifacts.folders f on f.id = a.folder_id
          where a.status = 'active' and f.status = 'archived'`); n != 0 {
			t.Fatalf("round %d: %d artifacts are active in an archived folder (errors %v)", round, n, errs)
		}
	}
}
