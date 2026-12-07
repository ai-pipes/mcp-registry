// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// groupSchema is the schema URN of the Group resource.
const groupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"

// GroupsPath is the collection of the Group resource.
const GroupsPath = "/scim/v2/Groups"

// groups serves the Group resource.
type groups struct {
	d       app.Deps
	baseURL string
	logger  *slog.Logger
}

// GroupRoutes are the routes of the Group resource (RFC 7644): POST and GET of /scim/v2/Groups,
// GET, PUT, PATCH and DELETE of /scim/v2/Groups/{id}. They expect RequireSCIMToken on the prefix.
// publicURL is PUBLIC_URL (meta.location is <PUBLIC_URL>/scim/v2/Groups/<id>, a member's $ref
// <PUBLIC_URL>/scim/v2/Users/<id>); unexpected failures are logged on logger without their text.
func GroupRoutes(d app.Deps, publicURL string, logger *slog.Logger) []httpx.Route {
	h := &groups{d: d, baseURL: strings.TrimRight(publicURL, "/"), logger: logger}
	one := GroupsPath + "/{id}"
	return []httpx.Route{
		{Method: http.MethodPost, Path: GroupsPath, Handler: http.HandlerFunc(h.create)},
		{Method: http.MethodGet, Path: GroupsPath, Handler: http.HandlerFunc(h.list)},
		{Method: http.MethodGet, Path: one, Handler: http.HandlerFunc(h.get)},
		{Method: http.MethodPut, Path: one, Handler: http.HandlerFunc(h.replace)},
		{Method: http.MethodPatch, Path: one, Handler: http.HandlerFunc(h.patch)},
		{Method: http.MethodDelete, Path: one, Handler: http.HandlerFunc(h.delete)},
	}
}

type groupMember struct {
	Value string `json:"value"`
	Ref   string `json:"$ref"`
	Type  string `json:"type"`
}

type groupMeta struct {
	ResourceType string `json:"resourceType"`
	Created      string `json:"created"`
	LastModified string `json:"lastModified"`
	Location     string `json:"location"`
}

// groupBody is a Group as the module writes it; Members is left out when excluded.
type groupBody struct {
	Schemas     []string       `json:"schemas"`
	ID          string         `json:"id"`
	DisplayName string         `json:"displayName"`
	ExternalID  string         `json:"externalId,omitempty"`
	Members     *[]groupMember `json:"members,omitempty"`
	Meta        groupMeta      `json:"meta"`
}

type groupListBody struct {
	Schemas      []string    `json:"schemas"`
	TotalResults int         `json:"totalResults"`
	StartIndex   int         `json:"startIndex"`
	ItemsPerPage int         `json:"itemsPerPage"`
	Resources    []groupBody `json:"Resources"`
}

func (h *groups) location(id string) string { return h.baseURL + GroupsPath + "/" + id }

func (h *groups) bodyOf(v app.GroupView, members bool) groupBody {
	b := groupBody{
		Schemas: []string{groupSchema}, ID: v.ID, DisplayName: v.DisplayName, ExternalID: v.ExternalID,
		Meta: groupMeta{ResourceType: "Group", Created: iso(v.Created), LastModified: iso(v.LastModified), Location: h.location(v.ID)},
	}
	if members {
		list := make([]groupMember, 0, len(v.Members))
		for _, id := range v.Members {
			list = append(list, groupMember{Value: id, Ref: h.baseURL + UsersPath + "/" + id, Type: "User"})
		}
		b.Members = &list
	}
	return b
}

// withMembers reads excludedAttributes: false when it names members (any case, with or without
// the Group schema's URN), whatever else it names.
func withMembers(q url.Values) bool {
	for _, a := range strings.Split(q.Get("excludedAttributes"), ",") {
		a = strings.TrimSpace(a)
		if len(a) > len(groupSchema)+1 && strings.EqualFold(a[:len(groupSchema)+1], groupSchema+":") {
			a = a[len(groupSchema)+1:]
		}
		if strings.EqualFold(a, "members") {
			return false
		}
	}
	return true
}

func readGroup(r *http.Request) (domain.GroupResource, error) {
	obj, err := readObject(r)
	if err != nil {
		return domain.GroupResource{}, err
	}
	return domain.NewGroup(obj)
}

func (h *groups) create(w http.ResponseWriter, r *http.Request) {
	g, err := readGroup(r)
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	v, err := app.CreateGroup(r.Context(), h.d, g)
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	w.Header().Set("Location", h.location(v.ID))
	writeJSON(w, http.StatusCreated, h.bodyOf(v, true))
}

func (h *groups) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	start, err := queryInt(q, "startIndex")
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	count, err := queryInt(q, "count")
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	members := withMembers(q)
	res, err := app.ListGroups(r.Context(), h.d, q.Get("filter"), domain.PageOf(start, count), members)
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	out := groupListBody{Schemas: []string{listResponseSchema}, TotalResults: res.Total, StartIndex: res.StartIndex, Resources: []groupBody{}}
	for _, v := range res.Groups {
		out.Resources = append(out.Resources, h.bodyOf(v, members))
	}
	out.ItemsPerPage = len(out.Resources)
	writeJSON(w, http.StatusOK, out)
}

func (h *groups) get(w http.ResponseWriter, r *http.Request) {
	members := withMembers(r.URL.Query())
	v, err := app.GetGroup(r.Context(), h.d, httpx.PathParam(r, "id"), members)
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, h.bodyOf(v, members))
}

func (h *groups) replace(w http.ResponseWriter, r *http.Request) {
	g, err := readGroup(r)
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	v, err := app.ReplaceGroup(r.Context(), h.d, httpx.PathParam(r, "id"), g)
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, h.bodyOf(v, true))
}

func (h *groups) patch(w http.ResponseWriter, r *http.Request) {
	ops, err := readPatch(r)
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	v, err := app.PatchGroup(r.Context(), h.d, httpx.PathParam(r, "id"), ops)
	if err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, h.bodyOf(v, true))
}

func (h *groups) delete(w http.ResponseWriter, r *http.Request) {
	if err := app.DeleteGroup(r.Context(), h.d, httpx.PathParam(r, "id")); err != nil {
		answerError(w, r, h.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
