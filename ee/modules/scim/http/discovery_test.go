// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

func discover(t *testing.T, path string) (int, map[string]any) {
	t.Helper()
	h := httpx.NewRouter(DiscoveryRoutes("https://gw.example.com/base/"), nil, http.NotFoundHandler())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if ct := w.Header().Get("Content-Type"); ct != ContentType {
		t.Errorf("%s: content type %q", path, ct)
	}
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("%s: %d %q", path, w.Code, w.Body.String())
	}
	return w.Code, m
}

// at reads a nested value: obj.a.b...
func at(m map[string]any, keys ...string) any {
	var v any = m
	for _, k := range keys {
		o, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = o[k]
	}
	return v
}

// The ServiceProviderConfig says what the module does: PATCH, filters of at most 200 results, a
// bearer token; no bulk, sort, ETag or password change.
func TestServiceProviderConfig(t *testing.T) {
	code, m := discover(t, "/scim/v2/ServiceProviderConfig")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	want := map[string]any{
		"patch.supported": true, "filter.supported": true, "filter.maxResults": float64(200),
		"bulk.supported": false, "sort.supported": false, "etag.supported": false, "changePassword.supported": false,
		"meta.resourceType": "ServiceProviderConfig", "meta.location": "https://gw.example.com/base/scim/v2/ServiceProviderConfig",
	}
	for path, v := range want {
		k1, k2, _ := strings.Cut(path, ".")
		if got := at(m, k1, k2); got != v {
			t.Errorf("%s = %v, want %v", path, got, v)
		}
	}
	if s, _ := m["schemas"].([]any); len(s) != 1 || s[0] != "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig" {
		t.Errorf("schemas %v", m["schemas"])
	}
	schemes, _ := m["authenticationSchemes"].([]any)
	if len(schemes) != 1 {
		t.Fatalf("schemes %v", m["authenticationSchemes"])
	}
	if s := schemes[0].(map[string]any); s["type"] != "oauthbearertoken" || s["primary"] != true || s["name"] == "" {
		t.Errorf("scheme %v", s)
	}
}

// ResourceTypes lists User and Group; each can be read by its id; another id is a SCIM 404.
func TestResourceTypes(t *testing.T) {
	code, m := discover(t, "/scim/v2/ResourceTypes")
	res, _ := m["Resources"].([]any)
	if code != 200 || m["totalResults"] != float64(2) || len(res) != 2 {
		t.Fatalf("%d %v", code, m)
	}
	for i, want := range []struct{ id, endpoint, schema string }{
		{"User", "/Users", "urn:ietf:params:scim:schemas:core:2.0:User"},
		{"Group", "/Groups", "urn:ietf:params:scim:schemas:core:2.0:Group"},
	} {
		r := res[i].(map[string]any)
		if r["id"] != want.id || r["name"] != want.id || r["endpoint"] != want.endpoint || r["schema"] != want.schema ||
			at(r, "meta", "location") != "https://gw.example.com/base/scim/v2/ResourceTypes/"+want.id {
			t.Errorf("resource type %d: %v", i, r)
		}
		code, one := discover(t, "/scim/v2/ResourceTypes/"+want.id)
		if code != 200 || one["id"] != want.id {
			t.Errorf("%s: %d %v", want.id, code, one)
		}
	}
	if code, m := discover(t, "/scim/v2/ResourceTypes/Device"); code != 404 || m["status"] != "404" {
		t.Errorf("unknown: %d %v", code, m)
	}
}

// Schemas describes the User and Group attributes the module keeps; each is read by its URN.
func TestSchemas(t *testing.T) {
	code, m := discover(t, "/scim/v2/Schemas")
	res, _ := m["Resources"].([]any)
	if code != 200 || len(res) != 2 {
		t.Fatalf("%d %v", code, m)
	}
	names := func(r map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		attrs, _ := r["attributes"].([]any)
		for _, a := range attrs {
			o := a.(map[string]any)
			out[o["name"].(string)] = o
		}
		return out
	}
	user := names(res[0].(map[string]any))
	for _, n := range []string{"userName", "name", "displayName", "emails", "active"} {
		if user[n] == nil {
			t.Errorf("User schema lacks %s", n)
		}
	}
	if u := user["userName"]; u["required"] != true || u["uniqueness"] != "server" || u["caseExact"] != false {
		t.Errorf("userName %v", u)
	}
	if e := user["emails"]; e["multiValued"] != true || e["type"] != "complex" {
		t.Errorf("emails %v", e)
	}
	group := names(res[1].(map[string]any))
	if group["displayName"]["required"] != true || group["members"]["multiValued"] != true {
		t.Errorf("Group schema %v", group)
	}
	for _, urn := range []string{"urn:ietf:params:scim:schemas:core:2.0:User", "urn:ietf:params:scim:schemas:core:2.0:Group"} {
		code, one := discover(t, "/scim/v2/Schemas/"+urn)
		if code != 200 || one["id"] != urn || at(one, "meta", "location") != "https://gw.example.com/base/scim/v2/Schemas/"+urn {
			t.Errorf("%s: %d %v", urn, code, one)
		}
	}
	if code, _ := discover(t, "/scim/v2/Schemas/urn:example:Other"); code != 404 {
		t.Errorf("unknown schema: %d", code)
	}
}

// Once the licence no longer allows scim, every request answers 403 before anything else runs
// (the bearer check included); while it does, the request goes on.
func TestRequireFeature(t *testing.T) {
	allowed := false
	reached := 0
	h := RequireFeature(func() bool { return allowed })(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached++
		w.WriteHeader(http.StatusNoContent)
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/scim/v2/Users", nil))
	want := `{"detail":"the licence does not include scim","schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"status":"403"}`
	if w.Code != 403 || w.Body.String() != want || w.Header().Get("Content-Type") != ContentType || reached != 0 {
		t.Errorf("refused: %d %q reached %d", w.Code, w.Body.String(), reached)
	}
	allowed = true
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/scim/v2/Users", nil))
	if w.Code != 204 || reached != 1 {
		t.Errorf("allowed: %d reached %d", w.Code, reached)
	}
}
