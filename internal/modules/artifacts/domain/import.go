package domain

import (
	"fmt"
	"time"
)

// ImportedVersion is one published version of an artifact's history as another registry stored
// it. Exactly one of Content.AuthorID and a non-empty RecordedAuthor names the author.
type ImportedVersion struct {
	ID             string
	Number         int
	Content        Content
	RecordedAuthor *string
	RestoredFrom   *int
	SourceCommit   *string
	CreatedAt      time.Time
}

// ImportParams is a whole artifact taken from another registry: its versions in ascending order
// and its current status and source (nil when it was not imported from GitHub), and its times.
type ImportParams struct {
	ID        string
	Kind      Kind
	Slug      string
	FolderID  string
	Status    Status
	Source    *Source
	Versions  []ImportedVersion
	CreatedAt time.Time
	UpdatedAt time.Time
}

func invalidImport(format string, args ...any) error {
	return newError(CodeInvalidImport, fmt.Sprintf(format, args...))
}

// ImportArtifact validates a whole history and builds the artifact with the last version current.
// It returns the history too: every version published, on top of the one before it, at the time
// it was created. The artifact is new (LoadedRevision 0) and records one version_published event
// for the last version, so search indexes it once.
func ImportArtifact(p ImportParams) (*Artifact, []Version, error) {
	if _, err := SpecFor(p.Kind); err != nil {
		return nil, nil, err
	}
	if err := checkNewSlug(p.Kind, p.Slug); err != nil {
		return nil, nil, err
	}
	if p.Status != StatusActive && p.Status != StatusArchived {
		return nil, nil, invalidImport("status %q is not active or archived", p.Status)
	}
	if p.CreatedAt.IsZero() {
		return nil, nil, invalidImport("an imported artifact needs its creation time")
	}
	if len(p.Versions) == 0 {
		return nil, nil, invalidImport("an imported artifact needs at least one version")
	}
	var source *Source
	if p.Source != nil {
		ref, err := ParseSourceRef(p.Source.SourceRef)
		if err != nil {
			return nil, nil, err
		}
		if p.Source.SyncedVersion < 1 || p.Source.SyncedVersion > len(p.Versions) {
			return nil, nil, invalidImport("source synced version %d is not a version of the artifact", p.Source.SyncedVersion)
		}
		source = &Source{SourceRef: cloneSourceRef(ref), SyncedVersion: p.Source.SyncedVersion}
	}
	history := make([]Version, 0, len(p.Versions))
	ids := make(map[string]bool, len(p.Versions))
	for i, iv := range p.Versions {
		if err := checkVersionID(iv, ids); err != nil {
			return nil, nil, err
		}
		v, err := importVersion(iv, i+1, p.Slug, source != nil)
		if err != nil {
			return nil, nil, err
		}
		history = append(history, v)
	}
	current := history[len(history)-1].clone()
	a := &Artifact{
		id: p.ID, kind: p.Kind, slug: p.Slug, folderID: p.FolderID, status: p.Status,
		current: &current, source: source, createdAt: p.CreatedAt, updatedAt: p.UpdatedAt,
	}
	a.events = append(a.events, artifactEvent(EventVersionPublished, a.id, a.kind, a.slug,
		map[string]any{"version": current.Number}))
	return a, history, nil
}

// checkVersionID refuses a version without an id or with the id of a version before it (seen).
func checkVersionID(iv ImportedVersion, seen map[string]bool) error {
	if iv.ID == "" {
		return invalidImport("version %d has no id", iv.Number)
	}
	if seen[iv.ID] {
		return invalidImport("version %d has the id %q of another version", iv.Number, iv.ID)
	}
	seen[iv.ID] = true
	return nil
}

// importVersion checks the version that must be number want and builds it as published.
func importVersion(iv ImportedVersion, want int, slug string, hasSource bool) (Version, error) {
	if iv.Number != want {
		return Version{}, invalidImport("version numbers must run from 1 without gaps")
	}
	if err := checkName(iv.Content.Parsed.Name, slug); err != nil {
		return Version{}, err
	}
	recorded := iv.RecordedAuthor != nil && *iv.RecordedAuthor != ""
	if (iv.Content.AuthorID != "") == recorded {
		return Version{}, invalidImport("version %d must have exactly one author", iv.Number)
	}
	if iv.RestoredFrom != nil && (*iv.RestoredFrom < 1 || *iv.RestoredFrom >= iv.Number) {
		return Version{}, invalidImport("version %d restores version %d, which is not before it", iv.Number, *iv.RestoredFrom)
	}
	if iv.SourceCommit != nil {
		if !hasSource {
			return Version{}, invalidImport("version %d has a source commit but the artifact has no source", iv.Number)
		}
		if _, err := ParseSourceCommit(*iv.SourceCommit); err != nil {
			return Version{}, err
		}
	}
	v := Version{
		ID: iv.ID, Number: iv.Number, State: StatePublished, BaseVersion: iv.Number - 1,
		Parsed: cloneParsed(iv.Content.Parsed), Manifest: iv.Content.Manifest, AuthorID: iv.Content.AuthorID,
		Message: clonePtr(iv.Content.Message), RestoredFrom: clonePtr(iv.RestoredFrom),
		SourceCommit: clonePtr(iv.SourceCommit), CreatedAt: iv.CreatedAt, PublishedAt: clonePtr(&iv.CreatedAt),
	}
	if recorded {
		v.RecordedAuthor = clonePtr(iv.RecordedAuthor)
	}
	return v, nil
}

// ImportFolder validates a folder taken from another registry as NewFolder does, plus its status,
// and keeps its times. An imported folder has no policy of its own (the default applies). The
// folder is new (LoadedRevision 0) and records no events.
func ImportFolder(s FolderState) (*Folder, error) {
	slug, err := parseNewFolderSlug(s.Slug)
	if err != nil {
		return nil, err
	}
	name, description, err := validateFolderFields(s.Name, s.Description)
	if err != nil {
		return nil, err
	}
	if s.Status != FolderActive && s.Status != FolderArchived {
		return nil, invalidImport("folder status %q is not active or archived", s.Status)
	}
	if s.Policy != nil {
		return nil, invalidImport("an imported folder has no policy of its own")
	}
	return &Folder{s: FolderState{
		ID: s.ID, Slug: slug, Name: name, Description: description, Status: s.Status,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}}, nil
}
