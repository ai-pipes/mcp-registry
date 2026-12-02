//go:build compat

package compat_test

// On the same machine the vectors the image under test STORES for the fixture tools match the
// vectors the reference image stores for the same tools within 1e-6. TestCatalogSearch compares
// search SCORES, but a score is a pure function of the rank (see there), so it says nothing about
// vectors; this file compares the vectors themselves.
//
// The expected vectors are produced at test time, on the same host: a second stack is booted from
// the reference image (harness.ReferenceImage) with the same fixtures, server names and
// descriptions, and its search.documents.embedding is read through SQL. No vectors are committed:
// the q8 model's vectors differ between CPUs of the same architecture by up to about 0.015 (found
// when goldens recorded on an Apple Silicon Mac failed on the GitHub arm64 runner: 39 of 84 vectors
// differed), so a reference is only meaningful when it comes from the machine that compares. When
// the image under test is the reference image this is a determinism check between two instances;
// for another image it is the real comparison (an embedder, normaliser, tokenizer or document-text
// change shows here).
//
// The scenario registers the `gitea` and `youtrack` fixture servers on both stacks with the name
// "<slug>" and the description "<slug> server", waits for the index, and compares every vector
// component-wise with the reference's vector of the same ref.
//
// The same stack serves the SEARCH_MIN_SIMILARITY scenario (configuration, requirement 7): the
// index is built once and the app is restarted with other floors.

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// vectorTolerance is the component-wise tolerance of the requirement.
const vectorTolerance = 1e-6

// parseVector reads pgvector's text form "[0.1,0.2,...]".
func parseVector(t *testing.T, text string) []float64 {
	t.Helper()
	inner := strings.TrimSuffix(strings.TrimPrefix(text, "["), "]")
	parts := strings.Split(inner, ",")
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		x, err := strconv.ParseFloat(p, 64)
		if err != nil {
			t.Fatalf("vector %.40q: %v", text, err)
		}
		out = append(out, x)
	}
	return out
}

// compareVectors lists every difference between the stored vectors and the reference (by ref):
// refs on one side only, lengths, and components further than tol apart (with the worst one).
func compareVectors(stored, want map[string][]float64, tol float64) []string {
	var problems []string
	for ref := range want {
		if _, ok := stored[ref]; !ok {
			problems = append(problems, ref+": no stored vector")
		}
	}
	for ref, got := range stored {
		w, ok := want[ref]
		if !ok {
			problems = append(problems, ref+": stored but not in the reference")
			continue
		}
		if len(got) != len(w) {
			problems = append(problems, fmt.Sprintf("%s: %d components, reference %d", ref, len(got), len(w)))
			continue
		}
		worst, at := 0.0, 0
		for i := range got {
			if d := math.Abs(got[i] - w[i]); d > worst {
				worst, at = d, i
			}
		}
		if worst > tol {
			problems = append(problems, fmt.Sprintf("%s: component %d differs by %.3g (> %.0e)", ref, at, worst, tol))
		}
	}
	slices.Sort(problems)
	return problems
}

// storedVectors reads the embedding of every document of the gitea and youtrack servers, by ref.
func storedVectors(t *testing.T, s *harness.Stack) map[string][]float64 {
	t.Helper()
	rows, err := s.DB.Query(t.Context(), "select ref, embedding::text from search.documents where server in ('gitea', 'youtrack') and embedding is not null")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string][]float64{}
	for rows.Next() {
		var ref, text string
		if err := rows.Scan(&ref, &text); err != nil {
			t.Fatal(err)
		}
		out[ref] = parseVector(t, text)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// vectorFixtures registers the gitea and youtrack fixture servers on s (name "<slug>", description
// "<slug> server") and waits until all 84 documents carry a vector.
func vectorFixtures(t *testing.T, s *harness.Stack, admin *harness.Client, gitea, youtrack *fakes.Upstream) {
	t.Helper()
	for _, srv := range []struct {
		slug string
		up   *fakes.Upstream
	}{{"gitea", gitea}, {"youtrack", youtrack}} {
		catalogRegister(t, admin, fakes.ServerInput(srv.up, srv.slug, "none", fakes.WithName(srv.slug), catalogWithDescription(srv.slug+" server")))
	}
	catalogWaitDocs(t, s, "gitea", 61)
	catalogWaitDocs(t, s, "youtrack", 23)
	harness.Eventually(t, "84 documents with a vector", func() bool { return len(storedVectors(t, s)) == 84 })
}

func TestSearchStoredVectors(t *testing.T) {
	s := harness.Start(t, harness.Options{})
	admin := s.Admin(t)
	token := admin.Token(t, "stored-vectors")

	gitea := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.FixtureTools("gitea")})
	youtrack := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.FixtureTools("youtrack")})
	vectorFixtures(t, s, admin, gitea, youtrack)

	// expected: the vector the reference image stores for every fixture tool, keyed by ref, produced
	// now on this machine by a second stack with the same fixtures.
	harness.RequireReferenceImage(t)
	ref := harness.Start(t, harness.Options{Image: harness.ReferenceImage(), CLI: harness.ReferenceCLI()})
	vectorFixtures(t, ref, ref.Admin(t), gitea, youtrack)
	expected := storedVectors(t, ref)
	if len(expected) != 84 {
		t.Fatalf("%d expected vectors, want 84", len(expected))
	}

	stored := func() map[string][]float64 { return storedVectors(t, s) }

	t.Run("every stored vector matches the reference within 1e-6", func(t *testing.T) {
		got := stored()
		if len(got) != 84 {
			t.Fatalf("%d stored vectors, want 84", len(got))
		}
		var worst float64
		for ref, vec := range got {
			for i, x := range vec {
				worst = math.Max(worst, math.Abs(x-expected[ref][i]))
			}
		}
		t.Logf("largest component difference of the 84 vectors: %.3g", worst)
		if problems := compareVectors(got, expected, vectorTolerance); len(problems) != 0 {
			t.Fatalf("%d of 84 stored vectors differ from the reference image's vectors on this machine:\n%s", len(problems), strings.Join(problems[:min(len(problems), 10)], "\n"))
		}
	})

	t.Run("the comparison fails when one stored vector is off by 1e-4 (not vacuous)", func(t *testing.T) {
		const victim = "gitea.list_pull_requests"
		var original string
		if err := s.DB.QueryRow(t.Context(), "select embedding::text from search.documents where ref = $1", victim).Scan(&original); err != nil {
			t.Fatal(err)
		}
		defer execSQL(t, s, "update search.documents set embedding = $2::vector where ref = $1", victim, original)
		// Shift the first component by 1e-4 (pgvector stores float4: the shift survives).
		vec := parseVector(t, original)
		vec[0] += 1e-4
		parts := make([]string, len(vec))
		for i, x := range vec {
			parts[i] = strconv.FormatFloat(x, 'g', -1, 32)
		}
		execSQL(t, s, "update search.documents set embedding = $2::vector where ref = $1", victim, "["+strings.Join(parts, ",")+"]")
		problems := compareVectors(stored(), expected, vectorTolerance)
		if len(problems) != 1 || !strings.HasPrefix(problems[0], victim+": component 0 differs") {
			t.Fatalf("a vector off by 1e-4 is not caught: %v", problems)
		}
	})

	t.Run("SEARCH_MIN_SIMILARITY sets the floor of vector candidates", func(t *testing.T) {
		both := []string{"gitea", "youtrack"}
		// after restarts the app searches the full text only until its embedding model has loaded in
		// the background (about a second: the image falls back silently, see the report), so a
		// result that must contain vector hits is polled until it holds more than the floor above it.
		refsAt := func(floor, query string, moreThan int) []string {
			t.Helper()
			env := map[string]string{}
			if floor != "" {
				env["SEARCH_MIN_SIMILARITY"] = floor
			}
			s.SwapImage(t, harness.DefaultImage(), "", env)
			c := s.MCP(t, token)
			var refs []string
			harness.Eventually(t, fmt.Sprintf("floor %q: more than %d hits for %q (the vector search is ready)", floor, moreThan, query), func() bool {
				refs = catalogHitRefs(catalogSearch(t, c, query, 25, both))
				return len(refs) > moreThan
			})
			return refs
		}
		isSubset := func(small, big []string) bool {
			return !slices.ContainsFunc(small, func(r string) bool { return !slices.Contains(big, r) })
		}
		for _, query := range []string{
			"create an issue in the tracker",     // no full-text hit at all: every hit is a vector hit
			"list pull requests in a repository", // a couple of full-text hits, and the vectors add more
		} {
			// The highest floor lets no vector candidate through: only the full-text hits stay (none
			// or few). It never needs a ready model, so it is not polled.
			s.SwapImage(t, harness.DefaultImage(), "", map[string]string{"SEARCH_MIN_SIMILARITY": "0.999"})
			high := catalogHitRefs(catalogSearch(t, s.MCP(t, token), query, 25, both))
			def := refsAt("", query, len(high))
			low := refsAt("0", query, len(def))
			t.Logf("%q: floor 0.999 -> %d hits, default -> %d, 0 -> %d", query, len(high), len(def), len(low))
			if !isSubset(high, def) || !isSubset(def, low) {
				t.Errorf("%q: the results do not grow with a lower floor: 0.999 %v, default %v, 0 %v", query, high, def, low)
			}
		}
		// The floor leaves full-text hits alone: with the highest floor an exact tool name is still found.
		s.SwapImage(t, harness.DefaultImage(), "", map[string]string{"SEARCH_MIN_SIMILARITY": "0.999"})
		if got := catalogHitRefs(catalogSearch(t, s.MCP(t, token), "create_issue", 25, both)); !slices.Contains(got, "youtrack.create_issue") {
			t.Errorf("a full-text match disappears with a high floor: %v", got)
		}
		s.SwapImage(t, harness.DefaultImage(), "") // the stack ends healthy on the default floor
	})
}
