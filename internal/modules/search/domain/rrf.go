package domain

import "slices"

// Ranked is an id with its fused score.
type Ranked struct {
	ID    string
	Score float64
}

// RRF is reciprocal rank fusion: score(id) = sum over the lists of 1 / (k + rank), ranks 1-based,
// summed in list order. An id counts once per list (its first position; a repeat still takes a
// rank). The result is sorted by descending score; ties keep first-seen order (the first list
// first, then ids that appear only later).
func RRF(lists [][]string, k int) []Ranked {
	scores := map[string]float64{}
	var order []string
	for _, list := range lists {
		seen := map[string]bool{}
		for i, id := range list {
			if seen[id] {
				continue
			}
			seen[id] = true
			prev, ok := scores[id]
			if !ok {
				order = append(order, id)
			}
			scores[id] = prev + 1/float64(k+i+1)
		}
	}
	out := make([]Ranked, 0, len(order))
	for _, id := range order {
		out = append(out, Ranked{ID: id, Score: scores[id]})
	}
	slices.SortStableFunc(out, func(a, b Ranked) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	return out
}

const (
	// SourceCatalog marks a gateway tool candidate; an empty Source means the same.
	SourceCatalog = "catalog"
	// SourceArtifacts marks an artifact candidate.
	SourceArtifacts = "artifacts"
	// KindTool is the kind of a gateway tool document.
	KindTool = "tool"
)

// Candidate is one row of a candidate list: a tool ref and the server (slug) of its document, or
// an artifact id with its kind and folder. The tool search queries leave Source, Kind and FolderID
// empty; the sweep's list (WithoutEmbedding) sets Source and Kind on every row, and FolderID on an
// artifact's.
type Candidate struct {
	Ref    string
	Server string
	// Source is SourceCatalog or SourceArtifacts; empty means SourceCatalog.
	Source   string
	Kind     string
	FolderID string
}

// ToolHit is a search result; Score is in (0, 1].
type ToolHit struct {
	Ref    string
	Server string
	Score  float64
}

// ArtifactHit is an artifact search result; Score is in (0, 1].
type ArtifactHit struct {
	ID       string
	Kind     string
	FolderID string
	Score    float64
}

// fusedRow is a fused candidate: its row (the vector list's when both have the ref) and the
// scaled score.
type fusedRow struct {
	row   Candidate
	score float64
}

// fuseRows fuses the full-text and the vector candidate lists (each already ordered; vector may
// be nil), keeps the first limit and scales each score by the best possible fused score over
// Lists lists: score = rrf / (Lists / (RRFK + 1)), a fixed divisor, never rescaled to the best hit.
func fuseRows(fts, vector []Candidate, limit int) []fusedRow {
	rowOf := make(map[string]Candidate, len(fts)+len(vector))
	refs := func(cs []Candidate) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			rowOf[c.Ref] = c
			out[i] = c.Ref
		}
		return out
	}
	lists := [][]string{refs(fts), refs(vector)}
	maxScore := float64(Lists) / float64(RRFK+1)
	fused := RRF(lists, RRFK)
	if limit < len(fused) {
		fused = fused[:max(limit, 0)]
	}
	rows := make([]fusedRow, 0, len(fused))
	for _, f := range fused {
		if row, ok := rowOf[f.ID]; ok {
			rows = append(rows, fusedRow{row: row, score: f.Score / maxScore})
		}
	}
	return rows
}

// Fuse fuses the candidate lists of tools (see fuseRows). The server of a hit is that of its
// candidate row (the vector row's when both lists have the ref).
func Fuse(fts, vector []Candidate, limit int) []ToolHit {
	rows := fuseRows(fts, vector, limit)
	hits := make([]ToolHit, 0, len(rows))
	for _, r := range rows {
		hits = append(hits, ToolHit{Ref: r.row.Ref, Server: r.row.Server, Score: r.score})
	}
	return hits
}

// FuseArtifacts fuses the candidate lists of artifacts as Fuse does (Ref is the artifact id). The
// kind and folder of a hit are those of its candidate row (the vector row's when both lists have it).
func FuseArtifacts(fts, vector []Candidate, limit int) []ArtifactHit {
	rows := fuseRows(fts, vector, limit)
	hits := make([]ArtifactHit, 0, len(rows))
	for _, r := range rows {
		hits = append(hits, ArtifactHit{ID: r.row.Ref, Kind: r.row.Kind, FolderID: r.row.FolderID, Score: r.score})
	}
	return hits
}
