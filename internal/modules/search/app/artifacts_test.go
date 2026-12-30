package app_test

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
)

const (
	artA = "00000000-0000-4000-8000-00000000000a"
	artB = "00000000-0000-4000-8000-00000000000b"
	artC = "00000000-0000-4000-8000-00000000000c"
)

// unreadable is what the artifacts module answers for an artifact whose entry file is broken.
var unreadable = kernel.NewDomainError("invalid_frontmatter", "SKILL.md must start with a frontmatter block delimited by ---")

func TestIndexArtifactWritesTheCurrentVersion(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "deploy-docker", "deploy services", "deploy with docker compose")
	if err := app.IndexArtifact(ctx, w.d, artA); err != nil {
		t.Fatal(err)
	}
	doc, ok := w.artifact(artA)
	if !ok {
		t.Fatal("no document")
	}
	want := app.ArtifactDocument{ID: artA, Kind: "skill", FolderID: "f1", Name: "deploy-docker", Description: "deploy services", Body: "deploy with docker compose"}
	if got := doc; got.ID != want.ID || got.Kind != want.Kind || got.FolderID != want.FolderID || got.Name != want.Name || got.Description != want.Description || got.Body != want.Body {
		t.Fatalf("document = %+v, want %+v", got, want)
	}
	passage := domain.BuildArtifactPassage("deploy-docker", "deploy services", "deploy with docker compose")
	if !slices.Equal(w.emb.passages, []string{passage}) {
		t.Fatalf("passages = %q, want %q", w.emb.passages, passage)
	}
	if !slices.Equal(doc.Embedding, vectorOf(passage)) {
		t.Fatal("the vector is not the passage's")
	}
	if len(w.refs()) != 0 {
		t.Fatalf("tool documents = %v", w.refs())
	}
}

func TestIndexArtifactRemovesAGoneArtifact(t *testing.T) {
	w := newWorld(t)
	w.seedArtifact(artA, true)
	if err := app.IndexArtifact(ctx, w.d, artA); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.artifact(artA); ok {
		t.Fatal("the document of a gone artifact is still there")
	}
	if len(w.emb.passages) != 0 {
		t.Fatalf("embedded %q", w.emb.passages)
	}
	if got := w.j.all(); !slices.Equal(got, []string{"artifact " + artA, "remove-artifacts " + artA}) {
		t.Fatalf("calls = %v", got)
	}
}

func TestIndexArtifactWithTheEmbedderDownWritesTextAndFails(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "a", "d", "body")
	w.failAll()
	if err := app.IndexArtifact(ctx, w.d, artA); !errors.Is(err, errEmbedder) {
		t.Fatalf("err = %v", err)
	}
	doc, ok := w.artifact(artA)
	if !ok || doc.Embedding != nil || doc.Body != "body" || w.j.count("upsert-artifact-failed") != 1 {
		t.Fatalf("document = %+v (%v), calls %v", doc, ok, w.j.all())
	}
	// A stored vector is kept and marked stale.
	w.emb.fail = nil
	if err := app.IndexArtifact(ctx, w.d, artA); err != nil {
		t.Fatal(err)
	}
	w.art.put(artA, "a", "d", "new body")
	w.failAll()
	_ = app.IndexArtifact(ctx, w.d, artA)
	if doc, _ := w.artifact(artA); doc.Embedding == nil || doc.Body != "new body" || !w.isStale(artA) {
		t.Fatalf("document = %+v, stale %v", doc, w.isStale(artA))
	}
}

func TestIndexArtifactTreatsAWrongLengthLikeAFailure(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "a", "d", "body")
	w.emb.short = true
	if err := app.IndexArtifact(ctx, w.d, artA); !errors.Is(err, app.ErrBadDimensions) {
		t.Fatalf("err = %v", err)
	}
	if doc, ok := w.artifact(artA); !ok || doc.Embedding != nil {
		t.Fatalf("document = %+v", doc)
	}
}

// Review Focus 3: a 1 MiB entry file is cut before it reaches the index, and the passage stays at
// the embedder's limit.
func TestIndexArtifactCapsTheFullTextBody(t *testing.T) {
	w := newWorld(t)
	body := strings.Repeat("abcdefgh", 1<<17) // 1 MiB
	w.art.put(artA, "big", "a big one", body)
	if err := app.IndexArtifact(ctx, w.d, artA); err != nil {
		t.Fatal(err)
	}
	doc, _ := w.artifact(artA)
	if n := domain.UTF16Len(doc.Body); n != 65536 {
		t.Fatalf("body length = %d", n)
	}
	if len(w.emb.passages) != 1 || domain.UTF16Len(w.emb.passages[0]) != domain.MaxPassageChars {
		t.Fatalf("passage length = %d", domain.UTF16Len(w.emb.passages[0]))
	}
}

func TestIndexArtifactOnACancelledContextWritesNothing(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "a", "d", "body")
	c, cancel := contextWithCancel()
	w.emb.fail = func(int, string) error { cancel(); return errEmbedder }
	if err := app.IndexArtifact(c, w.d, artA); err == nil {
		t.Fatal("no error")
	}
	if _, ok := w.artifact(artA); ok || w.j.count("upsert-artifact") != 0 {
		t.Fatalf("written: %v", w.j.all())
	}
}

func TestIndexArtifactReturnsTheErrorsOfTheSourceAndTheIndex(t *testing.T) {
	boom := errors.New("boom")
	w := newWorld(t)
	w.art.errFor[artA] = boom
	if err := app.IndexArtifact(ctx, w.d, artA); !errors.Is(err, boom) || errors.Is(err, app.ErrArtifactUnreadable) {
		t.Fatalf("err = %v", err)
	}
	w.art.errFor[artA] = unreadable
	if err := app.IndexArtifact(ctx, w.d, artA); !errors.Is(err, app.ErrArtifactUnreadable) {
		t.Fatalf("err = %v", err)
	}
	w = newWorld(t)
	w.art.put(artA, "a", "d", "b")
	w.idx.errArtUpsert = boom
	if err := app.IndexArtifact(ctx, w.d, artA); !errors.Is(err, boom) {
		t.Fatalf("upsert err = %v", err)
	}
	w.failAll()
	if err := app.IndexArtifact(ctx, w.d, artA); !errors.Is(err, boom) {
		t.Fatalf("upsert-failed err = %v", err)
	}
	w = newWorld(t)
	w.idx.errArtRemove = boom
	if err := app.IndexArtifact(ctx, w.d, artA); !errors.Is(err, boom) {
		t.Fatalf("remove err = %v", err)
	}
}

func TestEventHandlersCoverCatalogAndArtifacts(t *testing.T) {
	w := newWorld(t)
	h := app.EventHandlers(w.d)
	got := make([]string, 0, len(h))
	for k := range h {
		got = append(got, k)
	}
	// ecosystem_changed and bridge_needs_changed change no searchable row: the catalog's wiring
	// handles them, not search.
	catalogOwn := []string{catalog.EventEcosystemChanged, catalog.EventBridgeNeedsChanged}
	searched := slices.DeleteFunc(catalog.EventTypes(), func(typ string) bool { return slices.Contains(catalogOwn, typ) })
	want := append(searched, artifacts.EventTypes()...)
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Fatalf("handlers %v, want %v", got, want)
	}

	// A payload as the outbox returns it: JSON round-tripped (the version is a float64).
	w.art.put(artA, "a", "d", "body")
	raw, _ := json.Marshal(map[string]any{"artifactId": artA, "kind": "skill", "slug": "a", "version": 2})
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if err := h[artifacts.EventVersionPublished](ctx, payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.artifact(artA); !ok {
		t.Fatal("version_published did not index the artifact")
	}
	if err := h[artifacts.EventVersionPublished](ctx, map[string]any{"artifactId": artA, "kind": "skill"}); !errors.Is(err, app.ErrBadPayload) {
		t.Fatalf("a payload without slug: %v", err)
	}

	w.j.mu.Lock()
	w.j.calls = nil
	w.j.mu.Unlock()
	for _, typ := range []string{
		artifacts.EventVersionSubmitted, artifacts.EventVersionRejected,
		artifacts.EventFolderPolicyChanged, artifacts.EventFolderArchived, artifacts.EventFolderUnarchived,
	} {
		if err := h[typ](ctx, map[string]any{"artifactId": artB, "kind": "skill", "slug": "b", "folderId": "f1"}); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	if got := w.j.all(); len(got) != 0 {
		t.Fatalf("the no-op events called %v", got)
	}
}

func TestArtifactEventsBringTheDocumentInLineWithTheSource(t *testing.T) {
	for _, typ := range []string{artifacts.EventVersionPublished, artifacts.EventArchived, artifacts.EventUnarchived, artifacts.EventMoved} {
		t.Run(typ, func(t *testing.T) {
			w := newWorld(t)
			h := app.EventHandlers(w.d)[typ]
			ev := map[string]any{"artifactId": artA, "kind": "subagent", "slug": "a"}
			w.art.put(artA, "a", "d", "body")
			if err := h(ctx, ev); err != nil {
				t.Fatal(err)
			}
			if _, ok := w.artifact(artA); !ok {
				t.Fatal("not indexed")
			}
			w.art.drop(artA)
			if err := h(ctx, ev); err != nil {
				t.Fatal(err)
			}
			if _, ok := w.artifact(artA); ok {
				t.Fatal("not removed")
			}
			if err := h(ctx, map[string]any{"artifactId": artA, "kind": "tool", "slug": "a"}); !errors.Is(err, app.ErrBadPayload) {
				t.Fatalf("unknown kind: %v", err)
			}
		})
	}
}

// Ruling: an artifact whose content cannot be read (a missing blob, a broken entry file) is skipped
// and logged with its id; retrying would not fix it. An infrastructure error is still returned.
func TestArtifactEventOfAnUnreadableArtifactIsSkippedAndLogged(t *testing.T) {
	w := newWorld(t)
	h := app.EventHandlers(w.d)[artifacts.EventMoved]
	w.seedArtifact(artA, true) // its row still names the folder it left
	w.art.errFor[artA] = unreadable
	if err := h(ctx, map[string]any{"artifactId": artA, "kind": "skill", "slug": "a"}); err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(w.log.logs) != 1 || w.log.logs[0].msg != app.MsgArtifactSkipped || !slices.Contains(w.log.logs[0].args, any(artA)) {
		t.Fatalf("logs = %+v", w.log.logs)
	}
	// Fix round 1: the safe failure is "not searchable", so a stale row (old folder) is removed.
	if _, ok := w.artifact(artA); ok {
		t.Fatal("the row of an unreadable artifact stays, with its old folder")
	}
	for _, a := range w.log.logs[0].args {
		if s, ok := a.(string); ok && strings.Contains(s, "frontmatter block") {
			t.Fatalf("the log carries the error text: %+v", w.log.logs[0].args)
		}
	}
	boom := errors.New("connection refused")
	w.art.errFor[artA] = boom
	if err := h(ctx, map[string]any{"artifactId": artA, "kind": "skill", "slug": "a"}); !errors.Is(err, boom) {
		t.Fatalf("an infrastructure error: %v", err)
	}
}

func TestSearchArtifactsFiltersBothHalves(t *testing.T) {
	w := newWorld(t)
	for id, name := range map[string]string{artA: "deploy-docker", artB: "deploy-k8s", artC: "write-docs"} {
		w.art.put(id, name, name+" skill", "how to "+strings.ReplaceAll(name, "-", " "))
		if err := app.IndexArtifact(ctx, w.d, id); err != nil {
			t.Fatal(err)
		}
	}
	// artB is in another folder.
	w.idx.mu.Lock()
	d := w.idx.arts[artB]
	d.FolderID = "f2"
	w.idx.arts[artB] = d
	w.idx.mu.Unlock()

	f := domain.ArtifactFilter{Kinds: []string{"skill"}, FolderIDs: []string{"f1"}}
	hits, err := app.SearchArtifacts(ctx, w.d, "deploy", 10, f)
	if err != nil || len(hits) == 0 || hits[0].ID != artA || hits[0].Kind != "skill" || hits[0].FolderID != "f1" {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	for _, h := range hits {
		if h.ID == artB {
			t.Fatalf("a hit of another folder: %+v", hits)
		}
	}
	if len(w.idx.artFTSFilters) != 1 || len(w.idx.artVecFilters) != 1 {
		t.Fatalf("queries: fts %v, vector %v", w.idx.artFTSFilters, w.idx.artVecFilters)
	}
	for _, got := range []domain.ArtifactFilter{w.idx.artFTSFilters[0], w.idx.artVecFilters[0]} {
		if !slices.Equal(got.Kinds, f.Kinds) || !slices.Equal(got.FolderIDs, f.FolderIDs) {
			t.Fatalf("filter = %+v, want %+v", got, f)
		}
	}
	if w.idx.lastFloor != 0.4 || w.idx.lastLimit != domain.Candidates {
		t.Fatalf("floor %v, limit %d", w.idx.lastFloor, w.idx.lastLimit)
	}

	before := len(w.j.all())
	for name, f := range map[string]domain.ArtifactFilter{
		"no kinds":   {FolderIDs: []string{"f1"}},
		"no folders": {Kinds: []string{"skill"}},
	} {
		hits, err := app.SearchArtifacts(ctx, w.d, "deploy", 10, f)
		if err != nil || hits == nil || len(hits) != 0 {
			t.Fatalf("%s: hits = %#v, err = %v", name, hits, err)
		}
	}
	if hits, _ := app.SearchArtifacts(ctx, w.d, "  ", 10, f); hits == nil || len(hits) != 0 {
		t.Fatalf("blank query: %#v", hits)
	}
	if got := w.j.all()[before:]; len(got) != 0 {
		t.Fatalf("calls without a query: %v", got)
	}
}

// Artifact search has its own floor (SEARCH_SKILLS_MIN_SIMILARITY), tool search keeps MinSimilarity
// (SEARCH_MIN_SIMILARITY): each vector query receives its own, whatever the other is.
func TestSearchArtifactsAndSearchToolsEachPassTheirOwnFloor(t *testing.T) {
	w := newWorld(t)
	w.cat.put("gitea", map[string]string{"deploy": "deploy a service"})
	if _, err := app.ReindexAll(ctx, w.d); err != nil {
		t.Fatal(err)
	}
	w.art.put(artA, "deploy", "d", "body")
	if err := app.IndexArtifact(ctx, w.d, artA); err != nil {
		t.Fatal(err)
	}
	f := domain.ArtifactFilter{Kinds: []string{"skill", "subagent"}, FolderIDs: []string{"f1"}}
	for _, c := range []struct{ tools, skills float64 }{{0.83, 0.80}, {0.2, 0.9}, {0.6, 0.6}} {
		d := w.d
		d.MinSimilarity, d.SkillsMinSimilarity = c.tools, c.skills
		if _, err := app.SearchArtifacts(ctx, d, "deploy", 5, f); err != nil {
			t.Fatal(err)
		}
		if w.idx.lastFloor != c.skills {
			t.Fatalf("artifact search got floor %v, want the skills floor %v", w.idx.lastFloor, c.skills)
		}
		if _, err := app.SearchTools(ctx, d, "deploy", 5, domain.ToolFilter{Servers: []string{"gitea"}}); err != nil {
			t.Fatal(err)
		}
		if w.idx.lastFloor != c.tools {
			t.Fatalf("tool search got floor %v, want the tools floor %v", w.idx.lastFloor, c.tools)
		}
	}
}

func TestSearchArtifactsFallsBackToTextAndReturnsTheTextError(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "deploy", "d", "body")
	if err := app.IndexArtifact(ctx, w.d, artA); err != nil {
		t.Fatal(err)
	}
	f := domain.ArtifactFilter{Kinds: []string{"skill"}, FolderIDs: []string{"f1"}}
	w.idx.errArtVec = errors.New("vector down")
	hits, err := app.SearchArtifacts(ctx, w.d, "deploy", 5, f)
	if err != nil || len(hits) != 1 || hits[0].ID != artA {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	if len(w.log.logs) != 1 || w.log.logs[0].msg != app.MsgVectorFallback {
		t.Fatalf("logs = %+v", w.log.logs)
	}
	boom := errors.New("fts down")
	w.idx.errArtFTS = boom
	if _, err := app.SearchArtifacts(ctx, w.d, "deploy", 5, f); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	// The embedder not ready: text only, no vector query.
	w = newWorld(t)
	w.emb.notReady = true
	if _, err := app.SearchArtifacts(ctx, w.d, "deploy", 5, f); err != nil || w.j.count("artifact-vector") != 0 {
		t.Fatalf("err = %v, calls %v", err, w.j.all())
	}
}

func TestReindexArtifactsDropsGoneDocuments(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "a", "d", "body a")
	w.art.put(artB, "b", "d", "body b")
	w.seedArtifact(artC, true) // indexed, but the source no longer lists it
	w.seed("s.tool", true)     // a tool document is left alone
	n, err := app.ReindexArtifacts(ctx, w.d)
	if err != nil || n != 2 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	if _, ok := w.artifact(artC); ok {
		t.Fatal("the gone document is still there")
	}
	for _, id := range []string{artA, artB} {
		if d, ok := w.artifact(id); !ok || d.Embedding == nil {
			t.Fatalf("%s: %+v", id, d)
		}
	}
	if got := w.refs(); !slices.Equal(got, []string{"s.tool"}) {
		t.Fatalf("tool refs = %v", got)
	}
}

// Ruling: one broken artifact does not abort a reindex; it is skipped and logged, the others are
// indexed and no error is returned.
func TestReindexArtifactsSkipsAnUnreadableArtifact(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "a", "d", "body a")
	w.art.put(artB, "b", "d", "body b")
	w.art.put(artC, "c", "d", "body c")
	w.art.errFor[artB] = unreadable
	w.seedArtifact(artB, true)
	n, err := app.ReindexArtifacts(ctx, w.d)
	if err != nil || n != 2 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	if len(w.log.logs) != 1 || !slices.Contains(w.log.logs[0].args, any(artB)) {
		t.Fatalf("logs = %+v", w.log.logs)
	}
	if _, ok := w.artifact(artB); ok {
		t.Fatal("the row of the unreadable artifact stays")
	}
}

func TestAnUnreadableArtifactWhoseRowCannotBeRemovedFails(t *testing.T) {
	w := newWorld(t)
	boom := errors.New("boom")
	w.art.errFor[artA] = unreadable
	w.idx.errArtRemove = boom
	h := app.EventHandlers(w.d)[artifacts.EventMoved]
	if err := h(ctx, map[string]any{"artifactId": artA, "kind": "skill", "slug": "a"}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestReindexArtifactsKeepsGoingAfterAnEmbedderFailureAndReturnsTheFirstError(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "a", "d", "body a")
	w.art.put(artB, "b", "d", "body b")
	w.failAll()
	if _, err := app.ReindexArtifacts(ctx, w.d); !errors.Is(err, errEmbedder) {
		t.Fatalf("err = %v", err)
	}
	for _, id := range []string{artA, artB} {
		if _, ok := w.artifact(id); !ok {
			t.Fatalf("%s has no text row", id)
		}
	}
}

func TestReindexArtifactsReturnsTheErrorsOfItsReads(t *testing.T) {
	boom := errors.New("boom")
	for name, set := range map[string]func(w *world){
		"source ids": func(w *world) { w.art.errList = boom },
		"index ids":  func(w *world) { w.idx.errArtIDs = boom },
		"count":      func(w *world) { w.idx.errArtCount = boom },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			set(w)
			if _, err := app.ReindexArtifacts(ctx, w.d); !errors.Is(err, boom) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestReindexArtifactsStopsOnACancelledContext(t *testing.T) {
	w := newWorld(t)
	w.art.put(artA, "a", "d", "body a")
	w.art.put(artB, "b", "d", "body b")
	c, cancel := contextWithCancel()
	w.emb.fail = func(int, string) error { cancel(); return errEmbedder }
	if _, err := app.ReindexArtifacts(c, w.d); !errors.Is(err, c.Err()) || c.Err() == nil {
		t.Fatalf("err = %v", err)
	}
	if len(w.emb.passages) != 1 {
		t.Fatalf("went on after the cancel: %d passages", len(w.emb.passages))
	}
}
