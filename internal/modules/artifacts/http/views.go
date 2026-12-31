package http

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The JSON shapes of packages/contracts/src/artifacts.ts. Absent pointers are null and empty
// lists are [] (never null); `fields` is the stored map as it is: its numbers may be float64
// (decoded from Postgres jsonb) and nothing here type-asserts them.

type manifestFileDTO struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Binary bool   `json:"binary"`
	SHA256 string `json:"sha256"`
}

type versionDTO struct {
	ID           string                 `json:"id"`
	Number       *int                   `json:"number"`
	State        artifacts.VersionState `json:"state"`
	BaseVersion  int                    `json:"baseVersion"`
	Name         string                 `json:"name"`
	Description  string                 `json:"description"`
	Fields       map[string]any         `json:"fields"`
	Files        []manifestFileDTO      `json:"files"`
	AuthorID     string                 `json:"authorId"`
	AuthorName   *string                `json:"authorName"`
	Message      *string                `json:"message"`
	RestoredFrom *int                   `json:"restoredFrom"`
	SourceCommit *string                `json:"sourceCommit"`
	CreatedAt    string                 `json:"createdAt"`
	PublishedAt  *string                `json:"publishedAt"`
	ReviewerID   *string                `json:"reviewerId"`
	ReviewNote   *string                `json:"reviewNote"`
}

// rejectedDTO is a rejected version as its author reads it again; no list has it.
type rejectedDTO struct {
	versionDTO
	ReviewerName *string `json:"reviewerName"`
	RejectedAt   string  `json:"rejectedAt"`
}

type folderRefDTO struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type summaryDTO struct {
	Kind        string       `json:"kind"`
	Slug        string       `json:"slug"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Status      string       `json:"status"`
	Folder      folderRefDTO `json:"folder"`
	Version     *int         `json:"version"`
	HasPending  bool         `json:"hasPending"`
	UpdatedAt   string       `json:"updatedAt"`
	Score       *float64     `json:"score,omitempty"`
}

// listDTO is a page of artifacts; nextCursor is absent on the last one.
type listDTO struct {
	Artifacts  []summaryDTO `json:"artifacts"`
	NextCursor string       `json:"nextCursor,omitempty"`
}

type entryDTO struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
}

type sourceDTO struct {
	Host          string  `json:"host"`
	Repo          string  `json:"repo"`
	Path          string  `json:"path"`
	Ref           *string `json:"ref"`
	SyncedVersion int     `json:"syncedVersion"`
}

type artifactDTO struct {
	summaryDTO
	Current  *versionDTO  `json:"current"`
	Pending  *versionDTO  `json:"pending"`
	Rejected *rejectedDTO `json:"rejected,omitempty"`
	Entry    *entryDTO    `json:"entry"`
	Source   *sourceDTO   `json:"source"`
	// Revision: see folderDTO.Revision.
	Revision int `json:"revision,omitempty"`
}

type versionResponseDTO struct {
	Kind    string     `json:"kind"`
	Slug    string     `json:"slug"`
	Version versionDTO `json:"version"`
	Checks  *checksDTO `json:"checks,omitempty"`
}

type checksDTO struct {
	High     int          `json:"high"`
	Warnings int          `json:"warnings"`
	Findings []findingDTO `json:"findings"`
}

// findingDTO is one finding; its line is null when the file's name is meant.
type findingDTO struct {
	Rule        string `json:"rule"`
	Severity    string `json:"severity"`
	Path        string `json:"path"`
	Line        *int   `json:"line"`
	Description string `json:"description"`
}

type fileDiffDTO struct {
	Path     string  `json:"path"`
	Status   string  `json:"status"`
	Patch    *string `json:"patch"`
	TooLarge bool    `json:"tooLarge,omitempty"`
}

// iso is JavaScript's Date.toISOString: milliseconds and a Z.
func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func isoPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := iso(*t)
	return &s
}

// toVersionDTO shows a version; its number is null until it is published.
func toVersionDTO(v artifacts.VersionView) versionDTO {
	var number *int
	if v.State == artifacts.StatePublished && v.Number > 0 {
		n := v.Number
		number = &n
	}
	fields := v.Fields
	if fields == nil {
		fields = map[string]any{}
	}
	files := make([]manifestFileDTO, 0, len(v.Files))
	for _, f := range v.Files {
		files = append(files, manifestFileDTO{Path: f.Path, Size: f.Size, Binary: f.Binary, SHA256: f.SHA256})
	}
	return versionDTO{
		ID: v.ID, Number: number, State: v.State, BaseVersion: v.BaseVersion,
		Name: v.Name, Description: v.Description, Fields: fields, Files: files,
		AuthorID: v.AuthorID, AuthorName: v.AuthorName, Message: v.Message, RestoredFrom: v.RestoredFrom,
		SourceCommit: v.SourceCommit, CreatedAt: iso(v.CreatedAt), PublishedAt: isoPtr(v.PublishedAt),
		ReviewerID: v.ReviewerID, ReviewNote: v.ReviewNote,
	}
}

func toVersionDTOPtr(v *artifacts.VersionView) *versionDTO {
	if v == nil {
		return nil
	}
	out := toVersionDTO(*v)
	return &out
}

func toVersionDTOs(vs []artifacts.VersionView) []versionDTO {
	out := make([]versionDTO, 0, len(vs))
	for _, v := range vs {
		out = append(out, toVersionDTO(v))
	}
	return out
}

func toVersionResponse(kind artifacts.Kind, slug string, v artifacts.VersionView) versionResponseDTO {
	out := versionResponseDTO{Kind: string(kind), Slug: slug, Version: toVersionDTO(v)}
	if v.Checks != nil {
		checks := toChecksDTO(*v.Checks)
		out.Checks = &checks
	}
	return out
}

func toChecksDTO(r artifacts.CheckReport) checksDTO {
	out := checksDTO{High: r.High, Warnings: r.Warnings, Findings: make([]findingDTO, 0, len(r.Findings))}
	for _, f := range r.Findings {
		d := findingDTO{Rule: f.Rule, Severity: string(f.Severity), Path: f.Path, Description: f.Description}
		if f.Line > 0 {
			line := f.Line
			d.Line = &line
		}
		out.Findings = append(out.Findings, d)
	}
	return out
}

// toSummaryDTO shows an artifact in a list; version is the current number, null while nothing is
// published.
func toSummaryDTO(a artifacts.ArtifactView) summaryDTO {
	var version *int
	if a.Current != nil {
		n := a.Current.Number
		version = &n
	}
	return summaryDTO{
		Kind: string(a.Kind), Slug: a.Slug, Name: a.Name, Description: a.Description, Status: string(a.Status),
		Folder: folderRefDTO{Slug: a.FolderSlug, Name: a.FolderName}, Version: version,
		HasPending: a.Pending != nil, UpdatedAt: iso(a.UpdatedAt),
	}
}

// toListDTO shows a page of a listing; the cursor is opaque to clients (listCursor reads it).
func toListDTO(p artifacts.ArtifactPage) listDTO {
	out := listDTO{Artifacts: make([]summaryDTO, 0, len(p.Artifacts))}
	for _, a := range p.Artifacts {
		var version *int
		if a.Version > 0 {
			version = &a.Version
		}
		out.Artifacts = append(out.Artifacts, summaryDTO{
			Kind: string(a.Kind), Slug: a.Slug, Name: a.Name, Description: a.Description, Status: string(a.Status),
			Folder: folderRefDTO{Slug: a.FolderSlug, Name: a.FolderName}, Version: version,
			HasPending: a.HasPending, UpdatedAt: iso(a.UpdatedAt),
		})
	}
	if p.Next != "" {
		out.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(p.Next))
	}
	return out
}

func toHitDTOs(hits []artifacts.ArtifactHit) []summaryDTO {
	out := make([]summaryDTO, 0, len(hits))
	for _, h := range hits {
		s := toSummaryDTO(h.Artifact)
		score := h.Score
		s.Score = &score
		out = append(out, s)
	}
	return out
}

// toArtifactDTO shows an artifact with its versions and the entry file of the current one (nil
// while nothing is published).
func toArtifactDTO(a artifacts.ArtifactView, entry *entryDTO) artifactDTO {
	out := artifactDTO{
		summaryDTO: toSummaryDTO(a), Current: toVersionDTOPtr(a.Current), Pending: toVersionDTOPtr(a.Pending), Entry: entry,
		Revision: a.Revision,
	}
	if v := a.Rejected; v != nil {
		out.Rejected = &rejectedDTO{versionDTO: toVersionDTO(v.VersionView), ReviewerName: v.ReviewerName, RejectedAt: iso(v.RejectedAt)}
	}
	if s := a.Source; s != nil {
		out.Source = &sourceDTO{Host: s.Host, Repo: s.Repo, Path: s.Path, Ref: s.Ref, SyncedVersion: s.SyncedVersion}
	}
	return out
}

func toFileDiffDTOs(ds []artifacts.FileDiff) []fileDiffDTO {
	out := make([]fileDiffDTO, 0, len(ds))
	for _, d := range ds {
		out = append(out, fileDiffDTO{Path: d.Path, Status: d.Status, Patch: d.Patch, TooLarge: d.TooLarge})
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		httpx.WriteError(w, "internal", "Internal error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}
