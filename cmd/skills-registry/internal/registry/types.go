package registry

// The response shapes the CLI reads, with the JSON names of packages/contracts/src/artifacts.ts.
// Fields the CLI does not use are left out (unknown fields are ignored when decoding); the fixtures
// in clitest/testdata are checked against compat/schemas, so these names follow the contract.

// Kind is an artifact kind: the path segment of /api/artifacts/{kind}.
type Kind string

// The artifact kinds the CLI handles.
const (
	KindSkill    Kind = "skill"
	KindSubagent Kind = "subagent"
)

// FolderRef names an artifact's folder.
type FolderRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Folder is a folder as the caller sees it (FolderView); Review is "none" or "required".
type Folder struct {
	Slug       string `json:"slug"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Review     string `json:"review"`
	CanPublish bool   `json:"canPublish"`
}

// Summary is an artifact in a list (ArtifactSummary). Version is nil while nothing is published;
// Score is set on search results only.
type Summary struct {
	Kind        Kind      `json:"kind"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Folder      FolderRef `json:"folder"`
	Version     *int      `json:"version"`
	HasPending  bool      `json:"hasPending"`
	Score       *float64  `json:"score"`
}

// ManifestFile is one file of a version's manifest; SHA256 is lower-case hex.
type ManifestFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Binary bool   `json:"binary"`
	SHA256 string `json:"sha256"`
}

// Version is a version of an artifact (VersionView). Number is nil until it is published;
// BaseVersion is the published version it was made from (0 when none); Fields holds the kind's
// own frontmatter (a subagent's tools, model, skills).
type Version struct {
	ID           string         `json:"id"`
	Number       *int           `json:"number"`
	State        string         `json:"state"`
	BaseVersion  int            `json:"baseVersion"`
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Fields       map[string]any `json:"fields"`
	Files        []ManifestFile `json:"files"`
	AuthorName   *string        `json:"authorName"`
	Message      *string        `json:"message"`
	SourceCommit *string        `json:"sourceCommit"`
}

// Manifest is the version's whole manifest (the entry file included): path -> sha256.
func (v Version) Manifest() map[string]string {
	m := make(map[string]string, len(v.Files))
	for _, f := range v.Files {
		m[f.Path] = f.SHA256
	}
	return m
}

// Checks is the outcome of a version's content checks (ContentChecks): how many findings there are
// and the first of them, high ones first.
type Checks struct {
	High     int       `json:"high"`
	Warnings int       `json:"warnings"`
	Findings []Finding `json:"findings"`
}

// Finding is one thing the content checks found (ContentFinding); Line is nil when the file's name
// is meant.
type Finding struct {
	Rule        string `json:"rule"`
	Severity    string `json:"severity"`
	Path        string `json:"path"`
	Line        *int   `json:"line"`
	Description string `json:"description"`
}

// Entry is the kind's entry file (SKILL.md, SUBAGENT.md) of the current version.
type Entry struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
}

// Source is where an imported artifact came from; SyncedVersion is the last version taken from
// upstream. Ref is nil for the default branch; Path is "" at the repository root.
type Source struct {
	Host          string  `json:"host"`
	Repo          string  `json:"repo"`
	Path          string  `json:"path"`
	Ref           *string `json:"ref"`
	SyncedVersion int     `json:"syncedVersion"`
}

// Artifact is GET /api/artifacts/{kind}/{slug} (ArtifactView): the current version, the pending
// one when the caller may see it, the current entry file and the source of an imported artifact.
type Artifact struct {
	Summary
	Current *Version `json:"current"`
	Pending *Version `json:"pending"`
	Entry   *Entry   `json:"entry"`
	Source  *Source  `json:"source"`
}
