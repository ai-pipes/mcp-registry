package app

import (
	"context"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/search"
)

// The running server never holds a nil People port: the wiring takes identity's service, and
// refuses to be built without it.
func TestArtifactsWiringPeopleAreIdentitys(t *testing.T) {
	rt := bareRuntime(t)
	id := newIdentityWiring(rt)
	w := newArtifactsWiring(rt, id)
	p, ok := w.deps.People.(artifactsPeople)
	if !ok || p.svc != id.service {
		t.Fatalf("people = %#v, want identity's service", w.deps.People)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("no panic for a wiring without the identity service")
		}
	}()
	newArtifactsWiring(rt, identityWiring{})
}

// artifactIndex answers its candidates to the artifact full-text query and records the filter.
type artifactIndex struct {
	*fakeIndex
	found  []search.Candidate
	filter search.ArtifactFilter
}

func (i *artifactIndex) ArtifactFTSCandidates(_ context.Context, _ string, _ int, f search.ArtifactFilter) ([]search.Candidate, error) {
	i.filter = f
	return i.found, nil
}

// Search is built from the artifacts service, so the artifacts' search port is bound after it:
// unbound it is an error, bound it maps the search module's hits to ids and scores.
func TestLateArtifactSearchMapsHits(t *testing.T) {
	ctx := context.Background()
	late := &lateArtifactSearch{}
	if _, err := late.Search(ctx, "q", 50, []string{"skill"}, []string{"f1"}); err == nil || err.Error() != "artifacts search is not wired" {
		t.Fatalf("unbound: %v", err)
	}
	idx := &artifactIndex{fakeIndex: newFakeIndex(), found: []search.Candidate{
		{Ref: "a1", Kind: "skill", FolderID: "f1"},
		{Ref: "a2", Kind: "skill", FolderID: "f1"},
	}}
	var buf logBuf
	late.srch = wiringOver(&buf, idx, embedderHandle{Embedder: &fakeEmbedder{}}, fakeTools{}).service
	hits, err := late.Search(ctx, "q", 50, []string{"skill"}, []string{"f1"})
	if err != nil || len(hits) != 2 || hits[0].ID != "a1" || hits[1].ID != "a2" || hits[0].Score <= hits[1].Score || hits[1].Score <= 0 {
		t.Fatalf("hits = %+v, %v", hits, err)
	}
	if !reflect.DeepEqual(idx.filter, search.ArtifactFilter{Kinds: []string{"skill"}, FolderIDs: []string{"f1"}}) {
		t.Fatalf("filter = %+v", idx.filter)
	}
}

// The assembly binds the artifacts' search port to the search service it built.
func TestTheArtifactsSearchIsBoundToTheSearchService(t *testing.T) {
	_, w := buildModules(bareRuntime(t), nil)
	late, ok := w.art.deps.Search.(*lateArtifactSearch)
	if !ok || late.srch == nil || late.srch != w.srch.service {
		t.Fatalf("search port = %#v, want the search service", w.art.deps.Search)
	}
}
