package http

import (
	"net/http"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// createServiceAccountRequest is CreateServiceAccountRequest of the contracts.
type createServiceAccountRequest struct {
	Name   *string   `json:"name"`
	Groups *[]string `json:"groups"`
}

// setGroupsRequest is SetGroupsRequest of the contracts.
type setGroupsRequest struct {
	Groups *[]string `json:"groups"`
}

// groupsField is z.array(z.string()).max(domain.ServiceGroupsMax) for a member decoded into a
// pointer: absent (or null) is "is required". Trimming, empties and repeats are the domain's. A
// name with a reserved prefix is refused here (the domain would drop it silently): a local:
// group's members are set under /api/groups, and ar: groups come from the agents registry.
func groupsField(f *httpx.Fields, value *[]string) []string {
	if value == nil {
		f.Check(false, "groups", "is required")
		return nil
	}
	f.Check(len(*value) <= domain.ServiceGroupsMax, "groups", "must have at most "+itoa(domain.ServiceGroupsMax)+" items")
	f.Check(!slices.ContainsFunc(*value, domain.IsLocalGroup), "groups", "local groups are managed under /admin/groups")
	f.Check(!slices.ContainsFunc(*value, domain.IsEcosystemGroup), "groups", "ar: groups come from the agents registry")
	return *value
}

// createServiceAccount is POST /api/users/service-accounts: the body (422), then the use case,
// which makes the admin the owner. 201 with the account's UserSummary.
func (h *handlers) createServiceAccount(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var body createServiceAccountRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	name := ""
	if body.Name == nil {
		f.RequiredString("name", nil, 1, domain.ServiceNameMax)
	} else {
		name = f.TrimmedString("name", *body.Name, 1, domain.ServiceNameMax)
	}
	groups := groupsField(&f, body.Groups)
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	u, err := app.CreateServiceAccountAsAdmin(r.Context(), h.d, p, name, groups)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, userSummaryOf(u))
}

// setServiceAccountGroups is PUT /api/users/{id}/groups: the id (404), the body (422), the use
// case. 204.
func (h *handlers) setServiceAccountGroups(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "service account")
	if !ok {
		return
	}
	var body setGroupsRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	groups := groupsField(&f, body.Groups)
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	if err := app.SetServiceAccountGroups(r.Context(), h.d, p, id, groups); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	noContent(w)
}

// createServiceAccountToken is POST /api/users/{id}/tokens: the id (404), the body as POST
// /api/tokens takes it (422), the use case. 201 with CreateTokenResponse, the one answer that
// carries the value.
func (h *handlers) createServiceAccountToken(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "service account")
	if !ok {
		return
	}
	in, err := h.tokenInput(r)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	t, err := app.CreateServiceAccountToken(r.Context(), h.d, p, id, in)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeCreatedToken(w, t)
}
