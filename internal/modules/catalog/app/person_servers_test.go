package app_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// peopleServers is seeded (gitea open to all with two tools, priv for dev with one) plus shared (for
// dev, ops and alice by name, with two tools, one of them for ops only) and off (disabled, open to
// all, with one tool).
func peopleServers(t *testing.T) *harness {
	t.Helper()
	h := seeded(t)
	h.people.known[alice] = true
	h.mustCreate(t, "shared", nil, func(f *app.ServerFields) { f.Name, f.Access = "Shared", people([]string{"dev", "ops"}, alice) })
	h.mustCreate(t, "off", nil)
	h.mustApply(t, "shared", snap("read"), snap("write"))
	h.mustApply(t, "off", snap("list"))
	wantCode(t, app.SetStatus(ctx, h.deps, app.SetStatusCommand{Principal: admin, Slug: "off", Status: domain.StatusDisabled}), "ok")
	wantCode(t, setAccess(h, "shared", ptr(groups("ops")), "write"), "ok")
	return h
}

func (h *harness) serversOf(t *testing.T, p identity.Principal) map[string]app.PersonServerView {
	t.Helper()
	h.people.subjects = map[string]identity.Principal{p.UserID: p}
	views, err := app.ServersOf(ctx, h.deps, admin, p.UserID)
	if err != nil {
		t.Fatal(err)
	}
	out, slugs := map[string]app.PersonServerView{}, []string{}
	for _, v := range views {
		out[v.Slug] = v
		slugs = append(slugs, v.Slug)
	}
	equalStrings(t, slugs, []string{"gitea", "off", "priv", "shared"})
	return out
}

func TestServersOfRefusals(t *testing.T) {
	h := peopleServers(t)
	h.people.err = errors.New("boom")
	_, err := app.ServersOf(ctx, h.deps, member("dev"), alice)
	wantError(t, err, "forbidden", "administrators only")
	if len(h.people.subjectAsked) != 0 {
		t.Fatalf("a member's request read a person: %v", h.people.subjectAsked)
	}
	if _, err := app.ServersOf(ctx, h.deps, admin, alice); !errors.Is(err, h.people.err) {
		t.Fatalf("unreadable people: %v", err)
	}
	h.people.err = nil
	_, err = app.ServersOf(ctx, h.deps, admin, ghost)
	wantError(t, err, "not_found", "user not found")
	equalStrings(t, h.people.subjectAsked, []string{"admin-1>" + alice, "admin-1>" + ghost})
	h.people.subjects = map[string]identity.Principal{alice: person(alice)}
	h.tools.failRules = errors.New("no rules")
	if _, err := app.ServersOf(ctx, h.deps, admin, alice); !errors.Is(err, h.tools.failRules) {
		t.Fatalf("unreadable rules: %v", err)
	}
}

func TestServersOfSaysWhy(t *testing.T) {
	h := peopleServers(t)
	reason := func(k kernel.AccessReasonKind) kernel.AccessReason { return kernel.AccessReason{Kind: k} }
	group := func(g string) kernel.AccessReason {
		return kernel.AccessReason{Kind: kernel.ReasonGroup, Group: g}
	}
	type want struct {
		allowed          bool
		reasons          []kernel.AccessReason
		tools, toolCount int
	}
	owned := person(alice)
	owned.ProviderOwned = true
	everyone, isAdmin := reason(kernel.ReasonEveryone), reason(kernel.ReasonAdmin)
	for _, c := range []struct {
		name   string
		p      identity.Principal
		server string
		want   want
	}{
		{"an admin outside the groups", admin2, "shared", want{true, []kernel.AccessReason{isAdmin}, 2, 2}},
		{"an admin and a disabled server", admin2, "off", want{false, []kernel.AccessReason{isAdmin, everyone}, 0, 1}},
		{"open to everyone", person(bob), "gitea", want{true, []kernel.AccessReason{everyone}, 2, 2}},
		{"a disabled server", person(bob), "off", want{false, []kernel.AccessReason{everyone}, 0, 1}},
		{"two groups, and the rule lets one in", person(bob, "ops", "dev"), "shared", want{true, []kernel.AccessReason{group("ops"), group("dev")}, 2, 2}},
		{"a tool's rule narrows what is theirs", person(bob, "dev"), "shared", want{true, []kernel.AccessReason{group("dev")}, 1, 2}},
		{"named", person(alice), "shared", want{true, []kernel.AccessReason{reason(kernel.ReasonNamed)}, 1, 2}},
		{"named, but the provider owns them", owned, "shared", want{false, nil, 0, 2}},
		{"in none of the groups", person(bob, "qa"), "priv", want{false, nil, 0, 1}},
	} {
		v := h.serversOf(t, c.p)[c.server]
		if got := (want{v.Allowed, v.Reasons, v.Tools, v.ToolCount}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	v := h.serversOf(t, person(bob))["shared"]
	if v.Name != "Shared" || v.Status != domain.StatusActive || !v.Access.Equal(people([]string{"dev", "ops"}, alice)) {
		t.Errorf("the server: %+v", v)
	}
	if v := h.serversOf(t, person(bob))["off"]; v.Status != domain.StatusDisabled {
		t.Errorf("a disabled server: %+v", v)
	}
}

// What an administrator is told equals what the person's own agents get from list_servers.
func TestServersOfAgreesWithListServersFor(t *testing.T) {
	h := peopleServers(t)
	wantCode(t, setHidden(h, "gitea", true, "list"), "ok")
	owned := person(alice, "dev")
	owned.ProviderOwned = true
	for _, p := range []identity.Principal{admin2, person(alice), person(bob), person(bob, "dev"), person(bob, "ops"), owned} {
		own, err := app.ListServersFor(ctx, h.deps, p)
		if err != nil {
			t.Fatal(err)
		}
		mine := map[string]int{}
		for _, s := range own {
			mine[s.Slug] = s.ToolCount
		}
		for slug, v := range h.serversOf(t, p) {
			tools, listed := mine[slug]
			if v.Allowed != listed || v.Tools != tools {
				t.Errorf("%+v, %s: allowed %v with %d tools, their own list: %v with %d", p, slug, v.Allowed, v.Tools, listed, tools)
			}
		}
	}
}
