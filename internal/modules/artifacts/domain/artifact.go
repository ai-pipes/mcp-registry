package domain

import (
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Status is an artifact's lifecycle status.
type Status string

// The artifact statuses.
const (
	StatusActive   Status = "active"
	StatusArchived Status = "archived"
)

// NewArtifactParams creates an artifact. Review true puts the first version in review: it is
// pending (base 0) and the artifact has no current version until it is approved.
type NewArtifactParams struct {
	ID, VersionID string
	Kind          Kind
	Slug          string
	FolderID      string
	Content       Content
	Source        *SourceRef
	SourceCommit  *string
	Review        bool
	Now           time.Time
}

// ArtifactState is the persisted shape of an artifact. Revision is the repository's opaque
// write counter (compare-and-set key): State returns the revision the artifact was loaded at.
type ArtifactState struct {
	ID        string
	Kind      Kind
	Slug      string
	FolderID  string
	Status    Status
	Current   *Version
	Pending   *Version
	Source    *Source
	Revision  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SubmitParams is a new version on top of BaseVersion.
type SubmitParams struct {
	VersionID    string
	Content      Content
	BaseVersion  int
	SourceCommit *string
	Review       bool
	Now          time.Time
}

// RestoreParams re-publishes (or submits for review) the content of a published version.
type RestoreParams struct {
	VersionID   string
	From        Version
	BaseVersion int
	AuthorID    string
	Review      bool
	Now         time.Time
}

// ReviewParams approves or rejects the pending version VersionID.
type ReviewParams struct {
	VersionID, ReviewerID string
	Note                  *string
	Now                   time.Time
}

// Artifact is the aggregate: a skill or subagent with its current published version and at
// most one pending version.
type Artifact struct {
	id        string
	kind      Kind
	slug      string
	folderID  string
	status    Status
	current   *Version
	pending   *Version
	rejected  *Version // set by Reject on this value; never stored in ArtifactState
	source    *Source
	createdAt time.Time
	updatedAt time.Time
	loadedRev int
	events    []kernel.Event
}

// NewArtifact creates an artifact with its first version.
func NewArtifact(p NewArtifactParams) (*Artifact, error) {
	if _, err := SpecFor(p.Kind); err != nil {
		return nil, err
	}
	if err := checkNewSlug(p.Kind, p.Slug); err != nil {
		return nil, err
	}
	if (p.Source == nil) != (p.SourceCommit == nil) {
		return nil, newError(CodeInvalidSource, "source and source commit go together")
	}
	if err := checkName(p.Content.Parsed.Name, p.Slug); err != nil {
		return nil, err
	}
	a := &Artifact{
		id: p.ID, kind: p.Kind, slug: p.Slug, folderID: p.FolderID,
		status: StatusActive, createdAt: p.Now, updatedAt: p.Now,
	}
	if p.Source != nil {
		a.source = &Source{SourceRef: cloneSourceRef(*p.Source)}
	}
	a.addVersion(p.VersionID, p.Content, nil, p.SourceCommit, p.Review, p.Now)
	return a, nil
}

// RehydrateArtifact restores an artifact from storage without events.
func RehydrateArtifact(s ArtifactState) *Artifact {
	a := &Artifact{
		id: s.ID, kind: s.Kind, slug: s.Slug, folderID: s.FolderID, status: s.Status,
		current: cloneVersionPtr(s.Current), pending: cloneVersionPtr(s.Pending),
		createdAt: s.CreatedAt, updatedAt: s.UpdatedAt, loadedRev: s.Revision,
	}
	if s.Source != nil {
		a.source = &Source{SourceRef: cloneSourceRef(s.Source.SourceRef), SyncedVersion: s.Source.SyncedVersion}
	}
	return a
}

// checkNewSlug validates the slug of an artifact being created (or imported): a reserved slug
// is refused too.
func checkNewSlug(kind Kind, slug string) error {
	if _, err := ParseSlug(slug); err != nil {
		return err
	}
	if IsReservedSlug(slug) {
		return newError(CodeInvalidSlug, fmt.Sprintf(
			"slug %q is reserved: /%ss/%s is the new-%s page", slug, kind, slug, kind))
	}
	return nil
}

func cloneSourceRef(r SourceRef) SourceRef {
	r.Ref = clonePtr(r.Ref)
	return r
}

func checkName(name, slug string) error {
	if name != slug {
		return newError(CodeNameMismatch, fmt.Sprintf("frontmatter name %q must equal slug %q", name, slug))
	}
	return nil
}

// ID returns the artifact id.
func (a *Artifact) ID() string { return a.id }

// Kind returns the artifact kind.
func (a *Artifact) Kind() Kind { return a.kind }

// Slug returns the artifact slug.
func (a *Artifact) Slug() string { return a.slug }

// FolderID returns the current folder.
func (a *Artifact) FolderID() string { return a.folderID }

// Status returns the lifecycle status.
func (a *Artifact) Status() Status { return a.status }

// Current returns a copy of the current published version, or nil.
func (a *Artifact) Current() *Version { return cloneVersionPtr(a.current) }

// Rejected returns a copy of the version Reject rejected on this aggregate value, or nil. The
// aggregate drops a rejected version from its state, so the repository reads its reviewer and note
// here. A rehydrated artifact always starts with nil.
func (a *Artifact) Rejected() *Version { return cloneVersionPtr(a.rejected) }

// Pending returns a copy of the pending version, or nil.
func (a *Artifact) Pending() *Version { return cloneVersionPtr(a.pending) }

// Source returns a copy of the source, or nil for an artifact made in the registry.
func (a *Artifact) Source() *Source {
	if a.source == nil {
		return nil
	}
	return &Source{SourceRef: cloneSourceRef(a.source.SourceRef), SyncedVersion: a.source.SyncedVersion}
}

// CurrentNumber is the current version number; 0 when nothing is published yet.
func (a *Artifact) CurrentNumber() int {
	if a.current == nil {
		return 0
	}
	return a.current.Number
}

// LoadedRevision is the stored revision the artifact was rehydrated at (0 for a new one): the
// repository's compare-and-set key. It does not change when the aggregate mutates.
func (a *Artifact) LoadedRevision() int { return a.loadedRev }

// State returns the persisted shape (copies).
func (a *Artifact) State() ArtifactState {
	return ArtifactState{
		ID: a.id, Kind: a.kind, Slug: a.slug, FolderID: a.folderID, Status: a.status,
		Current: a.Current(), Pending: a.Pending(), Source: a.Source(), Revision: a.loadedRev, CreatedAt: a.createdAt, UpdatedAt: a.updatedAt,
	}
}

// PullEvents returns and clears the recorded events.
func (a *Artifact) PullEvents() []kernel.Event {
	out := a.events
	a.events = nil
	return out
}

func (a *Artifact) guardWrite(base int) error {
	if a.status == StatusArchived {
		return newError(CodeArchived, fmt.Sprintf("%s %q is archived", a.kind, a.slug))
	}
	if base != a.CurrentNumber() {
		return newError(CodeVersionConflict, fmt.Sprintf(
			"base version %d is stale; current is %d", base, a.CurrentNumber()))
	}
	return nil
}

// Submit adds a new version: published at once, or pending when Review is set (replacing any
// earlier pending version).
func (a *Artifact) Submit(p SubmitParams) (*Version, error) {
	if err := a.guardWrite(p.BaseVersion); err != nil {
		return nil, err
	}
	if err := checkName(p.Content.Parsed.Name, a.slug); err != nil {
		return nil, err
	}
	if p.SourceCommit != nil && a.source == nil {
		return nil, newError(CodeNotImported, fmt.Sprintf("%s %q was not imported from a source", a.kind, a.slug))
	}
	return a.addVersion(p.VersionID, p.Content, nil, p.SourceCommit, p.Review, p.Now), nil
}

// Restore re-creates the content of a published version as a new version.
func (a *Artifact) Restore(p RestoreParams) (*Version, error) {
	if err := a.guardWrite(p.BaseVersion); err != nil {
		return nil, err
	}
	msg := fmt.Sprintf("Rollback to version %d", p.From.Number)
	from := p.From.Number
	c := Content{Parsed: p.From.Parsed, Manifest: p.From.Manifest, AuthorID: p.AuthorID, Message: &msg}
	return a.addVersion(p.VersionID, c, &from, nil, p.Review, p.Now), nil
}

// addVersion builds a version on the current number and either publishes it or makes it the
// pending one.
func (a *Artifact) addVersion(id string, c Content, restoredFrom *int, commit *string, review bool, now time.Time) *Version {
	v := Version{
		ID: id, State: StatePending, BaseVersion: a.CurrentNumber(),
		Parsed: cloneParsed(c.Parsed), Manifest: c.Manifest, AuthorID: c.AuthorID,
		Message: clonePtr(c.Message), RestoredFrom: clonePtr(restoredFrom),
		SourceCommit: clonePtr(commit), CreatedAt: now,
	}
	a.updatedAt = now
	if review {
		a.pending = &v
		a.events = append(a.events, artifactEvent(EventVersionSubmitted, a.id, a.kind, a.slug,
			map[string]any{"versionId": id}))
	} else {
		a.publish(&v, now)
	}
	out := v.clone()
	return &out
}

// publish numbers v and makes it current.
func (a *Artifact) publish(v *Version, now time.Time) {
	v.Number = a.CurrentNumber() + 1
	v.State = StatePublished
	v.PublishedAt = &now
	a.current = v
	if v.SourceCommit != nil && a.source != nil {
		a.source.SyncedVersion = v.Number
	}
	a.events = append(a.events, artifactEvent(EventVersionPublished, a.id, a.kind, a.slug,
		map[string]any{"version": v.Number}))
}

func (a *Artifact) guardReview(p ReviewParams) error {
	if a.status == StatusArchived {
		return newError(CodeArchived, fmt.Sprintf("%s %q is archived", a.kind, a.slug))
	}
	if a.pending == nil || a.pending.ID != p.VersionID {
		return newError(CodeNoPending, fmt.Sprintf("%s %q has no pending version %q", a.kind, a.slug, p.VersionID))
	}
	return nil
}

// Approve publishes the pending version as the next number. If the artifact moved on since the
// version was submitted, it fails with version_conflict and the pending version stays.
func (a *Artifact) Approve(p ReviewParams) (*Version, error) {
	if err := a.guardReview(p); err != nil {
		return nil, err
	}
	if a.pending.BaseVersion != a.CurrentNumber() {
		return nil, newError(CodeVersionConflict, fmt.Sprintf(
			"base version %d is stale; current is %d", a.pending.BaseVersion, a.CurrentNumber()))
	}
	v := a.pending
	a.pending = nil
	v.ReviewerID = clonePtr(&p.ReviewerID)
	v.ReviewNote = clonePtr(p.Note)
	a.updatedAt = p.Now
	a.publish(v, p.Now)
	out := v.clone()
	return &out, nil
}

// Reject marks the pending version rejected and clears it.
func (a *Artifact) Reject(p ReviewParams) (*Version, error) {
	if err := a.guardReview(p); err != nil {
		return nil, err
	}
	v := a.pending
	a.pending = nil
	v.State = StateRejected
	v.RejectedAt = clonePtr(&p.Now)
	v.ReviewerID = clonePtr(&p.ReviewerID)
	v.ReviewNote = clonePtr(p.Note)
	a.rejected = v
	a.updatedAt = p.Now
	a.events = append(a.events, artifactEvent(EventVersionRejected, a.id, a.kind, a.slug,
		map[string]any{"versionId": v.ID}))
	out := v.clone()
	return &out, nil
}

// Archive archives an active artifact; false when it already was.
func (a *Artifact) Archive(now time.Time) bool {
	if a.status == StatusArchived {
		return false
	}
	a.status, a.updatedAt = StatusArchived, now
	a.events = append(a.events, artifactEvent(EventArchived, a.id, a.kind, a.slug, nil))
	return true
}

// Unarchive reactivates an archived artifact; false when it was active.
func (a *Artifact) Unarchive(now time.Time) bool {
	if a.status == StatusActive {
		return false
	}
	a.status, a.updatedAt = StatusActive, now
	a.events = append(a.events, artifactEvent(EventUnarchived, a.id, a.kind, a.slug, nil))
	return true
}

// MoveTo moves the artifact to another folder (the use case checks the target folder); false
// when it is already there.
func (a *Artifact) MoveTo(folderID, folderSlug string, now time.Time) (bool, error) {
	if a.status == StatusArchived {
		return false, newError(CodeArchived, fmt.Sprintf("%s %q is archived", a.kind, a.slug))
	}
	if folderID == a.folderID {
		return false, nil
	}
	a.folderID, a.updatedAt = folderID, now
	a.events = append(a.events, artifactEvent(EventMoved, a.id, a.kind, a.slug,
		map[string]any{"folder": folderSlug}))
	return true, nil
}

// CheckSeen refuses, with version_conflict, a change decided on another revision of the artifact than
// the one loaded; 0 was not told.
func (a *Artifact) CheckSeen(revision int) error {
	if revision == 0 || revision == a.loadedRev {
		return nil
	}
	return newError(CodeVersionConflict, fmt.Sprintf("%s %q was changed meanwhile; reload it and try again", a.kind, a.slug))
}
