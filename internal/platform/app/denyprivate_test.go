package app

import (
	"testing"

	coninfra "github.com/ai-pipes/mcp-registry/internal/modules/connections/infra"
	"github.com/ai-pipes/mcp-registry/internal/platform/upstream"
)

// UPSTREAM_DENY_PRIVATE reaches both clients that connect to addresses an admin entered: the
// upstream MCP client (shared by the catalog and the gateway) and the OAuth client of connections.
func TestUpstreamDenyPrivateReachesBothClients(t *testing.T) {
	for _, deny := range []bool{false, true} {
		rt := bareRuntime(t)
		rt.Config.UpstreamDenyPrivate = deny
		id := newIdentityWiring(rt)
		cat := newCatalogWiring(rt, id)
		con := newConnectionsWiring(rt, id, cat)
		up, ok := cat.upstream.(*upstream.Client)
		if !ok || up.DeniesPrivate() != deny {
			t.Errorf("deny=%v: upstream client %T", deny, cat.upstream)
		}
		oc, ok := con.deps.OAuth.(*coninfra.OAuthClient)
		if !ok || oc.DeniesPrivate() != deny {
			t.Errorf("deny=%v: OAuth client %T", deny, con.deps.OAuth)
		}
	}
}
