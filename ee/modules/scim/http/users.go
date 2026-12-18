// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The schema URNs of the User resource and of the messages this file answers with.
const (
	userSchema         = "urn:ietf:params:scim:schemas:core:2.0:User"
	listResponseSchema = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
)

// UsersPath is the collection of the User resource.
const UsersPath = "/scim/v2/Users"

// users serves the User resource.
type users struct {
	d       app.Deps
	baseURL string
	logger  *slog.Logger
}

// UserRoutes are the routes of the User resource (RFC 7644): POST and GET of /scim/v2/Users, GET,
// PUT, PATCH and DELETE of /scim/v2/Users/{id}. They expect RequireSCIMToken on the prefix.
// publicURL is PUBLIC_URL (meta.location is <PUBLIC_URL>/scim/v2/Users/<id>); unexpected failures
// are logged on logger without their text.
func UserRoutes(d app.Deps, publicURL string, logger *slog.Logger) []httpx.Route {
	h := &users{d: d, baseURL: strings.TrimRight(publicURL, "/"), logger: logger}
	one := UsersPath + "/{id}"
	return []httpx.Route{
		{Method: http.MethodPost, Path: UsersPath, Handler: http.HandlerFunc(h.create)},
		{Method: http.MethodGet, Path: UsersPath, Handler: http.HandlerFunc(h.list)},
		{Method: http.MethodGet, Path: one, Handler: http.HandlerFunc(h.get)},
		{Method: http.MethodPut, Path: one, Handler: http.HandlerFunc(h.replace)},
		{Method: http.MethodPatch, Path: one, Handler: http.HandlerFunc(h.patch)},
		{Method: http.MethodDelete, Path: one, Handler: http.HandlerFunc(h.delete)},
	}
}

type userName struct {
	Formatted string `json:"formatted"`
}

type userEmail struct {
	Value   string `json:"value"`
	Type    string `json:"type"`
	Primary bool   `json:"primary"`
}

type userMeta struct {
	ResourceType string `json:"resourceType"`
	Created      string `json:"created"`
	LastModified string `json:"lastModified"`
	Location     string `json:"location"`
}

// userBody is a User as the module writes it.
type userBody struct {
	Schemas     []string    `json:"schemas"`
	ID          string      `json:"id"`
	ExternalID  string      `json:"externalId,omitempty"`
	UserName    string      `json:"userName"`
	DisplayName string      `json:"displayName"`
	Name        userName    `json:"name"`
	Emails      []userEmail `json:"emails,omitempty"`
	Active      bool        `json:"active"`
	Meta        userMeta    `json:"meta"`
}

type listBody struct {
	Schemas      []string   `json:"schemas"`
	TotalResults int        `json:"totalResults"`
	StartIndex   int        `json:"startIndex"`
	ItemsPerPage int        `json:"itemsPerPage"`
	Resources    []userBody `json:"Resources"`
}

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func (h *users) location(id string) string { return h.baseURL + UsersPath + "/" + id }

func (h *users) bodyOf(v app.UserView) userBody {
	b := userBody{
		Schemas: []string{userSchema}, ID: v.ID, ExternalID: v.ExternalID, UserName: v.UserName,
		DisplayName: v.DisplayName, Name: userName{Formatted: v.DisplayName}, Active: v.Active,
		Meta: userMeta{ResourceType: "User", Created: iso(v.Created), LastModified: iso(v.LastModified), Location: h.location(v.ID)},
	}
	if v.Email != "" {
		b.Emails = []userEmail{{Value: v.Email, Type: "work", Primary: true}}
	}
	return b
}

// writeJSON answers v with status as application/scim+json.
func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	w.Header().Set("Content-Type", ContentType)
	w.WriteHeader(status)
	_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}

// fail answers err (answerError).
func (h *users) fail(w http.ResponseWriter, r *http.Request, err error) {
	answerError(w, r, h.logger, err)
}

// answerError answers err: a SCIM error as itself, text the database cannot hold (a NUL) as a 400
// invalidValue, anything else a 500 logged without its text.
func answerError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	var e domain.Error
	if errors.As(err, &e) {
		writeError(w, e)
		return
	}
	if httpx.UnstorableTextError(err) {
		writeError(w, domain.BadRequest(domain.ScimTypeInvalidValue, httpx.UnstorableText))
		return
	}
	writeInternal(w, r, logger, err)
}

// readObject reads a JSON object body sent as application/scim+json or application/json (or
// without a Content-Type); another media type is a 415, a body cut by the size limit a 413, a body
// that is not one JSON object a 400 invalidSyntax.
func readObject(r *http.Request) (map[string]any, error) {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || (mt != ContentType && mt != "application/json") {
			return nil, domain.Error{Status: http.StatusUnsupportedMediaType, Detail: "the body must be application/scim+json or application/json"}
		}
	}
	dec := json.NewDecoder(r.Body)
	var obj map[string]any
	err := dec.Decode(&obj)
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		return nil, domain.BodyTooLarge()
	}
	if err != nil || obj == nil || dec.More() {
		return nil, domain.BadRequest(domain.ScimTypeInvalidSyntax, "the body must be one JSON object")
	}
	return obj, nil
}

// readUser reads a POST or PUT body as a User resource.
func readUser(r *http.Request) (domain.UserResource, error) {
	obj, err := readObject(r)
	if err != nil {
		return domain.UserResource{}, err
	}
	return domain.NewUser(obj)
}

// readPatch reads a PATCH body's Operations (any case of the key and of each operation's op, path
// and value).
func readPatch(r *http.Request) ([]domain.PatchOp, error) {
	obj, err := readObject(r)
	if err != nil {
		return nil, err
	}
	list, ok := keyOf(obj, "Operations").([]any)
	if !ok || len(list) == 0 {
		return nil, domain.BadRequest(domain.ScimTypeInvalidSyntax, "Operations must be a non-empty list")
	}
	ops := make([]domain.PatchOp, 0, len(list))
	for _, item := range list {
		o, ok := item.(map[string]any)
		if !ok {
			return nil, domain.BadRequest(domain.ScimTypeInvalidSyntax, "each operation must be an object")
		}
		op, _ := keyOf(o, "op").(string)
		path, okPath := keyOf(o, "path").(string)
		if keyOf(o, "path") != nil && !okPath {
			return nil, domain.BadRequest(domain.ScimTypeInvalidPath, "path must be a string")
		}
		ops = append(ops, domain.PatchOp{Op: op, Path: path, Value: keyOf(o, "value")})
	}
	return ops, nil
}

// keyOf is the value of a key in any case (SCIM attribute names are case insensitive).
func keyOf(obj map[string]any, name string) any {
	if v, ok := obj[name]; ok {
		return v
	}
	for k, v := range obj {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return nil
}

// queryInt reads an integer query parameter; nil when absent, a 400 invalidValue when not one.
func queryInt(q url.Values, name string) (*int, error) {
	raw := q.Get(name)
	if raw == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return nil, domain.BadRequest(domain.ScimTypeInvalidValue, name+" must be an integer")
	}
	return &n, nil
}

func (h *users) create(w http.ResponseWriter, r *http.Request) {
	u, err := readUser(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v, err := app.CreateUser(r.Context(), h.d, u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Location", h.location(v.ID))
	writeJSON(w, http.StatusCreated, h.bodyOf(v))
}

func (h *users) list(w http.ResponseWriter, r *http.Request) {
	// Form decoding ("+" is a space): the identity providers send filter=userName+eq+"..." too.
	q := r.URL.Query()
	start, err := queryInt(q, "startIndex")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	count, err := queryInt(q, "count")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	res, err := app.ListUsers(r.Context(), h.d, q.Get("filter"), domain.PageOf(start, count))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := listBody{Schemas: []string{listResponseSchema}, TotalResults: res.Total, StartIndex: res.StartIndex, Resources: []userBody{}}
	for _, v := range res.Users {
		out.Resources = append(out.Resources, h.bodyOf(v))
	}
	out.ItemsPerPage = len(out.Resources)
	writeJSON(w, http.StatusOK, out)
}

func (h *users) get(w http.ResponseWriter, r *http.Request) {
	v, err := app.GetUser(r.Context(), h.d, httpx.PathParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.bodyOf(v))
}

func (h *users) replace(w http.ResponseWriter, r *http.Request) {
	u, err := readUser(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v, err := app.ReplaceUser(r.Context(), h.d, httpx.PathParam(r, "id"), u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.bodyOf(v))
}

func (h *users) patch(w http.ResponseWriter, r *http.Request) {
	ops, err := readPatch(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v, err := app.PatchUser(r.Context(), h.d, httpx.PathParam(r, "id"), ops)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.bodyOf(v))
}

func (h *users) delete(w http.ResponseWriter, r *http.Request) {
	if err := app.DeleteUser(r.Context(), h.d, httpx.PathParam(r, "id")); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
