package domain

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func importedVersions(t *testing.T, slug string, n int) []ImportedVersion {
	t.Helper()
	out := make([]ImportedVersion, n)
	for i := range out {
		out[i] = ImportedVersion{
			ID: "v" + string(rune('1'+i)), Number: i + 1, Content: testContent(t, slug),
			CreatedAt: t0.Add(time.Duration(i) * time.Hour),
		}
	}
	return out
}

func importParams(t *testing.T) ImportParams {
	t.Helper()
	return ImportParams{
		ID: "a1", Kind: KindSkill, Slug: "deploy", FolderID: "f1", Status: StatusActive,
		Versions: importedVersions(t, "deploy", 3), CreatedAt: t0, UpdatedAt: t0.Add(5 * time.Hour),
	}
}

func testSource(synced int) *Source {
	return &Source{SourceRef: SourceRef{Host: "github.com", Repo: "acme/skills", Path: "deploy"}, SyncedVersion: synced}
}

func TestImportArtifactKeepsTheWholeHistory(t *testing.T) {
	p := importParams(t)
	p.Status = StatusArchived
	p.Versions[2].RestoredFrom = ptr(1)
	p.Versions[1].SourceCommit = ptr(strings.Repeat("a", 40))
	p.Source = testSource(2)
	a, history, err := ImportArtifact(p)
	if err != nil {
		t.Fatal(err)
	}
	if a.Current().Number != 3 || a.Status() != StatusArchived || a.Source().SyncedVersion != 2 || a.Pending() != nil {
		t.Fatalf("state: %+v", a.State())
	}
	if a.LoadedRevision() != 0 || a.State().UpdatedAt != p.UpdatedAt || a.State().CreatedAt != t0 || a.FolderID() != "f1" {
		t.Fatalf("state: %+v", a.State())
	}
	var numbers, bases []int
	for _, v := range history {
		numbers, bases = append(numbers, v.Number), append(bases, v.BaseVersion)
		if v.State != StatePublished || v.PublishedAt == nil || !v.PublishedAt.Equal(v.CreatedAt) {
			t.Fatalf("version %d: %+v", v.Number, v)
		}
	}
	if !slices.Equal(numbers, []int{1, 2, 3}) || !slices.Equal(bases, []int{0, 1, 2}) {
		t.Fatalf("numbers %v bases %v", numbers, bases)
	}
	if *history[0].PublishedAt != history[0].CreatedAt || *history[2].RestoredFrom != 1 || *history[1].SourceCommit != strings.Repeat("a", 40) {
		t.Fatalf("history: %+v", history)
	}
	if history[0].ID != "v1" || history[0].AuthorID != "u1" || history[0].RecordedAuthor != nil {
		t.Fatalf("history[0]: %+v", history[0])
	}
	ev := a.PullEvents()
	if len(ev) != 1 || ev[0].Type != EventVersionPublished || ev[0].Payload["version"] != 3 ||
		ev[0].Payload["artifactId"] != "a1" || ev[0].Payload["kind"] != "skill" || ev[0].Payload["slug"] != "deploy" {
		t.Fatalf("events: %+v", ev)
	}
}

func TestImportArtifactRecordsAnUnmatchedAuthor(t *testing.T) {
	p := importParams(t)
	p.Versions[0].Content.AuthorID = ""
	p.Versions[0].RecordedAuthor = ptr("admin")
	p.Versions[1].RecordedAuthor = ptr("") // an empty recorded name next to an author id is no name
	_, history, err := ImportArtifact(p)
	if err != nil {
		t.Fatal(err)
	}
	if history[0].RecordedAuthor == nil || *history[0].RecordedAuthor != "admin" || history[0].AuthorID != "" {
		t.Fatalf("history[0]: %+v", history[0])
	}
	if history[1].RecordedAuthor != nil {
		t.Fatalf("history[1]: %+v", history[1])
	}
	c := history[0].clone()
	*history[0].RecordedAuthor = "changed"
	if *c.RecordedAuthor != "admin" {
		t.Fatal("clone shares RecordedAuthor")
	}
}

func TestImportArtifactRefuses(t *testing.T) {
	cases := []struct {
		name, code, msg string
		edit            func(p *ImportParams)
	}{
		{"unknown kind", CodeUnknownKind, "", func(p *ImportParams) { p.Kind = "tool" }},
		{"bad slug", CodeInvalidSlug, "", func(p *ImportParams) { p.Slug = "Bad" }},
		{"reserved slug", CodeInvalidSlug, "/skills/new is the new-skill page", func(p *ImportParams) {
			p.Slug = "new"
			for i := range p.Versions {
				p.Versions[i].Content.Parsed.Name = "new"
			}
		}},
		{"name differs", CodeNameMismatch, "", func(p *ImportParams) { p.Versions[1].Content.Parsed.Name = "other" }},
		{"empty list", CodeInvalidImport, "an imported artifact needs at least one version", func(p *ImportParams) { p.Versions = nil }},
		{"gap", CodeInvalidImport, "version numbers must run from 1 without gaps", func(p *ImportParams) {
			p.Versions = p.Versions[:2]
			p.Versions[1].Number = 3
		}},
		{"starts at 2", CodeInvalidImport, "version numbers must run from 1 without gaps", func(p *ImportParams) {
			for i := range p.Versions {
				p.Versions[i].Number++
			}
		}},
		{"both authors", CodeInvalidImport, "version 2 must have exactly one author", func(p *ImportParams) {
			p.Versions[1].RecordedAuthor = ptr("admin")
		}},
		{"neither author", CodeInvalidImport, "version 2 must have exactly one author", func(p *ImportParams) {
			p.Versions[1].Content.AuthorID = ""
			p.Versions[1].RecordedAuthor = ptr("")
		}},
		{"restores itself", CodeInvalidImport, "version 3 restores version 3, which is not before it", func(p *ImportParams) {
			p.Versions[2].RestoredFrom = ptr(3)
		}},
		{"synced beyond", CodeInvalidImport, "source synced version 4 is not a version of the artifact", func(p *ImportParams) {
			p.Source = testSource(4)
		}},
		{"commit without source", CodeInvalidImport, "version 2 has a source commit but the artifact has no source", func(p *ImportParams) {
			p.Versions[1].SourceCommit = ptr(strings.Repeat("a", 40))
		}},
		{"status", CodeInvalidImport, `status "gone" is not active or archived`, func(p *ImportParams) { p.Status = "gone" }},
		{"no creation time", CodeInvalidImport, "an imported artifact needs its creation time", func(p *ImportParams) {
			p.CreatedAt = time.Time{}
		}},
		{"empty version id", CodeInvalidImport, "version 2 has no id", func(p *ImportParams) { p.Versions[1].ID = "" }},
		{"duplicate version id", CodeInvalidImport, `version 3 has the id "v1" of another version`, func(p *ImportParams) {
			p.Versions[2].ID = "v1"
		}},
		{"bad repo", CodeInvalidSource, "", func(p *ImportParams) {
			p.Source = testSource(1)
			p.Source.Repo = "bad"
		}},
		{"bad commit", CodeInvalidSource, "", func(p *ImportParams) {
			p.Source = testSource(1)
			p.Versions[0].SourceCommit = ptr("abc")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := importParams(t)
			c.edit(&p)
			_, _, err := ImportArtifact(p)
			if err == nil {
				t.Fatal("accepted")
			}
			if got := code(t, err); got != c.code {
				t.Fatalf("code %q, want %q (%v)", got, c.code, err)
			}
			if !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("message %q, want %q", err.Error(), c.msg)
			}
		})
	}
}

func TestImportFolderKeepsStatusAndTimes(t *testing.T) {
	s := FolderState{
		ID: "f1", Slug: "ops", Name: " Ops ", Description: "Operations", Status: FolderArchived,
		Revision: 7, CreatedAt: t0, UpdatedAt: t0.Add(time.Hour),
	}
	f, err := ImportFolder(s)
	if err != nil {
		t.Fatal(err)
	}
	got := f.State()
	if got.Status != FolderArchived || !got.CreatedAt.Equal(t0) || !got.UpdatedAt.Equal(t0.Add(time.Hour)) ||
		got.Name != "Ops" || got.Policy != nil || f.LoadedRevision() != 0 || len(f.PullEvents()) != 0 {
		t.Fatalf("folder: %+v", got)
	}

	refused := []struct {
		name, code string
		edit       func(s *FolderState)
	}{
		{"reserved slug", CodeInvalidSlug, func(s *FolderState) { s.Slug = "new" }},
		{"bad slug", CodeInvalidSlug, func(s *FolderState) { s.Slug = "Ops" }},
		{"policy", CodeInvalidImport, func(s *FolderState) { p := DefaultPolicy(); s.Policy = &p }},
		{"empty name", CodeInvalidFolder, func(s *FolderState) { s.Name = "" }},
		{"status", CodeInvalidImport, func(s *FolderState) { s.Status = "gone" }},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			bad := s
			c.edit(&bad)
			if _, err := ImportFolder(bad); err == nil || code(t, err) != c.code {
				t.Fatalf("err %v, want %s", err, c.code)
			}
		})
	}
}
