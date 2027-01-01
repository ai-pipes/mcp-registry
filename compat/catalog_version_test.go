//go:build compat

package compat_test

// An edit of a server made from another version of it. Decided (both branches asserted):
// server-version; the reference shows no version and takes every edit.

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// versionedServer is a view of its own: the shared catalogView is compared between versions.
type versionedServer struct {
	Description string `json:"description"`
	Version     *int   `json:"version"`
}

func TestCatalogServerVersion(t *testing.T) {
	s := harness.Shared(t)
	admin := s.Admin(t)
	up := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	slug := harness.Unique("sv")
	catalogRegister(t, admin, fakes.ServerInput(up, slug, "none"))
	path := "/api/servers/" + slug
	read := func(t *testing.T) versionedServer {
		t.Helper()
		var v versionedServer
		admin.Do(t, "GET", path, nil).JSON(t, "ServerView", &v)
		return v
	}
	// put edits the description of the server as it is now, naming version when it is not nil.
	put := func(t *testing.T, description string, version *int) harness.Response {
		t.Helper()
		return admin.Do(t, "PUT", path, catalogPutBody(catalogGet(t, admin, slug), func(b map[string]any) {
			b["description"] = description
			if version != nil {
				b["version"] = *version
			}
		}))
	}
	taken := func(t *testing.T, what string, r harness.Response, description string) {
		t.Helper()
		if r.Status != 200 {
			t.Fatalf("%s: %d %.300s", what, r.Status, r.Body)
		}
		if got := read(t).Description; got != description {
			t.Fatalf("%s: stored %q, want %q", what, got, description)
		}
	}

	t.Run("two edits made from one version", func(t *testing.T) {
		// A new server is at version 0, which an edit names like any other. The reference ignores it.
		from := 0
		if s.Fixed(harness.DevServerVersion) {
			if v := read(t).Version; v == nil || *v != from {
				t.Fatalf("version of a new server: %v", v)
			}
		}
		taken(t, "the first edit", put(t, "first", &from), "first")
		r := put(t, "second", &from)
		if s.Fixed(harness.DevServerVersion) {
			catalogExpectError(t, "the second edit", r, 409, "server_conflict|server \""+slug+"\" was changed meanwhile; reload it and try again")
			if v := read(t); v.Description != "first" || v.Version == nil || *v.Version != 1 {
				t.Fatalf("after a refused edit: %+v", v)
			}
		} else {
			taken(t, "the second edit", r, "second")
		}
	})

	t.Run("an edit without a version", func(t *testing.T) {
		taken(t, "an edit without a version", put(t, "unconditional", nil), "unconditional")
	})
}
