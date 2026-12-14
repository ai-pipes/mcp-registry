package app_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

func hitSlugs(hits []app.ArtifactHit) []string {
	out := []string{}
	for _, h := range hits {
		out = append(out, h.Artifact.Slug)
	}
	return out
}

func skillQuery(query string, limit int, folders []string) app.SearchQuery {
	return app.SearchQuery{Principal: member, Kind: domain.KindSkill, Query: query, Limit: limit, FolderSlugs: folders}
}

// The index is updated asynchronously, so its folder can be stale after a move: s5 was just moved
// into a folder the member cannot see, but the index still answers it first. It is dropped before
// the limit (and so not counted), and the hidden folder never reaches the search.
func TestSearchRechecksTheLiveFolder(t *testing.T) {
	e := newEnv()
	a := e.addFolder(t, "a", nil)
	h := e.addFolder(t, "h", hiddenPolicy())
	for _, slug := range []string{"s1", "s2", "s3", "s4", "s5"} {
		e.addSkill(t, slug, a)
	}
	if _, err := e.artifacts.byID["a-s5"].MoveTo(h.ID(), h.Slug(), t0); err != nil {
		t.Fatal(err)
	}
	e.search.ids = []string{"a-s5", "a-s1", "a-s2", "a-s3", "a-s4"}

	got, err := app.SearchArtifacts(context.Background(), e.deps, skillQuery(" find ", 3, nil))
	if err != nil {
		t.Fatal(err)
	}
	if s := hitSlugs(got.Hits); !reflect.DeepEqual(s, []string{"s1", "s2", "s3"}) {
		t.Fatalf("hits = %v, want [s1 s2 s3]", s)
	}
	if got.Hits[0].Score != 0.5 || got.Hits[2].Score != 0.25 || got.Hits[0].Artifact.FolderSlug != "a" {
		t.Fatalf("hits = %+v", got.Hits)
	}
	if got.UnknownFolder != "" {
		t.Fatalf("unknown folder = %q", got.UnknownFolder)
	}
	want := []searchCall{{query: "find", limit: 50, kinds: []string{"skill"}, folderIDs: []string{a.ID()}}}
	if !reflect.DeepEqual(e.search.calls, want) {
		t.Fatalf("calls = %+v, want %+v", e.search.calls, want)
	}
}

func TestSearchDropsWrongKindArchivedAndPending(t *testing.T) {
	e := newEnv()
	a := e.addFolder(t, "a", nil)
	e.addArtifact(t, domain.KindSubagent, "agent", a, false)
	e.addSkill(t, "old", a).Archive(t0)
	e.addArtifact(t, domain.KindSkill, "pending-only", a, true)
	e.search.ids = []string{"a-agent", "a-old", "a-pending-only", "a-deleted"}

	got, err := app.SearchArtifacts(context.Background(), e.deps, app.SearchQuery{Principal: admin, Kind: domain.KindSkill, Query: "x", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got.Hits == nil || len(got.Hits) != 0 {
		t.Fatalf("hits = %#v, want empty (not nil)", got.Hits)
	}
}

func TestSearchFolderFilter(t *testing.T) {
	e := newEnv()
	a := e.addFolder(t, "a", nil)
	e.addFolder(t, "h", hiddenPolicy())
	e.addFolder(t, "old", nil).Archive(t0)
	e.addSkill(t, "s1", a)
	e.search.ids = []string{"a-s1"}
	ctx := context.Background()

	got, err := app.SearchArtifacts(ctx, e.deps, skillQuery("x", 5, []string{"a", "a"}))
	if err != nil || !reflect.DeepEqual(hitSlugs(got.Hits), []string{"s1"}) {
		t.Fatalf("search = %+v, %v", got, err)
	}
	if len(e.search.calls) != 1 || !reflect.DeepEqual(e.search.calls[0].folderIDs, []string{a.ID()}) {
		t.Fatalf("calls = %+v, want folder ids [%s] once", e.search.calls, a.ID())
	}
	// An archived folder the principal sees is no unknown one (the listing shows its artifacts):
	// it is named apart and nothing is searched; an unknown or hidden folder named with it wins.
	for slugs, want := range map[string][]string{"old": {"old"}, "a old": {"a", "old"}} {
		e.search.calls = nil
		got, err := app.SearchArtifacts(ctx, e.deps, skillQuery("x", 5, want))
		if err != nil || got.ArchivedFolder != "old" || got.UnknownFolder != "" || got.Hits == nil || len(got.Hits) != 0 || len(e.search.calls) != 0 {
			t.Fatalf("%s: search = %#v, %v, calls %v", slugs, got, err, e.search.calls)
		}
	}
	if got, _ := app.SearchArtifacts(ctx, e.deps, skillQuery("x", 5, []string{"old", "h"})); got.UnknownFolder != "h" || got.ArchivedFolder != "" {
		t.Fatalf("old and h: %#v", got)
	}
	for _, slugs := range [][]string{{"a", "h"}, {"missing", "h"}} {
		e.search.calls = nil
		got, err := app.SearchArtifacts(ctx, e.deps, skillQuery("x", 5, slugs))
		want := slugs[len(slugs)-1]
		if slugs[0] != "a" {
			want = slugs[0]
		}
		if err != nil || got.UnknownFolder != want || got.Hits == nil || len(got.Hits) != 0 {
			t.Fatalf("%v: search = %#v, %v, want unknown %q", slugs, got, err, want)
		}
		if len(e.search.calls) != 0 {
			t.Fatalf("%v: search was called: %+v", slugs, e.search.calls)
		}
	}
}

func TestSearchWithoutAQueryOrFoldersDoesNotSearch(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	// No folder at all: nothing to search.
	if got, err := app.SearchArtifacts(ctx, e.deps, skillQuery("x", 5, nil)); err != nil || got.Hits == nil || len(got.Hits) != 0 {
		t.Fatalf("no folders: %#v, %v", got, err)
	}
	e.addFolder(t, "a", nil)
	for _, q := range []app.SearchQuery{skillQuery("  ", 5, nil), skillQuery(" \t", 5, nil), skillQuery("x", 0, nil), skillQuery("x", 5, []string{})} {
		got, err := app.SearchArtifacts(ctx, e.deps, q)
		if err != nil || got.Hits == nil || len(got.Hits) != 0 || got.UnknownFolder != "" {
			t.Fatalf("%+v: %#v, %v", q, got, err)
		}
	}
	if len(e.search.calls) != 0 {
		t.Fatalf("search was called: %+v", e.search.calls)
	}
}

func TestSearchFailureIsTheError(t *testing.T) {
	e := newEnv()
	e.addFolder(t, "a", nil)
	e.search.err = errors.New("index down")
	if _, err := app.SearchArtifacts(context.Background(), e.deps, skillQuery("x", 5, nil)); !errors.Is(err, e.search.err) {
		t.Fatalf("err = %v", err)
	}
}

func TestServedSkill(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	a := e.addFolder(t, "a", reviewPolicy())
	h := e.addFolder(t, "h", hiddenPolicy())
	e.addSkill(t, "served", a)
	e.addArtifact(t, domain.KindSkill, "pending-only", a, true)
	e.addSkill(t, "old", a).Archive(t0)
	e.addSkill(t, "secret", h)
	e.addArtifact(t, domain.KindSubagent, "agent", a, false)

	v, err := app.ServedSkill(ctx, e.deps, member, "served")
	if err != nil || v == nil || v.Current == nil || v.Slug != "served" || v.FolderSlug != "a" || v.Kind != domain.KindSkill {
		t.Fatalf("served = %+v, %v", v, err)
	}
	for _, slug := range []string{"pending-only", "old", "secret", "agent", "missing", "Bad Slug"} {
		if v, err := app.ServedSkill(ctx, e.deps, member, slug); v != nil || err != nil {
			t.Fatalf("%q = %+v, %v, want nil, nil", slug, v, err)
		}
	}
}

// A pending version is never served, not even to a reviewer who may see it elsewhere.
func TestServedSkillLeavesThePendingVersionOut(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	a := e.addFolder(t, "a", reviewPolicy())
	e.addSkill(t, "served", a)
	if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: member, Kind: domain.KindSkill, Slug: "served", BaseVersion: 1, Files: skillFiles("served", "v2"),
	}); err != nil {
		t.Fatal(err)
	}
	v, err := app.ServedSkill(ctx, e.deps, member, "served")
	if err != nil || v == nil || v.Pending != nil || v.Current == nil || v.Current.Number != 1 {
		t.Fatalf("served = %+v, %v", v, err)
	}
}

// A hit is the artifact as the caller sees it: a pending version shows to its author and to the
// folder's reviewers only.
func TestSearchHitHidesThePendingVersionFromOthers(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	a := e.addFolder(t, "a", reviewPolicy())
	e.addSkill(t, "served", a)
	if _, err := app.SubmitVersion(ctx, e.deps, app.SubmitVersionCommand{
		Principal: member, Kind: domain.KindSkill, Slug: "served", BaseVersion: 1, Files: skillFiles("served", "v2"),
	}); err != nil {
		t.Fatal(err)
	}
	e.search.ids = []string{"a-served"}
	outsider := app.Principal{UserID: "outsider", Role: identity.RoleMember, Groups: []string{"dev"}}
	for _, c := range []struct {
		name        string
		p           app.Principal
		seesPending bool
	}{{"author", member, true}, {"reviewer", reviewer, true}, {"neither author nor reviewer", outsider, false}} {
		got, err := app.SearchArtifacts(ctx, e.deps, app.SearchQuery{Principal: c.p, Kind: domain.KindSkill, Query: "x", Limit: 5})
		if err != nil || len(got.Hits) != 1 {
			t.Fatalf("%s: %+v, %v", c.name, got, err)
		}
		v := got.Hits[0].Artifact
		if v.Current == nil || v.Current.Number != 1 || (v.Pending != nil) != c.seesPending {
			t.Errorf("%s: current %+v, pending %+v, want pending shown %v", c.name, v.Current, v.Pending, c.seesPending)
		}
	}
}

func TestSearchLoadFailureIsTheError(t *testing.T) {
	e := newEnv()
	a := e.addFolder(t, "a", nil)
	e.addSkill(t, "s1", a)
	e.search.ids = []string{"a-s1"}
	e.artifacts.findByIDErr = errors.New("store down")
	if _, err := app.SearchArtifacts(context.Background(), e.deps, skillQuery("x", 5, nil)); !errors.Is(err, e.artifacts.findByIDErr) {
		t.Fatalf("err = %v", err)
	}
}

func TestServedSkillInAnArchivedFolderIsNil(t *testing.T) {
	e := newEnv()
	f := e.addFolder(t, "a", nil)
	e.addSkill(t, "served", f)
	if !f.Archive(t0) {
		t.Fatal("not archived")
	}
	if v, err := app.ServedSkill(context.Background(), e.deps, admin, "served"); v != nil || err != nil {
		t.Fatalf("served = %+v, %v, want nil, nil", v, err)
	}
}
