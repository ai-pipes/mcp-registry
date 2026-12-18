package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// importedFrom is the audit meta "from" of everything the migration imports.
const importedFrom = "skills-registry"

// ImportFile is one file of an imported version: its bytes and their SHA-256 as the source
// recorded it.
type ImportFile struct {
	Path   string
	Bytes  []byte
	SHA256 string
}

// ImportVersion is one published version as the source stored it. AuthorID is the user of this
// registry the source author matched ("" for none). RecordedAuthor is the author's name as the
// source knows it (its login, or another stable name): it is stored only when AuthorID is "", and
// with AuthorID set it is compared on a re-run with a name stored earlier, so a version recorded
// by name stays the same author once that person is a user here.
type ImportVersion struct {
	Number         int
	Files          []ImportFile
	AuthorID       string
	RecordedAuthor *string
	Message        *string
	RestoredFrom   *int
	SourceCommit   *string
	CreatedAt      time.Time
	Derived        *ImportDerived
}

// ImportDerived is what the source stored as derived from a version's entry file: its name and
// description and, for a subagent, tools (nil = inherit every tool), model and skills. The import
// refuses a version whose entry file derives anything else here.
type ImportDerived struct {
	Name, Description string
	Tools             []string
	Model             string
	Skills            []string
}

// PendingFolder is a folder a dry run of ImportFolder reported imported (so it is not stored):
// its slug and status.
type PendingFolder struct {
	Slug   string
	Status domain.FolderStatus
}

// ImportArtifactCommand imports an artifact with its whole history. ID is the source's id, kept
// as this registry's; FolderID is the folder of this registry it goes into. With DryRun nothing
// is written. PendingFolder counts only with DryRun: FolderID is a folder that a dry run of
// ImportFolder reported imported (so it is not stored), with this slug and status.
type ImportArtifactCommand struct {
	ID                   string
	Kind                 domain.Kind
	Slug, FolderID       string
	Status               domain.Status
	Source               *domain.Source
	Versions             []ImportVersion
	CreatedAt, UpdatedAt time.Time
	DryRun               bool
	PendingFolder        *PendingFolder
}

// ImportOutcome is what ImportArtifact did, or (dry run) would do.
type ImportOutcome string

// The outcomes of an artifact import: stored; already stored as the source has it; already stored
// but different (never overwritten).
const (
	ImportImported  ImportOutcome = "imported"
	ImportUnchanged ImportOutcome = "unchanged"
	ImportDiffers   ImportOutcome = "differs"
)

// ImportResult is the outcome of an artifact import, the number of versions of the command,
// whether the target folder is archived (allowed for an archived artifact, and for one already
// stored; worth telling the operator) and, for differs, what differs.
type ImportResult struct {
	Outcome        ImportOutcome
	Versions       int
	FolderArchived bool
	Differences    []string
}

// ImportArtifact imports an artifact with every version. Each version goes through the kind's
// rules (BuildContent), its files must hash to the sha256 the source recorded, and what the source
// stored as derived from the entry file (Derived, when given) must be what the rules derive here;
// the target folder must exist (invalid_import otherwise, in a dry run too, unless the dry run
// names it as PendingFolder). An artifact whose id is already stored is compared and never written
// (unchanged or differs); one whose (kind, slug) is taken under another id is refused with exists;
// an active one whose target folder is archived is refused with archived (`folder "<slug>" is
// archived`, as the store refuses it), in a dry run too. The rest is stored with its whole
// history, one version_published event and one audit record without an actor.
func ImportArtifact(ctx context.Context, deps Deps, cmd ImportArtifactCommand) (ImportResult, error) {
	spec, err := domain.SpecFor(cmd.Kind)
	if err != nil {
		return ImportResult{}, err
	}
	versions := make([]domain.ImportedVersion, 0, len(cmd.Versions))
	blobs := map[string][]byte{}
	for _, iv := range cmd.Versions {
		v, vblobs, err := buildImportedVersion(deps, spec, iv)
		if err != nil {
			return ImportResult{}, err
		}
		v.ID = deps.IDs.New()
		versions = append(versions, v)
		for h, b := range vblobs {
			blobs[h] = b
		}
	}
	a, history, err := domain.ImportArtifact(domain.ImportParams{
		ID: cmd.ID, Kind: cmd.Kind, Slug: cmd.Slug, FolderID: cmd.FolderID, Status: cmd.Status,
		Source: cmd.Source, Versions: versions, CreatedAt: cmd.CreatedAt, UpdatedAt: cmd.UpdatedAt,
	})
	if err != nil {
		return ImportResult{}, err
	}
	folder, err := deps.Folders.FindByID(ctx, cmd.FolderID)
	if err != nil {
		return ImportResult{}, err
	}
	var folderStatus domain.FolderStatus
	switch {
	case folder != nil:
		folderStatus = folder.Status()
	case cmd.DryRun && cmd.PendingFolder != nil:
		folderStatus = cmd.PendingFolder.Status
	default:
		return ImportResult{}, kernel.NewDomainError(domain.CodeInvalidImport, fmt.Sprintf("folder %q does not exist", cmd.FolderID))
	}
	n := len(history)
	result := ImportResult{Outcome: ImportImported, Versions: n, FolderArchived: folderStatus == domain.FolderArchived}
	stored, err := deps.Artifacts.FindByID(ctx, cmd.ID)
	if err != nil {
		return ImportResult{}, err
	}
	if stored != nil {
		diffs, err := compareImport(ctx, deps, stored, a, history, cmd.Versions)
		if err != nil {
			return ImportResult{}, err
		}
		result.Outcome = ImportUnchanged
		if len(diffs) > 0 {
			result.Outcome, result.Differences = ImportDiffers, diffs
		}
		return result, nil
	}
	taken, err := deps.Artifacts.FindBySlug(ctx, cmd.Kind, cmd.Slug)
	if err != nil {
		return ImportResult{}, err
	}
	if taken != nil {
		return ImportResult{}, takenElsewhere(cmd)
	}
	if result.FolderArchived && cmd.Status == domain.StatusActive {
		// The store refuses it so (as any write of an active artifact there): a dry run says the same.
		slug := cmd.FolderID
		if folder != nil {
			slug = folder.Slug()
		} else if cmd.PendingFolder != nil {
			slug = cmd.PendingFolder.Slug
		}
		return ImportResult{}, kernel.NewDomainError(domain.CodeArchived, fmt.Sprintf("folder %q is archived", slug))
	}
	if cmd.DryRun {
		return result, nil
	}
	target := targetOf(a)
	eff := kernel.Effects{Events: a.PullEvents(), Audit: []kernel.AuditEntry{{
		Action: "artifact.import", Target: &target, Meta: map[string]any{"versions": n, "from": importedFrom},
	}}}
	if err := deps.Imports.Import(ctx, a, history, a.State().CreatedAt, blobs, eff); err != nil {
		if de, ok := kernel.AsDomainError(err); ok && de.Code == domain.CodeExists {
			return ImportResult{}, takenElsewhere(cmd)
		}
		return ImportResult{}, err
	}
	return result, nil
}

func takenElsewhere(cmd ImportArtifactCommand) error {
	return kernel.NewDomainError(domain.CodeExists,
		fmt.Sprintf("%s %q already exists in this registry with another id", cmd.Kind, cmd.Slug))
}

// buildImportedVersion runs one version through the kind's rules and checks every file against
// the sha256 the source recorded. The version id is left to the caller.
func buildImportedVersion(deps Deps, spec domain.KindSpec, iv ImportVersion) (domain.ImportedVersion, map[string][]byte, error) {
	files := make([]FileInput, len(iv.Files))
	for i, f := range iv.Files {
		files[i] = FileInput{Path: f.Path, Bytes: f.Bytes}
	}
	content, blobs, err := BuildContent(deps, spec, files, iv.AuthorID, iv.Message)
	if err != nil {
		return domain.ImportedVersion{}, nil, err
	}
	if iv.Derived != nil {
		if field, plural := derivedMismatch(content.Parsed, *iv.Derived, spec.Kind == domain.KindSubagent); field != "" {
			verb := "does"
			if plural {
				verb = "do"
			}
			return domain.ImportedVersion{}, nil, kernel.NewDomainError(domain.CodeInvalidImport,
				fmt.Sprintf("version %d: the stored %s %s not match %s", iv.Number, field, verb, spec.EntryFile))
		}
	}
	for _, f := range iv.Files {
		path, _ := domain.ParsePath(f.Path) // BuildContent accepted it
		if e, ok := content.Manifest.Get(path); !ok || e.SHA256 != f.SHA256 {
			return domain.ImportedVersion{}, nil, kernel.NewDomainError(domain.CodeInvalidImport,
				fmt.Sprintf("version %d file %q: content does not match its sha256", iv.Number, f.Path))
		}
	}
	v := domain.ImportedVersion{
		Number: iv.Number, Content: content, RestoredFrom: iv.RestoredFrom, SourceCommit: iv.SourceCommit,
		CreatedAt: iv.CreatedAt,
	}
	if iv.AuthorID == "" {
		v.RecordedAuthor = iv.RecordedAuthor
	}
	return v, blobs, nil
}

// derivedMismatch names the first field the source stored that differs from what the entry file
// derives here (and whether the name is plural), "" when they match. Tools, model and skills are
// compared only for a subagent; tools nil (inherit) differs from any list.
func derivedMismatch(p domain.Parsed, d ImportDerived, subagent bool) (field string, plural bool) {
	switch {
	case p.Name != d.Name:
		return "name", false
	case p.Description != d.Description:
		return "description", false
	case !subagent:
		return "", false
	}
	tools, _ := p.Fields["tools"].([]string)
	model, _ := p.Fields["model"].(string)
	skills, _ := p.Fields["skills"].([]string)
	switch {
	case (tools == nil) != (d.Tools == nil) || !slices.Equal(tools, d.Tools):
		return "tools", true
	case model != d.Model:
		return "model", false
	case !slices.Equal(skills, d.Skills):
		return "skills", true
	}
	return "", false
}

// compareImport compares a stored artifact with the import of the same id (as the domain built it)
// and its versions (cmds: the command's, for the authors): one line per difference, none when they match. Times count to the microsecond
// in UTC, as stored. It never writes.
func compareImport(ctx context.Context, deps Deps, stored, imported *domain.Artifact, history []domain.Version, cmds []ImportVersion) ([]string, error) {
	var diffs []string
	if stored.Kind() != imported.Kind() || stored.Slug() != imported.Slug() {
		diffs = append(diffs, fmt.Sprintf("kind or slug: registry %s", targetOf(stored)))
	}
	if stored.Status() != imported.Status() {
		diffs = append(diffs, fmt.Sprintf("status: registry %s, skills-registry %s", stored.Status(), imported.Status()))
	}
	if stored.FolderID() != imported.FolderID() {
		diffs = append(diffs, fmt.Sprintf("folder: registry %s, skills-registry %s", stored.FolderID(), imported.FolderID()))
	}
	all, err := deps.Artifacts.History(ctx, stored.ID())
	if err != nil {
		return nil, err
	}
	published := map[int]domain.Version{}
	for _, v := range all {
		if v.State == domain.StatePublished {
			published[v.Number] = v
		}
	}
	diffs = append(diffs, compareVersions(published, history, cmds)...)
	if !sameSource(stored.Source(), imported.Source()) {
		diffs = append(diffs, "source differs")
	}
	s, i := stored.State(), imported.State()
	if !sameTime(s.CreatedAt, i.CreatedAt) || !sameTime(s.UpdatedAt, i.UpdatedAt) {
		diffs = append(diffs, "times differ")
	}
	return diffs, nil
}

// compareVersions compares the stored published versions (by number) with the imported history
// (numbered 1..len, as the domain built it from the command) and the command's versions (the same
// order; they carry the source's name of a matched author).
func compareVersions(published map[int]domain.Version, history []domain.Version, cmds []ImportVersion) []string {
	same := len(published) == len(history)
	for _, v := range history {
		if _, ok := published[v.Number]; !ok {
			same = false
		}
	}
	if !same {
		return []string{fmt.Sprintf("versions: registry 1-%d, skills-registry 1-%d", maxNumber(published), len(history))}
	}
	var diffs []string
	for i, v := range history {
		s := published[v.Number]
		for _, d := range []struct {
			what string
			same bool
		}{
			{"files differ", sameFiles(s.Manifest, v.Manifest)},
			{"message differs", equalPtr(s.Message, v.Message)},
			{"restored-from differs", equalPtr(s.RestoredFrom, v.RestoredFrom)},
			{"author differs", sameAuthor(s, cmds[i])},
			{"created-at differs", sameTime(s.CreatedAt, v.CreatedAt)},
			{"source commit differs", equalPtr(s.SourceCommit, v.SourceCommit)},
		} {
			if !d.same {
				diffs = append(diffs, fmt.Sprintf("version %d: %s", v.Number, d.what))
			}
		}
	}
	return diffs
}

// sameTime compares two times as stored: UTC, to the microsecond.
func sameTime(a, b time.Time) bool {
	return a.UTC().Truncate(time.Microsecond).Equal(b.UTC().Truncate(time.Microsecond))
}

// sameSource compares two sources: the upstream reference and the version last taken from it.
func sameSource(a, b *domain.Source) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Host == b.Host && a.Repo == b.Repo && a.Path == b.Path && equalPtr(a.Ref, b.Ref) && a.SyncedVersion == b.SyncedVersion
}

func maxNumber(published map[int]domain.Version) int {
	m := 0
	for n := range published {
		m = max(m, n)
	}
	return m
}

// sameFiles reports whether two manifests hold the same paths with the same content.
func sameFiles(a, b domain.Manifest) bool {
	x, y := a.Entries(), b.Entries()
	if len(x) != len(y) {
		return false
	}
	for _, e := range x {
		other, ok := b.Get(e.Path)
		if !ok || other.SHA256 != e.SHA256 {
			return false
		}
	}
	return true
}

// sameAuthor reports whether the stored version and the imported one name the same author. A
// stored user id must be the matched one. A stored recorded name must be the source's name for
// the author, whether or not that person is a user of this registry by now.
func sameAuthor(stored domain.Version, iv ImportVersion) bool {
	if stored.AuthorID != "" {
		return stored.AuthorID == iv.AuthorID
	}
	return stored.RecordedAuthor != nil && equalPtr(stored.RecordedAuthor, iv.RecordedAuthor)
}

func equalPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// ImportFolderCommand imports a folder. ID is the source's id, kept as this registry's. With
// DryRun nothing is written.
type ImportFolderCommand struct {
	ID, Slug, Name, Description string
	Status                      domain.FolderStatus
	CreatedAt, UpdatedAt        time.Time
	DryRun                      bool
}

// FolderOutcome is what ImportFolder did, or (dry run) would do.
type FolderOutcome string

// The outcomes of a folder import: stored; its id is stored already; a folder of this registry
// with its slug takes its artifacts.
const (
	FolderImported FolderOutcome = "imported"
	FolderExists   FolderOutcome = "exists"
	FolderMerged   FolderOutcome = "merged"
)

// FolderImportResult is the outcome of a folder import, the id and status of this registry's
// folder the source folder's artifacts go into (a merge may go into an archived one) and, for
// exists, the fields that differ (information only).
type FolderImportResult struct {
	Outcome     FolderOutcome
	FolderID    string
	Status      domain.FolderStatus
	Differences []string
}

// ImportFolder imports a folder. A stored id is exists (nothing changes); a stored slug under
// another id is merged into that folder, whose policy, name and description are kept (so the
// source's `general` never creates a second one). The rest is stored with no policy of its own
// (the default: everybody sees and publishes, no review) and one audit record without an actor.
func ImportFolder(ctx context.Context, deps Deps, cmd ImportFolderCommand) (FolderImportResult, error) {
	stored, err := deps.Folders.FindByID(ctx, cmd.ID)
	if err != nil {
		return FolderImportResult{}, err
	}
	if stored != nil {
		return FolderImportResult{
			Outcome: FolderExists, FolderID: cmd.ID, Status: stored.Status(), Differences: folderDifferences(stored, cmd),
		}, nil
	}
	same, err := deps.Folders.FindBySlug(ctx, cmd.Slug)
	if err != nil {
		return FolderImportResult{}, err
	}
	if same != nil {
		return FolderImportResult{Outcome: FolderMerged, FolderID: same.ID(), Status: same.Status()}, nil
	}
	f, err := domain.ImportFolder(domain.FolderState{
		ID: cmd.ID, Slug: cmd.Slug, Name: cmd.Name, Description: cmd.Description, Status: cmd.Status,
		CreatedAt: cmd.CreatedAt, UpdatedAt: cmd.UpdatedAt,
	})
	if err != nil {
		return FolderImportResult{}, err
	}
	if !cmd.DryRun {
		target := f.Slug()
		eff := kernel.Effects{Audit: []kernel.AuditEntry{{
			Action: "folder.import", Target: &target, Meta: map[string]any{"from": importedFrom},
		}}}
		if err := deps.Folders.Create(ctx, f, eff); err != nil {
			return FolderImportResult{}, err
		}
	}
	return FolderImportResult{Outcome: FolderImported, FolderID: cmd.ID, Status: f.Status()}, nil
}

// folderDifferences names the fields of the stored folder that differ from the import.
func folderDifferences(f *domain.Folder, cmd ImportFolderCommand) []string {
	var out []string
	for _, d := range []struct {
		field string
		same  bool
	}{
		{"slug", f.Slug() == cmd.Slug},
		{"name", f.Name() == kernel.JSTrim(cmd.Name)},
		{"description", f.Description() == kernel.JSTrim(cmd.Description)},
		{"status", f.Status() == cmd.Status},
	} {
		if !d.same {
			out = append(out, d.field)
		}
	}
	return out
}
