package http

import (
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The admin routes of local groups (/api/groups, behind the session and admin guards on the prefix).

// localGroupMember is LocalGroupMember of the contracts.
type localGroupMember struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// localGroup is LocalGroup of the contracts.
type localGroup struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Members   []localGroupMember `json:"members"`
	CreatedAt string             `json:"createdAt"`
}

func localGroupOf(g app.LocalGroup) localGroup {
	members := make([]localGroupMember, 0, len(g.Members))
	for _, m := range g.Members {
		kind := m.Kind
		if kind == "" {
			kind = domain.KindPerson
		}
		members = append(members, localGroupMember{ID: m.ID, Name: m.Name, Kind: string(kind)})
	}
	return localGroup{ID: g.ID, Name: g.Name, Members: members, CreatedAt: iso(g.CreatedAt)}
}

// createGroupRequest is CreateGroupRequest of the contracts.
type createGroupRequest struct {
	Name *string `json:"name"`
}

// setMembersRequest is SetMembersRequest of the contracts.
type setMembersRequest struct {
	UserIDs *[]string `json:"userIds"`
}

// listGroups is GET /api/groups.
func (h *handlers) listGroups(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	groups, err := app.ListGroups(r.Context(), h.d, p)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := make([]localGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, localGroupOf(g))
	}
	writeJSON(w, http.StatusOK, out)
}

// knownGroups is GET /api/groups/known.
func (h *handlers) knownGroups(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	names, err := app.KnownGroups(r.Context(), h.d, p)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	if names == nil {
		names = []string{}
	}
	writeJSON(w, http.StatusOK, names)
}

// createGroup is POST /api/groups: the body (422), then the use case (the name's shape is the
// domain's, invalid_input). 201 with the group.
func (h *handlers) createGroup(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var body createGroupRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	name := ""
	if body.Name == nil {
		f.RequiredString("name", nil, 1, domain.LocalGroupNameMax)
	} else {
		name = f.TrimmedString("name", *body.Name, 1, domain.LocalGroupNameMax)
	}
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	g, err := app.CreateGroup(r.Context(), h.d, p, name)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, localGroupOf(g))
}

// deleteGroup is DELETE /api/groups/{id}: the id (404), the use case. 204.
func (h *handlers) deleteGroup(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "group")
	if !ok {
		return
	}
	if err := app.DeleteGroup(r.Context(), h.d, p, id); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	noContent(w)
}

// setGroupMembers is PUT /api/groups/{id}/members: the id (404), the body (422), the use case. 204.
func (h *handlers) setGroupMembers(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "group")
	if !ok {
		return
	}
	var body setMembersRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	var ids []string
	if body.UserIDs == nil {
		f.Check(false, "userIds", "is required")
	} else {
		f.Check(len(*body.UserIDs) <= domain.LocalGroupMembersMax, "userIds", "must have at most "+itoa(domain.LocalGroupMembersMax)+" items")
		ids = *body.UserIDs
	}
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	if err := app.SetGroupMembers(r.Context(), h.d, p, id, ids); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	noContent(w)
}
