package http

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The shapes of ArtifactAccess and BaselineCheck. They name groups and people, so their routes are
// an administrator's, in a signed-in session.

type personRefDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type accessReasonDTO struct {
	Kind  string  `json:"kind"`
	Group *string `json:"group,omitempty"`
}

type unreachedDTO struct {
	Everyone bool           `json:"everyone"`
	Groups   []string       `json:"groups"`
	People   []personRefDTO `json:"people"`
}

type accessFolderDTO struct {
	folderRefDTO
	Status    string    `json:"status"`
	Policy    policyDTO `json:"policy"`
	OwnPolicy bool      `json:"ownPolicy"`
}

type baselineAccessDTO struct {
	Mode      string       `json:"mode"`
	Access    accessDTO    `json:"access"`
	Unreached unreachedDTO `json:"unreached"`
}

type personBaselineDTO struct {
	Mode    string            `json:"mode"`
	Reasons []accessReasonDTO `json:"reasons"`
	Gets    bool              `json:"gets"`
}

type personAccessDTO struct {
	personRefDTO
	Kind        string             `json:"kind"`
	Managed     bool               `json:"managed"`
	LastLoginAt *string            `json:"lastLoginAt"`
	Sees        bool               `json:"sees"`
	Denied      *string            `json:"denied"`
	Reasons     []accessReasonDTO  `json:"reasons"`
	Baseline    *personBaselineDTO `json:"baseline"`
}

type artifactAccessDTO struct {
	Status    string             `json:"status"`
	Published bool               `json:"published"`
	Folder    accessFolderDTO    `json:"folder"`
	Baseline  *baselineAccessDTO `json:"baseline"`
	People    []personRefDTO     `json:"people"`
	Person    *personAccessDTO   `json:"person,omitempty"`
}

type baselineCheckDTO struct {
	Folder    folderRefDTO `json:"folder"`
	Unreached unreachedDTO `json:"unreached"`
}

func toReasonDTOs(in []kernel.AccessReason) []accessReasonDTO {
	out := make([]accessReasonDTO, 0, len(in))
	for _, r := range in {
		d := accessReasonDTO{Kind: string(r.Kind)}
		if r.Kind == kernel.ReasonGroup {
			d.Group = &r.Group
		}
		out = append(out, d)
	}
	return out
}

func toUnreachedDTO(u artifacts.Unreached, names map[string]string) unreachedDTO {
	out := unreachedDTO{Everyone: u.Everyone, Groups: nonNil(u.Groups), People: make([]personRefDTO, 0, len(u.Users))}
	for _, id := range u.Users {
		out.People = append(out.People, personRefDTO{ID: id, Name: names[id]})
	}
	return out
}

func toPersonAccessDTO(p artifacts.PersonAccess) *personAccessDTO {
	out := &personAccessDTO{
		personRefDTO: personRefDTO{ID: p.ID, Name: p.Name}, Kind: "person", Managed: p.ProviderOwned,
		LastLoginAt: isoPtr(p.LastLoginAt), Sees: p.Denied == "", Reasons: toReasonDTOs(p.Folder),
	}
	if p.Service {
		out.Kind = "service"
	}
	if p.Denied != "" {
		denied := string(p.Denied)
		out.Denied = &denied
	}
	if p.Baseline != nil {
		out.Baseline = &personBaselineDTO{Mode: string(p.Baseline.Mode), Reasons: toReasonDTOs(p.Baseline.Reasons), Gets: p.Baseline.Gets}
	}
	return out
}

func toArtifactAccessDTO(a artifacts.ArtifactAccess) artifactAccessDTO {
	out := artifactAccessDTO{
		Status: string(a.Status), Published: a.Published,
		Folder: accessFolderDTO{
			folderRefDTO: folderRefDTO{Slug: a.Folder.Slug, Name: a.Folder.Name},
			Status:       string(a.Folder.Status), Policy: toPolicyDTO(a.Folder.Policy), OwnPolicy: a.Folder.OwnPolicy,
		},
		People: make([]personRefDTO, 0, len(a.Names)),
	}
	for id, name := range a.Names {
		out.People = append(out.People, personRefDTO{ID: id, Name: name})
	}
	slices.SortFunc(out.People, func(x, y personRefDTO) int {
		if x.ID < y.ID {
			return -1
		}
		return 1
	})
	if a.Baseline != nil {
		out.Baseline = &baselineAccessDTO{
			Mode: string(a.Baseline.Mode), Access: toAccessDTO(a.Baseline.Access), Unreached: toUnreachedDTO(a.Baseline.Unreached, a.Names),
		}
	}
	if a.Person != nil {
		out.Person = toPersonAccessDTO(*a.Person)
	}
	return out
}

// access is who may see the artifact and why; `folder` asks as if it were moved there, `user` also
// about one person.
func (h *handlers) access(w http.ResponseWriter, r *http.Request) {
	p, kind, slug, ok := h.target(w, r)
	if !ok {
		return
	}
	query := httpx.QueryValues(r.URL.RawQuery)
	q := artifacts.AccessQuery{Principal: p, Kind: kind, Slug: slug, FolderSlug: query.Get("folder"), UserID: query.Get("user")}
	if q.FolderSlug != "" {
		if _, err := domain.ParseSlug(q.FolderSlug); err != nil {
			notFound(w, fmt.Sprintf("folder %q not found", q.FolderSlug))
			return
		}
	}
	out, err := h.art.ExplainAccess(r.Context(), q)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toArtifactAccessDTO(out))
}

// checkBaseline is whom a baseline with the access of the body would not reach; nothing is saved.
func (h *handlers) checkBaseline(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "skill")
	if !ok {
		return
	}
	var body struct {
		Access *accessBody `json:"access"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil {
		fail(w, r, err)
		return
	}
	var f httpx.Fields
	access := readAccess(&f, "access", body.Access)
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	out, err := h.art.CheckBaseline(r.Context(), artifacts.BaselineCheckQuery{Principal: p, Slug: slug, Access: access})
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, baselineCheckDTO{
		Folder: folderRefDTO{Slug: out.FolderSlug, Name: out.FolderName}, Unreached: toUnreachedDTO(out.Unreached, out.Names),
	})
}
