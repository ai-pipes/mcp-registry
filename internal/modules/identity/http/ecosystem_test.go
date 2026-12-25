package http_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

const (
	httpEcoRID  = "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01"
	httpEcoCode = "rlc_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"
	httpEcoLink = "https://reg.example/.well-known/oauth-authorization-server#" + httpEcoCode
)

type httpEcoLinks struct {
	app.EcosystemLinkRepository
	row *app.EcosystemLink
}

func (l *httpEcoLinks) Get(context.Context) (*app.EcosystemLink, error) { return l.row, nil }

func (l *httpEcoLinks) BeginLink(context.Context, app.EcosystemLink) (int64, bool, error) {
	return 1, l.row == nil || l.row.State == domain.LinkUnlinked, nil
}

func (l *httpEcoLinks) CompleteLink(_ context.Context, r app.EcosystemLink, _ []kernel.AuditEntry, _ []kernel.Event) error {
	l.row = &r
	return nil
}

func (l *httpEcoLinks) Unlink(context.Context, []kernel.AuditEntry) error {
	l.row.State = domain.LinkUnlinked
	return nil
}

type httpEcoRegistry struct {
	app.Registry
	noEcosystem bool
}

func (r httpEcoRegistry) Discover(context.Context, string) (domain.RegistryMetadata, error) {
	const base = "https://reg.example"
	var m domain.RegistryMetadata
	err := json.Unmarshal([]byte(`{"issuer":"`+base+`","token_endpoint":"`+base+`/t","jwks_uri":"`+base+`/j",
	  "ecosystem":{"contract_version":"1","resource_link_endpoint":"`+base+`/l","resource_sections_endpoint":"`+base+`/s",
	  "resource_events_endpoint":"`+base+`/e","resource_link_self_endpoint":"`+base+`/u"}}`), &m)
	if r.noEcosystem {
		m.Ecosystem = nil
	}
	return m, err
}

func (httpEcoRegistry) Consume(context.Context, domain.RegistryEndpoints, kernel.Secret, []byte) (app.LinkedResource, error) {
	return app.LinkedResource{ResourceID: httpEcoRID, Name: "mcp", Audience: "urn:uuid:" + httpEcoRID, Issuer: "https://reg.example"}, nil
}

func (httpEcoRegistry) UnlinkSelf(context.Context, app.ResourceCredentials) error { return nil }

type httpEcoTrust struct{ links *httpEcoLinks }

func (t httpEcoTrust) Current(context.Context) (app.EcosystemSnapshot, error) {
	s := app.EcosystemSnapshot{}
	if t.links.row != nil && t.links.row.State == domain.LinkLinked {
		s.Resource = &app.ResourceCredentials{}
	}
	return s, nil
}
func (httpEcoTrust) Invalidate() {}
func (httpEcoTrust) CredentialsOf(app.EcosystemLink) (app.ResourceCredentials, bool) {
	return app.ResourceCredentials{}, true
}

type httpEcoBox struct{}

func (httpEcoBox) Seal(string) ([]byte, error) { return []byte("sealed"), nil }
func (httpEcoBox) Open([]byte) (string, error) { return "", nil }

func ecoHTTPEnv(t *testing.T) (*env, *httpEcoLinks) {
	t.Helper()
	e := newEnv(t, false, true)
	links := &httpEcoLinks{}
	d := &e.f.Deps
	d.Links, d.Registry, d.Box, d.Trust = links, httpEcoRegistry{}, httpEcoBox{}, httpEcoTrust{links}
	d.NewResourceKey = func() (app.NewResourceKey, error) { return app.NewResourceKey{PEM: []byte("k")}, nil }
	e.rebuild(false, true)
	return e, links
}

const ecoUnlinkedJSON = `{"source":null,"state":null,"issuer":null,"resourceId":null,"resourceName":null,"feed":{"enabled":false,"lastSuccessAt":null}}`

func TestEcosystemRoutes(t *testing.T) {
	e, _ := ecoHTTPEnv(t)
	admin, _ := e.signIn("root", true)
	wantBody := func(method, path, body, want string) {
		t.Helper()
		r := e.do(method, path, body, withCookie(admin))
		if got := bodyOf(t, r); r.StatusCode != 200 || got != want {
			t.Fatalf("%s %s: %d %s, want %s", method, path, r.StatusCode, got, want)
		}
		schematest.Valid(t, "EcosystemStatus", want)
	}
	status := func(state, enabled string) string {
		return `{"source":"link","state":"` + state + `","issuer":"https://reg.example","resourceId":"` + httpEcoRID +
			`","resourceName":"mcp","feed":{"enabled":` + enabled + `,"lastSuccessAt":null}}`
	}
	wantBody("GET", "/api/ecosystem", "", ecoUnlinkedJSON)
	wantBody("POST", "/api/ecosystem/link", `{"link":"`+httpEcoLink+`"}`, status("linked", "true"))
	wantError(t, e.do("POST", "/api/ecosystem/link", `{"link":"`+httpEcoLink+`"}`, withCookie(admin)), 409, "already_linked", "already linked")
	wantBody("GET", "/api/ecosystem", "", status("linked", "true"))
	wantBody("POST", "/api/ecosystem/unlink", "", status("unlinked", "false"))
}

func TestEcosystemRoutesRefuse(t *testing.T) {
	e, _ := ecoHTTPEnv(t)
	admin, _ := e.signIn("root", true)
	member, _ := e.signIn("mia", false)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/ecosystem"}, {"POST", "/api/ecosystem/link"}, {"POST", "/api/ecosystem/unlink"},
	} {
		wantError(t, e.do(c.method, c.path, ""), 401, "unauthenticated", "sign in required")
		wantError(t, e.do(c.method, c.path, "", withCookie(member)), 403, "forbidden", "admin only")
		wantError(t, e.do(c.method, c.path, "", withCookie(admin), withHeader("Authorization", "Bearer sk_x")),
			401, "unauthenticated", "tokens do not work on the web API")
	}
	for body, message := range map[string]string{
		`{}`:          "link: is required",
		`{"link":""}`: "link: is required",
		`{"link":7}`:  "link: invalid type",
	} {
		wantError(t, e.do("POST", "/api/ecosystem/link", body, withCookie(admin)), 422, "invalid_request", message)
	}
	r := e.do("POST", "/api/ecosystem/link", `{"link":"http://evil.example/#`+httpEcoCode+`"}`, withCookie(admin))
	body := bodyOf(t, r)
	if r.StatusCode != 422 || !strings.Contains(body, "link: ") || strings.Contains(body+e.logs.String(), httpEcoCode) {
		t.Fatalf("%d %s", r.StatusCode, body)
	}
}

func TestEcosystemLinkToARegistryThatCannotLink(t *testing.T) {
	e, _ := ecoHTTPEnv(t)
	e.f.Deps.Registry = httpEcoRegistry{noEcosystem: true}
	e.rebuild(false, true)
	admin, _ := e.signIn("root", true)
	wantError(t, e.do("POST", "/api/ecosystem/link", `{"link":"`+httpEcoLink+`"}`, withCookie(admin)),
		502, "registry_unreachable", "the agents registry cannot be reached")
}
