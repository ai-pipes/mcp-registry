//go:build integration

package app

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	artapp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	artdomain "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	artinfra "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/modules/search"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

const (
	artifactVectorsOf = `select count(embedding)::int from search.documents where source = 'artifacts' and kind = $1`
	artifactDocsOf    = `select count(*)::int from search.documents where source = 'artifacts' and kind = $1`
	auditActionCount  = `select count(*)::int from platform.audit_log where action = $1`
)

// The composed server: the artifacts module writes to Postgres, its events reach the index
// through the outbox worker, search finds the artifact by kind and folder, an archive removes
// it, and `reindex` rebuilds the artifact documents next to the tools'.
func TestArtifactsRunOnPostgresAndReachSearch(t *testing.T) {
	ctx := context.Background()
	url := pgtest.StartURL(t)
	key := newKey(t)
	emb := newFakeEmbeddingServer(t)
	var ws wirings
	rs := startRealWith(t, url, key, remoteEmbedder(emb), func(rt Runtime) []Module {
		mods, w := buildModules(rt, nil)
		ws = w
		return mods
	})
	admin := identity.Principal{UserID: "00000000-0000-4000-8000-0000000000a1", Role: identity.RoleAdmin, Groups: []string{}}
	file := func(path, slug, description, body string) []artapp.FileInput {
		return []artapp.FileInput{{Path: path, Bytes: []byte("---\nname: " + slug + "\ndescription: " + description + "\n---\n" + body)}}
	}

	v, err := ws.art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{
		Principal: admin, Kind: artifacts.KindSkill, Slug: "deploy-docker",
		Files: file("SKILL.md", "deploy-docker", "ships containers", "deploy with docker compose"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.State != artifacts.StatePublished || v.Number != 1 {
		t.Fatalf("created %s version %d", v.State, v.Number)
	}
	waitCount(t, url, 1, artifactVectorsOf, "skill")
	waitCount(t, url, 0, unprocessed)

	id := queryText(t, url, `select id::text from artifacts.artifacts where kind = 'skill' and slug = 'deploy-docker'`)
	general := []string{artinfra.GeneralFolderID}
	hits, err := ws.srch.service.SearchArtifacts(ctx, "docker", 10, search.ArtifactFilter{Kinds: []string{"skill"}, FolderIDs: general})
	if err != nil || len(hits) != 1 || hits[0].ID != id || hits[0].Kind != "skill" || hits[0].FolderID != artinfra.GeneralFolderID {
		t.Fatalf("skills for docker: %+v, %v (want %s)", hits, err, id)
	}
	hits, err = ws.srch.service.SearchArtifacts(ctx, "docker", 10, search.ArtifactFilter{Kinds: []string{"subagent"}, FolderIDs: general})
	if err != nil || len(hits) != 0 {
		t.Fatalf("subagents for docker: %+v, %v", hits, err)
	}

	if _, err := ws.art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{
		Principal: admin, Kind: artifacts.KindSubagent, Slug: "reviewer",
		Files: file("SUBAGENT.md", "reviewer", "reviews changes", "read the diff"),
	}); err != nil {
		t.Fatal(err)
	}
	waitCount(t, url, 1, artifactVectorsOf, "subagent")

	if err := ws.art.service.ArchiveArtifact(ctx, artapp.ArtifactCommand{Principal: admin, Kind: artifacts.KindSkill, Slug: "deploy-docker"}); err != nil {
		t.Fatal(err)
	}
	waitCount(t, url, 0, artifactDocsOf, "skill")
	waitCount(t, url, 0, unprocessed)
	if code := rs.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d\n%s", code, rs.logs.String())
	}

	cfg := baseConfig(url, key)
	remoteEmbedder(emb)(&cfg)
	e := &cliEnv{t: t, url: url, key: key, cfg: cfg}
	if r := e.run("reindex"); r.code != 0 || r.stdout != "reindexed 0 tool(s)\nreindexed 1 artifact(s)\n" || r.stderr != "" {
		t.Fatalf("reindex: %+v", r)
	}
	if n := queryInt(t, url, artifactVectorsOf, "subagent"); n != 1 {
		t.Errorf("subagent vectors after reindex: %d", n)
	}

	for _, action := range []string{"artifact.create", "artifact.archive"} {
		if queryInt(t, url, auditActionCount, action) == 0 {
			t.Errorf("no %s in the audit log", action)
		}
	}
}

// Over Postgres the artifacts module asks identity about people: a policy naming an unknown person
// is refused, a stored one is accepted, a version carries its author's name, and the default
// folder stays active.
func TestArtifactsAskIdentityAboutPeople(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	rt := bareRuntime(t)
	rt.Pool = pool
	art := newArtifactsWiring(rt, newIdentityWiring(rt))
	var ann string
	if err := pool.QueryRow(ctx, `insert into identity.users (oidc_sub, name, role) values ('ann', 'Ann', 'member') returning id::text`).Scan(&ann); err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{UserID: "00000000-0000-4000-8000-0000000000a1", Role: identity.RoleAdmin, Groups: []string{}}
	if _, err := artapp.CreateFolder(ctx, art.deps, artapp.CreateFolderCommand{Principal: admin, Slug: "team", Name: "Team", Description: "team skills"}); err != nil {
		t.Fatal(err)
	}
	policy := artdomain.DefaultPolicy()
	set := func(user string) error {
		policy.Visibility = kernel.Access{Kind: kernel.AccessGroups, Users: []string{user}}
		_, err := artapp.SetFolderPolicy(ctx, art.deps, artapp.SetFolderPolicyCommand{Principal: admin, Slug: "team", Policy: &policy})
		return err
	}
	unknown := "00000000-0000-4000-8000-0000000000ff"
	if err := set(unknown); err == nil || err.Error() != "unknown user "+unknown {
		t.Fatalf("unknown person: %v", err)
	}
	if err := set(ann); err != nil {
		t.Fatalf("stored person: %v", err)
	}

	p := identity.Principal{UserID: ann, Role: identity.RoleMember, Groups: []string{}}
	if _, err := art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{
		Principal: p, Kind: artifacts.KindSkill, Slug: "notes", FolderSlug: "team",
		Files: []artapp.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: notes\ndescription: takes notes\n---\nbody")}},
	}); err != nil {
		t.Fatal(err)
	}
	v, err := artapp.GetArtifact(ctx, art.deps, p, artifacts.KindSkill, "notes")
	if err != nil || v.Current == nil || v.Current.AuthorName == nil || *v.Current.AuthorName != "Ann" {
		t.Fatalf("author name: %+v, %v", v.Current, err)
	}

	if _, err := artapp.ArchiveFolder(ctx, art.deps, artapp.FolderCommand{Principal: admin, Slug: "general"}); err == nil {
		t.Fatal("the default folder was archived")
	}
}
