package http

import (
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

type userSummary struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Email       *string  `json:"email"`
	Role        string   `json:"role"`
	Groups      []string `json:"groups"`
	Disabled    bool     `json:"disabled"`
	CreatedAt   string   `json:"createdAt"`
	LastLoginAt *string  `json:"lastLoginAt"`
	// AccessSuspendedAt is when a refused sign-in suspended the person; null when it is not.
	AccessSuspendedAt *string `json:"accessSuspendedAt"`
	// Kind is "person" or "service" (a service account).
	Kind string `json:"kind"`
	// Sub is the OIDC subject of a person, the svc-... name of a service account.
	Sub string `json:"sub"`
	// DirectoryManaged is whether the identity provider owns the person now (linked through SCIM,
	// the directory mode on).
	DirectoryManaged bool `json:"directoryManaged"`
	// Linked is whether the person carries the directory's mark, whatever the mode.
	Linked bool `json:"linked"`
	// Blocked is whether an admin blocked a directory-managed person.
	Blocked bool `json:"blocked"`
	// EcosystemManaged is whether the agents registry manages the service account.
	EcosystemManaged bool `json:"ecosystemManaged"`
	// EcosystemGroups are the ar: groups of the agent's latest token.
	EcosystemGroups []string `json:"ecosystemGroups"`
	// EcosystemState is the agent's state from the registry's events feed; absent when unknown.
	EcosystemState domain.AgentState `json:"ecosystemState,omitempty"`
}

func userSummaryOf(u app.UserSummary) userSummary {
	groups := u.Groups
	if groups == nil {
		groups = []string{}
	}
	ecosystem := u.EcosystemGroups
	if ecosystem == nil {
		ecosystem = []string{}
	}
	return userSummary{
		ID: u.ID, Name: u.Name, Email: u.Email, Role: string(u.Role), Groups: groups,
		Disabled: u.Disabled, CreatedAt: iso(u.CreatedAt), LastLoginAt: isoPtr(u.LastLoginAt),
		AccessSuspendedAt: isoPtr(u.AccessSuspendedAt), Kind: string(u.Kind), Sub: u.Sub,
		DirectoryManaged: u.DirectoryManaged, Linked: u.Linked, Blocked: u.Blocked,
		EcosystemManaged: u.EcosystemManaged, EcosystemGroups: ecosystem,
		EcosystemState: u.EcosystemState,
	}
}

type setDisabledRequest struct {
	Disabled *bool `json:"disabled"`
}

func (h *handlers) listUsers(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	rows, err := app.ListUsers(r.Context(), h.d, p)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := make([]userSummary, 0, len(rows))
	for _, u := range rows {
		out = append(out, userSummaryOf(u))
	}
	writeJSON(w, http.StatusOK, out)
}

// listUserTokens lists another person's tokens for an admin: the id (404), then the use case.
func (h *handlers) listUserTokens(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "user")
	if !ok {
		return
	}
	rows, err := app.ListUserTokens(r.Context(), h.d, p, id)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, tokenSummaries(rows))
}

// setDisabled checks in this order: the id (404), the body (422), then the use case.
func (h *handlers) setDisabled(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "user")
	if !ok {
		return
	}
	var body setDisabledRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	disabled := f.Bool("disabled", body.Disabled)
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	if err := app.SetDisabled(r.Context(), h.d, app.SetDisabledInput{Principal: p, UserID: id, Disabled: disabled}); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	noContent(w)
}

// unlinkUser takes a person back from the identity provider: the id (404), then the use case
// (404 for an unknown or unlinked person).
func (h *handlers) unlinkUser(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "user")
	if !ok {
		return
	}
	if err := app.UnlinkDirectoryPerson(r.Context(), h.d, &p, id); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	noContent(w)
}
