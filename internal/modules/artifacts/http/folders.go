package http

import (
	"net/http"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The folder bounds of packages/contracts/src/artifacts.ts (code points).
const (
	maxFolderName        = 100
	maxFolderDescription = 1000
)

// accessBody is an AccessInput as a request carries it: the catalog's shape.
type accessBody struct {
	Kind   *string   `json:"kind"`
	Groups *[]string `json:"groups"`
	Users  *[]string `json:"users"`
}

// readAccess checks an AccessInput member at path: the shape here, the limits through
// kernel.AccessRequestIssues (the rule and the messages the catalog uses). Whether a named person
// exists is the use case's question (invalid_access).
func readAccess(f *httpx.Fields, path string, b *accessBody) kernel.Access {
	if b == nil {
		f.Check(false, path, "is required")
		return kernel.Access{}
	}
	if b.Kind == nil {
		f.Check(false, path+".kind", "is required")
		return kernel.Access{}
	}
	switch kernel.AccessKind(*b.Kind) {
	case kernel.AccessAll:
		return kernel.Access{Kind: kernel.AccessAll}
	case kernel.AccessGroups:
		if b.Groups == nil {
			f.Check(false, path+".groups", "is required")
			return kernel.Access{}
		}
		a := kernel.Access{Kind: kernel.AccessGroups, Groups: slices.Clone(*b.Groups)}
		if b.Users != nil {
			a.Users = slices.Clone(*b.Users)
		}
		for _, issue := range kernel.AccessRequestIssues(path, a) {
			f.Check(false, issue.Path, issue.Message)
		}
		return a
	default:
		f.Check(false, path+".kind", "must be one of all, groups")
		return kernel.Access{}
	}
}

// accessDTO is an access as a response shows it: `groups` (even empty) on a groups access only,
// `users` only when somebody is named.
type accessDTO struct {
	Kind   string    `json:"kind"`
	Groups *[]string `json:"groups,omitempty"`
	Users  []string  `json:"users,omitempty"`
}

func toAccessDTO(a kernel.Access) accessDTO {
	if a.Kind != kernel.AccessGroups {
		return accessDTO{Kind: string(a.Kind)}
	}
	groups := slices.Clone(a.Groups)
	if groups == nil {
		groups = []string{}
	}
	return accessDTO{Kind: string(a.Kind), Groups: &groups, Users: a.Users}
}

type policyDTO struct {
	Visibility accessDTO  `json:"visibility"`
	Publishers accessDTO  `json:"publishers"`
	Review     string     `json:"review"`
	Reviewers  *accessDTO `json:"reviewers,omitempty"`
}

func toPolicyDTO(p artifacts.Policy) policyDTO {
	out := policyDTO{Visibility: toAccessDTO(p.Visibility), Publishers: toAccessDTO(p.Publishers), Review: string(p.Review)}
	if p.Reviewers.Kind != "" {
		reviewers := toAccessDTO(p.Reviewers)
		out.Reviewers = &reviewers
	}
	return out
}

type kindCountsDTO struct {
	Active   int `json:"active"`
	Archived int `json:"archived"`
}

// folderDTO is FolderView. Policy and OwnPolicy are set for an admin only: the policy names
// groups and people, which is admin information.
type folderDTO struct {
	Slug        string                   `json:"slug"`
	Name        string                   `json:"name"`
	Description string                   `json:"description"`
	Status      string                   `json:"status"`
	Review      string                   `json:"review"`
	CanPublish  bool                     `json:"canPublish"`
	CanReview   bool                     `json:"canReview"`
	Counts      map[string]kindCountsDTO `json:"counts"`
	Policy      *policyDTO               `json:"policy,omitempty"`
	OwnPolicy   *bool                    `json:"ownPolicy,omitempty"`
	// Audience is set for those who may publish into the folder, who could otherwise move a skill
	// from a restricted folder to an open one without knowing it. Revision, which a move or a change of
	// the policy may name as what was seen, goes to the same people: it tells that something changed.
	Audience string `json:"audience,omitempty"`
	Revision int    `json:"revision,omitempty"`
}

// audienceOf says whether everyone sees the folder, without telling who does when not everyone.
func audienceOf(p artifacts.Policy) string {
	if p.Visibility.Kind == kernel.AccessAll {
		return "everyone"
	}
	return "restricted"
}

func toFolderDTO(l artifacts.FolderListing, p identity.Principal) folderDTO {
	counts := make(map[string]kindCountsDTO, len(domain.Kinds()))
	for _, k := range domain.Kinds() {
		c := l.Counts[k]
		counts[string(k)] = kindCountsDTO{Active: c.Active, Archived: c.Archived}
	}
	out := folderDTO{
		Slug: l.Slug, Name: l.Name, Description: l.Description, Status: string(l.Status), Review: string(l.Policy.Review),
		CanPublish: l.CanPublish, CanReview: l.CanReview, Counts: counts,
	}
	if l.CanPublish {
		out.Audience, out.Revision = audienceOf(l.Policy), l.Revision
	}
	if p.Role == identity.RoleAdmin {
		policy, own := toPolicyDTO(l.Policy), l.OwnPolicy
		out.Policy, out.OwnPolicy = &policy, &own
	}
	return out
}

func (h *handlers) listFolders(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var f httpx.Fields
	status, present := f.QueryEnum("status", httpx.QueryValues(r.URL.RawQuery), "status", []string{"active", "archived", "all"})
	if !present {
		status = "active"
	}
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	listings, err := h.art.ListFolders(r.Context(), p, status)
	if err != nil {
		fail(w, r, err)
		return
	}
	out := make([]folderDTO, 0, len(listings))
	for _, l := range listings {
		out = append(out, toFolderDTO(l, p))
	}
	writeJSON(w, http.StatusOK, out)
}

// folderBody is CreateFolderRequest (slug, name, description) and UpdateFolderRequest (name,
// description).
type folderBody struct {
	Slug        *string `json:"slug"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func readFolderBody(r *http.Request, withSlug bool) (slug, name, description string, err error) {
	var body folderBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return "", "", "", err
	}
	var f httpx.Fields
	if withSlug {
		if body.Slug == nil {
			f.Check(false, "slug", "is required")
		} else {
			slug = slugField(&f, "slug", *body.Slug)
		}
	}
	name = f.RequiredString("name", body.Name, 1, maxFolderName)
	description = f.RequiredString("description", body.Description, 1, maxFolderDescription)
	return slug, name, description, f.Err()
}

// writeFolder answers a folder change with the folder as the caller (an admin) sees it.
func writeFolder(w http.ResponseWriter, r *http.Request, p identity.Principal, status int, l artifacts.FolderListing, err error) {
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, status, toFolderDTO(l, p))
}

func (h *handlers) createFolder(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	slug, name, description, err := readFolderBody(r, true)
	if err != nil {
		fail(w, r, err)
		return
	}
	l, err := h.art.CreateFolder(detached(r), artifacts.CreateFolderCommand{Principal: p, Slug: slug, Name: name, Description: description})
	writeFolder(w, r, p, http.StatusCreated, l, err)
}

func (h *handlers) editFolder(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "folder")
	if !ok {
		return
	}
	_, name, description, err := readFolderBody(r, false)
	if err != nil {
		fail(w, r, err)
		return
	}
	l, err := h.art.EditFolder(detached(r), artifacts.EditFolderCommand{Principal: p, Slug: slug, Name: name, Description: description})
	writeFolder(w, r, p, http.StatusOK, l, err)
}

// policyBody is FolderPolicy.
type policyBody struct {
	Visibility *accessBody `json:"visibility"`
	Publishers *accessBody `json:"publishers"`
	Review     *string     `json:"review"`
	Reviewers  *accessBody `json:"reviewers"`
}

// seenRevision is the optional ?revision=: the one of the folder the change was decided on; 0 when
// absent.
func seenRevision(f *httpx.Fields, r *http.Request) int {
	return f.QueryInt("revision", httpx.QueryValues(r.URL.RawQuery), "revision", 1, maxRevision, 0)
}

func (h *handlers) setFolderPolicy(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "folder")
	if !ok {
		return
	}
	var body policyBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		fail(w, r, err)
		return
	}
	var f httpx.Fields
	seen := seenRevision(&f, r)
	policy := artifacts.Policy{Visibility: readAccess(&f, "visibility", body.Visibility), Publishers: readAccess(&f, "publishers", body.Publishers)}
	if body.Review == nil {
		f.Check(false, "review", "is required")
	} else {
		policy.Review = artifacts.ReviewMode(*body.Review)
		f.Check(policy.Review == artifacts.ReviewNone || policy.Review == artifacts.ReviewRequired, "review", "must be one of none, required")
	}
	if body.Reviewers != nil {
		policy.Reviewers = readAccess(&f, "reviewers", body.Reviewers)
	}
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	l, err := h.art.SetFolderPolicy(detached(r), artifacts.SetFolderPolicyCommand{Principal: p, Slug: slug, Policy: &policy, SeenRevision: seen})
	writeFolder(w, r, p, http.StatusOK, l, err)
}

func (h *handlers) clearFolderPolicy(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "folder")
	if !ok {
		return
	}
	var f httpx.Fields
	seen := seenRevision(&f, r)
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	l, err := h.art.SetFolderPolicy(detached(r), artifacts.SetFolderPolicyCommand{Principal: p, Slug: slug, SeenRevision: seen})
	writeFolder(w, r, p, http.StatusOK, l, err)
}

func (h *handlers) archiveFolder(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "folder")
	if !ok {
		return
	}
	l, err := h.art.ArchiveFolder(detached(r), artifacts.FolderCommand{Principal: p, Slug: slug})
	writeFolder(w, r, p, http.StatusOK, l, err)
}

func (h *handlers) unarchiveFolder(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "folder")
	if !ok {
		return
	}
	l, err := h.art.UnarchiveFolder(detached(r), artifacts.FolderCommand{Principal: p, Slug: slug})
	writeFolder(w, r, p, http.StatusOK, l, err)
}
