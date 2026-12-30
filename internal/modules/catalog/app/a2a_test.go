package app_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

const (
	agentUUID = "0198f0a2-7b1c-7c3e-9a10-2f4b5c6d7e8f"
	cardFrom  = "https://agent.example.com/.well-known/agent-card.json"
	agentURL  = "https://agent.example.com/a2a"
	otherURL  = "https://elsewhere.example.org/a2a"
)

// fakeAgents is the registry's card of one agent.
type fakeAgents struct {
	doc   app.AgentCardDocument
	err   error
	asked []string
}

func (a *fakeAgents) AgentCard(_ context.Context, agentID string) (app.AgentCardDocument, error) {
	a.asked = append(a.asked, agentID)
	return a.doc, a.err
}

type fakeBridge struct {
	published [][]app.BridgeNeed
	err       error
}

func (b *fakeBridge) PublishBridgeNeeds(_ context.Context, needs []app.BridgeNeed) error {
	b.published = append(b.published, needs)
	return b.err
}

func agentCard(url, protocol string, skills ...string) []byte {
	list := []string{}
	for _, s := range skills {
		list = append(list, fmt.Sprintf(`{"id":%q,"name":"Skill %s","description":"does it"}`, s, s))
	}
	return fmt.Appendf(nil, `{"name":"Extractor","supportedInterfaces":[{"url":%q,"protocolBinding":"JSONRPC","protocolVersion":%q}],"skills":[%s]}`,
		url, protocol, strings.Join(list, ","))
}

func a2aHarness() (*harness, *fakeAgents) {
	h := newHarness()
	agents := &fakeAgents{doc: app.AgentCardDocument{Card: agentCard(agentURL, "1.0", "extract"), CardURL: cardFrom, AcceptsDelegated: true}}
	h.deps.Agents = agents
	return h, agents
}

func a2aFields(f *app.ServerFields) {
	f.Name, f.URL, f.Kind, f.AgentID, f.Access = "Extractor", "", domain.KindA2A, agentUUID, groups("dev")
}

func (h *harness) sync(slug string) error {
	_, err := app.SyncServer(ctx, h.deps, app.SyncCommand{Principal: &admin, Slug: slug})
	return err
}

// synced creates the a2a server "ext" and synchronises it.
func synced(t *testing.T) (*harness, *fakeAgents) {
	t.Helper()
	h, agents := a2aHarness()
	h.mustCreate(t, "ext", nil, a2aFields)
	if err := h.sync("ext"); err != nil {
		t.Fatal(err)
	}
	h.clean()
	return h, agents
}

func toolNames(t *testing.T, h *harness, slug string) []string {
	t.Helper()
	tools, err := h.tools.ListByServer(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, tool := range tools {
		if !tool.IsRemoved() {
			out = append(out, tool.Name())
		}
	}
	return out
}

func TestCreateA2AServerEmitsBridgeNeeds(t *testing.T) {
	h, _ := a2aHarness()
	view, err := app.CreateServer(ctx, h.deps, createCmd("ext", nil, a2aFields))
	if err != nil {
		t.Fatal(err)
	}
	if view.Kind != domain.KindA2A || view.AgentID != agentUUID || view.URL != "" {
		t.Fatalf("%+v", view)
	}
	if !slices.Contains(h.eventTypes(), domain.EventBridgeNeedsChanged) {
		t.Fatalf("events %v", h.eventTypes())
	}
}

// The address of an a2a server is the card's: not even the administrator who creates it names one.
func TestCreateA2AServerWithAnAddressIsRefused(t *testing.T) {
	h, _ := a2aHarness()
	_, err := app.CreateServer(ctx, h.deps, createCmd("ext", nil, a2aFields, func(f *app.ServerFields) { f.URL = agentURL }))
	wantError(t, err, app.CodeInvalidRequest, "url: the address of an a2a server comes from the agent card")
	_, err = app.CreateServer(ctx, h.deps, createCmd("ext", nil, a2aFields, func(f *app.ServerFields) { f.Kind, f.URL = "grpc", agentURL }))
	wantError(t, err, app.CodeInvalidRequest, "kind: must be one of mcp, a2a")
}

func TestSyncA2AStoresSkillsAndAddress(t *testing.T) {
	h, agents := a2aHarness()
	h.mustCreate(t, "ext", nil, a2aFields)
	h.clean()
	if err := h.sync("ext"); err != nil {
		t.Fatal(err)
	}
	row := h.servers.row(t, "ext")
	if row.URL != agentURL || row.ProtocolVersion == nil || *row.ProtocolVersion != "1.0" || row.LastSyncError != nil || row.ReviewURL != "" {
		t.Fatalf("%+v", row)
	}
	equalStrings(t, toolNames(t, h, "ext"), []string{"extract"})
	tool, _ := h.tools.row("ext", "extract")
	if string(tool.InputSchema) != domain.A2AToolInputSchema {
		t.Fatalf("schema %s", tool.InputSchema)
	}
	if !slices.Equal(agents.asked, []string{agentUUID}) || slices.Contains(h.journal.all(), "upstream.list") {
		t.Fatalf("asked %v journal %v", agents.asked, h.journal.all())
	}
	equalStrings(t, h.audit.actions(), []string{"server.agent_address", "server.sync"})
	if !slices.Contains(h.eventTypes(), domain.EventBridgeNeedsChanged) {
		t.Fatalf("events %v", h.eventTypes())
	}
	// The same card again changes nothing and writes no edit.
	h.clean()
	if err := h.sync("ext"); err != nil {
		t.Fatal(err)
	}
	equalStrings(t, h.audit.actions(), []string{"server.sync"})
}

func TestSyncA2AKeepsToolsWhenCardUnreadable(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(*fakeAgents)
		want string
	}{
		"unavailable": {func(a *fakeAgents) { a.err = fmt.Errorf("%w: 500", app.ErrAgentCardUnavailable) }, "the agent card cannot be read"},
		"no card":     {func(a *fakeAgents) { a.doc.Card = []byte("{") }, "the agent card is not valid"},
		"userinfo": {
			func(a *fakeAgents) { a.doc.Card = agentCard("https://u:p@agent.example.com/a2a", "1.0", "other") },
			"the agent card's address is not allowed",
		},
		"plain http": {
			func(a *fakeAgents) { a.doc.Card = agentCard("http://agent.example.com/a2a", "1.0", "other") },
			"the agent card's address must use https",
		},
		"no delegation": {func(a *fakeAgents) { a.doc.AcceptsDelegated = false }, "the agent does not accept calls on behalf of a person"},
		"bridge":        {func(a *fakeAgents) { a.err = app.ErrBridgeNotReady }, "the bridge is not ready in the agents registry"},
	} {
		h, agents := synced(t)
		c.set(agents)
		err := h.sync("ext")
		wantError(t, err, domain.CodeSyncFailed, c.want)
		row := h.servers.row(t, "ext")
		if row.URL != agentURL || *row.ProtocolVersion != "1.0" || row.LastSyncError == nil || *row.LastSyncError != c.want {
			t.Fatalf("%s: %+v", name, row)
		}
		equalStrings(t, toolNames(t, h, "ext"), []string{"extract"})
	}
}

// An address on another host waits for the administrator: nothing of that card takes effect.
func TestSyncA2AHoldsAMovedAddress(t *testing.T) {
	h, agents := synced(t)
	agents.doc.Card = agentCard(otherURL, "0.3", "other")
	wantError(t, h.sync("ext"), domain.CodeSyncFailed, "the agent's address waits for an administrator's approval")
	row := h.servers.row(t, "ext")
	if row.URL != agentURL || *row.ProtocolVersion != "1.0" || row.ReviewURL != otherURL || row.ReviewProtocol != "0.3" {
		t.Fatalf("%+v", row)
	}
	equalStrings(t, toolNames(t, h, "ext"), []string{"extract"})
	equalStrings(t, h.audit.actions(), []string{"server.agent_address", "server.sync"})
	view, err := app.GetServer(ctx, h.deps, admin, "ext")
	if err != nil || view.ReviewURL != otherURL || view.URL != agentURL {
		t.Fatalf("%v %+v", err, view)
	}
	if list, _ := app.ListServersFor(ctx, h.deps, member("dev")); len(list) != 0 {
		t.Fatalf("usable while held: %v", list)
	}
	// The card returns to the address in effect: the wait ends.
	agents.doc.Card = agentCard(agentURL, "1.0", "extract")
	if err := h.sync("ext"); err != nil {
		t.Fatal(err)
	}
	if row := h.servers.row(t, "ext"); row.ReviewURL != "" || row.LastSyncError != nil {
		t.Fatalf("%+v", row)
	}
}

func TestSyncA2AAllowedHostTakesEffect(t *testing.T) {
	h, agents := synced(t)
	allowed, err := kernel.ParseAgentHosts("pilot-extractor:8000")
	if err != nil {
		t.Fatal(err)
	}
	h.deps.AgentHosts = allowed
	agents.doc.Card = agentCard("http://pilot-extractor:8000/a2a", "1.0", "extract")
	if err := h.sync("ext"); err != nil {
		t.Fatal(err)
	}
	if row := h.servers.row(t, "ext"); row.URL != "http://pilot-extractor:8000/a2a" {
		t.Fatalf("%+v", row)
	}
}

func TestSyncA2AOtherFailures(t *testing.T) {
	h, agents := synced(t)
	agents.err = errors.New("boom")
	if err := h.sync("ext"); err == nil || code(err) == domain.CodeSyncFailed {
		t.Fatalf("an unexpected failure is not the agent's: %v", err)
	}
	// Without the port nothing can be read: the same as a bridge that is not ready.
	h.deps.Agents = nil
	wantError(t, h.sync("ext"), domain.CodeSyncFailed, "the bridge is not ready in the agents registry")
}

// Ids that cannot name a tool are counted in the log, never quoted.
func TestSyncA2ASkipsIdsAndLogsOnlyTheirCount(t *testing.T) {
	h, agents := a2aHarness()
	logs := &recordingLogger{}
	h.deps.Logger = logs
	agents.doc.Card = agentCard(agentURL, "1.0", "extract", "bad id")
	h.mustCreate(t, "ext", nil, a2aFields)
	if err := h.sync("ext"); err != nil {
		t.Fatal(err)
	}
	equalStrings(t, toolNames(t, h, "ext"), []string{"extract"})
	if text := fmt.Sprint(logs.warns); !strings.Contains(text, "count 1") || strings.Contains(text, "bad id") {
		t.Fatalf("%s", text)
	}
}

func TestApproveAgentAddress(t *testing.T) {
	h, agents := synced(t)
	agents.doc.Card = agentCard(otherURL, "0.3", "extract", "more")
	_ = h.sync("ext")
	h.clean()
	cmd := app.ApproveAgentAddressCommand{Principal: member("dev"), Slug: "ext", URL: otherURL}
	_, err := app.ApproveAgentAddress(ctx, h.deps, cmd)
	wantCode(t, err, domain.CodeForbidden)
	cmd.Principal, cmd.URL = admin, "https://not-the-one.example.org/"
	_, err = app.ApproveAgentAddress(ctx, h.deps, cmd)
	wantError(t, err, domain.CodeInvalidServer, "this address does not wait for review")
	equalStrings(t, h.audit.actions(), []string{})
	cmd.URL = otherURL
	view, err := app.ApproveAgentAddress(ctx, h.deps, cmd)
	if err != nil {
		t.Fatal(err)
	}
	row := h.servers.row(t, "ext")
	if row.URL != otherURL || *row.ProtocolVersion != "0.3" || row.ReviewURL != "" || view.URL != otherURL || view.ReviewURL != "" {
		t.Fatalf("%+v %+v", row, view)
	}
	// The approval is followed by a synchronisation, which brings the card's tools.
	equalStrings(t, h.audit.actions(), []string{"server.agent_address_approve", "server.sync"})
	equalStrings(t, toolNames(t, h, "ext"), []string{"extract", "more"})
	if view.LastSyncError != nil || view.ToolCount != 2 {
		t.Fatalf("%+v", view)
	}
	_, err = app.ApproveAgentAddress(ctx, h.deps, app.ApproveAgentAddressCommand{Principal: admin, Slug: "none", URL: otherURL})
	wantCode(t, err, domain.CodeNotFound)
}

func TestUpdateA2AServerKeepsTheAddress(t *testing.T) {
	h, _ := synced(t)
	update := func(mut ...func(*app.ServerFields)) error {
		f := fields(append([]func(*app.ServerFields){a2aFields}, mut...)...)
		_, err := app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin, Slug: "ext", Fields: f})
		return err
	}
	// The whole server sent back, and a body without the address, kind or agent.
	for _, mut := range []func(*app.ServerFields){
		func(f *app.ServerFields) { f.URL = agentURL },
		func(*app.ServerFields) {},
		func(f *app.ServerFields) { f.URL, f.Kind, f.AgentID = agentURL, "", "" },
	} {
		if err := update(mut); err != nil {
			t.Fatal(err)
		}
	}
	wantCode(t, update(func(f *app.ServerFields) { f.URL = otherURL }), domain.CodeInvalidServer)
	wantCode(t, update(func(f *app.ServerFields) { f.AgentID = "0198f0a2-7b1c-7c3e-9a10-000000000000" }), domain.CodeInvalidServer)
	if row := h.servers.row(t, "ext"); row.URL != agentURL || *row.ProtocolVersion != "1.0" {
		t.Fatalf("%+v", row)
	}
}

func TestPublishBridgeNeedsLeavesHiddenTools(t *testing.T) {
	h, agents := a2aHarness()
	agents.doc.Card = agentCard(agentURL, "1.0", "extract", "secret")
	h.mustCreate(t, "ext", nil, a2aFields)
	if err := h.sync("ext"); err != nil {
		t.Fatal(err)
	}
	// Not a need: a server without a visible tool, and one that is no agent.
	h.mustCreate(t, "empty", nil, a2aFields)
	h.mustCreate(t, "gitea", nil)
	h.mustApply(t, "gitea", snap("a"))
	h.clean()
	if err := app.SetToolHidden(ctx, h.deps, app.SetToolHiddenCommand{Principal: admin, Ref: "ext.secret", Hidden: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.eventTypes(), domain.EventBridgeNeedsChanged) {
		t.Fatalf("hiding a skill changes the need: %v", h.eventTypes())
	}
	// Without a bridge nothing is published.
	if err := app.PublishBridgeNeeds(ctx, h.deps); err != nil {
		t.Fatal(err)
	}
	bridge := &fakeBridge{}
	h.deps.Bridge = bridge
	// A disabled server stays in the card: enabling it must not wait for a new approval.
	if err := app.SetStatus(ctx, h.deps, app.SetStatusCommand{Principal: admin, Slug: "ext", Status: domain.StatusDisabled}); err != nil {
		t.Fatal(err)
	}
	if err := app.PublishBridgeNeeds(ctx, h.deps); err != nil {
		t.Fatal(err)
	}
	want := [][]app.BridgeNeed{{{Server: "ext", ServerName: "Extractor", AgentID: agentUUID, Skills: []string{"extract"}}}}
	if !reflect.DeepEqual(bridge.published, want) {
		t.Fatalf("%+v", bridge.published)
	}
	bridge.err = errors.New("down")
	if err := app.PublishBridgeNeeds(ctx, h.deps); err == nil {
		t.Fatal("a failure must be retried")
	}
}

// ruled is a synchronised a2a server and an mcp server of the group dev, each with the tools open
// and narrow, the latter narrowed to the group ops.
func ruled(t *testing.T) *harness {
	t.Helper()
	h, agents := a2aHarness()
	agents.doc.Card = agentCard(agentURL, "1.0", "open", "narrow")
	h.mustCreate(t, "ext", nil, a2aFields)
	if err := h.sync("ext"); err != nil {
		t.Fatal(err)
	}
	h.mustCreate(t, "gitea", nil, func(f *app.ServerFields) { f.Access = groups("dev") })
	h.mustApply(t, "gitea", snap("open"), snap("narrow"))
	for _, server := range []string{"ext", "gitea"} {
		rule := groups("ops")
		if err := app.SetToolsAccess(ctx, h.deps, app.SetToolsAccessCommand{Principal: admin, Server: server, Tools: []string{"narrow"}, Access: &rule}); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// An administrator in the server's group and outside a tool's rule passes the rule of an mcp
// server and not that of an a2a server.
func TestA2AToolRulesJudgeAnAdminAsAMember(t *testing.T) {
	h := ruled(t)
	p := admin
	p.Groups = []string{"dev"}

	list, err := app.ListServersFor(ctx, h.deps, p)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %+v", err, list)
	}
	ext, gitea := list[0], list[1]
	if ext.ToolCount != 1 || !slices.Equal(ext.DeniedRefs, []string{"ext.narrow"}) || gitea.ToolCount != 2 || len(gitea.DeniedRefs) != 0 {
		t.Fatalf("servers %+v", list)
	}
	entries, err := app.ListCatalogFor(ctx, h.deps, p)
	if err != nil {
		t.Fatal(err)
	}
	refs := []string{}
	for _, e := range entries {
		for _, tool := range e.Tools {
			refs = append(refs, tool.Ref)
		}
	}
	equalStrings(t, refs, []string{"ext.open", "gitea.narrow", "gitea.open"})
	_, err = app.GetToolFor(ctx, h.deps, p, "ext.narrow")
	wantCode(t, err, domain.CodeNotFound)
	if _, err := app.GetToolFor(ctx, h.deps, p, "gitea.narrow"); err != nil {
		t.Fatal(err)
	}
	target, ok, err := app.A2ATargetFor(ctx, h.deps, p, "ext")
	if err != nil || !ok || !slices.Equal(target.Skills, []string{"open"}) {
		t.Fatalf("%v %v %+v", ok, err, target)
	}
}

func TestA2ATargetForMemberRule(t *testing.T) {
	h := ruled(t)
	target, ok, err := app.A2ATargetFor(ctx, h.deps, member("dev", "ops"), "ext")
	want := app.A2ATarget{Server: "ext", ServerName: "Extractor", AgentID: agentUUID, Skills: []string{"narrow", "open"}}
	if err != nil || !ok || !reflect.DeepEqual(target, want) {
		t.Fatalf("%v %v %+v", ok, err, target)
	}
	refused := func(p app.Principal, slug string) {
		t.Helper()
		if target, ok, err := app.A2ATargetFor(ctx, h.deps, p, slug); err != nil || ok {
			t.Fatalf("%s: %v %v %+v", slug, ok, err, target)
		}
	}
	refused(admin, "ext") // an administrator outside the server's groups
	refused(member(), "ext")
	refused(member("dev"), "gitea")
	refused(member("dev"), "none")
	for _, name := range []string{"open"} {
		if err := app.SetToolHidden(ctx, h.deps, app.SetToolHiddenCommand{Principal: admin, Ref: "ext." + name, Hidden: true}); err != nil {
			t.Fatal(err)
		}
	}
	refused(member("dev"), "ext") // no skill left to delegate
}

func TestServerCallTargetOfAnA2AServerCarriesOnlyTheAddressInEffect(t *testing.T) {
	h, agents := synced(t)
	agents.doc.Card = agentCard(otherURL, "0.3", "extract")
	_ = h.sync("ext")
	got, err := app.GetServerForUpstream(ctx, h.deps, "ext")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != domain.KindA2A || got.AgentID != agentUUID || got.URL != agentURL || got.Protocol != "1.0" {
		t.Fatalf("%+v", got)
	}
}

// An agent has no MCP stream to follow, whatever its row says.
func TestWatchSkipsA2A(t *testing.T) {
	h := newWatchHarness(t, "ext")
	h.servers.setRow("ext", func(st *domain.ServerState) { st.Kind, st.AgentID = domain.KindA2A, agentUUID })
	h.run(t)
	h.watcher.none(t)
	if err := h.stop(); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
