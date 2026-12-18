//go:build integration

package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	authorA     = "44444444-4444-4444-8444-444444444444"
	reviewerA   = "55555555-5555-4555-8555-555555555555"
	artifactID1 = "60000000-0000-4000-8000-000000000001"
	artifactID2 = "60000000-0000-4000-8000-000000000002"
	artifactID3 = "60000000-0000-4000-8000-000000000003"
	artifactID4 = "60000000-0000-4000-8000-000000000004"
	commitA     = "0123456789abcdef0123456789abcdef01234567"
)

// versionID is the n-th version id of the tests.
func versionID(n int) string { return fmt.Sprintf("70000000-0000-4000-8000-%012d", n) }

var pngBytes = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}

func contentDeps() app.Deps { return app.Deps{Hasher: SHA256Hasher{}, Decoder: YAMLDecoder{}} }

func skillMD(slug, body string) []byte {
	return []byte("---\nname: " + slug + "\ndescription: About " + slug + "\ncount: 3\nratio: 0.5\ntags: [a, b]\nnested:\n  on: true\n---\n" + body)
}

// buildContent builds the content and blobs of a kind's files.
func buildContent(t *testing.T, kind domain.Kind, files []app.FileInput) (domain.Content, map[string][]byte) {
	t.Helper()
	spec, err := domain.SpecFor(kind)
	mustOK(t, err)
	msg := "a message"
	c, blobs, err := app.BuildContent(contentDeps(), spec, files, authorA, &msg)
	mustOK(t, err)
	return c, blobs
}

func skillFiles(slug, body string) []app.FileInput {
	return []app.FileInput{{Path: "SKILL.md", Bytes: skillMD(slug, body)}}
}

// newSkill is a skill in the general folder with one published version (or a pending one).
func newSkill(t *testing.T, id, slug string, files []app.FileInput, review bool) (*domain.Artifact, map[string][]byte) {
	t.Helper()
	return newSkillIn(t, id, slug, GeneralFolderID, files, review)
}

// newSkillIn is newSkill in the given folder.
func newSkillIn(t *testing.T, id, slug, folderID string, files []app.FileInput, review bool) (*domain.Artifact, map[string][]byte) {
	t.Helper()
	c, blobs := buildContent(t, domain.KindSkill, files)
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: id, VersionID: versionID(nextVersion()), Kind: domain.KindSkill, Slug: slug, FolderID: folderID,
		Content: c, Review: review, Now: t0,
	})
	mustOK(t, err)
	return a, blobs
}

var versionSeq int

func nextVersion() int { versionSeq++; return versionSeq }

func createArtifact(t *testing.T, r Repos, a *domain.Artifact, blobs map[string][]byte) {
	t.Helper()
	mustOK(t, r.Artifacts.Create(context.Background(), a, blobs, kernel.Effects{Events: a.PullEvents()}))
}

func loadArtifact(t *testing.T, r Repos, id string) *domain.Artifact {
	t.Helper()
	a, err := r.Artifacts.FindByID(context.Background(), id)
	if err != nil || a == nil {
		t.Fatalf("FindByID(%s) = %v, %v", id, a, err)
	}
	return a
}

// asStored is a state in the form a database gives it back (see asStoredVersion).
func asStored(t *testing.T, st domain.ArtifactState) domain.ArtifactState {
	t.Helper()
	asStoredVersion(t, st.Kind, st.Current)
	asStoredVersion(t, st.Kind, st.Pending)
	return st
}

// asStoredVersion puts a version in the form a database gives it back: Fields round-tripped
// through JSON, the manifest ordered by path. A nil version stays nil.
func asStoredVersion(t *testing.T, kind domain.Kind, v *domain.Version) {
	t.Helper()
	if v == nil {
		return
	}
	spec, err := domain.SpecFor(kind)
	mustOK(t, err)
	raw, err := json.Marshal(v.Parsed.Fields)
	mustOK(t, err)
	var fields map[string]any
	mustOK(t, json.Unmarshal(raw, &fields))
	stringLists(fields, "tools", "skills")
	v.Parsed.Fields = fields
	entries := v.Manifest.Entries()
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	v.Manifest, err = domain.NewManifest(entries, spec.EntryFile)
	mustOK(t, err)
}

func versionRows(t *testing.T, pool *pgxpool.Pool, artifactID, state string) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`select id::text from artifacts.versions where artifact_id = $1::uuid and state = $2 order by id`, artifactID, state)
	mustOK(t, err)
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		mustOK(t, rows.Scan(&id))
		out = append(out, id)
	}
	mustOK(t, rows.Err())
	return out
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	mustOK(t, pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

func historyNumbers(t *testing.T, r Repos, id string) []int {
	t.Helper()
	h, err := r.Artifacts.History(context.Background(), id)
	mustOK(t, err)
	out := []int{}
	for _, v := range h {
		out = append(out, v.Number)
	}
	return out
}

func TestCreateRoundTripsTheArtifact(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	files := []app.FileInput{
		{Path: "SKILL.md", Bytes: skillMD("demo", "body")},
		{Path: "docs/a.md", Bytes: []byte("# A")},
		{Path: "img.png", Bytes: pngBytes},
	}
	c, blobs := buildContent(t, domain.KindSkill, files)
	ref := "main"
	commit := commitA
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: artifactID1, VersionID: versionID(nextVersion()), Kind: domain.KindSkill, Slug: "demo", FolderID: GeneralFolderID,
		Content: c, Source: &domain.SourceRef{Host: "github.com", Repo: "acme/skills", Path: "skills/demo", Ref: &ref},
		SourceCommit: &commit, Now: t0,
	})
	mustOK(t, err)
	createArtifact(t, r, a, blobs)

	want := asStored(t, a.State())
	want.Revision = 1
	bySlug, err := r.Artifacts.FindBySlug(ctx, domain.KindSkill, "demo")
	mustOK(t, err)
	byID := loadArtifact(t, r, artifactID1)
	for name, got := range map[string]*domain.Artifact{"FindBySlug": bySlug, "FindByID": byID} {
		if got == nil || !reflect.DeepEqual(got.State(), want) {
			t.Fatalf("%s:\n got %+v\nwant %+v", name, got.State(), want)
		}
	}
	cur := byID.Current()
	if cur.Parsed.Fields["count"] != float64(3) || cur.SourceCommit == nil || *cur.SourceCommit != commitA {
		t.Fatalf("current = %+v", cur)
	}
	if !slices.Equal(cur.Manifest.Entries(), asStored(t, a.State()).Current.Manifest.Entries()) {
		t.Fatalf("manifest = %+v", cur.Manifest.Entries())
	}
	if src := byID.Source(); src == nil || src.SyncedVersion != 1 || src.Repo != "acme/skills" || *src.Ref != "main" {
		t.Fatalf("source = %+v", src)
	}
	for _, f := range files {
		e, _ := cur.Manifest.Get(f.Path)
		got, err := r.Blobs.Get(ctx, e.SHA256)
		mustOK(t, err)
		if !bytes.Equal(got, f.Bytes) {
			t.Fatalf("blob of %s = %q", f.Path, got)
		}
	}
	if b, err := r.Blobs.Get(ctx, SHA256Hasher{}.SHA256([]byte("absent"))); b != nil || err != nil {
		t.Fatalf("unknown blob = %v, %v", b, err)
	}
	for _, id := range []string{artifactID2, "not-a-uuid", ""} {
		if got, err := r.Artifacts.FindByID(ctx, id); got != nil || err != nil {
			t.Fatalf("FindByID(%q) = %v, %v", id, got, err)
		}
	}
	if got, err := r.Artifacts.FindBySlug(ctx, domain.KindSubagent, "demo"); got != nil || err != nil {
		t.Fatalf("FindBySlug(subagent) = %v, %v", got, err)
	}
	if v, err := r.Artifacts.FindVersion(ctx, "not-a-uuid", 1); v != nil || err != nil {
		t.Fatalf("FindVersion(non-uuid) = %v, %v", v, err)
	}
}

func TestASubagentRoundTripsItsFields(t *testing.T) {
	_, r := setup(t)
	c, blobs := buildContent(t, domain.KindSubagent, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: helper\ndescription: Helps\n---\nbody")}})
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: artifactID1, VersionID: versionID(nextVersion()), Kind: domain.KindSubagent, Slug: "helper", FolderID: GeneralFolderID, Content: c, Now: t0,
	})
	mustOK(t, err)
	createArtifact(t, r, a, blobs)
	got := loadArtifact(t, r, artifactID1)
	want := asStored(t, a.State())
	want.Revision = 1
	if !reflect.DeepEqual(got.State(), want) {
		t.Fatalf("got %+v\nwant %+v", got.State(), want)
	}
	if f := got.Current().Parsed.Fields; f["tools"] != nil || f["model"] != "inherit" {
		t.Fatalf("fields = %#v", f)
	}
}

// A Postgres round trip gives back the typed lists a fresh build holds: tools and skills are
// []string, not the []any that JSON decoding makes; an absent tools list stays nil, an
// absent skills list is empty.
func TestASubagentsListFieldsComeBackAsStringSlices(t *testing.T) {
	_, r := setup(t)
	c, blobs := buildContent(t, domain.KindSubagent, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: helper\ndescription: d\ntools: [Read, Grep]\nskills: [alpha, beta]\n---\n")}})
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: artifactID1, VersionID: versionID(nextVersion()), Kind: domain.KindSubagent, Slug: "helper", FolderID: GeneralFolderID, Content: c, Now: t0,
	})
	mustOK(t, err)
	createArtifact(t, r, a, blobs)
	fresh, got := a.Current().Parsed.Fields, loadArtifact(t, r, artifactID1).Current().Parsed.Fields
	for _, key := range []string{"tools", "skills"} {
		if !reflect.DeepEqual(got[key], fresh[key]) {
			t.Fatalf("%s: round trip %#v, fresh %#v", key, got[key], fresh[key])
		}
	}
	if !reflect.DeepEqual(got["tools"], []string{"Read", "Grep"}) || !reflect.DeepEqual(got["skills"], []string{"alpha", "beta"}) {
		t.Fatalf("fields = %#v", got)
	}

	c2, blobs2 := buildContent(t, domain.KindSubagent, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: bare\ndescription: d\n---\n")}})
	b, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: artifactID2, VersionID: versionID(nextVersion()), Kind: domain.KindSubagent, Slug: "bare", FolderID: GeneralFolderID, Content: c2, Now: t0,
	})
	mustOK(t, err)
	createArtifact(t, r, b, blobs2)
	bare := loadArtifact(t, r, artifactID2).Current().Parsed.Fields
	if bare["tools"] != nil || !reflect.DeepEqual(bare["skills"], []string{}) {
		t.Fatalf("bare fields = %#v, fresh %#v", bare, b.Current().Parsed.Fields)
	}
}

func TestCreateOfATakenSlugIsExists(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "one"), false)
	createArtifact(t, r, a, blobs)
	outboxBefore, auditBefore := len(outboxRows(t, pool)), len(auditRows(t, pool))

	dup, blobs := newSkill(t, artifactID2, "demo", skillFiles("demo", "two"), false)
	err := r.Artifacts.Create(ctx, dup, blobs, kernel.Effects{Events: dup.PullEvents(), Audit: []kernel.AuditEntry{auditEntry("skill.create", "demo")}})
	wantCode(t, err, domain.CodeExists, `skill "demo" already exists`)
	if len(outboxRows(t, pool)) != outboxBefore || len(auditRows(t, pool)) != auditBefore {
		t.Fatal("a refused create wrote an event or an audit record")
	}

	// the same id under another slug is a primary key violation: an internal error, not exists
	sameID, blobs := newSkill(t, artifactID1, "other", skillFiles("other", "x"), false)
	err = r.Artifacts.Create(ctx, sameID, blobs, kernel.Effects{})
	if err == nil {
		t.Fatal("a duplicate id was accepted")
	}
	if _, ok := kernel.AsDomainError(err); ok {
		t.Fatalf("a duplicate id is a domain error: %v", err)
	}

	c, blobs := buildContent(t, domain.KindSubagent, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: demo\ndescription: d\n---\n")}})
	sub, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: artifactID3, VersionID: versionID(nextVersion()), Kind: domain.KindSubagent, Slug: "demo", FolderID: GeneralFolderID, Content: c, Now: t0,
	})
	mustOK(t, err)
	createArtifact(t, r, sub, blobs)
	if got, err := r.Artifacts.FindBySlug(ctx, domain.KindSubagent, "demo"); err != nil || got == nil || got.ID() != artifactID3 {
		t.Fatalf("subagent = %v, %v", got, err)
	}
}

func submit(t *testing.T, a *domain.Artifact, body string, review bool) (*domain.Version, map[string][]byte) {
	t.Helper()
	c, blobs := buildContent(t, domain.KindSkill, skillFiles(a.Slug(), body))
	v, err := a.Submit(domain.SubmitParams{VersionID: versionID(nextVersion()), Content: c, BaseVersion: a.CurrentNumber(), Review: review, Now: t1})
	mustOK(t, err)
	return v, blobs
}

func TestSaveIsCompareAndSet(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "one"), false)
	createArtifact(t, r, a, blobs)
	outboxBefore := len(outboxRows(t, pool))

	first, second := loadArtifact(t, r, artifactID1), loadArtifact(t, r, artifactID1)
	_, blobs = submit(t, first, "two", false)
	firstEvents := first.PullEvents()
	mustOK(t, r.Artifacts.Save(ctx, first, blobs, kernel.Effects{Events: firstEvents}))
	got := loadArtifact(t, r, artifactID1)
	if got.LoadedRevision() != 2 || got.CurrentNumber() != 2 || got.State().UpdatedAt != t1 || got.State().CreatedAt != t0 {
		t.Fatalf("after save: %+v", got.State())
	}

	second.Archive(t1)
	auditBefore := len(auditRows(t, pool))
	err := r.Artifacts.Save(ctx, second, nil, kernel.Effects{Events: second.PullEvents(), Audit: []kernel.AuditEntry{auditEntry("skill.archive", "demo")}})
	wantCode(t, err, domain.CodeVersionConflict, "")
	got = loadArtifact(t, r, artifactID1)
	if got.Status() != domain.StatusActive || got.LoadedRevision() != 2 {
		t.Fatalf("a refused save changed the artifact: %+v", got.State())
	}
	rows := outboxRows(t, pool)[outboxBefore:]
	if len(rows) != len(firstEvents) || rows[0].Type != firstEvents[0].Type {
		t.Fatalf("outbox = %+v, want the first save's %d events", rows, len(firstEvents))
	}
	if len(auditRows(t, pool)) != auditBefore {
		t.Fatal("a refused save wrote an audit record")
	}

	ghost, _ := newSkill(t, artifactID2, "ghost", skillFiles("ghost", "x"), false)
	ghost = domain.RehydrateArtifact(func() domain.ArtifactState { st := ghost.State(); st.Revision = 1; return st }())
	wantCode(t, r.Artifacts.Save(ctx, ghost, nil, kernel.Effects{}), domain.CodeNotFound, "")
}

func TestTwoSavesAtOneRevisionExactlyOneWins(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "one"), false)
	createArtifact(t, r, a, blobs)
	for round := range 15 {
		x, y := loadArtifact(t, r, artifactID1), loadArtifact(t, r, artifactID1)
		_, bx := submit(t, x, fmt.Sprintf("x%d", round), false)
		_, by := submit(t, y, fmt.Sprintf("y%d", round), false)
		var errX, errY error
		gate(func() { errX = r.Artifacts.Save(ctx, x, bx, kernel.Effects{Events: x.PullEvents()}) },
			func() { errY = r.Artifacts.Save(ctx, y, by, kernel.Effects{Events: y.PullEvents()}) })
		if (errX == nil) == (errY == nil) {
			t.Fatalf("round %d: errors %v / %v: exactly one must succeed", round, errX, errY)
		}
		loser := errX
		if loser == nil {
			loser = errY
		}
		wantCode(t, loser, domain.CodeVersionConflict, "")
	}
}

func TestAReplacedPendingVersionLeavesOneRow(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "one"), false)
	createArtifact(t, r, a, blobs)

	x := loadArtifact(t, r, artifactID1)
	p1, blobs := submit(t, x, "p1", true)
	mustOK(t, r.Artifacts.Save(ctx, x, blobs, kernel.Effects{Events: x.PullEvents()}))
	y := loadArtifact(t, r, artifactID1)
	if y.Pending() == nil || y.Pending().ID != p1.ID {
		t.Fatalf("pending = %+v", y.Pending())
	}
	p2, blobs := submit(t, y, "p2", true)
	mustOK(t, r.Artifacts.Save(ctx, y, blobs, kernel.Effects{Events: y.PullEvents()}))

	if n := count(t, pool, `select count(*) from artifacts.versions where artifact_id = $1::uuid and state = 'pending'`, artifactID1); n != 1 {
		t.Fatalf("pending rows = %d", n)
	}
	if got := versionRows(t, pool, artifactID1, "pending"); !slices.Equal(got, []string{p2.ID}) {
		t.Fatalf("pending row = %v, want %s", got, p2.ID)
	}
	if n := count(t, pool, `select count(*) from artifacts.versions where id = $1::uuid`, p1.ID); n != 0 {
		t.Fatal("the replaced pending version is still stored")
	}
	if n := count(t, pool, `select count(*) from artifacts.version_files where version_id = $1::uuid`, p1.ID); n != 0 {
		t.Fatal("the replaced pending version's files are still stored")
	}
	got := loadArtifact(t, r, artifactID1)
	want := asStored(t, y.State())
	want.Revision = 3
	if !reflect.DeepEqual(got.State(), want) {
		t.Fatalf("got %+v\nwant %+v", got.State(), want)
	}
}

func TestTheDatabaseHoldsAtMostOnePendingRow(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "one"), true)
	createArtifact(t, r, a, blobs)
	_, err := pool.Exec(ctx, `insert into artifacts.versions (id, artifact_id, state, base_version, name, description, fields, author_id, created_at)
      values ($1::uuid, $2::uuid, 'pending', 0, 'demo', 'd', '{}', $3::uuid, now())`, versionID(nextVersion()), artifactID1, authorA)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != uniqueViolation {
		t.Fatalf("second pending row: %v", err)
	}
}

func TestApproveAndRejectUpdateTheVersionRow(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", skillFiles("demo", "one"), false)
	createArtifact(t, r, a, blobs)
	x := loadArtifact(t, r, artifactID1)
	p, blobs := submit(t, x, "two", true)
	mustOK(t, r.Artifacts.Save(ctx, x, blobs, kernel.Effects{Events: x.PullEvents()}))

	note := "looks good"
	y := loadArtifact(t, r, artifactID1)
	_, err := y.Approve(domain.ReviewParams{VersionID: p.ID, ReviewerID: reviewerA, Note: &note, Now: t1})
	mustOK(t, err)
	mustOK(t, r.Artifacts.Save(ctx, y, nil, kernel.Effects{Events: y.PullEvents()}))

	var state, reviewer, gotNote string
	var number int
	var publishedSet bool
	mustOK(t, pool.QueryRow(ctx, `select state, number, reviewer_id::text, review_note, published_at is not null from artifacts.versions where id = $1::uuid`, p.ID).
		Scan(&state, &number, &reviewer, &gotNote, &publishedSet))
	if state != "published" || number != 2 || reviewer != reviewerA || gotNote != note || !publishedSet {
		t.Fatalf("approved row = %s %d %s %s %v", state, number, reviewer, gotNote, publishedSet)
	}
	if h := historyNumbers(t, r, artifactID1); !slices.Equal(h, []int{1, 2}) {
		t.Fatalf("history = %v", h)
	}
	v2, err := r.Artifacts.FindVersion(ctx, artifactID1, 2)
	mustOK(t, err)
	if v2 == nil || v2.ID != p.ID || v2.ReviewerID == nil || *v2.ReviewerID != reviewerA {
		t.Fatalf("FindVersion 2 = %+v", v2)
	}
	if v3, err := r.Artifacts.FindVersion(ctx, artifactID1, 3); v3 != nil || err != nil {
		t.Fatalf("FindVersion 3 = %v, %v", v3, err)
	}

	z := loadArtifact(t, r, artifactID1)
	q, blobs := submit(t, z, "three", true)
	mustOK(t, r.Artifacts.Save(ctx, z, blobs, kernel.Effects{Events: z.PullEvents()}))
	w := loadArtifact(t, r, artifactID1)
	rejectNote := "no"
	_, err = w.Reject(domain.ReviewParams{VersionID: q.ID, ReviewerID: reviewerA, Note: &rejectNote, Now: t1})
	mustOK(t, err)
	mustOK(t, r.Artifacts.Save(ctx, w, nil, kernel.Effects{Events: w.PullEvents()}))

	var rnum *int
	mustOK(t, pool.QueryRow(ctx, `select state, number, reviewer_id::text, review_note from artifacts.versions where id = $1::uuid`, q.ID).
		Scan(&state, &rnum, &reviewer, &gotNote))
	if state != "rejected" || rnum != nil || reviewer != reviewerA || gotNote != rejectNote {
		t.Fatalf("rejected row = %s %v %s %s", state, rnum, reviewer, gotNote)
	}
	got, err := r.Artifacts.FindBySlug(ctx, domain.KindSkill, "demo")
	mustOK(t, err)
	if got.Pending() != nil || got.CurrentNumber() != 2 {
		t.Fatalf("after reject: %+v", got.State())
	}
	if h := historyNumbers(t, r, artifactID1); !slices.Equal(h, []int{1, 2}) {
		t.Fatalf("history = %v", h)
	}
	// which of the artifacts the user wrote a version of (any state), in one query; ids that name
	// no artifact (or are no uuid) and a user id that is no uuid answer nothing
	authored, err := r.Artifacts.AuthoredAmong(ctx, []string{artifactID1, "not-a-uuid", "00000000-0000-0000-0000-000000000000"}, authorA)
	mustOK(t, err)
	if len(authored) != 1 || !authored[artifactID1] {
		t.Fatalf("authored by the author = %v", authored)
	}
	if none, err := r.Artifacts.AuthoredAmong(ctx, []string{artifactID1}, reviewerA); err != nil || len(none) != 0 {
		t.Fatalf("authored by the reviewer = %v, %v", none, err)
	}
	if none, err := r.Artifacts.AuthoredAmong(ctx, []string{artifactID1}, "not-a-uuid"); err != nil || len(none) != 0 {
		t.Fatalf("authored by a bad id = %v, %v", none, err)
	}
	if none, err := r.Artifacts.AuthoredAmong(ctx, nil, authorA); err != nil || len(none) != 0 {
		t.Fatalf("authored among nothing = %v, %v", none, err)
	}
	pending, err := r.Artifacts.ListPending(ctx)
	mustOK(t, err)
	if len(pending) != 0 {
		t.Fatalf("pending list = %d", len(pending))
	}
}

func TestIdenticalContentIsStoredOnce(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	shared := app.FileInput{Path: "docs/shared.md", Bytes: []byte("shared content")}
	a, blobs := newSkill(t, artifactID1, "demo", []app.FileInput{{Path: "SKILL.md", Bytes: skillMD("demo", "one")}, shared}, false)
	createArtifact(t, r, a, blobs)
	x := loadArtifact(t, r, artifactID1)
	c, blobs := buildContent(t, domain.KindSkill, []app.FileInput{{Path: "SKILL.md", Bytes: skillMD("demo", "two")}, shared})
	_, err := x.Submit(domain.SubmitParams{VersionID: versionID(nextVersion()), Content: c, BaseVersion: 1, Now: t1})
	mustOK(t, err)
	mustOK(t, r.Artifacts.Save(ctx, x, blobs, kernel.Effects{Events: x.PullEvents()}))

	hash := SHA256Hasher{}.SHA256(shared.Bytes)
	if n := count(t, pool, `select count(*) from artifacts.blobs where sha256 = $1`, hash); n != 1 {
		t.Fatalf("blob rows for the shared file = %d", n)
	}
	if n := count(t, pool, `select count(*) from artifacts.version_files where sha256 = $1`, hash); n != 2 {
		t.Fatalf("version files naming the shared blob = %d", n)
	}
}

func fileHashes(t *testing.T, pool *pgxpool.Pool, versionID string) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `select path || '=' || sha256 from artifacts.version_files where version_id = $1::uuid order by path`, versionID)
	mustOK(t, err)
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		mustOK(t, rows.Scan(&s))
		out = append(out, s)
	}
	mustOK(t, rows.Err())
	return out
}

func TestRestoreReusesStoredBlobs(t *testing.T) {
	ctx := context.Background()
	pool, r := setup(t)
	a, blobs := newSkill(t, artifactID1, "demo", []app.FileInput{{Path: "SKILL.md", Bytes: skillMD("demo", "one")}, {Path: "b.bin", Bytes: pngBytes}}, false)
	createArtifact(t, r, a, blobs)
	x := loadArtifact(t, r, artifactID1)
	_, blobs = submit(t, x, "two", false)
	mustOK(t, r.Artifacts.Save(ctx, x, blobs, kernel.Effects{Events: x.PullEvents()}))

	y := loadArtifact(t, r, artifactID1)
	v1, err := r.Artifacts.FindVersion(ctx, artifactID1, 1)
	mustOK(t, err)
	restored, err := y.Restore(domain.RestoreParams{VersionID: versionID(nextVersion()), From: *v1, BaseVersion: 2, AuthorID: authorA, Now: t1})
	mustOK(t, err)
	mustOK(t, r.Artifacts.Save(ctx, y, nil, kernel.Effects{Events: y.PullEvents()}))

	if got, want := fileHashes(t, pool, restored.ID), fileHashes(t, pool, v1.ID); !slices.Equal(got, want) || len(got) != 2 {
		t.Fatalf("restored files %v, want %v", got, want)
	}
	v3, err := r.Artifacts.FindVersion(ctx, artifactID1, 3)
	mustOK(t, err)
	if v3 == nil || v3.RestoredFrom == nil || *v3.RestoredFrom != 1 {
		t.Fatalf("version 3 = %+v", v3)
	}
	if h := historyNumbers(t, r, artifactID1); !slices.Equal(h, []int{1, 2, 3}) {
		t.Fatalf("history = %v", h)
	}
}

func TestListsLoadWholeAggregates(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	createFolder(t, r, newFolder(t, folderID1, "docs"))
	zeta, blobs := newSkill(t, artifactID1, "zeta", skillFiles("zeta", "z"), true)
	createArtifact(t, r, zeta, blobs)
	alpha, blobs := newSkill(t, artifactID2, "alpha", []app.FileInput{{Path: "SKILL.md", Bytes: skillMD("alpha", "a")}, {Path: "x.md", Bytes: []byte("x")}}, false)
	createArtifact(t, r, alpha, blobs)
	x := loadArtifact(t, r, artifactID2)
	_, blobs = submit(t, x, "pending", true)
	mustOK(t, r.Artifacts.Save(ctx, x, blobs, kernel.Effects{Events: x.PullEvents()}))
	c, blobs := buildContent(t, domain.KindSubagent, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte("---\nname: helper\ndescription: d\ntools: [Read]\n---\n")}})
	sub, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: artifactID3, VersionID: versionID(nextVersion()), Kind: domain.KindSubagent, Slug: "helper", FolderID: GeneralFolderID, Content: c, Now: t0,
	})
	mustOK(t, err)
	createArtifact(t, r, sub, blobs)
	elsewhere, blobs := newSkill(t, artifactID4, "elsewhere", skillFiles("elsewhere", "e"), false)
	createArtifact(t, r, elsewhere, blobs)
	y := loadArtifact(t, r, artifactID4)
	if _, err := y.MoveTo(folderID1, "docs", t1); err != nil {
		t.Fatal(err)
	}
	mustOK(t, r.Artifacts.Save(ctx, y, nil, kernel.Effects{Events: y.PullEvents()}))

	check := func(name string, list []*domain.Artifact, err error, ids ...string) {
		t.Helper()
		mustOK(t, err)
		got := []string{}
		for _, a := range list {
			got = append(got, a.ID())
			if want := loadArtifact(t, r, a.ID()); !reflect.DeepEqual(a.State(), want.State()) {
				t.Fatalf("%s: %s = %+v\nwant %+v", name, a.Slug(), a.State(), want.State())
			}
		}
		if !slices.Equal(got, ids) {
			t.Fatalf("%s = %v, want %v", name, got, ids)
		}
	}
	list, err := r.Artifacts.ListInFolder(ctx, GeneralFolderID)
	check("ListInFolder(general)", list, err, artifactID2, artifactID1, artifactID3)
	list, err = r.Artifacts.ListInFolder(ctx, folderID1)
	check("ListInFolder(docs)", list, err, artifactID4)
	list, err = r.Artifacts.ListInFolder(ctx, "not-a-uuid")
	check("ListInFolder(non-uuid)", list, err)
	list, err = r.Artifacts.ListByKind(ctx, domain.KindSkill)
	check("ListByKind(skill)", list, err, artifactID2, artifactID4, artifactID1)
	list, err = r.Artifacts.ListByKind(ctx, domain.KindSubagent)
	check("ListByKind(subagent)", list, err, artifactID3)
	list, err = r.Artifacts.ListPending(ctx)
	check("ListPending", list, err, artifactID2, artifactID1)
	if p, c := list[0].Pending(), list[0].Current(); p == nil || len(p.Manifest.Entries()) != 1 || c == nil || len(c.Manifest.Entries()) != 2 {
		t.Fatalf("alpha in ListPending = %+v", list[0].State())
	}
}

func TestArtifactEffectsRollBackWithTheChange(t *testing.T) {
	ctx := context.Background()
	pool, _ := setup(t)
	boom := errors.New("boom")
	nothingStored := func(what string) {
		t.Helper()
		for _, table := range []string{"artifacts.artifacts", "artifacts.sources", "artifacts.versions", "artifacts.version_files", "artifacts.blobs", "platform.outbox"} {
			if n := count(t, pool, `select count(*) from `+table); n != 0 {
				t.Fatalf("%s left %d rows in %s", what, n, table)
			}
		}
	}
	commit := commitA
	c, blobs := buildContent(t, domain.KindSkill, skillFiles("demo", "one"))
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: artifactID1, VersionID: versionID(nextVersion()), Kind: domain.KindSkill, Slug: "demo", FolderID: GeneralFolderID,
		Content: c, Source: &domain.SourceRef{Host: "github.com", Repo: "acme/skills"}, SourceCommit: &commit, Now: t0,
	})
	mustOK(t, err)
	events := a.PullEvents()

	failing := &pgArtifacts{pool: pool, afterEvents: func() error { return boom }}
	if err := failing.Create(ctx, a, blobs, kernel.Effects{Events: events, Audit: []kernel.AuditEntry{auditEntry("skill.create", "demo")}}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	nothingStored("a failed create")
	if len(auditRows(t, pool)) != 0 {
		t.Fatal("a failed create left an audit record")
	}

	plain := &pgArtifacts{pool: pool}
	err = plain.Create(ctx, a, blobs, kernel.Effects{Events: []kernel.Event{{Type: "x.unlisted", Payload: map[string]any{}}}})
	if err == nil {
		t.Fatal("an unlisted event type was accepted")
	}
	if _, ok := kernel.AsDomainError(err); ok {
		t.Fatalf("an unlisted event type is a domain error: %v", err)
	}
	nothingStored("an unlisted event type")

	mustOK(t, plain.Create(ctx, a, blobs, kernel.Effects{}))
	stored, err := plain.FindByID(ctx, artifactID1)
	mustOK(t, err)
	c2, blobs2 := buildContent(t, domain.KindSkill, skillFiles("demo", "two"))
	_, err = stored.Submit(domain.SubmitParams{VersionID: versionID(nextVersion()), Content: c2, BaseVersion: 1, Now: t1})
	mustOK(t, err)
	failingSave := &pgArtifacts{pool: pool, afterEvents: func() error { return boom }}
	if err := failingSave.Save(ctx, stored, blobs2, kernel.Effects{Events: stored.PullEvents()}); !errors.Is(err, boom) {
		t.Fatalf("save err = %v, want boom", err)
	}
	again, err := plain.FindByID(ctx, artifactID1)
	mustOK(t, err)
	if again.LoadedRevision() != 1 || again.CurrentNumber() != 1 || len(outboxRows(t, pool)) != 0 ||
		count(t, pool, `select count(*) from artifacts.versions`) != 1 || count(t, pool, `select count(*) from artifacts.blobs`) != 1 {
		t.Fatalf("a failed save changed the artifact: %+v", again.State())
	}
}

// TestReadsSeeOneStateWhileThePendingVersionIsReplaced: every read is one snapshot. A writer
// keeps replacing the pending version (its description names the revision it is saved at) while
// readers load the artifact: no read fails on a version whose files were deleted meanwhile, and the
// pending version a read returns is the one of the revision it read.
func TestReadsSeeOneStateWhileThePendingVersionIsReplaced(t *testing.T) {
	ctx := context.Background()
	_, r := setup(t)
	pendingMD := func(rev int) []app.FileInput {
		return []app.FileInput{
			{Path: "SKILL.md", Bytes: fmt.Appendf(nil, "---\nname: demo\ndescription: rev %d\n---\n", rev)},
			{Path: "docs/a.md", Bytes: fmt.Appendf(nil, "a %d", rev)},
		}
	}
	a, blobs := newSkill(t, artifactID1, "demo", pendingMD(1), true)
	createArtifact(t, r, a, blobs)

	const writes = 150
	done := make(chan struct{})
	var writeErr error
	check := func(a *domain.Artifact) error {
		p := a.Pending()
		if p == nil {
			return fmt.Errorf("revision %d has no pending version", a.LoadedRevision())
		}
		if want := fmt.Sprintf("rev %d", a.LoadedRevision()); p.Parsed.Description != want || len(p.Manifest.Entries()) != 2 {
			return fmt.Errorf("revision %d has pending %q with %d files", a.LoadedRevision(), p.Parsed.Description, len(p.Manifest.Entries()))
		}
		return nil
	}
	reader := func(read func() ([]*domain.Artifact, error)) func() error {
		return func() error {
			for {
				select {
				case <-done:
					return nil
				default:
				}
				list, err := read()
				if err != nil {
					return err
				}
				for _, a := range list {
					if err := check(a); err != nil {
						return err
					}
				}
			}
		}
	}
	readers := []func() error{
		reader(func() ([]*domain.Artifact, error) {
			a, err := r.Artifacts.FindByID(ctx, artifactID1)
			return []*domain.Artifact{a}, err
		}),
		reader(func() ([]*domain.Artifact, error) {
			a, err := r.Artifacts.FindBySlug(ctx, domain.KindSkill, "demo")
			return []*domain.Artifact{a}, err
		}),
		reader(func() ([]*domain.Artifact, error) { return r.Artifacts.ListPending(ctx) }),
		reader(func() ([]*domain.Artifact, error) { return r.Artifacts.ListByKind(ctx, domain.KindSkill) }),
	}
	readErrs := make([]error, len(readers))
	fns := []func(){func() {
		defer close(done)
		for range writes {
			x, err := r.Artifacts.FindByID(ctx, artifactID1)
			if err != nil {
				writeErr = err
				return
			}
			c, blobs := buildContent(t, domain.KindSkill, pendingMD(x.LoadedRevision()+1))
			if _, err := x.Submit(domain.SubmitParams{VersionID: versionID(nextVersion()), Content: c, Review: true, Now: t1}); err != nil {
				writeErr = err
				return
			}
			if err := r.Artifacts.Save(ctx, x, blobs, kernel.Effects{Events: x.PullEvents()}); err != nil {
				writeErr = err
				return
			}
		}
	}}
	for i, read := range readers {
		fns = append(fns, func() { readErrs[i] = read() })
	}
	gate(fns...)
	mustOK(t, writeErr)
	for i, err := range readErrs {
		if err != nil {
			t.Fatalf("reader %d: %v", i, err)
		}
	}
	if got := loadArtifact(t, r, artifactID1).LoadedRevision(); got != writes+1 {
		t.Fatalf("revision = %d, want %d", got, writes+1)
	}
}
