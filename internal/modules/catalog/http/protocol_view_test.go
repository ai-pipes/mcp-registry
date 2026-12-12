package http_test

import (
	"strings"
	"testing"
)

// The view carries protocolVersion only once a synchronisation learned it: no key, never an
// empty string, while it is unknown.
func TestServerViewProtocolVersionOnlyWhenKnown(t *testing.T) {
	e := newEnv(t)
	e.addServer("gitea", nil)
	if r := e.admin("GET", "/api/servers/gitea", nil); r.Status != 200 || strings.Contains(r.Body, "protocolVersion") {
		t.Fatalf("unknown: %d %s", r.Status, r.Body)
	}
	e.servers.mu.Lock()
	st := e.servers.rows["gitea"]
	v := "2026-07-28"
	st.ProtocolVersion = &v
	e.servers.rows["gitea"] = st
	e.servers.mu.Unlock()
	for _, path := range []string{"/api/servers/gitea", "/api/servers"} {
		r := e.admin("GET", path, nil)
		if r.Status != 200 || !strings.Contains(r.Body, `"protocolVersion":"2026-07-28"`) {
			t.Fatalf("%s: %d %s", path, r.Status, r.Body)
		}
	}
}
