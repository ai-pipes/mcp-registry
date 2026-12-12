// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"net/http"
	"strings"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The schema URNs of the discovery resources (RFC 7643 sections 5 to 7).
const (
	serviceProviderConfigSchema = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	resourceTypeSchema          = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	schemaSchema                = "urn:ietf:params:scim:schemas:core:2.0:Schema"
)

// The discovery endpoints (RFC 7644 section 4).
const (
	serviceProviderConfigPath = "/scim/v2/ServiceProviderConfig"
	resourceTypesPath         = "/scim/v2/ResourceTypes"
	schemasPath               = "/scim/v2/Schemas"
)

type supported struct {
	Supported bool `json:"supported"`
}

type bulkSupport struct {
	Supported      bool `json:"supported"`
	MaxOperations  int  `json:"maxOperations"`
	MaxPayloadSize int  `json:"maxPayloadSize"`
}

type filterSupport struct {
	Supported  bool `json:"supported"`
	MaxResults int  `json:"maxResults"`
}

type authScheme struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Primary     bool   `json:"primary"`
}

type discoveryMeta struct {
	ResourceType string `json:"resourceType"`
	Location     string `json:"location"`
}

type serviceProviderConfig struct {
	Schemas               []string      `json:"schemas"`
	Patch                 supported     `json:"patch"`
	Bulk                  bulkSupport   `json:"bulk"`
	Filter                filterSupport `json:"filter"`
	ChangePassword        supported     `json:"changePassword"`
	Sort                  supported     `json:"sort"`
	ETag                  supported     `json:"etag"`
	AuthenticationSchemes []authScheme  `json:"authenticationSchemes"`
	Meta                  discoveryMeta `json:"meta"`
}

type resourceType struct {
	Schemas     []string      `json:"schemas"`
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Endpoint    string        `json:"endpoint"`
	Description string        `json:"description"`
	Schema      string        `json:"schema"`
	Meta        discoveryMeta `json:"meta"`
}

// attribute is an attribute definition of a schema (RFC 7643 section 7).
type attribute struct {
	Name          string      `json:"name"`
	Type          string      `json:"type"`
	MultiValued   bool        `json:"multiValued"`
	Description   string      `json:"description"`
	Required      bool        `json:"required"`
	CaseExact     bool        `json:"caseExact"`
	Mutability    string      `json:"mutability"`
	Returned      string      `json:"returned"`
	Uniqueness    string      `json:"uniqueness"`
	SubAttributes []attribute `json:"subAttributes,omitempty"`
}

type schema struct {
	Schemas     []string      `json:"schemas"`
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Attributes  []attribute   `json:"attributes"`
	Meta        discoveryMeta `json:"meta"`
}

type discoveryList[T any] struct {
	Schemas      []string `json:"schemas"`
	TotalResults int      `json:"totalResults"`
	StartIndex   int      `json:"startIndex"`
	ItemsPerPage int      `json:"itemsPerPage"`
	Resources    []T      `json:"Resources"`
}

// str is a readWrite string attribute, returned by default, not unique.
func str(name, description string) attribute {
	return attribute{Name: name, Type: "string", Description: description, Mutability: "readWrite", Returned: "default", Uniqueness: "none"}
}

// userAttributes are the User attributes the module keeps (externalId and id are common
// attributes, RFC 7643 section 3.1, outside the schema).
func userAttributes() []attribute {
	userName := str("userName", "The person's sign-in name; their subject when no externalId is sent.")
	userName.Required, userName.Uniqueness = true, "server"
	name := attribute{
		Name: "name", Type: "complex", Description: "The person's name.", Mutability: "readWrite", Returned: "default", Uniqueness: "none",
		SubAttributes: []attribute{str("formatted", "The full name, as it is shown.")},
	}
	emails := attribute{
		Name: "emails", Type: "complex", MultiValued: true, Description: "Email addresses; the primary (else the first) is kept.",
		Mutability: "readWrite", Returned: "default", Uniqueness: "none",
		SubAttributes: []attribute{
			str("value", "The address."), str("type", "work, home or other."),
			{Name: "primary", Type: "boolean", Description: "The preferred address.", Mutability: "readWrite", Returned: "default", Uniqueness: "none"},
		},
	}
	active := attribute{Name: "active", Type: "boolean", Description: "Whether the person may use the gateway.", Mutability: "readWrite", Returned: "default", Uniqueness: "none"}
	return []attribute{userName, name, str("displayName", "The name shown for the person."), emails, active}
}

// groupAttributes are the Group attributes the module keeps.
func groupAttributes() []attribute {
	displayName := str("displayName", "The group's name (or its externalId, by SCIM_GROUP_NAME) in its members' groups.")
	displayName.Required = true
	members := attribute{
		Name: "members", Type: "complex", MultiValued: true, Description: "The group's members: Users only.",
		Mutability: "readWrite", Returned: "default", Uniqueness: "none",
		SubAttributes: []attribute{{
			Name: "value", Type: "string", Description: "The member User's id.", Mutability: "immutable", Returned: "default", Uniqueness: "none",
		}},
	}
	return []attribute{displayName, members}
}

// discovery serves the discovery resources, which do not depend on anything stored.
type discovery struct{ baseURL string }

// DiscoveryRoutes are the discovery endpoints (RFC 7644 section 4): GET of
// /scim/v2/ServiceProviderConfig, /scim/v2/ResourceTypes[/{id}] and /scim/v2/Schemas[/{id}].
// publicURL is PUBLIC_URL (each resource's meta.location is under it). They expect
// RequireSCIMToken on the prefix like every route of the module.
func DiscoveryRoutes(publicURL string) []httpx.Route {
	h := &discovery{baseURL: strings.TrimRight(publicURL, "/")}
	return []httpx.Route{
		{Method: http.MethodGet, Path: serviceProviderConfigPath, Handler: http.HandlerFunc(h.serviceProviderConfig)},
		{Method: http.MethodGet, Path: resourceTypesPath, Handler: http.HandlerFunc(h.resourceTypes)},
		{Method: http.MethodGet, Path: resourceTypesPath + "/{id}", Handler: http.HandlerFunc(h.resourceType)},
		{Method: http.MethodGet, Path: schemasPath, Handler: http.HandlerFunc(h.schemas)},
		{Method: http.MethodGet, Path: schemasPath + "/{id}", Handler: http.HandlerFunc(h.schema)},
	}
}

func (h *discovery) serviceProviderConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, serviceProviderConfig{
		Schemas: []string{serviceProviderConfigSchema},
		Patch:   supported{true},
		Filter:  filterSupport{Supported: true, MaxResults: domain.ListMax},
		AuthenticationSchemes: []authScheme{{
			Type: "oauthbearertoken", Name: "OAuth Bearer Token", Primary: true,
			Description: "A SCIM token (scim_...) created with mcp-registry create-scim-token, sent as Authorization: Bearer.",
		}},
		Meta: discoveryMeta{ResourceType: "ServiceProviderConfig", Location: h.baseURL + serviceProviderConfigPath},
	})
}

func (h *discovery) resourceTypeList() []resourceType {
	of := func(id, endpoint, description, schema string) resourceType {
		return resourceType{
			Schemas: []string{resourceTypeSchema}, ID: id, Name: id, Endpoint: endpoint, Description: description, Schema: schema,
			Meta: discoveryMeta{ResourceType: "ResourceType", Location: h.baseURL + resourceTypesPath + "/" + id},
		}
	}
	return []resourceType{
		of("User", "/Users", "A person of the gateway", userSchema),
		of("Group", "/Groups", "A group named in its members' groups", groupSchema),
	}
}

func (h *discovery) schemaList() []schema {
	of := func(id, name, description string, attrs []attribute) schema {
		return schema{
			Schemas: []string{schemaSchema}, ID: id, Name: name, Description: description, Attributes: attrs,
			Meta: discoveryMeta{ResourceType: "Schema", Location: h.baseURL + schemasPath + "/" + id},
		}
	}
	return []schema{
		of(userSchema, "User", "User Account", userAttributes()),
		of(groupSchema, "Group", "Group", groupAttributes()),
	}
}

// writeList answers all of items as one ListResponse page.
func writeList[T any](w http.ResponseWriter, items []T) {
	writeJSON(w, http.StatusOK, discoveryList[T]{
		Schemas: []string{listResponseSchema}, TotalResults: len(items), StartIndex: 1, ItemsPerPage: len(items), Resources: items,
	})
}

func (h *discovery) resourceTypes(w http.ResponseWriter, _ *http.Request) {
	writeList(w, h.resourceTypeList())
}

func (h *discovery) resourceType(w http.ResponseWriter, r *http.Request) {
	id := httpx.PathParam(r, "id")
	for _, t := range h.resourceTypeList() {
		if t.ID == id {
			writeJSON(w, http.StatusOK, t)
			return
		}
	}
	writeError(w, domain.Error{Status: http.StatusNotFound, Detail: "resource type not found"})
}

func (h *discovery) schemas(w http.ResponseWriter, _ *http.Request) {
	writeList(w, h.schemaList())
}

func (h *discovery) schema(w http.ResponseWriter, r *http.Request) {
	id := httpx.PathParam(r, "id")
	for _, s := range h.schemaList() {
		if s.ID == id {
			writeJSON(w, http.StatusOK, s)
			return
		}
	}
	writeError(w, domain.Error{Status: http.StatusNotFound, Detail: "schema not found"})
}
