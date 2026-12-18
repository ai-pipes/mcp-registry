//go:build integration

package infra

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	folderID1 = "10000000-0000-4000-8000-000000000001"
	folderID2 = "10000000-0000-4000-8000-000000000002"
	folderID3 = "10000000-0000-4000-8000-000000000003"
	leadUser  = "33333333-3333-4333-8333-333333333333"
)

func newFolder(t *testing.T, id, slug string) *domain.Folder {
	t.Helper()
	f, err := domain.NewFolder(domain.NewFolderParams{ID: id, Slug: slug, Name: "Name of " + slug, Description: "About " + slug, Now: t0})
	mustOK(t, err)
	return f
}

func createFolder(t *testing.T, r Repos, f *domain.Folder) {
	t.Helper()
	mustOK(t, r.Folders.Create(context.Background(), f, kernel.Effects{Events: f.PullEvents()}))
}

func loadFolder(t *testing.T, r Repos, slug string) *domain.Folder {
	t.Helper()
	f, err := r.Folders.FindBySlug(context.Background(), slug)
	if err != nil || f == nil {
		t.Fatalf("FindBySlug(%s) = %v, %v", slug, f, err)
	}
	return f
}

func folderCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	mustOK(t, pool.QueryRow(context.Background(), `select count(*) from artifacts.folders`).Scan(&n))
	return n
}

func TestTheGeneralFolderIsSeeded(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	f, err := r.Folders.FindBySlug(ctx, "general")
	mustOK(t, err)
	if f == nil || f.ID() != GeneralFolderID || f.Slug() != "general" || f.Name() != "General" ||
		f.Description() != "General skills without a specific topic" || f.Status() != domain.FolderActive ||
		f.HasOwnPolicy() || f.LoadedRevision() != 1 {
		t.Fatalf("general folder = %+v", f)
	}
	byID, err := r.Folders.FindByID(ctx, GeneralFolderID)
	mustOK(t, err)
	if byID == nil || byID.Slug() != "general" {
		t.Fatalf("FindByID = %+v", byID)
	}
}

func TestFolderFindReturnsNilWhenAbsent(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	if f, err := r.Folders.FindBySlug(ctx, "nope"); f != nil || err != nil {
		t.Fatalf("FindBySlug = %v, %v", f, err)
	}
	for _, id := range []string{folderID1, "not-a-uuid", ""} {
		if f, err := r.Folders.FindByID(ctx, id); f != nil || err != nil {
			t.Fatalf("FindByID(%q) = %v, %v", id, f, err)
		}
	}
}

func TestFolderCreateStoresEveryFieldAtRevisionOne(t *testing.T) {
	pool, r := setup(t)
	f := newFolder(t, folderID1, "docs")
	mustOK(t, r.Folders.Create(context.Background(), f, kernel.Effects{Audit: []kernel.AuditEntry{auditEntry("folder.create", "docs")}}))
	got := loadFolder(t, r, "docs")
	want := f.State()
	want.Revision = 1
	if !reflect.DeepEqual(got.State(), want) {
		t.Fatalf("stored %+v, want %+v", got.State(), want)
	}
	if got.State().CreatedAt.Location() != time.UTC {
		t.Fatalf("created at is not UTC: %v", got.State().CreatedAt)
	}
	if a := auditRows(t, pool); len(a) != 1 || a[0].Action != "folder.create" {
		t.Fatalf("audit = %+v", a)
	}
}

func TestFolderRoundTripsItsPolicy(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "docs"))
	f := loadFolder(t, r, "docs")
	policy := domain.Policy{
		Visibility: kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"dev"}},
		Publishers: kernel.Access{Kind: kernel.AccessAll},
		Review:     domain.ReviewRequired,
		Reviewers:  kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"leads"}, Users: []string{leadUser}},
	}
	changed, err := f.SetPolicy(policy, t1)
	mustOK(t, err)
	if !changed {
		t.Fatal("SetPolicy did not change the folder")
	}
	mustOK(t, r.Folders.Save(ctx, f, kernel.Effects{Events: f.PullEvents()}))

	got := loadFolder(t, r, "docs")
	if !got.HasOwnPolicy() || !reflect.DeepEqual(got.Policy(), policy) || got.LoadedRevision() != 2 || !got.State().UpdatedAt.Equal(t1) {
		t.Fatalf("reloaded policy = %+v (own %v), revision %d", got.Policy(), got.HasOwnPolicy(), got.LoadedRevision())
	}
	if rows := outboxRows(t, pool); len(rows) != 1 || rows[0].Type != domain.EventFolderPolicyChanged || rows[0].Payload["folderId"] != folderID1 {
		t.Fatalf("outbox = %+v", rows)
	}

	if !got.ClearPolicy(t1) {
		t.Fatal("ClearPolicy did not change the folder")
	}
	mustOK(t, r.Folders.Save(ctx, got, kernel.Effects{Events: got.PullEvents()}))
	cleared := loadFolder(t, r, "docs")
	if cleared.HasOwnPolicy() || cleared.LoadedRevision() != 3 {
		t.Fatalf("after ClearPolicy: own %v, revision %d", cleared.HasOwnPolicy(), cleared.LoadedRevision())
	}
	var isNull bool
	mustOK(t, pool.QueryRow(ctx, `select policy is null from artifacts.folders where id = $1`, folderID1).Scan(&isNull))
	if !isNull {
		t.Fatal("a cleared policy is stored as something other than SQL null")
	}
}

func TestFolderSaveStoresNameDescriptionAndStatus(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "docs"))
	f := loadFolder(t, r, "docs")
	_, err := f.Edit("Documents", "Everything written", t1)
	mustOK(t, err)
	mustOK(t, r.Folders.Save(ctx, f, kernel.Effects{Events: f.PullEvents()}))
	got := loadFolder(t, r, "docs")
	if got.Name() != "Documents" || got.Description() != "Everything written" || got.Status() != domain.FolderActive ||
		!got.State().CreatedAt.Equal(t0) || !got.State().UpdatedAt.Equal(t1) {
		t.Fatalf("saved %+v", got.State())
	}
}

// Archiving a folder takes its artifacts with it (ArchiveWithContents); Save alone would leave
// them active in an archived folder, so it refuses the change. Nothing is written.
func TestFolderSaveRefusesToArchiveAnActiveFolder(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "docs"))
	f := loadFolder(t, r, "docs")
	f.Archive(t1)
	err := r.Folders.Save(ctx, f, kernel.Effects{Events: f.PullEvents()})
	if err == nil || !strings.Contains(err.Error(), "ArchiveWithContents") {
		t.Fatalf("err = %v", err)
	}
	if _, isDomain := kernel.AsDomainError(err); isDomain {
		t.Fatalf("want an internal error, got %v", err)
	}
	if got := loadFolder(t, r, "docs"); got.Status() != domain.FolderActive || got.LoadedRevision() != 1 {
		t.Fatalf("stored %+v at revision %d", got.State(), got.LoadedRevision())
	}
	if rows := outboxRows(t, pool); len(rows) != 0 {
		t.Fatalf("outbox = %+v", rows)
	}
}

func TestFolderCreateOfATakenSlugIsExistsAndWritesNothing(t *testing.T) {
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "docs"))
	outboxBefore, auditBefore := len(outboxRows(t, pool)), len(auditRows(t, pool))

	dup := newFolder(t, folderID2, "docs")
	err := r.Folders.Create(context.Background(), dup, kernel.Effects{
		Events: []kernel.Event{{Type: domain.EventFolderPolicyChanged, Payload: map[string]any{"folderId": folderID2}}},
		Audit:  []kernel.AuditEntry{auditEntry("folder.create", "docs")},
	})
	wantCode(t, err, domain.CodeExists, `folder "docs" already exists`)
	if len(outboxRows(t, pool)) != outboxBefore || len(auditRows(t, pool)) != auditBefore {
		t.Fatal("a refused create wrote an event or an audit record")
	}
	if folderCount(t, pool) != 2 { // general and docs
		t.Fatalf("folders = %d", folderCount(t, pool))
	}
}

func TestFolderCreateOfATakenIDIsAnInternalError(t *testing.T) {
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "docs"))
	err := r.Folders.Create(context.Background(), newFolder(t, folderID1, "other"), kernel.Effects{})
	if err == nil {
		t.Fatal("a duplicate id was accepted")
	}
	if _, ok := kernel.AsDomainError(err); ok {
		t.Fatalf("a duplicate id is a domain error: %v", err)
	}
	if folderCount(t, pool) != 2 {
		t.Fatalf("folders = %d", folderCount(t, pool))
	}
}

func TestFolderSaveIsCompareAndSet(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "docs"))
	first, second := loadFolder(t, r, "docs"), loadFolder(t, r, "docs")
	_, err := first.Edit("First", "From the first", t1)
	mustOK(t, err)
	mustOK(t, r.Folders.Save(ctx, first, kernel.Effects{}))

	_, err = second.Edit("Second", "From the second", t1)
	mustOK(t, err)
	second.Archive(t1)
	outboxBefore, auditBefore := len(outboxRows(t, pool)), len(auditRows(t, pool))
	err = r.Folders.Save(ctx, second, kernel.Effects{Events: second.PullEvents(), Audit: []kernel.AuditEntry{auditEntry("folder.archive", "docs")}})
	wantCode(t, err, domain.CodeVersionConflict, "")
	got := loadFolder(t, r, "docs")
	if got.Name() != "First" || got.Status() != domain.FolderActive || got.LoadedRevision() != 2 {
		t.Fatalf("after the refused save: %+v", got.State())
	}
	if len(outboxRows(t, pool)) != outboxBefore || len(auditRows(t, pool)) != auditBefore {
		t.Fatal("a refused save wrote an event or an audit record")
	}

	ghost := domain.RehydrateFolder(domain.FolderState{
		ID: folderID3, Slug: "ghost", Name: "Ghost", Description: "Not stored", Status: domain.FolderActive,
		Revision: 1, CreatedAt: t0, UpdatedAt: t0,
	})
	wantCode(t, r.Folders.Save(ctx, ghost, kernel.Effects{}), domain.CodeNotFound, "")
}

func TestTwoFolderSavesAtOneRevisionExactlyOneWins(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "docs"))
	for round := range 10 {
		a, b := loadFolder(t, r, "docs"), loadFolder(t, r, "docs")
		_, err := a.Edit("From a", "a", t1)
		mustOK(t, err)
		_, err = b.Edit("From b", "b", t1)
		mustOK(t, err)
		var errA, errB error
		gate(func() { errA = r.Folders.Save(ctx, a, kernel.Effects{}) }, func() { errB = r.Folders.Save(ctx, b, kernel.Effects{}) })
		if (errA == nil) == (errB == nil) {
			t.Fatalf("round %d: errors %v / %v: exactly one must succeed", round, errA, errB)
		}
		loser := errA
		if loser == nil {
			loser = errB
		}
		wantCode(t, loser, domain.CodeVersionConflict, "")
	}
}

func TestFolderListIsOrderedBySlug(t *testing.T) {
	_, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "zeta"))
	createFolder(t, r, newFolder(t, folderID2, "alpha"))
	createFolder(t, r, newFolder(t, folderID3, "mid"))
	list, err := r.Folders.List(context.Background())
	mustOK(t, err)
	slugs := []string{}
	for _, f := range list {
		slugs = append(slugs, f.Slug())
	}
	if !slices.Equal(slugs, []string{"alpha", "general", "mid", "zeta"}) {
		t.Fatalf("slugs = %v", slugs)
	}
}

func TestFolderEffectsRollBackWithTheChange(t *testing.T) {
	ctx := context.Background()
	pool, _ := setup(t)
	boom := errors.New("boom")
	failing := &pgFolders{pool: pool, afterEvents: func() error { return boom }}
	f := newFolder(t, folderID1, "docs")
	err := failing.Create(ctx, f, kernel.Effects{
		Events: []kernel.Event{{Type: domain.EventFolderPolicyChanged, Payload: map[string]any{"folderId": folderID1}}},
		Audit:  []kernel.AuditEntry{auditEntry("folder.create", "docs")},
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if folderCount(t, pool) != 1 || len(outboxRows(t, pool)) != 0 || len(auditRows(t, pool)) != 0 {
		t.Fatal("a failed create left a folder, an event or an audit record")
	}

	plain := &pgFolders{pool: pool}
	err = plain.Create(ctx, f, kernel.Effects{Events: []kernel.Event{{Type: "x.unlisted", Payload: map[string]any{}}}})
	if err == nil {
		t.Fatal("an unlisted event type was accepted")
	}
	if _, ok := kernel.AsDomainError(err); ok {
		t.Fatalf("an unlisted event type is a domain error: %v", err)
	}
	if folderCount(t, pool) != 1 || len(outboxRows(t, pool)) != 0 {
		t.Fatal("an unlisted event type left a folder or an event")
	}

	mustOK(t, plain.Create(ctx, f, kernel.Effects{}))
	stored, err := plain.FindBySlug(ctx, "docs")
	mustOK(t, err)
	_, err = stored.Edit("Changed", "Changed", t1)
	mustOK(t, err)
	failingSave := &pgFolders{pool: pool, afterEvents: func() error { return boom }}
	if err := failingSave.Save(ctx, stored, kernel.Effects{Events: []kernel.Event{{Type: domain.EventFolderArchived, Payload: map[string]any{"folderId": folderID1}}}}); !errors.Is(err, boom) {
		t.Fatalf("save err = %v, want boom", err)
	}
	again, err := plain.FindBySlug(ctx, "docs")
	mustOK(t, err)
	if again.Name() != "Name of docs" || again.LoadedRevision() != 1 || len(outboxRows(t, pool)) != 0 {
		t.Fatalf("a failed save changed the folder: %+v", again.State())
	}
}
