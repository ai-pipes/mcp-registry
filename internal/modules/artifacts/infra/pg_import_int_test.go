//go:build integration

package infra

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	importedID1 = "61000000-0000-4000-8000-000000000001"
	importedID2 = "61000000-0000-4000-8000-000000000002"
	folderID9   = "62000000-0000-4000-8000-000000000009"
)

// Times with microseconds, as the source stores them.
var (
	importT0 = time.Date(2025, 3, 1, 9, 0, 0, 123456000, time.UTC)
	importT1 = time.Date(2025, 3, 2, 9, 0, 0, 234567000, time.UTC)
	importT2 = time.Date(2025, 3, 3, 9, 0, 0, 345678000, time.UTC)
	importT3 = time.Date(2025, 3, 4, 9, 0, 0, 456789000, time.UTC)
)

// importedVersion is version n of an imported skill, by the user authorID or, when authorID is
// "", by the recorded name.
func importedVersion(t *testing.T, slug string, n int, body, authorID string, recorded *string, at time.Time) (domain.ImportedVersion, map[string][]byte) {
	t.Helper()
	spec, err := domain.SpecFor(domain.KindSkill)
	mustOK(t, err)
	msg := "version message"
	files := []app.FileInput{{Path: "SKILL.md", Bytes: skillMD(slug, body)}, {Path: "assets/logo.png", Bytes: pngBytes}}
	c, blobs, err := app.BuildContent(contentDeps(), spec, files, authorID, &msg)
	mustOK(t, err)
	return domain.ImportedVersion{ID: versionID(nextVersion()), Number: n, Content: c, RecordedAuthor: recorded, CreatedAt: at}, blobs
}

// importedSkill is a skill of 3 versions as skills-registry stored it: v1 by the recorded name
// "admin", v2 and v3 by authorA, v3 restores v1 at a commit, the source synced at v2.
func importedSkill(t *testing.T, id, slug, folderID string, status domain.Status) (*domain.Artifact, []domain.Version, map[string][]byte) {
	t.Helper()
	admin := "admin"
	blobs := map[string][]byte{}
	var versions []domain.ImportedVersion
	for i, at := range []time.Time{importT1, importT2, importT3} {
		author, recorded := authorA, (*string)(nil)
		if i == 0 {
			author, recorded = "", &admin
		}
		v, b := importedVersion(t, slug, i+1, "body "+string(rune('a'+i)), author, recorded, at)
		for h, bytes := range b {
			blobs[h] = bytes
		}
		versions = append(versions, v)
	}
	one, commit := 1, commitA
	versions[2].RestoredFrom, versions[2].SourceCommit = &one, &commit
	a, history, err := domain.ImportArtifact(domain.ImportParams{
		ID: id, Kind: domain.KindSkill, Slug: slug, FolderID: folderID, Status: status,
		Source:   &domain.Source{SourceRef: domain.SourceRef{Host: "github.com", Repo: "acme/skills", Path: "skills/" + slug}, SyncedVersion: 2},
		Versions: versions, CreatedAt: importT0, UpdatedAt: importT3,
	})
	mustOK(t, err)
	return a, history, blobs
}

func importEffects(a *domain.Artifact) kernel.Effects {
	target := string(a.Kind()) + ":" + a.Slug()
	return kernel.Effects{Events: a.PullEvents(), Audit: []kernel.AuditEntry{{Action: "artifact.import", Target: &target}}}
}

func importInto(r Repos, a *domain.Artifact, history []domain.Version, blobs map[string][]byte) error {
	return r.Imports.Import(context.Background(), a, history, a.State().CreatedAt, blobs, importEffects(a))
}

// rowCounts is the number of rows of every table an import writes.
func rowCounts(t *testing.T, pool *pgxpool.Pool) [6]int {
	t.Helper()
	var out [6]int
	for i, table := range []string{"artifacts.artifacts", "artifacts.versions", "artifacts.version_files", "artifacts.sources", "platform.outbox", "platform.audit_log"} {
		out[i] = count(t, pool, `select count(*)::int from `+table)
	}
	return out
}

func TestImportStoresTheHistoryAsGiven(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, history, blobs := importedSkill(t, importedID1, "imported-skill", GeneralFolderID, domain.StatusArchived)
	mustOK(t, importInto(r, a, history, blobs))

	got := loadArtifact(t, r, importedID1)
	if got.CurrentNumber() != 3 || got.Status() != domain.StatusArchived || got.Source() == nil || got.Source().SyncedVersion != 2 ||
		got.Pending() != nil || got.LoadedRevision() != 1 || !got.State().CreatedAt.Equal(importT0) || !got.State().UpdatedAt.Equal(importT3) {
		t.Fatalf("stored artifact: %+v", got.State())
	}
	var created time.Time
	mustOK(t, pool.QueryRow(ctx, `select created_at from artifacts.artifacts where id = $1::uuid`, importedID1).Scan(&created))
	if !created.Equal(importT0) {
		t.Fatalf("created_at = %v, want %v", created, importT0)
	}

	stored, err := r.Artifacts.History(ctx, importedID1)
	mustOK(t, err)
	if len(stored) != 3 {
		t.Fatalf("history: %d versions", len(stored))
	}
	for i, v := range stored {
		want := history[i]
		if v.Number != i+1 || !v.CreatedAt.Equal(want.CreatedAt) || v.PublishedAt == nil || !v.PublishedAt.Equal(want.CreatedAt) {
			t.Fatalf("version %d: number %d, created %v, published %v", i+1, v.Number, v.CreatedAt, v.PublishedAt)
		}
	}
	if stored[0].AuthorID != "" || stored[0].RecordedAuthor == nil || *stored[0].RecordedAuthor != "admin" {
		t.Fatalf("v1 author: %q, %v", stored[0].AuthorID, stored[0].RecordedAuthor)
	}
	if stored[1].AuthorID != authorA || stored[1].RecordedAuthor != nil {
		t.Fatalf("v2 author: %q, %v", stored[1].AuthorID, stored[1].RecordedAuthor)
	}
	// Every version reads back as the domain built it from its files: the name, description and
	// fields the entry file yields, the whole manifest, the authors, restore and commit.
	for i := range history {
		want := history[i]
		asStoredVersion(t, domain.KindSkill, &want)
		if !reflect.DeepEqual(stored[i], want) {
			t.Fatalf("version %d:\n got %+v\nwant %+v", i+1, stored[i], want)
		}
	}
	if len(stored[0].Manifest.Entries()) != 2 {
		t.Fatalf("v1 manifest: %+v", stored[0].Manifest.Entries())
	}

	events := outboxRows(t, pool)
	if len(events) != 1 || events[0].Type != domain.EventVersionPublished || events[0].Payload["version"] != float64(3) {
		t.Fatalf("outbox: %+v", events)
	}
	audit := auditRows(t, pool)
	if len(audit) != 1 || audit[0].Action != "artifact.import" || audit[0].ActorID != nil {
		t.Fatalf("audit: %+v", audit)
	}
}

func TestImportOfATakenIdOrSlugIsExists(t *testing.T) {
	pool, r := setup(t)
	a, history, blobs := importedSkill(t, importedID1, "imported-skill", GeneralFolderID, domain.StatusActive)
	mustOK(t, importInto(r, a, history, blobs))
	before := rowCounts(t, pool)

	again, history2, blobs2 := importedSkill(t, importedID1, "other-skill", GeneralFolderID, domain.StatusActive)
	wantCode(t, importInto(r, again, history2, blobs2), domain.CodeExists, `skill id "`+importedID1+`" already exists`)
	if after := rowCounts(t, pool); after != before {
		t.Fatalf("rows after a taken id: %v, before %v", after, before)
	}

	sameSlug, history3, blobs3 := importedSkill(t, importedID2, "imported-skill", GeneralFolderID, domain.StatusActive)
	wantCode(t, importInto(r, sameSlug, history3, blobs3), domain.CodeExists, `skill "imported-skill" already exists`)
	if after := rowCounts(t, pool); after != before {
		t.Fatalf("rows after a taken slug: %v, before %v", after, before)
	}
}

func TestImportRollsBackWithItsEffects(t *testing.T) {
	pool, _ := setup(t)
	boom := errors.New("boom")
	failing := &pgArtifacts{pool: pool, afterEvents: func() error { return boom }}
	a, history, blobs := importedSkill(t, importedID1, "imported-skill", GeneralFolderID, domain.StatusActive)
	if err := failing.Import(context.Background(), a, history, a.State().CreatedAt, blobs, importEffects(a)); !errors.Is(err, boom) {
		t.Fatalf("import = %v, want boom", err)
	}
	if n := rowCounts(t, pool); n != [6]int{} {
		t.Fatalf("rows after a rolled back import: %v", n)
	}
}

func TestImportIntoAnArchivedFolder(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	f, err := domain.ImportFolder(domain.FolderState{ID: folderID9, Slug: "old-team", Name: "Old team", Description: "the old team", Status: domain.FolderArchived, CreatedAt: importT0, UpdatedAt: importT0})
	mustOK(t, err)
	mustOK(t, r.Folders.Create(ctx, f, kernel.Effects{}))

	archived, history, blobs := importedSkill(t, importedID1, "archived-skill", folderID9, domain.StatusArchived)
	mustOK(t, importInto(r, archived, history, blobs))
	if got := loadArtifact(t, r, importedID1); got.FolderID() != folderID9 || got.Status() != domain.StatusArchived {
		t.Fatalf("stored: %+v", got.State())
	}

	active, history2, blobs2 := importedSkill(t, importedID2, "active-skill", folderID9, domain.StatusActive)
	wantCode(t, importInto(r, active, history2, blobs2), domain.CodeArchived, `folder "old-team" is archived`)
	if got, err := r.Artifacts.FindByID(ctx, importedID2); err != nil || got != nil {
		t.Fatalf("refused import stored: %v, %v", got, err)
	}
}

func TestVersionsAuthorCheck(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "body"), false)
	createArtifact(t, r, a, blobs)
	for _, tc := range []struct {
		name     string
		authorID *string
		recorded *string
	}{
		{"both", ptr(authorA), ptr("admin")},
		{"neither", nil, nil},
	} {
		_, err := pool.Exec(ctx, `insert into artifacts.versions (id, artifact_id, number, state, base_version, name, description,
          fields, author_id, author_name, created_at, published_at)
          values ($1::uuid, $2::uuid, 2, 'published', 1, 'demo', 'About demo', '{}', $3::uuid, $4, now(), now())`,
			versionID(nextVersion()), artifactID1, tc.authorID, tc.recorded)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "versions_author_check" {
			t.Fatalf("%s: %v, want the versions_author_check violation", tc.name, err)
		}
	}
}

func ptr(s string) *string { return &s }
