package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// AccessQuery asks an artifact's folder and baseline who gets it (admin only). FolderSlug, when
// set, judges the artifact as if it were in that folder: what a move would lead to. UserID, when
// set, also judges one person or service account.
type AccessQuery struct {
	Principal
	Kind       domain.Kind
	Slug       string
	FolderSlug string
	UserID     string
}

// ArtifactAccess is who may see an artifact and why. Names has the names of the people the policy
// and the baseline list (an unknown id is absent).
type ArtifactAccess struct {
	Folder FolderView
	Status domain.Status
	// Published is whether it has a current version; before that only its authors, the folder's
	// reviewers and administrators know of it.
	Published bool
	// Baseline is nil when there is none (always for a subagent).
	Baseline *BaselineAccess
	Names    map[string]string
	// Person is the answer about AccessQuery.UserID; nil when nobody was asked about.
	Person *PersonAccess
}

// BaselineAccess is a skill's baseline and whom of it the folder's visibility leaves out.
type BaselineAccess struct {
	Access    kernel.Access
	Mode      domain.BaselineMode
	Unreached domain.Unreached
}

// Denial is what keeps a person from an artifact.
type Denial string

// The denials, in the order they are looked for.
const (
	DeniedDisabled    Denial = "disabled"    // the account is disabled
	DeniedSuspended   Denial = "suspended"   // the identity provider refused their last sign-in
	DeniedFolder      Denial = "folder"      // the folder is not visible to them
	DeniedUnpublished Denial = "unpublished" // nothing is published and they may not know of it
)

// PersonAccess is whether one person or service account sees the artifact now. It carries nothing
// about their own choices (subscriptions, hidden skills).
type PersonAccess struct {
	ID, Name string
	Service  bool
	// ProviderOwned: only the identity provider's groups count for them.
	ProviderOwned bool
	LastLoginAt   *time.Time
	// Denied is empty when they see it.
	Denied Denial
	// Folder is why the folder is visible to them, empty when it is not; a disabled person may have
	// reasons and still see nothing.
	Folder []kernel.AccessReason
	// Baseline is nil when the baseline does not name them (or there is none).
	Baseline *PersonBaseline
}

// PersonBaseline is a baseline that names the person: why, and whether it gives them the skill.
type PersonBaseline struct {
	Mode    domain.BaselineMode
	Reasons []kernel.AccessReason
	// Gets: they see the skill and it is offered to agents. In BaselineDefault they may hide it.
	Gets bool
}

// ExplainAccess tells an administrator who may see an artifact and why. The answers come from the
// rules that decide access (Policy.CanSee, knowsArtifact, Access.Reasons), asked for the person as
// for a request of theirs.
func ExplainAccess(ctx context.Context, deps Deps, q AccessQuery) (ArtifactAccess, error) {
	if err := requireAdmin(q.Principal); err != nil {
		return ArtifactAccess{}, err
	}
	a, f, err := visibleArtifact(ctx, deps, q.Principal, q.Kind, q.Slug, false)
	if err != nil {
		return ArtifactAccess{}, err
	}
	if q.FolderSlug != "" {
		if f, err = loadFolder(ctx, deps, q.FolderSlug); err != nil {
			return ArtifactAccess{}, err
		}
	}
	out := ArtifactAccess{Folder: toFolderView(f), Status: a.Status(), Published: a.Current() != nil}
	named := policyAccesses(f.Policy())
	baseline, err := baselineOf(ctx, deps, a)
	if err != nil {
		return ArtifactAccess{}, err
	}
	if baseline != nil {
		named = append(named, baseline.Access)
		gap, err := unreached(ctx, deps, q.Principal, f, baseline.Access)
		if err != nil {
			return ArtifactAccess{}, err
		}
		out.Baseline = &BaselineAccess{Access: baseline.Access, Mode: baseline.Mode, Unreached: gap}
	}
	if out.Names, err = namesIn(ctx, deps, named...); err != nil {
		return ArtifactAccess{}, err
	}
	if q.UserID != "" {
		if out.Person, err = explainPerson(ctx, deps, q, a, f, baseline); err != nil {
			return ArtifactAccess{}, err
		}
	}
	return out, nil
}

func explainPerson(ctx context.Context, deps Deps, q AccessQuery, a *domain.Artifact, f *domain.Folder, baseline *domain.Baseline) (*PersonAccess, error) {
	id := strings.ToLower(q.UserID)
	subjects, err := deps.People.Subjects(ctx, q.Principal, []string{id})
	if err != nil {
		return nil, err
	}
	s, known := subjects[id]
	if !known {
		return nil, kernel.NewDomainError(domain.CodeNotFound, "user not found")
	}
	actor := actorOf(s.Principal)
	out := &PersonAccess{
		ID: id, Name: s.Principal.Name, Service: s.Kind == identity.KindService,
		ProviderOwned: s.Principal.ProviderOwned, LastLoginAt: s.LastLoginAt,
		Folder: f.Policy().Visibility.Reasons(actor),
	}
	switch {
	case s.Disabled:
		out.Denied = DeniedDisabled
	case s.Suspended:
		out.Denied = DeniedSuspended
	case !f.Policy().CanSee(actor):
		out.Denied = DeniedFolder
	default:
		knows, err := knowsArtifact(ctx, deps, a, f, s.Principal)
		if err != nil {
			return nil, err
		}
		if !knows {
			out.Denied = DeniedUnpublished
		}
	}
	if baseline != nil {
		if reasons := baseline.Access.Reasons(actor); len(reasons) > 0 {
			out.Baseline = &PersonBaseline{Mode: baseline.Mode, Reasons: reasons, Gets: out.Denied == "" && offered(a, f)}
		}
	}
	return out, nil
}

// BaselineCheckQuery asks whom a baseline with this access would not reach (admin only).
type BaselineCheckQuery struct {
	Principal
	Slug   string
	Access kernel.Access
}

// BaselineCheck is the skill's folder and whom of the access its visibility leaves out.
type BaselineCheck struct {
	FolderSlug, FolderName string
	Unreached              domain.Unreached
	Names                  map[string]string
}

// CheckBaseline judges a baseline before it is saved; it writes nothing.
func CheckBaseline(ctx context.Context, deps Deps, q BaselineCheckQuery) (BaselineCheck, error) {
	if err := requireAdmin(q.Principal); err != nil {
		return BaselineCheck{}, err
	}
	a, err := findSkill(ctx, deps, q.Slug)
	if err != nil {
		return BaselineCheck{}, err
	}
	access, err := kernel.ParseAccess(q.Access)
	if err != nil {
		return BaselineCheck{}, err
	}
	f, err := deps.Folders.FindByID(ctx, a.FolderID())
	if err != nil {
		return BaselineCheck{}, err
	}
	if f == nil {
		return BaselineCheck{}, fmt.Errorf("the folder of skill %q is missing", a.Slug())
	}
	gap, err := unreached(ctx, deps, q.Principal, f, access)
	if err != nil {
		return BaselineCheck{}, err
	}
	names, err := namesIn(ctx, deps, kernel.Access{Users: gap.Users})
	if err != nil {
		return BaselineCheck{}, err
	}
	return BaselineCheck{FolderSlug: f.Slug(), FolderName: f.Name(), Unreached: gap, Names: names}, nil
}

// baselineOf is the artifact's baseline, nil without one.
func baselineOf(ctx context.Context, deps Deps, a *domain.Artifact) (*domain.Baseline, error) {
	all, err := deps.SkillSets.Baselines(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(b domain.Baseline) bool { return b.ArtifactID == a.ID() })
	if i < 0 {
		return nil, nil
	}
	return &all[i], nil
}

// unreached is Policy.Unreached with the people the access names read from identity.
func unreached(ctx context.Context, deps Deps, by Principal, f *domain.Folder, access kernel.Access) (domain.Unreached, error) {
	actors := map[string]kernel.Actor{}
	if len(access.Users) > 0 {
		subjects, err := deps.People.Subjects(ctx, by, access.Users)
		if err != nil {
			return domain.Unreached{}, err
		}
		for id, s := range subjects {
			actors[id] = actorOf(s.Principal)
		}
	}
	return f.Policy().Unreached(access, actors), nil
}

// namesIn is the names of the people the accesses list.
func namesIn(ctx context.Context, deps Deps, accesses ...kernel.Access) (map[string]string, error) {
	var ids []string
	for _, access := range accesses {
		for _, id := range access.Users {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return map[string]string{}, nil
	}
	return deps.People.Names(ctx, ids)
}
