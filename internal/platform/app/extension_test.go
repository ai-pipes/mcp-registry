package app

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

func extensionModule(m Module) Extension {
	return func(Runtime, Core) Module { return m }
}

func TestModulesAppendExtensionsAfterTheCore(t *testing.T) {
	rt := bareRuntime(t)
	first := Module{Commands: []CLICommand{{Name: "ext-one"}}}
	second := Module{Commands: []CLICommand{{Name: "ext-two"}}}
	got := modules(rt, extensionModule(first), extensionModule(second))
	if len(got) != 10 {
		t.Fatalf("modules() = %d entries, want the 8 of the core and 2 extensions", len(got))
	}
	if got[8].Commands[0].Name != "ext-one" || got[9].Commands[0].Name != "ext-two" {
		t.Errorf("extensions are not last and in the order passed: %q, %q", got[8].Commands[0].Name, got[9].Commands[0].Name)
	}
	if n := len(modules(rt)); n != 8 {
		t.Errorf("without extensions modules() = %d entries", n)
	}
}

func TestAnExtensionSeesTheCoreServices(t *testing.T) {
	var seen Core
	_, w := buildModules(bareRuntime(t), []Extension{func(_ Runtime, core Core) Module {
		seen = core
		return Module{}
	}})
	if seen.Identity == nil || seen.Catalog == nil || seen.Connections == nil || seen.Search == nil || seen.Gateway == nil || seen.Artifacts == nil {
		t.Fatalf("a core service is nil: %+v", seen)
	}
	if seen.Identity != w.id.service {
		t.Error("Core.Identity is not the identity wiring's service")
	}
	if seen.Catalog != w.cat.service {
		t.Error("Core.Catalog is not the catalog wiring's service")
	}
	if seen.Connections != w.con.service {
		t.Error("Core.Connections is not the connections wiring's service")
	}
	if seen.Search != w.srch.service {
		t.Error("Core.Search is not the search wiring's service")
	}
	if seen.Gateway != w.gw.service {
		t.Error("Core.Gateway is not the gateway wiring's service")
	}
	if seen.Artifacts != w.art.service {
		t.Error("Core.Artifacts is not the artifacts wiring's service")
	}
}

func assembleWith(t *testing.T, m Module) (assembled, error) {
	t.Helper()
	return assemble(modules(bareRuntime(t), extensionModule(m)))
}

func TestAnExtensionCannotTakeACoreCommand(t *testing.T) {
	_, err := assembleWith(t, Module{Commands: []CLICommand{{Name: "create-user"}}})
	if err == nil || err.Error() != `command "create-user" is registered twice` {
		t.Fatalf("err = %v", err)
	}
}

func TestAnExtensionCannotTakeACoreRoute(t *testing.T) {
	_, err := assembleWith(t, Module{Routes: []httpx.Route{{Method: http.MethodGet, Path: "/api/users", Handler: say("x")}}})
	if err == nil || err.Error() != "route GET /api/users is registered twice" {
		t.Fatalf("err = %v", err)
	}
}

func TestAnExtensionCannotTakeACorePrefix(t *testing.T) {
	_, err := assembleWith(t, Module{Prefixes: []httpx.Prefix{{Path: "/api/audit"}}})
	if err == nil || err.Error() != "prefix /api/audit is registered twice" {
		t.Fatalf("err = %v", err)
	}
}

func TestAnExtensionMayAddItsOwnCommandRouteAndPrefix(t *testing.T) {
	_, err := assembleWith(t, Module{
		Commands: []CLICommand{{Name: "ext-ping"}},
		Routes:   []httpx.Route{{Method: http.MethodGet, Path: "/api/ext/ping", Handler: say("x")}},
		Prefixes: []httpx.Prefix{{Path: "/api/ext"}},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUsageListsExtensionCommandsAfterTheCore(t *testing.T) {
	asm, err := assembleWith(t, Module{Commands: []CLICommand{
		{Name: "zeta", Usage: "  mcp-registry zeta\n"}, {Name: "alpha", Usage: "  mcp-registry alpha\n"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	u := usageOrdered(asm.commands, asm.commandOrder)
	iCore, iZeta, iAlpha := strings.Index(u, "reset-key-check"), strings.Index(u, "zeta"), strings.Index(u, "alpha")
	if iCore < 0 || iZeta < iCore || iAlpha < iZeta {
		t.Errorf("order: core %d, zeta %d, alpha %d in\n%s", iCore, iZeta, iAlpha, u)
	}
}
