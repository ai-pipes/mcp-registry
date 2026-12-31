package app_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

func setAccess(h *harness, server string, rule *domain.Access, tools ...string) error {
	return app.SetToolsAccess(ctx, h.deps, app.SetToolsAccessCommand{Principal: admin, Server: server, Tools: tools, Access: rule})
}

func setHidden(h *harness, server string, hidden bool, tools ...string) error {
	return app.SetToolsHidden(ctx, h.deps, app.SetToolsHiddenCommand{Principal: admin, Server: server, Tools: tools, Hidden: hidden})
}

// A closed tool is the missing tool for the person: one answer, absent from the catalogue, not
// counted, and its ref only in the field the search filter reads.
func TestAToolRuleNarrowsTheServer(t *testing.T) {
	h := seeded(t)
	h.people.known[alice] = true
	wantCode(t, setAccess(h, "gitea", ptr(people([]string{"ops"}, alice)), "list"), "ok")
	wantCode(t, setAccess(h, "priv", ptr(groups("everyone")), "list"), "ok")
	owned := person(alice)
	owned.ProviderOwned = true
	ownedOps := person(alice, "ops")
	ownedOps.ProviderOwned = true
	for _, c := range []struct {
		name string
		p    identity.Principal
		may  bool
	}{
		{"member", member("dev"), false},
		{"group", member("ops"), true},
		{"named", person(alice), true},
		{"provider-owned and named", owned, false},
		{"provider-owned in the group", ownedOps, true},
		{"admin", admin, true},
	} {
		_, err := app.GetToolFor(ctx, h.deps, c.p, "gitea.list")
		count, denied, refs := 2, []string(nil), []string{"gitea.issues.create", "gitea.list"}
		if c.may {
			wantCode(t, err, "ok")
		} else {
			wantError(t, err, "not_found", `tool "gitea.list" not found`)
			_, missing := app.GetToolFor(ctx, h.deps, c.p, "gitea.nope")
			if strings.ReplaceAll(missing.Error(), "nope", "list") != err.Error() {
				t.Fatalf("closed %q, missing %q", err, missing)
			}
			count, denied, refs = 1, []string{"gitea.list"}, refs[:1]
		}
		servers, err := app.ListServersFor(ctx, h.deps, c.p)
		if err != nil || servers[0].ToolCount != count || !reflect.DeepEqual(servers[0].DeniedRefs, denied) {
			t.Fatalf("%s: servers %+v %v", c.name, servers, err)
		}
		if raw, _ := json.Marshal(servers); strings.Contains(string(raw), "gitea.list") {
			t.Fatalf("%s: the refs reach JSON: %s", c.name, raw)
		}
		entries, err := app.ListCatalogFor(ctx, h.deps, c.p)
		var got []string
		for _, tool := range entries[0].Tools {
			got = append(got, tool.Ref)
		}
		if err != nil || !reflect.DeepEqual(got, refs) {
			t.Fatalf("%s: catalogue %v %v", c.name, got, err)
		}
	}
	// The rule never widens the server's access.
	_, err := app.GetToolFor(ctx, h.deps, member("everyone"), "priv.list")
	wantCode(t, err, "not_found")
	// Everything closed: the server stays, with 0.
	servers, err := app.ListServersFor(ctx, h.deps, member("dev"))
	if err != nil || len(servers) != 2 || servers[1].Slug != "priv" || servers[1].ToolCount != 0 {
		t.Fatalf("priv: %+v %v", servers, err)
	}
	// A hidden or removed tool is out of the count already and is not subtracted again.
	wantCode(t, setHidden(h, "gitea", true, "list"), "ok")
	servers, _ = app.ListServersFor(ctx, h.deps, member("dev"))
	if servers[0].ToolCount != 1 || servers[0].DeniedRefs != nil {
		t.Fatalf("hidden and closed: %+v", servers[0])
	}
	h.tools.failRules = errors.New("boom")
	if _, err := app.ListServersFor(ctx, h.deps, admin); !errors.Is(err, h.tools.failRules) {
		t.Fatalf("unreadable rules: %v", err)
	}
}

func TestSetToolsAccess(t *testing.T) {
	h := seeded(t)
	h.people.known[alice] = true
	rule := people([]string{" dev "}, strings.ToUpper(alice))
	wantCode(t, setAccess(h, "gitea", &rule, "list", "issues.create", "list"), "ok")
	stored := map[string]any{"kind": "groups", "groups": []string{"dev"}, "users": []string{alice}}
	want := []kernel.AuditEntry{
		{ActorID: ptr("admin-1"), Action: "tool.access", Target: ptr("gitea.list"), Meta: map[string]any{"from": nil, "to": stored}},
		{ActorID: ptr("admin-1"), Action: "tool.access", Target: ptr("gitea.issues.create"), Meta: map[string]any{"from": nil, "to": stored}},
	}
	if !reflect.DeepEqual(h.audit.entries, want) {
		t.Fatalf("audit = %+v", h.audit.entries)
	}
	if len(h.tools.writes) != 1 || len(*h.outbox) != 0 {
		t.Fatalf("writes %+v, outbox %+v", h.tools.writes, *h.outbox)
	}
	views, err := app.ListServerTools(ctx, h.deps, admin, "gitea")
	if err != nil || views[1].Access == nil || !views[1].Access.Equal(people([]string{"dev"}, alice)) {
		t.Fatalf("admin view %+v %v", views, err)
	}
	// The same rule again writes nothing; only the tool that changes is audited.
	h.clean()
	wantCode(t, setAccess(h, "gitea", &rule, "list", "issues.create"), "ok")
	if len(h.tools.writes)+len(h.audit.entries) != 0 {
		t.Fatal("an unchanged rule wrote something")
	}
	wantCode(t, setAccess(h, "gitea", &accessAll, "list"), "ok")
	wantCode(t, setAccess(h, "gitea", nil, "list", "issues.create"), "ok")
	if len(h.audit.entries) != 2 || !reflect.DeepEqual(h.audit.entries[1].Meta, map[string]any{"from": stored, "to": nil}) {
		t.Fatalf("audit = %+v", h.audit.entries)
	}
}

func TestSetToolsAccessRefusals(t *testing.T) {
	h := seeded(t)
	h.mustApply(t, "gitea", snap("list")) // issues.create goes
	h.clean()
	dev := groups("dev")
	wantError(t, setAccess(h, "gitea", &dev, "list", "nope"), "not_found", `tool "gitea.nope" not found`)
	wantError(t, setAccess(h, "gitea", &dev, "list", "issues.create"), "not_found", `tool "gitea.issues.create" not found`)
	wantError(t, setAccess(h, "zz", &dev, "list"), "not_found", `server "zz" not found`)
	wantError(t, setAccess(h, "gitea", ptr(people(nil, ghost)), "list"), "invalid_access", "unknown user "+ghost)
	wantCode(t, setAccess(h, "gitea", ptr(groups()), "list"), "invalid_access")
	wantCode(t, app.SetToolsAccess(ctx, h.deps, app.SetToolsAccessCommand{Principal: member(), Server: "gitea", Tools: []string{"list"}}), "forbidden")
	h.audit.fail = errors.New("boom")
	if err := setAccess(h, "gitea", &dev, "list"); !errors.Is(err, h.audit.fail) {
		t.Fatalf("audit failure: %v", err)
	}
	if st, _ := h.tools.row("gitea", "list"); st.Access != nil || len(h.tools.writes)+len(h.audit.entries) != 0 {
		t.Fatal("a refused batch changed something")
	}
}

func TestSetToolsHidden(t *testing.T) {
	h := seeded(t)
	wantCode(t, setHidden(h, "gitea", true, "list"), "ok")
	h.clean()
	wantCode(t, setHidden(h, "gitea", true, "issues.create", "list"), "ok")
	want := []kernel.Event{domain.ToolsChangedEvent("gitea", []string{"gitea.issues.create"})}
	if !reflect.DeepEqual(*h.outbox, want) {
		t.Fatalf("events %+v", *h.outbox)
	}
	h.clean()
	wantCode(t, setHidden(h, "gitea", false, "issues.create", "list"), "ok")
	equalStrings(t, h.audit.actions(), []string{"tool.unhide", "tool.unhide"})
	if len(*h.outbox) != 1 {
		t.Fatalf("one event for the batch: %+v", *h.outbox)
	}
	h.mustApply(t, "gitea", snap("list"))
	h.clean()
	wantCode(t, setHidden(h, "gitea", true, "list", "issues.create"), "not_found")
	wantCode(t, app.SetToolsHidden(ctx, h.deps, app.SetToolsHiddenCommand{Principal: member(), Server: "gitea", Tools: []string{"list"}}), "forbidden")
	if st, _ := h.tools.row("gitea", "list"); st.Hidden || len(h.audit.entries) != 0 {
		t.Fatal("a refused batch changed something")
	}
}

// callToken is an agent's principal; its role is admin to show that the admin rule is not applied.
func callToken(sections []string, groups ...string) identity.Principal {
	return identity.Principal{
		UserID: "u-agent", Role: identity.RoleAdmin, Groups: groups, Via: identity.ViaCallToken, TokenID: "jti", Sections: sections,
	}
}

// An agent gets the servers its scope names that are open to the ecosystem, and their tools under
// the tools' own rules; nothing else of a person's rules applies to the server.
func TestAnAgentIsJudgedByScopeAndFlag(t *testing.T) {
	h := newHarness()
	open := func(f *app.ServerFields) { f.OpenToEcosystem = ptr(true) }
	h.mustCreate(t, "git", nil, open, func(f *app.ServerFields) { f.Access = groups("nobody") })
	h.mustCreate(t, "other", nil, open) // open to all and to the ecosystem, not in the scope
	h.mustCreate(t, "wiki", nil)        // open to all, closed to the ecosystem
	for _, slug := range []string{"git", "other", "wiki"} {
		h.mustApply(t, slug, snap("alpha"), snap("beta"))
	}
	agent := callToken([]string{"git", "wiki"}, "ar:ops")

	get := func(p identity.Principal, ref string) error {
		_, err := app.GetToolFor(ctx, h.deps, p, ref)
		return err
	}
	// check says what every read of the catalog gives the principal: the servers with their counts.
	check := func(p identity.Principal, want map[string]int) {
		t.Helper()
		servers, err := app.ListServersFor(ctx, h.deps, p)
		got := map[string]int{}
		for _, s := range servers {
			got[s.Slug] = s.ToolCount
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("servers %v %v, want %v", got, err, want)
		}
		entries, err := app.ListCatalogFor(ctx, h.deps, p)
		browsed := map[string]int{}
		for _, e := range entries {
			browsed[e.Slug] = len(e.Tools)
		}
		if err != nil || !reflect.DeepEqual(browsed, want) {
			t.Fatalf("catalogue %v %v, want %v", browsed, err, want)
		}
	}

	wantCode(t, setAccess(h, "git", ptr(groups("ar:dev")), "beta"), "ok")
	wantCode(t, get(agent, "git.alpha"), "ok")
	wantCode(t, get(agent, "git.beta"), "not_found") // the admin role does not pass the rule
	wantCode(t, get(agent, "wiki.alpha"), "not_found")
	wantCode(t, get(agent, "other.alpha"), "not_found")
	check(agent, map[string]int{"git": 1})
	wantCode(t, setAccess(h, "git", ptr(groups("ar:ops")), "beta"), "ok")
	wantCode(t, get(agent, "git.beta"), "ok")
	check(agent, map[string]int{"git": 2})

	// No section means no server: an empty list, and a missing one with a call token.
	for _, sections := range [][]string{{}, nil} {
		p := callToken(sections, "ar:ops", "nobody")
		for _, ref := range []string{"git.alpha", "wiki.alpha", "other.alpha"} {
			wantCode(t, get(p, ref), "not_found")
		}
		check(p, map[string]int{})
	}
	// An agent administers nothing.
	_, err := app.ListAllServers(ctx, h.deps, agent)
	wantCode(t, err, "forbidden")

	// An older replica can switch an open server to personal credentials and keep the flag.
	before := h.servers.rows["git"]
	switched := before
	switched.Auth = authPAT
	h.servers.rows["git"] = switched
	wantCode(t, get(agent, "git.alpha"), "not_found")
	check(agent, map[string]int{})
	h.servers.rows["git"] = before

	// Disabling and closing take effect on the next call.
	wantCode(t, app.SetStatus(ctx, h.deps, app.SetStatusCommand{Principal: admin, Slug: "git", Status: domain.StatusDisabled}), "ok")
	wantCode(t, get(agent, "git.alpha"), "not_found")
	check(agent, map[string]int{})
	wantCode(t, app.SetStatus(ctx, h.deps, app.SetStatusCommand{Principal: admin, Slug: "git", Status: domain.StatusActive}), "ok")
	wantCode(t, get(agent, "git.alpha"), "ok")
	_, err = app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin, Slug: "git", Fields: fields(
		func(f *app.ServerFields) { f.OpenToEcosystem = ptr(false) })})
	wantCode(t, err, "ok")
	wantCode(t, get(agent, "git.alpha"), "not_found")
	check(agent, map[string]int{})
}

// onBehalf is an agent acting for a person; the role is admin to show that it is not applied.
func onBehalf(sections []string, userID string, groups ...string) identity.Principal {
	p := callToken(sections, groups...)
	p.UserID, p.OnBehalf = userID, &identity.OnBehalf{AgentAccountID: "u-agent", AgentID: "agent", Delegation: "d"}
	return p
}

func TestListServersOnBehalfSeesOnlyThePersonsServers(t *testing.T) {
	h := newHarness()
	for slug, access := range map[string]domain.Access{"mine": groups("eng"), "named": people(nil, alice), "theirs": groups("ops")} {
		h.people.known[alice] = true
		h.mustCreate(t, slug, nil, func(f *app.ServerFields) { f.Access, f.OpenToEcosystem = access, ptr(true) })
	}
	scope := []string{"mine", "named", "theirs"}
	slugs := func(p identity.Principal) []string {
		t.Helper()
		list, err := app.ListServersFor(ctx, h.deps, p)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, s := range list {
			out = append(out, s.Slug)
		}
		return out
	}
	equalStrings(t, slugs(onBehalf(scope, alice, "eng")), []string{"mine", "named"})
	// A person the directory owns is matched by groups only.
	owned := onBehalf(scope, alice, "eng")
	owned.ProviderOwned = true
	equalStrings(t, slugs(owned), []string{"mine"})
	equalStrings(t, slugs(callToken(scope)), []string{"mine", "named", "theirs"})
}

// A call on behalf of a person resolves a tool only of a server that is in the person's access and in
// the token's scope; anything else is the missing tool. The administrator's role is not applied.
func TestGetToolForOnBehalf(t *testing.T) {
	h := newHarness()
	for slug, access := range map[string]domain.Access{"mine": groups("eng"), "unscoped": groups("eng"), "theirs": groups("ops")} {
		h.mustCreate(t, slug, nil, func(f *app.ServerFields) { f.Access, f.OpenToEcosystem = access, ptr(true) })
		h.mustApply(t, slug, snap("alpha"))
	}
	// onBehalf carries the admin role: "theirs" staying closed shows it is judged as a member.
	p := onBehalf([]string{"mine", "theirs"}, alice, "eng")
	_, err := app.GetToolFor(ctx, h.deps, p, "mine.alpha")
	wantCode(t, err, "ok")
	for _, slug := range []string{"theirs", "unscoped"} {
		_, err := app.GetToolFor(ctx, h.deps, p, slug+".alpha")
		wantError(t, err, "not_found", `tool "`+slug+`.alpha" not found`)
	}
}
