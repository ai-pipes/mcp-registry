//go:build integration

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// tsMigrationsDir holds skills-registry's own migration files, copied byte for byte (see SOURCE).
const tsMigrationsDir = "testdata/skills-registry/migrations"

// The standard fixture's ids.
const (
	tsGeneralID  = "00000000-0000-4000-8000-000000000001" // seeded by skills-registry's 0006
	tsDevopsID   = "7a000000-0000-4000-8000-000000000001"
	tsOldID      = "7a000000-0000-4000-8000-000000000002"
	tsAliceID    = "7b000000-0000-4000-8000-000000000001"
	tsAdminID    = "7b000000-0000-4000-8000-000000000002"
	tsBobID      = "7b000000-0000-4000-8000-000000000003"
	tsDeployID   = "7c000000-0000-4000-8000-000000000001"
	tsLegacyID   = "7c000000-0000-4000-8000-000000000002"
	tsReviewerID = "7d000000-0000-4000-8000-000000000001"
)

// The standard fixture's file contents.
const (
	tsDeploySkillV1 = "---\nname: deploy\ndescription: Deploy the service\n---\n# Deploy\n\nRun scripts/run.sh.\n"
	tsDeploySkillV2 = "---\nname: deploy\ndescription: Deploy the service\n---\n# Deploy\n\nRun scripts/run.sh twice.\n"
	tsDeployRun     = "#!/bin/sh\necho deploy\n"
	tsLegacySkill   = "---\nname: legacy\ndescription: An old skill\n---\n# Legacy\n"
	tsReviewerV1    = "---\nname: reviewer\ndescription: Reviews changes\nmodel: inherit\nskills:\n  - deploy\n---\nReview the change.\n"
	tsReviewerV2    = "---\nname: reviewer\ndescription: Reviews changes\ntools: [Read, Grep]\nmodel: sonnet\nskills:\n  - deploy\n---\nReview the change carefully.\n"
)

// tsDeployImage is a binary file: its bytes include 0x00 and 0xff.
var tsDeployImage = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff, 0x00, 0xfe, 0x7f}

// tsFixture is what seedStandard inserted: the snapshot a reader must return and every blob by hash.
type tsFixture struct {
	Snapshot tsSnapshot
	Blobs    map[string][]byte
}

// startTS gives the test an empty database with skills-registry's twelve migrations applied as
// its runner applies them: each file in its own transaction, its name recorded in
// platform.schema_migrations. It returns the database's URL and a pool on it.
func startTS(t *testing.T) (url string, pool *pgxpool.Pool) {
	t.Helper()
	url = pgtest.StartURL(t)
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)

	dir := os.DirFS(tsMigrationsDir)
	entries, err := fs.ReadDir(dir, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if !slices.Equal(names, tsMigrations) {
		t.Fatalf("copied migrations %v, tsMigrations %v", names, tsMigrations)
	}

	ctx := context.Background()
	if _, err := pool.Exec(ctx, `create schema if not exists platform;
      create table if not exists platform.schema_migrations (name text primary key, applied_at timestamptz not null default now())`); err != nil {
		t.Fatalf("runner table: %v", err)
	}
	for _, name := range names {
		text, err := fs.ReadFile(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(text)); err != nil {
			t.Fatalf("migration %s: %v", name, err)
		}
		if _, err := tx.Exec(ctx, `insert into platform.schema_migrations (name) values ($1)`, name); err != nil {
			t.Fatalf("record %s: %v", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit %s: %v", name, err)
		}
	}
	return url, pool
}

func tsHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func strPtr(s string) *string { return &s }

func intPtr(n int) *int { return &n }

// seedStandard inserts the standard fixture (users, folders, two skills, one subagent) into a
// database made by startTS and returns it.
func seedStandard(t *testing.T, pool *pgxpool.Pool) tsFixture {
	t.Helper()
	ctx := context.Background()
	base := time.Date(2026, 11, 1, 10, 0, 0, 123456000, time.UTC)
	step := 0
	at := func() time.Time {
		v := base.Add(time.Duration(step) * time.Hour)
		step++
		return v
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v\n%s", err, sql)
		}
	}
	fx := tsFixture{Snapshot: tsSnapshot{Users: map[string]tsUser{}}, Blobs: map[string][]byte{}}
	blob := func(b []byte) string {
		h := tsHash(b)
		if _, ok := fx.Blobs[h]; !ok {
			fx.Blobs[h] = b
			exec(`insert into catalog.blobs (hash, bytes, size) values ($1, $2, $3)`, h, b, len(b))
		}
		return h
	}

	// Users.
	users := []tsUser{
		{ID: tsAliceID, Login: "alice", OIDCIss: strPtr("https://idp.example.test/"), OIDCSub: strPtr("sub-alice")},
		{ID: tsAdminID, Login: "admin"},
		{ID: tsBobID, Login: "bob", OIDCIss: strPtr("https://other-idp.test"), OIDCSub: strPtr("sub-bob")},
	}
	for _, u := range users {
		role, password := "member", (*string)(nil)
		if u.Login == "admin" {
			role, password = "admin", strPtr("$argon2id$fixture")
		}
		exec(`insert into identity.users (id, login, password_hash, role, oidc_iss, oidc_sub, created_at) values ($1, $2, $3, $4, $5, $6, $7)`,
			u.ID, u.Login, password, role, u.OIDCIss, u.OIDCSub, at())
		fx.Snapshot.Users[u.ID] = u
	}

	// Folders: general keeps the name and description its migrations gave it.
	general := tsFolder{ID: tsGeneralID, Slug: "general", Name: "General", Description: "General skills without a specific topic", Status: "active", CreatedAt: at(), UpdatedAt: at()}
	exec(`update catalog.folders set created_at = $2, updated_at = $3 where id = $1`, general.ID, general.CreatedAt, general.UpdatedAt)
	devops := tsFolder{ID: tsDevopsID, Slug: "devops", Name: "DevOps", Description: "Deploys and pipelines", Status: "active", CreatedAt: at(), UpdatedAt: at()}
	old := tsFolder{ID: tsOldID, Slug: "old", Name: "Old", Description: "Retired skills", Status: "archived", CreatedAt: at(), UpdatedAt: at()}
	for _, f := range []tsFolder{devops, old} {
		exec(`insert into catalog.folders (id, slug, name, description, status, created_at, updated_at) values ($1, $2, $3, $4, $5, $6, $7)`,
			f.ID, f.Slug, f.Name, f.Description, f.Status, f.CreatedAt, f.UpdatedAt)
	}
	fx.Snapshot.Folders = []tsFolder{devops, general, old} // by slug

	// Skills.
	type file struct {
		path  string
		bytes []byte
	}
	addSkillVersion := func(a *tsArtifact, v tsVersion, name, description string, files []file) {
		t.Helper()
		exec(`insert into catalog.skill_versions (skill_id, number, name, description, author_id, message, created_at, restored_from, source_commit)
          values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			a.ID, v.Number, name, description, v.AuthorID, v.Message, v.CreatedAt, v.RestoredFrom, v.SourceCommit)
		v.Derived = artifacts.ImportDerived{Name: name, Description: description}
		for _, f := range files {
			h := blob(f.bytes)
			exec(`insert into catalog.version_files (skill_id, number, path, hash, size, "binary") values ($1, $2, $3, $4, $5, $6)`,
				a.ID, v.Number, f.path, h, len(f.bytes), f.path == "img.png")
			v.Files = append(v.Files, tsFile{Path: f.path, SHA256: h, Size: int64(len(f.bytes))})
		}
		sort.Slice(v.Files, func(i, j int) bool { return v.Files[i].Path < v.Files[j].Path })
		a.Versions = append(a.Versions, v)
	}
	insertSkill := func(a tsArtifact) {
		exec(`insert into catalog.skills (id, slug, status, current_version, folder_id, created_at, updated_at) values ($1, $2, $3, $4, $5, $6, $7)`,
			a.ID, a.Slug, a.Status, a.CurrentVersion, a.FolderID, a.CreatedAt, a.UpdatedAt)
		if s := a.Source; s != nil {
			exec(`insert into catalog.skill_sources (skill_id, host, repo, path, ref, synced_version) values ($1, $2, $3, $4, $5, $6)`,
				a.ID, s.Host, s.Repo, s.Path, s.Ref, s.SyncedVersion)
		}
	}

	deploy := tsArtifact{
		ID: tsDeployID, Slug: "deploy", FolderID: tsDevopsID, Status: "active", CurrentVersion: 3, CreatedAt: at(), UpdatedAt: at(),
		Source: &tsSourceRef{Host: "github.com", Repo: "acme/skills", Path: "deploy", SyncedVersion: 2},
	}
	insertSkill(deploy)
	v1Files := []file{{"SKILL.md", []byte(tsDeploySkillV1)}, {"scripts/run.sh", []byte(tsDeployRun)}, {"img.png", tsDeployImage}}
	addSkillVersion(&deploy, tsVersion{Number: 1, AuthorID: tsAliceID, CreatedAt: at()}, "deploy", "Deploy the service", v1Files)
	addSkillVersion(&deploy, tsVersion{Number: 2, AuthorID: tsAdminID, Message: strPtr("tune"), SourceCommit: strPtr(strings.Repeat("a", 40)), CreatedAt: at()},
		"deploy", "Deploy the service", []file{{"SKILL.md", []byte(tsDeploySkillV2)}, {"scripts/run.sh", []byte(tsDeployRun)}})
	addSkillVersion(&deploy, tsVersion{Number: 3, AuthorID: tsAliceID, RestoredFrom: intPtr(1), CreatedAt: at()}, "deploy", "Deploy the service", v1Files)

	legacy := tsArtifact{ID: tsLegacyID, Slug: "legacy", FolderID: tsOldID, Status: "archived", CurrentVersion: 1, CreatedAt: at(), UpdatedAt: at()}
	insertSkill(legacy)
	addSkillVersion(&legacy, tsVersion{Number: 1, AuthorID: tsBobID, CreatedAt: at()}, "legacy", "An old skill", []file{{"SKILL.md", []byte(tsLegacySkill)}})
	fx.Snapshot.Skills = []tsArtifact{deploy, legacy}

	// The subagent.
	reviewer := tsArtifact{ID: tsReviewerID, Slug: "reviewer", FolderID: tsGeneralID, Status: "active", CurrentVersion: 2, CreatedAt: at(), UpdatedAt: at()}
	exec(`insert into catalog.subagents (id, slug, folder_id, status, current_version, created_at, updated_at) values ($1, $2, $3, $4, $5, $6, $7)`,
		reviewer.ID, reviewer.Slug, reviewer.FolderID, reviewer.Status, reviewer.CurrentVersion, reviewer.CreatedAt, reviewer.UpdatedAt)
	addSubagentVersion := func(v tsVersion, content string, tools []string, model string) {
		t.Helper()
		h := blob([]byte(content))
		exec(`insert into catalog.subagent_versions (subagent_id, number, name, description, tools, model, skills, content_hash, size, author_id, message, created_at, restored_from)
          values ($1, $2, 'reviewer', 'Reviews changes', $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			reviewer.ID, v.Number, tools, model, []string{"deploy"}, h, len(content), v.AuthorID, v.Message, v.CreatedAt, v.RestoredFrom)
		v.Files = []tsFile{{Path: "SUBAGENT.md", SHA256: h, Size: int64(len(content))}}
		v.Derived = artifacts.ImportDerived{Name: "reviewer", Description: "Reviews changes", Tools: tools, Model: model, Skills: []string{"deploy"}}
		reviewer.Versions = append(reviewer.Versions, v)
	}
	addSubagentVersion(tsVersion{Number: 1, AuthorID: tsAliceID, CreatedAt: at()}, tsReviewerV1, nil, "inherit")
	addSubagentVersion(tsVersion{Number: 2, AuthorID: tsAdminID, Message: strPtr("narrow the tools"), CreatedAt: at()}, tsReviewerV2, []string{"Read", "Grep"}, "sonnet")
	fx.Snapshot.Subagents = []tsArtifact{reviewer}
	return fx
}
