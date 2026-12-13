package domain_test

import (
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
)

func ids(r []domain.Ranked) []string {
	out := make([]string, 0, len(r))
	for _, x := range r {
		out = append(out, x.ID)
	}
	return out
}

func TestRRFFusesTwoRankedLists(t *testing.T) {
	got := ids(domain.RRF([][]string{{"a", "b", "c"}, {"c", "a"}}, 60))
	if want := []string{"a", "c", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRRFSumsOneOverKPlusRankWithOneBasedRanks(t *testing.T) {
	r := domain.RRF([][]string{{"a"}, {"x", "a"}}, 60)
	want := 1.0/61 + 1.0/62
	if d := r[0].Score - want; d > 1e-15 || d < -1e-15 {
		t.Fatalf("score %v, want %v", r[0].Score, want)
	}
}

func TestRRFKeepsFirstSeenOrderOnTiesAndHandlesEmptyInput(t *testing.T) {
	if got := ids(domain.RRF([][]string{{"a"}, {"b"}}, 60)); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("ties: %v", got)
	}
	// a tie of three, spread over lists: first-seen is the first list, then ids seen later
	if got := ids(domain.RRF([][]string{{"a", "c"}, {"b", "d"}}, 60)); !reflect.DeepEqual(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("interleaved ties: %v", got)
	}
	if got := domain.RRF(nil, 60); len(got) != 0 {
		t.Fatalf("nil: %v", got)
	}
	if got := domain.RRF([][]string{{}, {}}, 60); len(got) != 0 {
		t.Fatalf("empty lists: %v", got)
	}
}

func TestRRFCountsAnIDOncePerList(t *testing.T) {
	r := domain.RRF([][]string{{"a", "a"}}, 60)
	if len(r) != 1 || r[0].Score != 1.0/61 {
		t.Fatalf("got %v", r)
	}
	// the duplicate still occupies a rank: b is at position 3 of the list, so 1/63
	r = domain.RRF([][]string{{"a", "a", "b"}}, 60)
	if r[1].ID != "b" || r[1].Score != 1.0/63 {
		t.Fatalf("got %v", r)
	}
}

func TestRRFSortsByDescendingScore(t *testing.T) {
	got := ids(domain.RRF([][]string{{"x", "y", "z"}, {"z", "y"}}, 60))
	// z: 1/63+1/61 > y: 1/62+1/62 > x: 1/61
	if want := []string{"z", "y", "x"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Expected values computed with node: (1/(60+i)+1/(60+j))/(2/(60+1)) and (0+1/(60+i))/(2/(60+1)).
func TestScoreEqualsJavaScriptDoubles(t *testing.T) {
	pairs := []struct {
		i, j int
		want float64
	}{
		{1, 1, 1},
		{1, 2, 0.9919354838709679},
		{2, 1, 0.9919354838709679},
		{3, 7, 0.939350864723999},
		{10, 50, 0.712987012987013},
		{50, 50, 0.5545454545454545},
		{1, 50, 0.7772727272727272},
		{5, 23, 0.8367006487488415},
		{7, 7, 0.9104477611940298},
		{1, 3, 0.9841269841269842},
	}
	for _, p := range pairs {
		fts := make([]string, p.i)
		vec := make([]string, p.j)
		for n := range fts {
			fts[n] = "f" + itoa(n)
		}
		for n := range vec {
			vec[n] = "v" + itoa(n)
		}
		fts[p.i-1], vec[p.j-1] = "t", "t"
		hits := domain.Fuse(cands(fts), cands(vec), 1000)
		var got float64 = -1
		for _, h := range hits {
			if h.Ref == "t" {
				got = h.Score
			}
		}
		if got != p.want {
			t.Errorf("ranks (%d,%d): got %v, want %v", p.i, p.j, got, p.want)
		}
	}
	single := map[int]float64{1: 0.5, 2: 0.4919354838709677, 3: 0.4841269841269841, 10: 0.43571428571428567, 50: 0.2772727272727272}
	for i, want := range single {
		fts := make([]string, i)
		for n := range fts {
			fts[n] = "f" + itoa(n)
		}
		hits := domain.Fuse(cands(fts), nil, 1000)
		if got := hits[i-1].Score; got != want {
			t.Errorf("single rank %d: got %v, want %v", i, got, want)
		}
	}
}

func cands(refs []string) []domain.Candidate {
	out := make([]domain.Candidate, 0, len(refs))
	for _, r := range refs {
		out = append(out, domain.Candidate{Ref: r, Server: "srv-" + r})
	}
	return out
}

func TestFuseScoresAreInZeroExclusiveToOne(t *testing.T) {
	hits := domain.Fuse(cands([]string{"a", "b"}), cands([]string{"a", "c"}), 10)
	if hits[0].Ref != "a" || hits[0].Score != 1 {
		t.Fatalf("first in both lists must score exactly 1: %+v", hits[0])
	}
	for _, h := range hits {
		if h.Score <= 0 || h.Score > 1 {
			t.Fatalf("score out of range: %+v", h)
		}
	}
	if hits := domain.Fuse(cands([]string{"a"}), nil, 10); hits[0].Score != 0.5 {
		t.Fatalf("text-only first hit must score exactly 0.5: %+v", hits[0])
	}
}

func TestFuseScoreDoesNotDependOnTheVectorListBeingPresent(t *testing.T) {
	text := domain.Fuse(cands([]string{"a", "b"}), nil, 10)
	empty := domain.Fuse(cands([]string{"a", "b"}), []domain.Candidate{}, 10)
	if !reflect.DeepEqual(text, empty) {
		t.Fatalf("%v != %v", text, empty)
	}
}

func TestFuseAppliesLimitAfterFusion(t *testing.T) {
	hits := domain.Fuse(cands([]string{"a", "b", "c"}), cands([]string{"c", "b"}), 2)
	if len(hits) != 2 || hits[0].Ref != "c" || hits[1].Ref != "b" {
		// c: 1/63+1/61 > b: 1/62+1/62 > a: 1/61
		t.Fatalf("got %+v", hits)
	}
	if got := domain.Fuse(cands([]string{"a"}), nil, 0); len(got) != 0 {
		t.Fatalf("limit 0: %v", got)
	}
}

func TestFuseTakesTheServerFromTheRowNotFromTheRef(t *testing.T) {
	fts := []domain.Candidate{{Ref: "gitea.issues.create", Server: "gitea"}}
	hits := domain.Fuse(fts, nil, 5)
	if hits[0].Server != "gitea" || hits[0].Ref != "gitea.issues.create" {
		t.Fatalf("%+v", hits[0])
	}
	// a ref in both lists: the vector row's server wins (a later entry overwrites in the map)
	hits = domain.Fuse([]domain.Candidate{{Ref: "r", Server: "fromFTS"}}, []domain.Candidate{{Ref: "r", Server: "fromVector"}}, 5)
	if hits[0].Server != "fromVector" {
		t.Fatalf("%+v", hits[0])
	}
}

func TestFuseOrdersTiesTextListFirstThenVectorOnly(t *testing.T) {
	hits := domain.Fuse(cands([]string{"a"}), cands([]string{"b"}), 5)
	if hits[0].Ref != "a" || hits[1].Ref != "b" {
		t.Fatalf("%+v", hits)
	}
}

func TestFuseOfNothingIsEmpty(t *testing.T) {
	if got := domain.Fuse(nil, nil, 5); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestRRFTiesStayStableBeyondTwelveElements(t *testing.T) {
	var fts, vec, want []string
	for i := 0; i < 20; i++ {
		f, v := "f"+itoa(i), "v"+itoa(i)
		fts, vec = append(fts, f), append(vec, v)
		want = append(want, f, v) // equal scores at each rank: text list first (JavaScript order)
	}
	if got := ids(domain.RRF([][]string{fts, vec}, 60)); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestFuseArtifacts(t *testing.T) {
	fts := []domain.Candidate{
		{Ref: "x", Source: domain.SourceArtifacts, Kind: "skill", FolderID: "f1"},
		{Ref: "y", Source: domain.SourceArtifacts, Kind: "subagent", FolderID: "f2"},
	}
	vec := []domain.Candidate{
		{Ref: "x", Source: domain.SourceArtifacts, Kind: "skill", FolderID: "f1"},
	}
	hits := domain.FuseArtifacts(fts, vec, 10)
	if len(hits) != 2 || hits[0].ID != "x" || hits[1].ID != "y" {
		t.Fatalf("hits = %+v", hits)
	}
	if d := hits[0].Score - 1; d > 1e-12 || d < -1e-12 {
		t.Errorf("x score = %v, want 1", hits[0].Score)
	}
	if hits[1].Score >= hits[0].Score {
		t.Errorf("y must score below x: %v", hits[1].Score)
	}
	if hits[0].Kind != "skill" || hits[0].FolderID != "f1" || hits[1].Kind != "subagent" || hits[1].FolderID != "f2" {
		t.Errorf("kind/folder not copied: %+v", hits)
	}
	yOnly := domain.FuseArtifacts(fts[1:], nil, 5)
	if len(yOnly) != 1 || yOnly[0].ID != "y" || yOnly[0].Score < 0.5-1e-12 || yOnly[0].Score > 0.5+1e-12 {
		t.Errorf("y alone at FTS rank 1 = %+v, want score 0.5", yOnly)
	}
	if got := domain.FuseArtifacts(fts, vec, 1); len(got) != 1 || got[0].ID != "x" {
		t.Errorf("limit 1 = %+v", got)
	}
	if got := domain.FuseArtifacts(fts, vec, 0); len(got) != 0 {
		t.Errorf("limit 0 = %+v", got)
	}
}

func TestFuseArtifactsVectorHalfStandsAlone(t *testing.T) {
	// The similarity floor is applied to the vector candidates before fusion, so an empty or
	// floored-out vector half leaves the full-text hits scored as without it.
	fts := []domain.Candidate{{Ref: "a", Kind: "skill", FolderID: "f"}}
	vec := []domain.Candidate{{Ref: "b", Kind: "subagent", FolderID: "g"}}
	only := domain.FuseArtifacts(nil, vec, 10)
	if len(only) != 1 || only[0].ID != "b" || only[0].Kind != "subagent" || only[0].FolderID != "g" {
		t.Fatalf("vector only = %+v", only)
	}
	if d := only[0].Score - 0.5; d > 1e-12 || d < -1e-12 {
		t.Errorf("vector-only score = %v, want 0.5", only[0].Score)
	}
	withEmpty := domain.FuseArtifacts(fts, nil, 10)
	if len(withEmpty) != 1 || withEmpty[0].Score != domain.FuseArtifacts(fts, []domain.Candidate{}, 10)[0].Score {
		t.Errorf("nil and empty vector differ: %+v", withEmpty)
	}
}

func TestFuseArtifactsTakesKindAndFolderFromTheVectorRow(t *testing.T) {
	fts := []domain.Candidate{{Ref: "x", Kind: "skill", FolderID: "old"}}
	vec := []domain.Candidate{{Ref: "x", Kind: "skill", FolderID: "new"}}
	if got := domain.FuseArtifacts(fts, vec, 5); got[0].FolderID != "new" {
		t.Errorf("folder = %q, want the vector row's", got[0].FolderID)
	}
}
