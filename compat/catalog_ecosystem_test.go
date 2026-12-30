//go:build compat

package compat_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// A server can be opened to the agents of the agents registry (openToEcosystem, off by default).
// The reference does not know the field: it drops it, whatever its value and whatever the server's
// credentials.
func TestCatalogEcosystemFlag(t *testing.T) {
	s := harness.Start(t, harness.Options{})
	admin := s.Admin(t)
	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("alpha")})
	slug := harness.Unique("eco")
	catalogRegister(t, admin, fakes.ServerInput(up, slug, "none"))
	put := func(t *testing.T, mut func(map[string]any)) harness.Response {
		t.Helper()
		return admin.Do(t, "PUT", "/api/servers/"+slug, catalogPutBody(catalogGet(t, admin, slug), mut))
	}
	// stored is the server's view as GET answers it.
	stored := func(t *testing.T) string {
		t.Helper()
		r := admin.Do(t, "GET", "/api/servers/"+slug, nil)
		if r.Status != 200 {
			t.Fatalf("GET: %d %.300s", r.Status, r.Body)
		}
		return string(r.Body)
	}
	open := func(b map[string]any) { b["openToEcosystem"] = true }

	if !s.Fixed(harness.DevEcosystem) {
		r := put(t, open)
		if r.Status != 200 || strings.Contains(string(r.Body), "openToEcosystem") {
			t.Fatalf("reference: PUT with openToEcosystem: %d %.300s", r.Status, r.Body)
		}
		if body := stored(t); strings.Contains(body, "openToEcosystem") {
			t.Fatalf("reference: GET: %.300s", body)
		}
		r = put(t, func(b map[string]any) { b["openToEcosystem"] = "yes" })
		if r.Status != 200 || strings.Contains(string(r.Body), "openToEcosystem") {
			t.Fatalf("reference: PUT with a string: %d %.300s", r.Status, r.Body)
		}
		pat := harness.Unique("eco-pat")
		personal := fakes.ServerInput(up, pat, "pat_user")
		personal["openToEcosystem"] = true
		if r := admin.Do(t, "POST", "/api/servers", personal); r.Status != 201 || strings.Contains(string(r.Body), "openToEcosystem") {
			t.Fatalf("reference: personal credentials: %d %.300s", r.Status, r.Body)
		}
		r = admin.Do(t, "PUT", "/api/servers/"+pat, catalogPutBody(catalogGet(t, admin, pat), open))
		if r.Status != 200 || strings.Contains(string(r.Body), "openToEcosystem") {
			t.Fatalf("reference: PUT with personal credentials: %d %.300s", r.Status, r.Body)
		}
		return
	}

	want := func(t *testing.T, value string) {
		t.Helper()
		if body := stored(t); !strings.Contains(body, `"openToEcosystem":`+value) {
			t.Fatalf("GET: %.300s, want openToEcosystem %s", body, value)
		}
	}
	want(t, "false")
	if r := put(t, open); r.Status != 200 {
		t.Fatalf("PUT: %d %.300s", r.Status, r.Body)
	}
	want(t, "true")
	// A client that does not send the field keeps it.
	if r := put(t, nil); r.Status != 200 {
		t.Fatalf("PUT without the field: %d %.300s", r.Status, r.Body)
	}
	want(t, "true")
	if r := put(t, func(b map[string]any) { b["openToEcosystem"] = "yes" }); r.Status != 422 ||
		!strings.Contains(string(r.Body), "openToEcosystem: Invalid input: expected boolean, received string") {
		t.Fatalf("PUT with a string: %d %.300s", r.Status, r.Body)
	}
	personal := harness.Unique("eco-pat")
	body := fakes.ServerInput(up, personal, "pat_user")
	body["openToEcosystem"] = true
	if r := admin.Do(t, "POST", "/api/servers", body); r.Status != 422 ||
		!strings.Contains(string(r.Body), "a server with personal credentials cannot be open to the ecosystem") {
		t.Fatalf("personal credentials: %d %.300s", r.Status, r.Body)
	}
	body["openToEcosystem"] = false
	if r := admin.Do(t, "POST", "/api/servers", body); r.Status != 201 {
		t.Fatalf("personal credentials, not open: %d %.300s", r.Status, r.Body)
	}
	r := admin.Do(t, "PUT", "/api/servers/"+personal, catalogPutBody(catalogGet(t, admin, personal), open))
	if r.Status != 422 || errorCode(t, r) != "invalid_server|a server with personal credentials cannot be open to the ecosystem" {
		t.Fatalf("opening a server with personal credentials: %d %.300s", r.Status, r.Body)
	}
}
