package domain

import "github.com/ai-pipes/mcp-registry/internal/kernel"

const (
	// Candidates is the length of each candidate list before fusion.
	Candidates = 50
	// RRFK is the constant of reciprocal rank fusion.
	RRFK = 60
	// Lists is the number of candidate lists a perfect hit tops (full text and vector).
	Lists = 2
	// DefaultMinSimilarity is the default cosine similarity a vector candidate must reach
	// (calibrated on multilingual-e5-small q8: unrelated queries <= 0.809, relevant >= 0.859).
	DefaultMinSimilarity = 0.83
	// DefaultSkillsMinSimilarity is the default floor of artifact search (skills and subagents):
	// the skills-registry server's 0.80. On 6033 real SKILL.md and 240 labelled queries it returns
	// that server's hit lists exactly; the tools' 0.83 lost recall and left some intent queries
	// with nothing.
	DefaultSkillsMinSimilarity = 0.80
)

// PrepareQuery trims the query as JavaScript's trim() does. ok is false (nothing to search, no
// index and no embedder call) for a blank query, a limit <= 0 or no servers to search in.
func PrepareQuery(query string, limit int, servers []string) (trimmed string, ok bool) {
	trimmed = kernel.JSTrim(query)
	if trimmed == "" || limit <= 0 || len(servers) == 0 {
		return "", false
	}
	return trimmed, true
}

// QueryFitsTheEmbedder reports whether a (trimmed) query is at most MaxPassageChars UTF-16 units;
// a longer one is searched by text only, without a warning.
func QueryFitsTheEmbedder(query string) bool { return UTF16Len(query) <= MaxPassageChars }

// ToolFilter narrows a tool search: only tools of Servers (required to be non-empty), and none of
// DeniedRefs, the tools of those servers the person may not use.
type ToolFilter struct {
	Servers    []string
	DeniedRefs []string
}

// ArtifactFilter narrows an artifact search; both lists are required to be non-empty.
type ArtifactFilter struct {
	Kinds     []string
	FolderIDs []string
}

// PrepareArtifactQuery is PrepareQuery over the filter's folders; ok is also false when no kinds
// are allowed (no hits, no query).
func PrepareArtifactQuery(query string, limit int, f ArtifactFilter) (trimmed string, ok bool) {
	if len(f.Kinds) == 0 {
		return "", false
	}
	return PrepareQuery(query, limit, f.FolderIDs)
}
