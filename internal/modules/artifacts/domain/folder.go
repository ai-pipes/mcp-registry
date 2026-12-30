package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// ReviewMode says whether a folder's publications wait for a reviewer.
type ReviewMode string

// The review modes.
const (
	ReviewNone     ReviewMode = "none"
	ReviewRequired ReviewMode = "required"
)

// Policy is who sees a folder, who publishes into it and who reviews what is published.
// Reviewers is the zero Access unless Review is ReviewRequired.
type Policy struct {
	Visibility, Publishers kernel.Access
	Review                 ReviewMode
	Reviewers              kernel.Access
}

// DefaultPolicy is what a folder without its own policy has: open to all, no review.
func DefaultPolicy() Policy {
	return Policy{
		Visibility: kernel.Access{Kind: kernel.AccessAll},
		Publishers: kernel.Access{Kind: kernel.AccessAll},
		Review:     ReviewNone,
	}
}

// ParsePolicy validates a policy. Reviewers are required with ReviewRequired and cleared with ReviewNone.
func ParsePolicy(p Policy) (Policy, error) {
	var out Policy
	var err error
	if out.Visibility, err = kernel.ParseAccess(p.Visibility); err != nil {
		return Policy{}, err
	}
	if out.Publishers, err = kernel.ParseAccess(p.Publishers); err != nil {
		return Policy{}, err
	}
	switch p.Review {
	case ReviewNone:
		out.Review = ReviewNone
	case ReviewRequired:
		if p.Reviewers.Kind == "" {
			return Policy{}, newError(CodeInvalidPolicy, "reviewers are required when review is required")
		}
		if out.Reviewers, err = kernel.ParseAccess(p.Reviewers); err != nil {
			return Policy{}, err
		}
		out.Review = ReviewRequired
	default:
		return Policy{}, newError(CodeInvalidPolicy, `review must be "none" or "required"`)
	}
	return out, nil
}

// CanSee reports whether the actor may see the folder and what is in it.
func (p Policy) CanSee(a kernel.Actor) bool { return p.Visibility.Allows(a) }

// Unreached is the part of an access whose folder is not visible to it: a baseline names them, yet
// they do not get the skill, since a baseline gives no access.
type Unreached struct {
	// Everyone: the access is open to all and the folder is not.
	Everyone bool
	// Groups are the groups that do not open the folder by themselves; a member may still see it for
	// another reason (another group, their name, being an administrator).
	Groups []string
	// Users are the people named who do not see the folder at all.
	Users []string
}

// Unreached judges each party of the access by CanSee: a group as somebody with that group alone, a
// person by who they are (people, by user id; one missing there is left out).
func (p Policy) Unreached(access kernel.Access, people map[string]kernel.Actor) Unreached {
	var out Unreached
	if access.Kind == kernel.AccessAll {
		out.Everyone = !p.CanSee(kernel.Actor{})
		return out
	}
	for _, g := range access.Groups {
		if !p.CanSee(kernel.Actor{Groups: []string{g}}) {
			out.Groups = append(out.Groups, g)
		}
	}
	for _, id := range access.Users {
		if actor, known := people[id]; known && !p.CanSee(actor) {
			out.Users = append(out.Users, id)
		}
	}
	return out
}

// CanPublish reports whether the actor may publish into the folder; publishers must also see it.
func (p Policy) CanPublish(a kernel.Actor) bool { return p.CanSee(a) && p.Publishers.Allows(a) }

// CanReview reports whether the actor may approve or reject pending versions: an admin, or a
// reviewer who also sees the folder.
func (p Policy) CanReview(a kernel.Actor) bool {
	if a.Admin {
		return true
	}
	return p.Reviewers.Kind != "" && p.CanSee(a) && p.Reviewers.Allows(a)
}

// NeedsReview reports whether publications wait for a reviewer.
func (p Policy) NeedsReview() bool { return p.Review == ReviewRequired }

func (p Policy) equal(o Policy) bool {
	return p.Review == o.Review && p.Visibility.Equal(o.Visibility) &&
		p.Publishers.Equal(o.Publishers) && p.Reviewers.Equal(o.Reviewers)
}

func (p Policy) clone() Policy {
	p.Visibility, p.Publishers, p.Reviewers = p.Visibility.Clone(), p.Publishers.Clone(), p.Reviewers.Clone()
	return p
}

// FolderStatus is a folder's lifecycle state.
type FolderStatus string

// The folder statuses.
const (
	FolderActive   FolderStatus = "active"
	FolderArchived FolderStatus = "archived"
)

const (
	maxFolderName        = 100
	maxFolderDescription = 1000
)

// FolderState is the persisted shape of a Folder. Policy is nil when the folder has no own policy.
// Revision is the repository's opaque write counter (compare-and-set key); the folder never
// changes it.
type FolderState struct {
	ID, Slug, Name, Description string
	Status                      FolderStatus
	Policy                      *Policy
	Revision                    int
	CreatedAt, UpdatedAt        time.Time
}

// NewFolderParams are the inputs of NewFolder.
type NewFolderParams struct {
	ID, Slug, Name, Description string
	Now                         time.Time
}

// Folder is the aggregate that groups artifacts and carries their access policy.
type Folder struct {
	s      FolderState
	events []kernel.Event
}

func validateFolderFields(name, description string) (string, string, error) {
	name, description = kernel.JSTrim(name), kernel.JSTrim(description)
	if strings.ContainsRune(name, 0) || strings.ContainsRune(description, 0) {
		return "", "", newError(CodeInvalidFolder, "folder name and description must not contain a NUL character")
	}
	if n := utf8.RuneCountInString(name); n < 1 || n > maxFolderName {
		return "", "", newError(CodeInvalidFolder, fmt.Sprintf("folder name must be 1-%d characters", maxFolderName))
	}
	if n := utf8.RuneCountInString(description); n < 1 || n > maxFolderDescription {
		return "", "", newError(CodeInvalidFolder, fmt.Sprintf("folder description must be 1-%d characters", maxFolderDescription))
	}
	return name, description, nil
}

// parseNewFolderSlug validates the slug of a folder being created (or imported): a reserved slug
// is refused too.
func parseNewFolderSlug(raw string) (string, error) {
	slug, err := ParseSlug(raw)
	if err != nil {
		return "", err
	}
	if IsReservedSlug(slug) {
		return "", newError(CodeInvalidSlug, fmt.Sprintf("slug %q is reserved: /folders/new is the new-folder page", slug))
	}
	return slug, nil
}

// NewFolder creates an active folder without its own policy.
func NewFolder(p NewFolderParams) (*Folder, error) {
	slug, err := parseNewFolderSlug(p.Slug)
	if err != nil {
		return nil, err
	}
	name, description, err := validateFolderFields(p.Name, p.Description)
	if err != nil {
		return nil, err
	}
	return &Folder{s: FolderState{
		ID: p.ID, Slug: slug, Name: name, Description: description,
		Status: FolderActive, CreatedAt: p.Now, UpdatedAt: p.Now,
	}}, nil
}

// RehydrateFolder restores a folder from storage without validation.
func RehydrateFolder(s FolderState) *Folder {
	if s.Policy != nil {
		p := s.Policy.clone()
		s.Policy = &p
	}
	return &Folder{s: s}
}

// ID returns the folder's id.
func (f *Folder) ID() string { return f.s.ID }

// Slug returns the folder's slug.
func (f *Folder) Slug() string { return f.s.Slug }

// Name returns the folder's name.
func (f *Folder) Name() string { return f.s.Name }

// Description returns the folder's description.
func (f *Folder) Description() string { return f.s.Description }

// Status returns the folder's status.
func (f *Folder) Status() FolderStatus { return f.s.Status }

// Policy returns the effective policy: the own one, or DefaultPolicy.
func (f *Folder) Policy() Policy {
	if f.s.Policy == nil {
		return DefaultPolicy()
	}
	return f.s.Policy.clone()
}

// LoadedRevision is the stored revision the folder was rehydrated at (0 for a new one): the
// repository's compare-and-set key.
func (f *Folder) LoadedRevision() int { return f.s.Revision }

// HasOwnPolicy reports whether the folder has a policy of its own.
func (f *Folder) HasOwnPolicy() bool { return f.s.Policy != nil }

// Edit changes name and description (allowed for an archived folder too); false when nothing changed.
func (f *Folder) Edit(name, description string, now time.Time) (bool, error) {
	name, description, err := validateFolderFields(name, description)
	if err != nil {
		return false, err
	}
	if name == f.s.Name && description == f.s.Description {
		return false, nil
	}
	f.s.Name, f.s.Description, f.s.UpdatedAt = name, description, now
	return true, nil
}

// SetPolicy validates and stores the folder's own policy; false when the stored policy is the same.
func (f *Folder) SetPolicy(p Policy, now time.Time) (bool, error) {
	p, err := ParsePolicy(p)
	if err != nil {
		return false, err
	}
	if f.s.Policy != nil && f.s.Policy.equal(p) {
		return false, nil
	}
	f.s.Policy, f.s.UpdatedAt = &p, now
	f.events = append(f.events, folderEvent(EventFolderPolicyChanged, f.s.ID))
	return true, nil
}

// ClearPolicy removes the own policy (the default applies again); false when there was none.
func (f *Folder) ClearPolicy(now time.Time) bool {
	if f.s.Policy == nil {
		return false
	}
	f.s.Policy, f.s.UpdatedAt = nil, now
	f.events = append(f.events, folderEvent(EventFolderPolicyChanged, f.s.ID))
	return true
}

// Archive archives the folder; false when it already is.
func (f *Folder) Archive(now time.Time) bool {
	return f.setStatus(FolderArchived, EventFolderArchived, now)
}

// Unarchive makes the folder active again; false when it already is.
func (f *Folder) Unarchive(now time.Time) bool {
	return f.setStatus(FolderActive, EventFolderUnarchived, now)
}

func (f *Folder) setStatus(status FolderStatus, event string, now time.Time) bool {
	if f.s.Status == status {
		return false
	}
	f.s.Status, f.s.UpdatedAt = status, now
	f.events = append(f.events, folderEvent(event, f.s.ID))
	return true
}

// State returns a copy of the persisted shape.
func (f *Folder) State() FolderState {
	s := f.s
	if s.Policy != nil {
		p := s.Policy.clone()
		s.Policy = &p
	}
	return s
}

// PullEvents returns the events raised since the last call and forgets them.
func (f *Folder) PullEvents() []kernel.Event {
	ev := f.events
	f.events = nil
	return ev
}

// CheckSeen refuses, with version_conflict, a change decided on another revision of the folder than
// the one loaded; 0 was not told.
func (f *Folder) CheckSeen(revision int) error {
	if revision == 0 || revision == f.s.Revision {
		return nil
	}
	return newError(CodeVersionConflict, fmt.Sprintf("folder %q was changed meanwhile; reload it and try again", f.s.Slug))
}
