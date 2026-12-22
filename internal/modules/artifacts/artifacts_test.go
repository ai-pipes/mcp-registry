package artifacts_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

func TestParseArtifactEvent(t *testing.T) {
	// every event the aggregate raises survives the outbox round trip (ints become float64)
	a, err := domain.NewArtifact(domain.NewArtifactParams{
		ID: "a1", VersionID: "v1", Kind: domain.KindSkill, Slug: "alpha", FolderID: "f",
		Content: domain.Content{Parsed: domain.Parsed{Name: "alpha"}, Manifest: mustManifest(t)}, Now: t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	events := a.PullEvents()
	if len(events) != 1 || events[0].Type != artifacts.EventVersionPublished {
		t.Fatalf("events = %+v", events)
	}
	for _, payload := range []map[string]any{events[0].Payload, jsonRoundTrip(t, events[0].Payload)} {
		got, ok := artifacts.ParseArtifactEvent(payload)
		if !ok || got != (artifacts.ArtifactEvent{ArtifactID: "a1", Kind: artifacts.KindSkill, Slug: "alpha", Version: 1}) {
			t.Fatalf("parsed = %+v, %v", got, ok)
		}
	}
	got, ok := artifacts.ParseArtifactEvent(map[string]any{"artifactId": "a", "kind": "subagent", "slug": "s", "versionId": "v"})
	if !ok || got.Version != 0 || got.Kind != artifacts.KindSubagent {
		t.Fatalf("event without a number = %+v, %v", got, ok)
	}
	for name, bad := range map[string]map[string]any{
		"no slug":       {"artifactId": "a", "kind": "skill", "version": 1},
		"no id":         {"kind": "skill", "slug": "s"},
		"no kind":       {"artifactId": "a", "slug": "s"},
		"unknown kind":  {"artifactId": "a", "kind": "widget", "slug": "s"},
		"empty slug":    {"artifactId": "a", "kind": "skill", "slug": ""},
		"version text":  {"artifactId": "a", "kind": "skill", "slug": "s", "version": "1"},
		"slug not text": {"artifactId": "a", "kind": "skill", "slug": 5},
	} {
		if _, ok := artifacts.ParseArtifactEvent(bad); ok {
			t.Errorf("%s accepted", name)
		}
	}
	if len(artifacts.EventTypes()) != len(domain.EventTypes()) {
		t.Fatal("EventTypes differs from the domain's")
	}
}

func TestServiceDelegates(t *testing.T) {
	d := newDeps(t)
	s := artifacts.New(d)
	ctx := context.Background()
	p := artifacts.Principal{UserID: "u"}
	v, err := s.CreateArtifact(ctx, artifacts.CreateArtifactCommand{
		Principal: p, Kind: artifacts.KindSkill, Slug: "alpha",
		Files: []artifacts.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: alpha\ndescription: d\n---\nbody")}},
	})
	if err != nil || v.Number != 1 || v.State != artifacts.StatePublished {
		t.Fatalf("create = %+v, %v", v, err)
	}
	got, err := s.GetArtifact(ctx, p, artifacts.KindSkill, "alpha")
	if err != nil || got.Current == nil || got.FolderSlug != "general" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if list, err := s.ListArtifacts(ctx, artifacts.ListQuery{Principal: p, Kind: artifacts.KindSkill, Limit: 10}); err != nil || len(list.Artifacts) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if h, err := s.History(ctx, p, artifacts.KindSkill, "alpha"); err != nil || len(h) != 1 {
		t.Fatalf("history = %+v, %v", h, err)
	}
	if b, _, err := s.GetFile(ctx, p, artifacts.KindSkill, "alpha", 0, "SKILL.md"); err != nil || len(b) == 0 {
		t.Fatalf("file = %q, %v", b, err)
	}
	if items, err := s.PendingReviews(ctx, p); err != nil || len(items) != 0 {
		t.Fatalf("pending = %+v, %v", items, err)
	}
	cmd := artifacts.ArtifactCommand{Principal: p, Kind: artifacts.KindSkill, Slug: "alpha"}
	if err := s.ArchiveArtifact(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	if err := s.UnarchiveArtifact(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitVersion(ctx, artifacts.SubmitVersionCommand{
		Principal: p, Kind: artifacts.KindSkill, Slug: "alpha", BaseVersion: 1,
		Files: []artifacts.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: alpha\ndescription: d\n---\nv2")}},
	}); err != nil {
		t.Fatal(err)
	}
	if v, err := s.RestoreVersion(ctx, artifacts.RestoreVersionCommand{Principal: p, Kind: artifacts.KindSkill, Slug: "alpha", Version: 1, BaseVersion: 2}); err != nil || v.Number != 3 {
		t.Fatalf("restore = %+v, %v", v, err)
	}
	if err := s.MoveArtifact(ctx, artifacts.MoveArtifactCommand{Principal: p, Kind: artifacts.KindSkill, Slug: "alpha", ToFolder: "general"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApproveVersion(ctx, artifacts.ReviewCommand{Principal: p, Kind: artifacts.KindSkill, Slug: "alpha", VersionID: "x"}); err == nil {
		t.Fatal("approve without a pending version")
	}
	if _, err := s.RejectVersion(ctx, artifacts.ReviewCommand{Principal: p, Kind: artifacts.KindSkill, Slug: "alpha", VersionID: "x"}); err == nil {
		t.Fatal("reject without a pending version")
	}
	a, _ := d.Artifacts.FindBySlug(ctx, artifacts.KindSkill, "alpha")
	if ok, err := s.CanSee(ctx, p, a); err != nil || !ok {
		t.Fatalf("CanSee = %v, %v", ok, err)
	}
}

func TestServiceIndexSourceDelegates(t *testing.T) {
	d := newDeps(t)
	s := artifacts.New(d)
	ctx := context.Background()
	if _, err := s.CreateArtifact(ctx, artifacts.CreateArtifactCommand{
		Principal: artifacts.Principal{UserID: "u"}, Kind: artifacts.KindSkill, Slug: "alpha",
		Files: []artifacts.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: alpha\ndescription: d\n---\n body ")}},
	}); err != nil {
		t.Fatal(err)
	}
	ids, err := s.ArtifactIDsForIndex(ctx)
	if err != nil || len(ids) != 1 {
		t.Fatalf("ids = %v, %v", ids, err)
	}
	src, err := s.ArtifactForIndex(ctx, ids[0])
	if err != nil || src == nil || src.Slug != "alpha" || src.Body != "body" || src.FolderID != "f" {
		t.Fatalf("source = %+v, %v", src, err)
	}
}

func TestServiceSearchAndServedSkillDelegate(t *testing.T) {
	d := newDeps(t)
	s := artifacts.New(d)
	ctx := context.Background()
	p := artifacts.Principal{UserID: "u"}
	if _, err := s.CreateArtifact(ctx, artifacts.CreateArtifactCommand{
		Principal: p, Kind: artifacts.KindSkill, Slug: "alpha",
		Files: []artifacts.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: alpha\ndescription: d\n---\nbody")}},
	}); err != nil {
		t.Fatal(err)
	}
	a, _ := d.Artifacts.FindBySlug(ctx, artifacts.KindSkill, "alpha")
	d.Search.(*search).ids = []string{a.ID()}
	var res artifacts.SearchResult
	res, err := s.SearchArtifacts(ctx, artifacts.SearchQuery{Principal: p, Kind: artifacts.KindSkill, Query: "alpha", Limit: 5})
	var hit artifacts.ArtifactHit
	if len(res.Hits) == 1 {
		hit = res.Hits[0]
	}
	if err != nil || len(res.Hits) != 1 || res.UnknownFolder != "" || hit.Score != 1 || hit.Artifact.Slug != "alpha" {
		t.Fatalf("search = %+v, %v", res, err)
	}
	if v, err := s.ServedSkill(ctx, p, "alpha"); err != nil || v == nil || v.Current == nil {
		t.Fatalf("served = %+v, %v", v, err)
	}
	if v, err := s.ServedSkill(ctx, p, "missing"); err != nil || v != nil {
		t.Fatalf("served missing = %+v, %v", v, err)
	}
}

func TestServiceFolderAndSkillSetMethodsDelegate(t *testing.T) {
	d := newDeps(t)
	s := artifacts.New(d)
	ctx := context.Background()
	admin := artifacts.Principal{UserID: "admin", Role: "admin"} // identity's admin role (the root may not import identity)
	user := artifacts.Principal{UserID: "u"}

	created, err := s.CreateFolder(ctx, artifacts.CreateFolderCommand{Principal: admin, Slug: "docs", Name: "Docs", Description: "d"})
	if err != nil || created.Slug != "docs" || !created.CanReview || len(created.Counts) != 2 {
		t.Fatalf("create folder = %+v, %v", created, err)
	}
	if f, err := s.EditFolder(ctx, artifacts.EditFolderCommand{Principal: admin, Slug: "docs", Name: "Documents", Description: "d"}); err != nil || f.Name != "Documents" {
		t.Fatalf("edit folder = %+v, %v", f, err)
	}
	policy := artifacts.Policy{
		Visibility: kernel.Access{Kind: kernel.AccessAll}, Publishers: kernel.Access{Kind: kernel.AccessAll},
		Review: artifacts.ReviewNone,
	}
	if f, err := s.SetFolderPolicy(ctx, artifacts.SetFolderPolicyCommand{Principal: admin, Slug: "docs", Policy: &policy}); err != nil || !f.OwnPolicy {
		t.Fatalf("set policy = %+v, %v", f, err)
	}
	if f, err := s.ArchiveFolder(ctx, artifacts.FolderCommand{Principal: admin, Slug: "docs"}); err != nil || f.Status != artifacts.FolderArchived {
		t.Fatalf("archive folder = %+v, %v", f, err)
	}
	if f, err := s.UnarchiveFolder(ctx, artifacts.FolderCommand{Principal: admin, Slug: "docs"}); err != nil || f.Status != artifacts.FolderActive {
		t.Fatalf("unarchive folder = %+v, %v", f, err)
	}
	if _, err := s.ArchiveFolder(ctx, artifacts.FolderCommand{Principal: admin, Slug: "general"}); !hasCode(err, artifacts.CodeInvalidFolder) {
		t.Fatalf("archive general: %v", err)
	}
	if list, err := s.ListFolders(ctx, user, "all"); err != nil || len(list) != 2 {
		t.Fatalf("list folders = %+v, %v", list, err)
	}

	if _, err := s.CreateArtifact(ctx, artifacts.CreateArtifactCommand{
		Principal: user, Kind: artifacts.KindSkill, Slug: "alpha",
		Files: []artifacts.FileInput{{Path: "SKILL.md", Bytes: []byte("---\nname: alpha\ndescription: d\n---\nbody")}},
	}); err != nil {
		t.Fatal(err)
	}
	if v, err := s.GetVersion(ctx, user, artifacts.KindSkill, "alpha", 1); err != nil || v.Number != 1 {
		t.Fatalf("get version = %+v, %v", v, err)
	}
	if d, err := s.DiffVersions(ctx, artifacts.DiffQuery{Principal: user, Kind: artifacts.KindSkill, Slug: "alpha", From: 0, To: 1}); err != nil || len(d) != 1 || d[0].Path != "SKILL.md" || d[0].Status != "added" || d[0].Patch == nil {
		t.Fatalf("diff = %+v, %v", d, err)
	}
	if _, err := s.DiffVersions(ctx, artifacts.DiffQuery{Principal: user, Kind: artifacts.KindSkill, Slug: "alpha", From: 1, ToPending: true}); !hasCode(err, artifacts.CodeNotFound) {
		t.Fatalf("diff against a missing pending version: %v", err)
	}
	all := kernel.Access{Kind: kernel.AccessAll}
	if err := s.SetBaseline(ctx, artifacts.SetBaselineCommand{Principal: admin, Slug: "alpha", Access: all, Mode: artifacts.BaselineDefault}); err != nil {
		t.Fatal(err)
	}
	if b, err := s.ListBaselines(ctx, admin); err != nil || len(b) != 1 || b[0].Mode != artifacts.BaselineDefault {
		t.Fatalf("baselines = %+v, %v", b, err)
	}
	if c, err := s.CheckBaseline(ctx, artifacts.BaselineCheckQuery{Principal: admin, Slug: "alpha", Access: all}); err != nil || c.FolderSlug != "general" || c.Unreached.Everyone {
		t.Fatalf("baseline check = %+v, %v", c, err)
	}
	if a, err := s.ExplainAccess(ctx, artifacts.AccessQuery{Principal: admin, Kind: artifacts.KindSkill, Slug: "alpha"}); err != nil || !a.Published || a.Baseline == nil {
		t.Fatalf("access = %+v, %v", a, err)
	}
	if set, err := s.SkillSetFor(ctx, user); err != nil || len(set) != 1 || set[0].Required {
		t.Fatalf("skill set = %+v, %v", set, err)
	}
	if err := s.SetHidden(ctx, artifacts.HideCommand{Principal: user, Slug: "alpha", Hidden: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Subscribe(ctx, artifacts.SubscriptionCommand{Principal: user, FolderSlug: "docs"}); err != nil {
		t.Fatal(err)
	}
	c, err := s.MyChoices(ctx, user)
	if want := (artifacts.Choices{Skills: []string{}, Folders: []string{"docs"}, Hidden: []string{"alpha"}}); err != nil || !reflect.DeepEqual(c, want) {
		t.Fatalf("choices = %+v, %v", c, err)
	}
	if err := s.Unsubscribe(ctx, artifacts.SubscriptionCommand{Principal: user, FolderSlug: "docs"}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.MyChoices(ctx, user); err != nil || len(c.Folders) != 0 {
		t.Fatalf("choices after unsubscribe = %+v, %v", c, err)
	}
	if err := s.RemoveBaseline(ctx, artifacts.BaselineCommand{Principal: admin, Slug: "alpha"}); err != nil {
		t.Fatal(err)
	}
	if b, err := s.ListBaselines(ctx, admin); err != nil || len(b) != 0 {
		t.Fatalf("baselines after remove = %+v, %v", b, err)
	}
	if _, err := s.SubmitVersion(ctx, artifacts.SubmitVersionCommand{
		Principal: user, Kind: artifacts.KindSkill, Slug: "alpha", BaseVersion: 1, Keep: make([]string, 501),
	}); !hasCode(err, artifacts.CodeLimitExceeded) {
		t.Fatalf("keep limit: %v", err)
	}
	b, _ := s.ListBaselines(ctx, admin)
	set, _ := s.SkillSetFor(ctx, user)
	aliasesCompile(d.People, set, created.FolderView, created.Counts[artifacts.KindSkill],
		artifacts.ReviewRequired, artifacts.BaselineRequired, artifacts.FolderActive, b)
}

// aliasesCompile takes a value of every alias the delegation test does not otherwise name.
func aliasesCompile(artifacts.People, []artifacts.SkillSetEntry, artifacts.FolderView, artifacts.FolderCounts,
	artifacts.ReviewMode, artifacts.BaselineMode, artifacts.FolderStatus, []artifacts.BaselineView,
) {
	var _ artifacts.Version
}

func hasCode(err error, code string) bool {
	de, ok := kernel.AsDomainError(err)
	return ok && de.Code == code
}

func TestServiceImportMethodsDelegate(t *testing.T) {
	s := artifacts.New(newDeps(t))
	ctx := context.Background()
	f, err := s.ImportFolder(ctx, artifacts.ImportFolderCommand{
		ID: "src-docs", Slug: "docs", Name: "Docs", Description: "d", Status: artifacts.FolderActive, DryRun: true,
	})
	if err != nil || f.Outcome != artifacts.FolderImported || f.FolderID != "src-docs" {
		t.Fatalf("import folder = %+v, %v", f, err)
	}
	if f, err := s.ImportFolder(ctx, artifacts.ImportFolderCommand{ID: "f", Slug: "general", Name: "General", Description: "g", Status: artifacts.FolderActive}); err != nil || f.Outcome != artifacts.FolderExists {
		t.Fatalf("import general = %+v, %v", f, err)
	}
	md := []byte("---\nname: alpha\ndescription: d\n---\nbody")
	a, err := s.ImportArtifact(ctx, artifacts.ImportArtifactCommand{
		ID: "src-alpha", Kind: artifacts.KindSkill, Slug: "alpha", FolderID: "f", Status: artifacts.StatusActive, DryRun: true, CreatedAt: t0,
		Versions: []artifacts.ImportVersion{{Number: 1, AuthorID: "u", Files: []artifacts.ImportFile{
			{Path: "SKILL.md", Bytes: md, SHA256: hasher{}.SHA256(md)},
		}}},
	})
	if err != nil || a.Outcome != artifacts.ImportImported || a.Versions != 1 {
		t.Fatalf("import artifact = %+v, %v", a, err)
	}
	if artifacts.ImportUnchanged != "unchanged" || artifacts.ImportDiffers != "differs" || artifacts.FolderMerged != "merged" {
		t.Fatal("outcome constants")
	}
}
