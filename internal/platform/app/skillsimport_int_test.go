//go:build integration

package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	artapp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	artdomain "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	artinfra "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/modules/search"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// importEnv is a target registry (the CLI over its own database, OIDC configured, the persons
// sub-alice and sub-bob created) and a skills-registry source seeded with the standard fixture.
type importEnv struct {
	*cliEnv
	srcURL      string
	src         *pgxpool.Pool
	fx          tsFixture
	alice, bob  string // the target persons' ids
	importAdmin identity.Principal
}

func newImportEnv(t *testing.T) *importEnv {
	t.Helper()
	e := newCLIEnv(t)
	e.cfg.OIDC = &config.OIDCClient{Issuer: "https://idp.example.test", ClientID: "registry", ClientSecret: config.NewSecret("secret")}
	srcURL, src := startTS(t)
	fx := seedStandard(t, src)
	e.ok("create-user", "--sub", "sub-alice", "--name", "Alice")
	e.ok("create-user", "--sub", "sub-bob", "--name", "Bob")
	return &importEnv{
		cliEnv: e, srcURL: srcURL, src: src, fx: fx,
		alice:       e.text(`select id::text from identity.users where oidc_sub = 'sub-alice'`),
		bob:         e.text(`select id::text from identity.users where oidc_sub = 'sub-bob'`),
		importAdmin: identity.Principal{UserID: "00000000-0000-4000-8000-0000000000a1", Role: identity.RoleAdmin, Groups: []string{}},
	}
}

// artifactsWiring is the target's artifacts module, for what a test does around the command.
func (e *importEnv) artifacts() artifactsWiring {
	e.t.Helper()
	pool, err := pgxpool.New(context.Background(), e.url)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(pool.Close)
	rt := bareRuntime(e.t)
	rt.Pool = pool
	rt.Config.ArtifactContentChecks = e.cfg.ArtifactContentChecks
	return newArtifactsWiring(rt, newIdentityWiring(rt))
}

func (e *importEnv) importRun(args ...string) cliRun {
	e.t.Helper()
	return e.run(append([]string{"import-skills-registry", e.srcURL}, args...)...)
}

func lines(ls ...string) string { return strings.Join(ls, "\n") + "\n" }

// standardImport is the stdout of the first import of the standard fixture.
var standardImport = lines(
	"folder devops: imported",
	"folder general: exists",
	"folder old: imported",
	"skill deploy: imported (3 version(s))",
	"skill legacy: imported (1 version(s))",
	"subagent reviewer: imported (2 version(s))",
	"authors: 1 matched, 2 recorded by name: admin, bob",
	"imported 2 folder(s), 2 skill(s), 1 subagent(s); 0 unchanged; 0 differ; 0 refused",
)

// targetCounts counts what an import writes in the target: every artifacts.* table, the outbox and
// the audit log.
func (e *importEnv) targetCounts() string {
	e.t.Helper()
	var b strings.Builder
	for _, table := range []string{"artifacts.folders", "artifacts.artifacts", "artifacts.sources", "artifacts.versions", "artifacts.version_files", "artifacts.blobs", "platform.outbox", "platform.audit_log"} {
		fmt.Fprintf(&b, "%s=%d ", table, e.count(`select count(*)::int from `+table))
	}
	return b.String()
}

// sourceCounts counts the rows of every catalog.* and identity.* table of the source.
func (e *importEnv) sourceCounts() string {
	e.t.Helper()
	ctx := context.Background()
	rows, err := e.src.Query(ctx, `select table_schema || '.' || table_name from information_schema.tables
      where table_schema in ('catalog', 'identity') and table_type = 'BASE TABLE' order by 1`)
	if err != nil {
		e.t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			e.t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	if len(tables) < 8 {
		e.t.Fatalf("source tables %v", tables)
	}
	var b strings.Builder
	for _, table := range tables {
		var n int
		if err := e.src.QueryRow(ctx, `select count(*)::int from `+table).Scan(&n); err != nil {
			e.t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s=%d ", table, n)
	}
	return b.String()
}

func TestImportSkillsRegistryCopiesEverything(t *testing.T) {
	e := newImportEnv(t)
	before := e.sourceCounts()

	r := e.importRun()
	if r.code != 0 || r.stdout != standardImport || r.stderr != "" {
		t.Fatalf("import: %+v\nwant stdout\n%s", r, standardImport)
	}

	// Ids, statuses, policy.
	for slug, id := range map[string]string{"devops": tsDevopsID, "general": tsGeneralID, "old": tsOldID} {
		if got := e.text(`select id::text from artifacts.folders where slug = $1`, slug); got != id {
			t.Errorf("folder %s id %s, want %s", slug, got, id)
		}
	}
	for slug, id := range map[string]string{"deploy": tsDeployID, "legacy": tsLegacyID, "reviewer": tsReviewerID} {
		if got := e.text(`select id::text from artifacts.artifacts where slug = $1`, slug); got != id {
			t.Errorf("artifact %s id %s, want %s", slug, got, id)
		}
	}
	if got := e.text(`select status from artifacts.folders where slug = 'old'`); got != "archived" {
		t.Errorf("old is %s", got)
	}
	if got := e.text(`select status from artifacts.artifacts where slug = 'legacy'`); got != "archived" {
		t.Errorf("legacy is %s", got)
	}
	if n := e.count(`select count(*)::int from artifacts.folders where slug = 'devops' and policy is null`); n != 1 {
		t.Errorf("devops has a policy")
	}

	// deploy's history.
	if got := e.text(`select current_version::text from artifacts.artifacts where id = $1`, tsDeployID); got != "3" {
		t.Errorf("deploy current_version %s", got)
	}
	if got := e.text(`select json_agg(restored_from order by number)::text from artifacts.versions where artifact_id = $1`, tsDeployID); got != "[null, null, 1]" {
		t.Errorf("deploy restored_from %s", got)
	}
	if got := e.text(`select source_commit from artifacts.versions where artifact_id = $1 and number = 2`, tsDeployID); got != strings.Repeat("a", 40) {
		t.Errorf("deploy v2 source_commit %q", got)
	}
	if got := e.text(`select synced_version::text from artifacts.sources where artifact_id = $1`, tsDeployID); got != "2" {
		t.Errorf("deploy synced_version %s", got)
	}
	for _, v := range e.fx.Snapshot.Skills[0].Versions {
		want := v.CreatedAt.Format("2006-01-02T15:04:05.000000Z")
		got := e.text(`select to_char(created_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') || ' ' || to_char(published_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
          from artifacts.versions where artifact_id = $1 and number = $2`, tsDeployID, v.Number)
		if got != want+" "+want {
			t.Errorf("deploy v%d created/published %s, want %s twice", v.Number, got, want)
		}
	}

	// Authors.
	for _, n := range []int{1, 3} {
		if got := e.text(`select coalesce(author_id::text, 'none') from artifacts.versions where artifact_id = $1 and number = $2`, tsDeployID, n); got != e.alice {
			t.Errorf("deploy v%d author %s, want alice %s", n, got, e.alice)
		}
	}
	if got := e.text(`select coalesce(author_name, 'none') from artifacts.versions where artifact_id = $1 and number = 2`, tsDeployID); got != "admin" {
		t.Errorf("deploy v2 author_name %s", got)
	}
	// Another issuer: bob stays a recorded name although sub-bob is a person here.
	if got := e.text(`select coalesce(author_name, 'none') || ' ' || coalesce(author_id::text, 'none') from artifacts.versions where artifact_id = $1 and number = 1`, tsLegacyID); got != "bob none" {
		t.Errorf("legacy v1 author %s", got)
	}

	// The binary blob.
	png := tsHash(tsDeployImage)
	var content []byte
	var binary bool
	target, err := pgxpool.New(context.Background(), e.url)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err := target.QueryRow(context.Background(), `select b.content, f."binary" from artifacts.blobs b
      join artifacts.version_files f on f.sha256 = b.sha256 where b.sha256 = $1 limit 1`, png).Scan(&content, &binary); err != nil {
		t.Fatal(err)
	}
	if string(content) != string(tsDeployImage) || !binary {
		t.Errorf("img.png bytes %v binary %v", content, binary)
	}

	// The subagent's fields.
	if got := e.text(`select fields->>'tools' || ' ' || (fields->>'model') from artifacts.versions where artifact_id = $1 and number = 2`, tsReviewerID); got != `["Read", "Grep"] sonnet` {
		t.Errorf("reviewer v2 fields %s", got)
	}

	// Events and audit.
	if n := e.count(`select count(*)::int from platform.outbox where type = 'artifacts.version_published'`); n != 3 {
		t.Errorf("version_published events: %d", n)
	}
	for action, want := range map[string]int{"artifact.import": 3, "folder.import": 2} {
		if n := e.count(`select count(*)::int from platform.audit_log where action = $1 and via = 'cli' and actor_id is null`, action); n != want {
			t.Errorf("%s rows: %d, want %d", action, n, want)
		}
		if n := e.count(`select count(*)::int from platform.audit_log where action = $1`, action); n != want {
			t.Errorf("all %s rows: %d, want %d", action, n, want)
		}
	}

	if after := e.sourceCounts(); after != before {
		t.Errorf("source rows changed:\n before %s\n after  %s", before, after)
	}
}

func TestImportSkillsRegistryAgainIsUnchanged(t *testing.T) {
	e := newImportEnv(t)
	e.ok("import-skills-registry", e.srcURL)
	written := e.targetCounts()

	again := lines(
		"folder devops: exists",
		"folder general: exists",
		"folder old: exists",
		"skill deploy: unchanged",
		"skill legacy: unchanged",
		"subagent reviewer: unchanged",
		"authors: 0 matched, 0 recorded by name",
		"imported 0 folder(s), 0 skill(s), 0 subagent(s); 3 unchanged; 0 differ; 0 refused",
	)
	if r := e.importRun(); r.code != 0 || r.stdout != again || r.stderr != "" {
		t.Fatalf("again: %+v\nwant stdout\n%s", r, again)
	}
	if got := e.targetCounts(); got != written {
		t.Fatalf("the second run wrote:\n before %s\n after  %s", written, got)
	}

	art := e.artifacts()
	if _, err := art.service.SubmitVersion(context.Background(), artapp.SubmitVersionCommand{
		Principal: e.importAdmin, Kind: artifacts.KindSkill, Slug: "deploy", BaseVersion: 3,
		Files: []artapp.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: deploy\ndescription: Deploy the service\n---\nv4\n")}},
	}); err != nil {
		t.Fatal(err)
	}
	r := e.importRun()
	if r.code != 1 || r.stderr != "error: 1 item(s) refused or differ\n" {
		t.Fatalf("third run: %+v", r)
	}
	// Submitting v4 also moved the artifact's updated_at.
	if want := "skill deploy: differs: versions: registry 1-4, skills-registry 1-3; times differ\n"; !strings.Contains(r.stdout, want) {
		t.Fatalf("third run stdout:\n%s\nwant a line %q", r.stdout, want)
	}
	if !strings.HasSuffix(r.stdout, "imported 0 folder(s), 0 skill(s), 0 subagent(s); 2 unchanged; 1 differ; 0 refused\n") {
		t.Fatalf("third run summary:\n%s", r.stdout)
	}
}

func TestImportSkillsRegistryDryRunWritesNothing(t *testing.T) {
	e := newImportEnv(t)
	before := e.targetCounts()
	want := lines(
		"folder devops: would import",
		"folder general: exists",
		"folder old: would import",
		"skill deploy: would import (3 version(s))",
		"skill legacy: would import (1 version(s))",
		"subagent reviewer: would import (2 version(s))",
		"authors: 1 matched, 2 recorded by name: admin, bob",
		"would import 2 folder(s), 2 skill(s), 1 subagent(s); 0 unchanged; 0 differ; 0 refused",
	)
	if r := e.importRun("--dry-run"); r.code != 0 || r.stdout != want || r.stderr != "" {
		t.Fatalf("dry run: %+v\nwant stdout\n%s", r, want)
	}
	if after := e.targetCounts(); after != before {
		t.Fatalf("the dry run wrote:\n before %s\n after  %s", before, after)
	}
}

// insertTSSkill adds a one-version skill to the source.
func insertTSSkill(t *testing.T, src *pgxpool.Pool, id, slug, folderID, content string) {
	t.Helper()
	ctx := context.Background()
	h := tsHash([]byte(content))
	at := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into catalog.blobs (hash, bytes, size) values ($1, $2, $3) on conflict do nothing`, []any{h, []byte(content), len(content)}},
		{`insert into catalog.skills (id, slug, status, current_version, folder_id, created_at, updated_at) values ($1, $2, 'active', 1, $3, $4, $4)`, []any{id, slug, folderID, at}},
		{`insert into catalog.skill_versions (skill_id, number, name, description, author_id, created_at) values ($1, 1, $2, 'd', $3, $4)`, []any{id, slug, tsAliceID, at}},
		{`insert into catalog.version_files (skill_id, number, path, hash, size, "binary") values ($1, 1, 'SKILL.md', $2, $3, false)`, []any{id, h, len(content)}},
	} {
		if _, err := src.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%v\n%s", err, q.sql)
		}
	}
}

// ARTIFACT_CONTENT_CHECKS=block refuses no import: the history arrives whole, its findings show on
// the version, and only then publishing or restoring such content is refused.
func TestImportSkillsRegistryIgnoresContentChecks(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	md := "---\nname: odd\ndescription: d\n---\nrun \u202Ethis\n"
	insertTSSkill(t, e.src, "7c000000-0000-4000-8000-00000000000a", "odd", tsGeneralID, md)
	e.cfg.ArtifactContentChecks = "block"
	if r := e.importRun(); r.code != 0 || r.stderr != "" || !strings.Contains(r.stdout, "skill odd: imported (1 version(s))\n") {
		t.Fatalf("import: %+v", r)
	}
	art := e.artifacts().service
	report, err := art.CheckVersion(ctx, artifacts.ChecksQuery{Principal: e.importAdmin, Kind: artifacts.KindSkill, Slug: "odd", Version: 1})
	if err != nil || report.High != 1 || report.Findings[0].Line != 5 {
		t.Fatalf("checks: %+v %v", report, err)
	}
	_, err = art.SubmitVersion(ctx, artapp.SubmitVersionCommand{
		Principal: e.importAdmin, Kind: artifacts.KindSkill, Slug: "odd", BaseVersion: 1,
		Files: []artapp.FileInput{{Path: "SKILL.md", Bytes: []byte(md + "more\n")}},
	})
	if de, ok := kernel.AsDomainError(err); !ok || de.Code != artdomain.CodeContentRefused {
		t.Fatalf("submit: %v", err)
	}
	if n := e.count(`select count(*)::int from artifacts.versions v join artifacts.artifacts a on a.id = v.artifact_id where a.slug = 'odd'`); n != 1 {
		t.Fatalf("%d versions stored", n)
	}
	if r := e.importRun(); r.code != 0 || !strings.Contains(r.stdout, "skill odd: unchanged\n") {
		t.Fatalf("again: %+v", r)
	}
}

func TestImportSkillsRegistryRefusesWhatItCannotTrust(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	run := tsHash([]byte(tsDeployRun))
	if _, err := e.src.Exec(ctx, `update catalog.blobs set bytes = 'corrupt' where hash = $1`, run); err != nil {
		t.Fatal(err)
	}
	insertTSSkill(t, e.src, "7c000000-0000-4000-8000-000000000009", "new", tsGeneralID, "---\nname: new\ndescription: d\n---\nbody\n")
	color := "---\nname: painter\ndescription: Paints\ncolor: blue\n---\nPaint.\n"
	h := tsHash([]byte(color))
	at := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into catalog.blobs (hash, bytes, size) values ($1, $2, $3)`, []any{h, []byte(color), len(color)}},
		{`insert into catalog.subagents (id, slug, folder_id, status, current_version, created_at, updated_at) values ('7d000000-0000-4000-8000-000000000002', 'painter', $1, 'active', 1, $2, $2)`, []any{tsGeneralID, at}},
		{`insert into catalog.subagent_versions (subagent_id, number, name, description, tools, model, skills, content_hash, size, author_id, created_at)
          values ('7d000000-0000-4000-8000-000000000002', 1, 'painter', 'Paints', null, 'inherit', '{}', $1, $2, $3, $4)`, []any{h, len(color), tsAliceID, at}},
	} {
		if _, err := e.src.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%v\n%s", err, q.sql)
		}
	}

	r := e.importRun()
	if r.code != 1 || r.stderr != "error: 3 item(s) refused or differ\n" {
		t.Fatalf("import: %+v", r)
	}
	got := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	byLabel := map[string]string{}
	for _, l := range got {
		label, rest, _ := strings.Cut(l, ": ")
		byLabel[label] = rest
	}
	for label, prefix := range map[string]string{
		"skill deploy":      `refused: invalid_import: version 1 file "scripts/run.sh": content does not match its sha256`,
		"skill new":         "refused: invalid_slug: ",
		"subagent painter":  "refused: invalid_frontmatter: ",
		"skill legacy":      "imported (1 version(s))",
		"subagent reviewer": "imported (2 version(s))",
	} {
		if !strings.HasPrefix(byLabel[label], prefix) {
			t.Errorf("%s: %q, want the prefix %q\n%s", label, byLabel[label], prefix, r.stdout)
		}
	}
	if want := "imported 2 folder(s), 1 skill(s), 1 subagent(s); 0 unchanged; 0 differ; 3 refused"; got[len(got)-1] != want {
		t.Errorf("summary %q, want %q", got[len(got)-1], want)
	}
	if n := e.count(`select count(*)::int from artifacts.artifacts where id = $1`, tsDeployID); n != 0 {
		t.Fatal("deploy was stored")
	}

	if _, err := e.src.Exec(ctx, `update catalog.blobs set bytes = $2 where hash = $1`, run, []byte(tsDeployRun)); err != nil {
		t.Fatal(err)
	}
	r = e.importRun()
	if !strings.Contains(r.stdout, "skill deploy: imported (3 version(s))\n") || r.code != 1 {
		t.Fatalf("after the fix: %+v", r)
	}
	if n := e.count(`select count(*)::int from artifacts.artifacts where id = $1`, tsDeployID); n != 1 {
		t.Fatal("deploy was not stored")
	}
}

func TestImportSkillsRegistryKeepsATakenSlugAndMergesFolders(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	art := e.artifacts()
	if _, err := artapp.CreateFolder(ctx, art.deps, artapp.CreateFolderCommand{Principal: e.importAdmin, Slug: "devops", Name: "Ops here", Description: "ours"}); err != nil {
		t.Fatal(err)
	}
	policy := artdomain.DefaultPolicy()
	policy.Review = artdomain.ReviewRequired
	policy.Reviewers = kernel.Access{Kind: kernel.AccessGroups, Groups: []string{"ops"}}
	if _, err := artapp.SetFolderPolicy(ctx, art.deps, artapp.SetFolderPolicyCommand{Principal: e.importAdmin, Slug: "devops", Policy: &policy}); err != nil {
		t.Fatal(err)
	}
	policyBefore := e.text(`select policy::text from artifacts.folders where slug = 'devops'`)
	if _, err := art.service.CreateArtifact(ctx, artapp.CreateArtifactCommand{
		Principal: e.importAdmin, Kind: artifacts.KindSkill, Slug: "deploy",
		Files: []artapp.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: deploy\ndescription: native\n---\nours\n")}},
	}); err != nil {
		t.Fatal(err)
	}

	r := e.importRun()
	if r.code != 1 || r.stderr != "error: 1 item(s) refused or differ\n" {
		t.Fatalf("import: %+v", r)
	}
	for _, want := range []string{
		"folder devops: merged into the existing folder\n",
		`skill deploy: refused: exists: skill "deploy" already exists in this registry with another id` + "\n",
		"subagent reviewer: imported (2 version(s))\n",
		"imported 1 folder(s), 1 skill(s), 1 subagent(s); 0 unchanged; 0 differ; 1 refused\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	if n := e.count(`select count(*)::int from artifacts.folders where id = $1`, tsDevopsID); n != 0 {
		t.Error("a second devops folder was stored")
	}
	if got := e.text(`select policy::text from artifacts.folders where slug = 'devops'`); got != policyBefore {
		t.Errorf("devops policy %s, was %s", got, policyBefore)
	}
}

func TestImportSkillsRegistryMapAuthor(t *testing.T) {
	e := newImportEnv(t)
	before := e.targetCounts()
	r := e.importRun("--map-author", "nobody=sub-alice")
	if r.code != 1 || r.stdout != "" || r.stderr != "error: --map-author: skills-registry has no user nobody\n" {
		t.Fatalf("unknown login: %+v", r)
	}
	if got := e.targetCounts(); got != before {
		t.Fatalf("a refused --map-author wrote:\n before %s\n after  %s", before, got)
	}

	r = e.importRun("--map-author", "admin=sub-alice")
	if r.code != 0 || !strings.Contains(r.stdout, "authors: 2 matched, 1 recorded by name: bob\n") {
		t.Fatalf("mapped: %+v", r)
	}
	if n := e.count(`select count(*)::int from artifacts.versions where author_name = 'admin'`); n != 0 {
		t.Fatalf("%d versions recorded by the name admin", n)
	}
	if got := e.text(`select author_id::text from artifacts.versions where artifact_id = $1 and number = 2`, tsDeployID); got != e.alice {
		t.Fatalf("deploy v2 author %s, want alice %s", got, e.alice)
	}
	// A re-run with the same mapping is unchanged.
	if r := e.importRun("--map-author", "admin=sub-alice"); r.code != 0 || !strings.Contains(r.stdout, "; 3 unchanged; 0 differ; 0 refused\n") {
		t.Fatalf("again: %+v", r)
	}
}

func TestImportedSkillsAreSearchable(t *testing.T) {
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
	srcURL, src := startTS(t)
	seedStandard(t, src)

	cfg := baseConfig(url, key)
	remoteEmbedder(emb)(&cfg)
	e := &cliEnv{t: t, url: url, key: key, cfg: cfg}
	if r := e.run("import-skills-registry", srcURL); r.code != 0 {
		t.Fatalf("import: %+v", r)
	}
	waitCount(t, url, 1, artifactVectorsOf, "skill")
	waitCount(t, url, 1, artifactVectorsOf, "subagent")
	waitCount(t, url, 0, unprocessed)

	hits, err := ws.srch.service.SearchArtifacts(ctx, "deploy", 10, search.ArtifactFilter{Kinds: []string{"skill"}, FolderIDs: []string{tsDevopsID}})
	if err != nil || len(hits) != 1 || hits[0].ID != tsDeployID {
		t.Fatalf("search for deploy: %+v, %v", hits, err)
	}
	if n := queryInt(t, url, `select count(*)::int from search.documents where source = 'artifacts' and ref = $1`, tsLegacyID); n != 0 {
		t.Fatalf("the archived legacy has %d document(s)", n)
	}
	if n := queryInt(t, url, `select count(*)::int from artifacts.folders where id = $1`, artinfra.GeneralFolderID); n != 1 {
		t.Fatal("no general folder")
	}
	if code := rs.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d\n%s", code, rs.logs.String())
	}
}

// A folder the import refuses takes its artifacts with it; a blob the source lacks refuses the
// artifact that needs it (skills-registry's foreign key prevents it, a damaged copy need not).
func TestImportSkillsRegistryRefusesWhatIsMissing(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	const newFolderID = "7a000000-0000-4000-8000-000000000009"
	if _, err := e.src.Exec(ctx, `insert into catalog.folders (id, slug, name, description, status) values ($1, 'new', 'New', 'reserved here', 'active')`, newFolderID); err != nil {
		t.Fatal(err)
	}
	insertTSSkill(t, e.src, "7c000000-0000-4000-8000-000000000008", "x", newFolderID, "---\nname: x\ndescription: d\n---\nbody\n")
	run := tsHash([]byte(tsDeployRun))
	if _, err := e.src.Exec(ctx, `alter table catalog.version_files drop constraint version_files_hash_fkey;
      delete from catalog.blobs where hash = '`+run+`'`); err != nil {
		t.Fatal(err)
	}

	r := e.importRun()
	if r.code != 1 || r.stderr != "error: 3 item(s) refused or differ\n" {
		t.Fatalf("import: %+v", r)
	}
	for _, want := range []string{
		"folder new: refused: invalid_slug: ",
		"skill deploy: refused: invalid_import: blob " + run + " is missing from skills-registry\n",
		"skill x: refused: invalid_import: folder new was not imported\n",
		"skill legacy: imported (1 version(s))\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	if n := e.count(`select count(*)::int from artifacts.artifacts where slug in ('x', 'deploy')`); n != 0 {
		t.Fatalf("%d refused artifact(s) stored", n)
	}
}

// A source folder merged into a folder archived here cannot take an active artifact: the dry run
// says so as the real run does.
func TestImportSkillsRegistryRefusesAnActiveArtifactInAnArchivedFolder(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	art := e.artifacts()
	if _, err := artapp.CreateFolder(ctx, art.deps, artapp.CreateFolderCommand{Principal: e.importAdmin, Slug: "devops", Name: "Ops here", Description: "ours"}); err != nil {
		t.Fatal(err)
	}
	if _, err := artapp.ArchiveFolder(ctx, art.deps, artapp.FolderCommand{Principal: e.importAdmin, Slug: "devops"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--dry-run"}, {}} {
		r := e.importRun(args...)
		if r.code != 1 || r.stderr != "error: 1 item(s) refused or differ\n" {
			t.Fatalf("%v: %+v", args, r)
		}
		for _, want := range []string{
			"folder devops: merged into the existing folder, which is archived\n",
			`skill deploy: refused: archived: folder "devops" is archived` + "\n",
			"; 1 refused\n",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("%v: stdout lacks %q:\n%s", args, want, r.stdout)
			}
		}
	}
	if n := e.count(`select count(*)::int from artifacts.artifacts where id = $1`, tsDeployID); n != 0 {
		t.Fatal("deploy was stored")
	}
}

// What the source stored next to a version must agree with it: the current version is the last
// one, and the columns it derived from the entry file are what its rules derive here.
func TestImportSkillsRegistryRefusesAnInconsistentSource(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	for _, q := range []string{
		`update catalog.skills set current_version = 2 where id = '` + tsDeployID + `'`,
		`update catalog.skill_versions set description = 'tampered' where skill_id = '` + tsLegacyID + `' and number = 1`,
		`update catalog.subagent_versions set tools = '{Read}' where subagent_id = '` + tsReviewerID + `' and number = 2`,
	} {
		if _, err := e.src.Exec(ctx, q); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	for _, args := range [][]string{{"--dry-run"}, {}} {
		r := e.importRun(args...)
		if r.code != 1 || r.stderr != "error: 3 item(s) refused or differ\n" {
			t.Fatalf("%v: %+v", args, r)
		}
		for _, want := range []string{
			"skill deploy: refused: invalid_import: current version 2 is not the last version 3\n",
			"skill legacy: refused: invalid_import: version 1: the stored description does not match SKILL.md\n",
			"subagent reviewer: refused: invalid_import: version 2: the stored tools do not match SUBAGENT.md\n",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("%v: stdout lacks %q:\n%s", args, want, r.stdout)
			}
		}
	}
	if n := e.count(`select count(*)::int from artifacts.artifacts`); n != 0 {
		t.Fatalf("%d artifact(s) stored", n)
	}
}
