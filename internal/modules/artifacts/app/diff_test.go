package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// countingBlobs counts the reads of the blobs of a store.
type countingBlobs struct {
	app.BlobStore
	reads int
}

func (c *countingBlobs) Get(ctx context.Context, h string) ([]byte, error) {
	c.reads++
	return c.BlobStore.Get(ctx, h)
}

func diffSkill(slug, body string, extra ...app.FileInput) []app.FileInput {
	return append(skillFiles(slug, body), extra...)
}

func diffFile(path, content string) app.FileInput {
	return app.FileInput{Path: path, Bytes: []byte(content)}
}

func diffEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv()
	e.addFolder(t, "general", nil)
	return e
}

func diffSubmit(t *testing.T, e *env, p app.Principal, base int, files []app.FileInput) app.VersionView {
	t.Helper()
	v, err := app.SubmitVersion(context.Background(), e.deps, app.SubmitVersionCommand{
		Principal: p, Kind: domain.KindSkill, Slug: "alpha", BaseVersion: base, Files: files,
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func diffCreate(t *testing.T, e *env, files []app.FileInput) {
	t.Helper()
	if _, err := app.CreateArtifact(context.Background(), e.deps, app.CreateArtifactCommand{
		Principal: author, Kind: domain.KindSkill, Slug: "alpha", Files: files,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDiffVersions(t *testing.T) {
	e := diffEnv(t)
	diffCreate(t, e, diffSkill("alpha", "one\n", diffFile("a.txt", "a\n"), diffFile("img.png", "\x00\x01\x02")))
	diffSubmit(t, e, author, 1, diffSkill("alpha", "two\n", diffFile("b.txt", "b\n"), diffFile("img.png", "\x00\x01\x03")))
	ctx := context.Background()

	got, err := app.DiffVersions(ctx, e.deps, app.DiffQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 1, To: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("diff = %+v", got)
	}
	want := []struct{ path, status string }{{"SKILL.md", "modified"}, {"a.txt", "removed"}, {"b.txt", "added"}, {"img.png", "modified"}}
	for i, w := range want {
		if got[i].Path != w.path || got[i].Status != w.status || got[i].TooLarge {
			t.Errorf("file %d = %+v, want %v", i, got[i], w)
		}
	}
	if p := *got[0].Patch; !strings.Contains(p, "-one\n+two\n") || !strings.HasPrefix(p, "Index: SKILL.md\n") {
		t.Errorf("SKILL.md patch = %q", p)
	}
	if p := *got[1].Patch; !strings.Contains(p, "@@ -1,1 +0,0 @@\n-a\n") {
		t.Errorf("removed patch = %q", p)
	}
	if p := *got[2].Patch; !strings.Contains(p, "@@ -0,0 +1,1 @@\n+b\n") {
		t.Errorf("added patch = %q", p)
	}
	if got[3].Patch != nil {
		t.Errorf("binary file has a patch: %q", *got[3].Patch)
	}

	// from the empty version everything is added
	got, err = app.DiffVersions(ctx, e.deps, app.DiffQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 0, To: 1})
	if err != nil || len(got) != 3 {
		t.Fatalf("from empty: %+v, %v", got, err)
	}
	for _, f := range got {
		if f.Status != "added" {
			t.Errorf("%s is %s", f.Path, f.Status)
		}
	}

	// the same version twice: unchanged, no patches
	got, err = app.DiffVersions(ctx, e.deps, app.DiffQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 1, To: 1})
	if err != nil || len(got) != 3 {
		t.Fatalf("same: %+v, %v", got, err)
	}
	for _, f := range got {
		if f.Status != "unchanged" || f.Patch != nil || f.TooLarge {
			t.Errorf("%+v", f)
		}
	}
}

func TestDiffVersionsRefusals(t *testing.T) {
	e := diffEnv(t)
	hidden := e.addFolder(t, "secret", hiddenPolicy())
	e.addSkill(t, "beta", hidden)
	diffCreate(t, e, skillFiles("alpha", "x"))
	ctx := context.Background()
	for name, q := range map[string]app.DiffQuery{
		"missing slug":  {Principal: member, Kind: domain.KindSkill, Slug: "nope", From: 0, To: 1},
		"hidden":        {Principal: member, Kind: domain.KindSkill, Slug: "beta", From: 0, To: 1},
		"unknown from":  {Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 5, To: 1},
		"unknown to":    {Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 0, To: 7},
		"to zero":       {Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 0, To: 0},
		"wrong kind":    {Principal: member, Kind: domain.KindSubagent, Slug: "alpha", From: 0, To: 1},
		"invalid kind":  {Principal: member, Kind: "widget", Slug: "alpha", From: 0, To: 1},
		"negative from": {Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: -1, To: 1},
	} {
		_, err := app.DiffVersions(ctx, e.deps, q)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		want := domain.CodeNotFound
		if name == "invalid kind" {
			want = domain.CodeUnknownKind
		}
		if c := code(t, err); c != want {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDiffVersionsBounds(t *testing.T) {
	e := diffEnv(t)
	big := strings.Repeat("0123456789abcdef\n", 300000/17+1)[:300000]
	diffCreate(t, e, diffSkill("alpha", "x", diffFile("big.txt", big)))
	diffSubmit(t, e, author, 1, diffSkill("alpha", "x", diffFile("big.txt", big+"more\n")))
	cb := &countingBlobs{BlobStore: e.deps.Blobs}
	e.deps.Blobs = cb
	got, err := app.DiffVersions(context.Background(), e.deps, app.DiffQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 1, To: 2})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, f := range got {
		if f.Path == "big.txt" {
			found = true
			if !f.TooLarge || f.Patch != nil || f.Status != "modified" {
				t.Errorf("big = %+v", f)
			}
		}
	}
	if !found {
		t.Fatalf("big.txt missing: %+v", got)
	}
	if cb.reads != 0 {
		t.Errorf("%d blobs read (SKILL.md is unchanged and big.txt too large)", cb.reads)
	}
}

func TestDiffVersionsRequestBudget(t *testing.T) {
	e := diffEnv(t)
	// 6 files of 190 000 bytes on both sides: two pairs (760 020 bytes) fit the 1 000 000 budget, the other four do not
	var v1, v2 []app.FileInput
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		text := strings.Repeat(n+"\n", 95000)
		v1 = append(v1, diffFile(n+".txt", text))
		v2 = append(v2, diffFile(n+".txt", text+"tail\n"))
	}
	diffCreate(t, e, diffSkill("alpha", "x", v1...))
	diffSubmit(t, e, author, 1, diffSkill("alpha", "x", v2...))
	got, err := app.DiffVersions(context.Background(), e.deps, app.DiffQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 1, To: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got {
		switch f.Path {
		case "a.txt", "b.txt":
			if f.TooLarge || f.Patch == nil || f.Status != "modified" {
				t.Errorf("%s should be patched: %+v", f.Path, f)
			}
		case "c.txt", "d.txt", "e.txt", "f.txt":
			if !f.TooLarge || f.Patch != nil || f.Status != "modified" {
				t.Errorf("%s should be too large: %+v", f.Path, f)
			}
		}
	}
}

func TestDiffVersionsGivesUpOnWideEdits(t *testing.T) {
	e := diffEnv(t)
	var a, b strings.Builder
	for i := 0; i < 8000; i++ {
		a.WriteString("old line " + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + "\n")
		b.WriteString("new line " + strings.Repeat("y", i%5) + string(rune('A'+i%26)) + "\n")
	}
	diffCreate(t, e, diffSkill("alpha", "x", diffFile("w.txt", a.String())))
	diffSubmit(t, e, author, 1, diffSkill("alpha", "x", diffFile("w.txt", b.String())))
	got, err := app.DiffVersions(context.Background(), e.deps, app.DiffQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 1, To: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got {
		if f.Path == "w.txt" && (!f.TooLarge || f.Patch != nil) {
			t.Fatalf("w.txt = %+v", f)
		}
	}
}

func TestDiffVersionsMissingBlob(t *testing.T) {
	e := diffEnv(t)
	diffCreate(t, e, diffSkill("alpha", "one"))
	diffSubmit(t, e, author, 1, diffSkill("alpha", "two"))
	for h := range e.deps.Blobs.(*memBlobs).byHash {
		delete(e.deps.Blobs.(*memBlobs).byHash, h)
	}
	_, err := app.DiffVersions(context.Background(), e.deps, app.DiffQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 1, To: 2})
	if err == nil {
		t.Fatal("a missing blob gave a diff")
	}
	if _, isDomain := kernel.AsDomainError(err); isDomain {
		t.Fatalf("a missing blob is an unexpected failure, got %v", err)
	}
}

func TestDiffAgainstPending(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "general", reviewPolicy())
	ctx := context.Background()
	v1, err := app.CreateArtifact(ctx, e.deps, app.CreateArtifactCommand{Principal: author, Kind: domain.KindSkill, Slug: "alpha", Files: skillFiles("alpha", "one\n")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.ApproveVersion(ctx, e.deps, app.ReviewCommand{Principal: reviewer, Kind: domain.KindSkill, Slug: "alpha", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	diffSubmit(t, e, author, 1, diffSkill("alpha", "two\n"))
	q := func(p app.Principal) ([]app.FileDiff, error) {
		return app.DiffVersions(ctx, e.deps, app.DiffQuery{Principal: p, Kind: domain.KindSkill, Slug: "alpha", From: 1, ToPending: true})
	}
	for name, p := range map[string]app.Principal{"author": author, "reviewer": reviewer, "admin": admin} {
		got, err := q(p)
		if err != nil || len(got) != 1 || got[0].Status != "modified" || !strings.Contains(*got[0].Patch, "-one\n+two\n") {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	// a hidden pending version answers exactly as a missing one
	e2 := diffEnv(t)
	diffCreate(t, e2, skillFiles("alpha", "x"))
	_, errMissing := app.DiffVersions(ctx, e2.deps, app.DiffQuery{Principal: member, Kind: domain.KindSkill, Slug: "alpha", From: 1, ToPending: true})
	if errMissing == nil || code(t, errMissing) != domain.CodeNotFound || !strings.Contains(errMissing.Error(), `skill "alpha" has no pending version`) {
		t.Errorf("no pending: %v", errMissing)
	}
	_, errHidden := q(member)
	if errHidden == nil || errHidden.Error() != errMissing.Error() {
		t.Errorf("hidden pending %q differs from missing %q", errHidden, errMissing)
	}
	// from the empty version to the pending one
	got, err := app.DiffVersions(ctx, e.deps, app.DiffQuery{Principal: author, Kind: domain.KindSkill, Slug: "alpha", From: 0, ToPending: true})
	if err != nil || len(got) != 1 || got[0].Status != "added" {
		t.Errorf("empty to pending: %+v, %v", got, err)
	}
}
