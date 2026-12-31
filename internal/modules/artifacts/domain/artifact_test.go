package domain

import (
	"strings"
	"testing"
	"time"
)

func testContent(t *testing.T, name string) Content {
	t.Helper()
	m, err := NewManifest([]ManifestEntry{{Path: "SKILL.md", SHA256: "aa", Size: 3}}, "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	return Content{
		Parsed:   Parsed{Name: name, Description: "d", Fields: map[string]any{"k": []any{"v"}}},
		Manifest: m, AuthorID: "u1",
	}
}

func newTestArtifact(t *testing.T, review bool) *Artifact {
	t.Helper()
	a, err := NewArtifact(NewArtifactParams{
		ID: "a1", VersionID: "v1", Kind: KindSkill, Slug: "deploy", FolderID: "f1",
		Content: testContent(t, "deploy"), Review: review, Now: t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func submit(t *testing.T, a *Artifact, id string, base int, review bool) *Version {
	t.Helper()
	v, err := a.Submit(SubmitParams{VersionID: id, Content: testContent(t, a.Slug()), BaseVersion: base, Review: review, Now: t0.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestNewArtifactPublishesWithoutReview(t *testing.T) {
	a := newTestArtifact(t, false)
	if a.CurrentNumber() != 1 || a.Pending() != nil || a.Current().State != StatePublished || a.Current().PublishedAt == nil {
		t.Fatalf("state: %+v", a.State())
	}
	if !a.State().CreatedAt.Equal(a.State().UpdatedAt) || a.State().CreatedAt.IsZero() ||
		!RehydrateArtifact(a.State()).State().CreatedAt.Equal(a.State().CreatedAt) {
		t.Fatalf("times: %+v", a.State())
	}
	if a.LoadedRevision() != 0 || a.State().Revision != 0 || a.ID() != "a1" || a.Kind() != KindSkill || a.Status() != StatusActive || a.FolderID() != "f1" {
		t.Fatal("accessors")
	}
	ev := a.PullEvents()
	if len(ev) != 1 || ev[0].Type != "artifacts.version_published" || ev[0].Payload["version"] != 1 || ev[0].Payload["kind"] != "skill" {
		t.Fatalf("events: %+v", ev)
	}
	if len(a.PullEvents()) != 0 {
		t.Fatal("events not cleared")
	}
}

func TestNewArtifactWithReviewIsPending(t *testing.T) {
	a := newTestArtifact(t, true)
	if a.Current() != nil || a.CurrentNumber() != 0 || a.Pending().State != StatePending || a.Pending().Number != 0 || a.Pending().BaseVersion != 0 {
		t.Fatalf("state: %+v", a.State())
	}
	ev := a.PullEvents()
	if len(ev) != 1 || ev[0].Type != "artifacts.version_submitted" || ev[0].Payload["versionId"] != "v1" {
		t.Fatalf("events: %+v", ev)
	}
}

func TestNewArtifactRejects(t *testing.T) {
	base := NewArtifactParams{ID: "a", VersionID: "v", Kind: KindSubagent, Slug: "x", FolderID: "f", Content: testContent(t, "x"), Now: t0}
	cases := []struct {
		name string
		mod  func(p *NewArtifactParams)
		code string
		msg  string
	}{
		{"unknown kind", func(p *NewArtifactParams) { p.Kind = "nope" }, CodeUnknownKind, ""},
		{"bad slug", func(p *NewArtifactParams) { p.Slug = "Bad" }, CodeInvalidSlug, ""},
		{"reserved", func(p *NewArtifactParams) { p.Slug = "new"; p.Content = testContent(t, "new") }, CodeInvalidSlug, `slug "new" is reserved: /subagents/new is the new-subagent page`},
		{"name mismatch", func(p *NewArtifactParams) { p.Content = testContent(t, "y") }, CodeNameMismatch, `frontmatter name "y" must equal slug "x"`},
		{"source only", func(p *NewArtifactParams) { p.Source = &SourceRef{Host: "github.com", Repo: "o/r"} }, CodeInvalidSource, "go together"},
		{"commit only", func(p *NewArtifactParams) { c := strings.Repeat("a", 40); p.SourceCommit = &c }, CodeInvalidSource, "go together"},
	}
	for _, c := range cases {
		p := base
		c.mod(&p)
		_, err := NewArtifact(p)
		if err == nil || code(t, err) != c.code || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestSubmitStaleBase(t *testing.T) {
	a := newTestArtifact(t, false)
	_, err := a.Submit(SubmitParams{VersionID: "v2", Content: testContent(t, "deploy"), BaseVersion: 0, Now: t0})
	if code(t, err) != CodeVersionConflict || !strings.Contains(err.Error(), "base version 0 is stale; current is 1") {
		t.Fatalf("got %v", err)
	}
	_, err = a.Submit(SubmitParams{VersionID: "v2", Content: testContent(t, "other"), BaseVersion: 1, Now: t0})
	if code(t, err) != CodeNameMismatch {
		t.Fatalf("got %v", err)
	}
}

func TestSubmitPublishesNext(t *testing.T) {
	a := newTestArtifact(t, false)
	v := submit(t, a, "v2", 1, false)
	if v.Number != 2 || a.CurrentNumber() != 2 || a.LoadedRevision() != 0 {
		t.Fatalf("number %d", v.Number)
	}
	// returned versions do not alias the aggregate
	v.Parsed.Fields["k"] = "mutated"
	if _, ok := a.Current().Parsed.Fields["k"].([]any); !ok {
		t.Fatal("aliased fields")
	}
}

func TestSubmitReplacesPending(t *testing.T) {
	a := newTestArtifact(t, false)
	submit(t, a, "p1", 1, true)
	submit(t, a, "p2", 1, true)
	if a.Pending().ID != "p2" || a.Pending().BaseVersion != 1 || a.CurrentNumber() != 1 {
		t.Fatalf("state: %+v", a.State())
	}
}

func TestApproveAfterInterveningPublish(t *testing.T) {
	a := newTestArtifact(t, false)
	submit(t, a, "p1", 1, true)
	submit(t, a, "v2", 1, false)
	_, err := a.Approve(ReviewParams{VersionID: "p1", ReviewerID: "r", Now: t0})
	if code(t, err) != CodeVersionConflict || a.CurrentNumber() != 2 || a.Pending() == nil {
		t.Fatalf("got %v", err)
	}
}

func TestApprovePublishesNextNumber(t *testing.T) {
	a := newTestArtifact(t, false)
	submit(t, a, "p1", 1, true)
	a.PullEvents()
	note := "ok"
	at := t0.Add(2 * time.Hour)
	v, err := a.Approve(ReviewParams{VersionID: "p1", ReviewerID: "r1", Note: &note, Now: at})
	if err != nil {
		t.Fatal(err)
	}
	if v.Number != 2 || v.State != StatePublished || *v.ReviewerID != "r1" || *v.ReviewNote != "ok" || !v.PublishedAt.Equal(at) || a.Pending() != nil || a.CurrentNumber() != 2 {
		t.Fatalf("version: %+v", v)
	}
	ev := a.PullEvents()
	if len(ev) != 1 || ev[0].Type != "artifacts.version_published" || ev[0].Payload["version"] != 2 {
		t.Fatalf("events: %+v", ev)
	}
}

func TestApproveFirstPendingOfNewArtifact(t *testing.T) {
	a := newTestArtifact(t, true)
	v, err := a.Approve(ReviewParams{VersionID: "v1", ReviewerID: "r", Now: t0})
	if err != nil || v.Number != 1 || a.CurrentNumber() != 1 {
		t.Fatalf("got %v %+v", err, v)
	}
}

func TestRejectClearsPending(t *testing.T) {
	a := newTestArtifact(t, false)
	submit(t, a, "p1", 1, true)
	a.PullEvents()
	v, err := a.Reject(ReviewParams{VersionID: "p1", ReviewerID: "r", Now: t0})
	if err != nil || v.State != StateRejected || v.Number != 0 || a.Pending() != nil {
		t.Fatalf("got %v %+v", err, v)
	}
	ev := a.PullEvents()
	if len(ev) != 1 || ev[0].Type != "artifacts.version_rejected" || ev[0].Payload["versionId"] != "p1" {
		t.Fatalf("events: %+v", ev)
	}
}

func TestReviewNoPending(t *testing.T) {
	a := newTestArtifact(t, false)
	for _, f := range []func(ReviewParams) (*Version, error){a.Approve, a.Reject} {
		if _, err := f(ReviewParams{VersionID: "x", Now: t0}); code(t, err) != CodeNoPending {
			t.Fatalf("got %v", err)
		}
	}
	submit(t, a, "p1", 1, true)
	if _, err := a.Approve(ReviewParams{VersionID: "other", Now: t0}); code(t, err) != CodeNoPending {
		t.Fatalf("got %v", err)
	}
}

func TestRestoreMessageAndOrigin(t *testing.T) {
	a := newTestArtifact(t, false)
	submit(t, a, "v2", 1, false)
	from := a.Current().clone()
	from.Number = 1
	v, err := a.Restore(RestoreParams{VersionID: "v3", From: from, BaseVersion: 2, AuthorID: "u2", Now: t0})
	if err != nil {
		t.Fatal(err)
	}
	if *v.Message != "Rollback to version 1" || *v.RestoredFrom != 1 || v.SourceCommit != nil || v.Number != 3 || v.AuthorID != "u2" {
		t.Fatalf("version: %+v", v)
	}
	if _, err := a.Restore(RestoreParams{VersionID: "v4", From: from, BaseVersion: 1, Now: t0}); code(t, err) != CodeVersionConflict {
		t.Fatalf("got %v", err)
	}
	r, err := a.Restore(RestoreParams{VersionID: "v5", From: from, BaseVersion: 3, Review: true, Now: t0})
	if err != nil || r.State != StatePending || a.Pending().ID != "v5" {
		t.Fatalf("got %v", err)
	}
}

func TestSourceCommitRules(t *testing.T) {
	a := newTestArtifact(t, false)
	commit := strings.Repeat("a", 40)
	_, err := a.Submit(SubmitParams{VersionID: "v2", Content: testContent(t, "deploy"), BaseVersion: 1, SourceCommit: &commit, Now: t0})
	if code(t, err) != CodeNotImported || !strings.Contains(err.Error(), `skill "deploy" was not imported from a source`) {
		t.Fatalf("got %v", err)
	}
	ref := "main"
	src := SourceRef{Host: "github.com", Repo: "o/r", Path: "x", Ref: &ref}
	s, err := NewArtifact(NewArtifactParams{ID: "a2", VersionID: "v1", Kind: KindSkill, Slug: "deploy", FolderID: "f", Content: testContent(t, "deploy"), Source: &src, SourceCommit: &commit, Now: t0})
	if err != nil {
		t.Fatal(err)
	}
	if s.Source().SyncedVersion != 1 || *s.Source().Ref != "main" {
		t.Fatalf("source: %+v", s.Source())
	}
	*src.Ref = "changed"
	if *s.Source().Ref != "main" {
		t.Fatal("source aliased")
	}
	if _, err := s.Submit(SubmitParams{VersionID: "v2", Content: testContent(t, "deploy"), BaseVersion: 1, SourceCommit: &commit, Now: t0}); err != nil {
		t.Fatal(err)
	}
	if s.Source().SyncedVersion != 2 {
		t.Fatalf("synced %d", s.Source().SyncedVersion)
	}
	// a reviewed sourced version syncs only on approval
	if _, err := s.Submit(SubmitParams{VersionID: "p", Content: testContent(t, "deploy"), BaseVersion: 2, SourceCommit: &commit, Review: true, Now: t0}); err != nil {
		t.Fatal(err)
	}
	if s.Source().SyncedVersion != 2 {
		t.Fatal("synced before approval")
	}
	if _, err := s.Approve(ReviewParams{VersionID: "p", ReviewerID: "r", Now: t0}); err != nil || s.Source().SyncedVersion != 3 {
		t.Fatalf("approve: %v %d", err, s.Source().SyncedVersion)
	}
	// reviewed first version of a sourced artifact is not synced yet
	r, _ := NewArtifact(NewArtifactParams{ID: "a3", VersionID: "v1", Kind: KindSkill, Slug: "deploy", FolderID: "f", Content: testContent(t, "deploy"), Source: &src, SourceCommit: &commit, Review: true, Now: t0})
	if r.Source().SyncedVersion != 0 {
		t.Fatal("synced early")
	}
}

func TestArchivedGuards(t *testing.T) {
	a := newTestArtifact(t, false)
	submit(t, a, "p1", 1, true)
	a.PullEvents()
	if !a.Archive(t0) || a.Status() != StatusArchived {
		t.Fatal("archive")
	}
	if len(a.PullEvents()) != 1 {
		t.Fatal("archive event")
	}
	if a.Archive(t0) || len(a.PullEvents()) != 0 {
		t.Fatal("second archive must be a no-op")
	}
	if _, err := a.Submit(SubmitParams{VersionID: "x", Content: testContent(t, "deploy"), BaseVersion: 1, Now: t0}); code(t, err) != CodeArchived || !strings.Contains(err.Error(), `skill "deploy" is archived`) {
		t.Fatalf("submit: %v", err)
	}
	if _, err := a.Restore(RestoreParams{VersionID: "x", From: *a.Current(), BaseVersion: 1, Now: t0}); code(t, err) != CodeArchived {
		t.Fatalf("restore: %v", err)
	}
	if _, err := a.Approve(ReviewParams{VersionID: "p1", Now: t0}); code(t, err) != CodeArchived {
		t.Fatalf("approve: %v", err)
	}
	if _, err := a.Reject(ReviewParams{VersionID: "p1", Now: t0}); code(t, err) != CodeArchived {
		t.Fatalf("reject: %v", err)
	}
	if _, err := a.MoveTo("f2", "ops", t0); code(t, err) != CodeArchived {
		t.Fatalf("move: %v", err)
	}
	if !a.Unarchive(t0) || a.Unarchive(t0) || a.Status() != StatusActive {
		t.Fatal("unarchive")
	}
	if ev := a.PullEvents(); len(ev) != 1 || ev[0].Type != "artifacts.unarchived" {
		t.Fatalf("events %+v", ev)
	}
}

func TestMoveTo(t *testing.T) {
	a := newTestArtifact(t, false)
	a.PullEvents()
	if moved, err := a.MoveTo("f1", "ops", t0); moved || err != nil {
		t.Fatal("same folder")
	}
	moved, err := a.MoveTo("f2", "ops", t0)
	if !moved || err != nil || a.FolderID() != "f2" || a.LoadedRevision() != 0 {
		t.Fatal("move")
	}
	ev := a.PullEvents()
	if len(ev) != 1 || ev[0].Type != "artifacts.moved" || ev[0].Payload["folder"] != "ops" {
		t.Fatalf("events %+v", ev)
	}
}

func TestRehydrateRoundTrip(t *testing.T) {
	a := newTestArtifact(t, false)
	submit(t, a, "p1", 1, true)
	st0 := a.State()
	st0.Revision = 7
	b := RehydrateArtifact(st0)
	if b.CurrentNumber() != 1 || b.LoadedRevision() != 7 || b.State().Revision != 7 || b.Pending().ID != "p1" || len(b.PullEvents()) != 0 || b.Source() != nil {
		t.Fatalf("state: %+v", b.State())
	}
	submit(t, b, "v2", 1, false)
	if b.LoadedRevision() != 7 {
		t.Fatal("loaded revision moved")
	}
	ref := "r"
	st := a.State()
	st.Source = &Source{SourceRef: SourceRef{Host: "github.com", Repo: "o/r", Ref: &ref}, SyncedVersion: 4}
	if c := RehydrateArtifact(st); c.Source().SyncedVersion != 4 {
		t.Fatal("source")
	}
}

func TestEventTypesIncludeArtifactEvents(t *testing.T) {
	if len(EventTypes()) != 9 {
		t.Fatalf("got %v", EventTypes())
	}
}

func TestCloneValue(t *testing.T) {
	in := map[string]any{"l": []string{"a"}, "n": 1}
	out := cloneParsed(Parsed{Fields: in}).Fields
	out["l"].([]string)[0] = "z"
	if in["l"].([]string)[0] != "a" {
		t.Fatal("aliased")
	}
}

func TestRejectedIsKeptUntilReload(t *testing.T) {
	a := newTestArtifact(t, false)
	if a.Rejected() != nil {
		t.Fatal("a fresh artifact has a rejected version")
	}
	submit(t, a, "p1", 1, true)
	note := "no"
	if _, err := a.Reject(ReviewParams{VersionID: "p1", ReviewerID: "rev", Note: &note, Now: t0}); err != nil {
		t.Fatal(err)
	}
	r := a.Rejected()
	if r == nil || r.State != StateRejected || *r.ReviewerID != "rev" || *r.ReviewNote != "no" {
		t.Fatalf("rejected = %+v", r)
	}
	if a.Pending() != nil {
		t.Fatal("pending kept")
	}
	if RehydrateArtifact(a.State()).Rejected() != nil {
		t.Fatal("a reloaded artifact has a rejected version")
	}
}

// Only a rejection has a time of rejection: an approved version has the time it was published.
func TestRejectRecordsWhen(t *testing.T) {
	a := newTestArtifact(t, false)
	at := t0.Add(time.Hour)
	submit(t, a, "p1", 1, true)
	v, err := a.Reject(ReviewParams{VersionID: "p1", ReviewerID: "r", Now: at})
	if err != nil {
		t.Fatal(err)
	}
	kept := a.Rejected()
	if v.RejectedAt == nil || !v.RejectedAt.Equal(at) || kept.RejectedAt == nil || !kept.RejectedAt.Equal(at) {
		t.Fatalf("rejected at %v, kept %v; want %v", v.RejectedAt, kept.RejectedAt, at)
	}
	*v.RejectedAt = t0
	if !a.Rejected().RejectedAt.Equal(at) {
		t.Fatal("the returned version shares its time with the aggregate")
	}

	submit(t, a, "p2", 1, true)
	if p := a.Pending(); p.RejectedAt != nil {
		t.Fatalf("a waiting version was rejected at %v", p.RejectedAt)
	}
	if v, err = a.Approve(ReviewParams{VersionID: "p2", ReviewerID: "r", Now: at}); err != nil || v.RejectedAt != nil {
		t.Fatalf("approved: %+v, %v", v, err)
	}
}
