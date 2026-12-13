package artifacts_test

import (
	"context"
	"testing"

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
	if list, err := s.ListArtifacts(ctx, p, artifacts.KindSkill, ""); err != nil || len(list) != 1 {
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
