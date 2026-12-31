package domain_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

const agentID = "0198f0a2-7b1c-7c3e-9a10-2f4b5c6d7e8f"

func a2aParams() domain.NewServerParams {
	return domain.NewServerParams{
		Slug: "extractor", Name: "Extractor", Kind: domain.KindA2A, AgentID: agentID,
		Auth:   domain.AuthMode{Kind: domain.AuthNone},
		Access: domain.Access{Kind: domain.AccessGroups, Groups: []string{"dev"}},
		Now:    t0,
	}
}

// newA2A is a synchronised a2a server.
func newA2A(t *testing.T) *domain.Server {
	t.Helper()
	s, err := domain.NewServer(a2aParams())
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.ApplyAgentCard(endpoint, "1.0", cardURL, kernel.AgentHosts{}, t1), "")
	s.PullEvents()
	return s
}

func TestNewA2AServerValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*domain.NewServerParams)
		code   string
		msg    string
	}{
		{"groups", func(*domain.NewServerParams) {}, "", ""},
		{"named people", func(p *domain.NewServerParams) {
			p.Access = domain.Access{Kind: domain.AccessGroups, Users: []string{agentID}}
		}, "", ""},
		{"access all", func(p *domain.NewServerParams) { p.Access = domain.Access{Kind: domain.AccessAll} }, domain.CodeInvalidServer, "an a2a server is open to groups only"},
		{"ecosystem", func(p *domain.NewServerParams) { p.OpenToEcosystem = true }, domain.CodeInvalidServer, "an a2a server cannot be open to the ecosystem"},
		{"shared secret", func(p *domain.NewServerParams) {
			p.Auth = domain.AuthMode{Kind: domain.AuthSharedSecret, Header: "Authorization", Template: "Bearer {secret}"}
		}, domain.CodeInvalidServer, "an a2a server takes no authentication settings"},
		{"no agent id", func(p *domain.NewServerParams) { p.AgentID = "" }, domain.CodeInvalidServer, "agent id must be a UUID"},
		{"bad agent id", func(p *domain.NewServerParams) { p.AgentID = "extractor" }, domain.CodeInvalidServer, "agent id must be a UUID"},
		{"upper case agent id", func(p *domain.NewServerParams) { p.AgentID = strings.ToUpper(agentID) }, domain.CodeInvalidServer, "agent id must be a UUID"},
		{"bad url", func(p *domain.NewServerParams) { p.URL = "ftp://x" }, domain.CodeInvalidServer, "upstream URL must be a valid http(s) URL"},
		{"unknown kind", func(p *domain.NewServerParams) { p.Kind = "grpc" }, domain.CodeInvalidServer, "server kind must be mcp or a2a"},
		// The web contract's z.uuid() checks the version and the variant: one server it refuses breaks the whole list.
		{"agent id of no uuid version", func(p *domain.NewServerParams) { p.AgentID = "0198f0a2-7b1c-0c3e-9a10-2f4b5c6d7e8f" }, domain.CodeInvalidServer, "agent id must be a UUID"},
		{"agent id of no uuid variant", func(p *domain.NewServerParams) { p.AgentID = "11111111-1111-1111-1111-111111111111" }, domain.CodeInvalidServer, "agent id must be a UUID"},
		{"mcp with an agent", func(p *domain.NewServerParams) { p.Kind, p.URL = domain.KindMCP, "https://x.example.com" }, domain.CodeInvalidServer, "only an a2a server names an agent"},
		{"mcp without url", func(p *domain.NewServerParams) { p.Kind, p.AgentID = "", "" }, domain.CodeInvalidServer, "upstream URL must be a valid http(s) URL"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := a2aParams()
			c.mutate(&p)
			s, err := domain.NewServer(p)
			if c.code != "" {
				wantMsg(t, err, c.code, c.msg)
				return
			}
			wantCode(t, err, "")
			if s.Kind() != domain.KindA2A || s.AgentID() != agentID || s.URL() != "" {
				t.Fatalf("kind %q agent %q url %q", s.Kind(), s.AgentID(), s.URL())
			}
		})
	}
}

func TestMCPServerKind(t *testing.T) {
	for _, s := range []*domain.Server{newServer(t), domain.RehydrateServer(domain.ServerState{Slug: "old"})} {
		if s.Kind() != domain.KindMCP || s.AgentID() != "" {
			t.Fatalf("kind %q agent %q", s.Kind(), s.AgentID())
		}
	}
}

func TestA2AEditCannotMoveAddress(t *testing.T) {
	const msg = "the address of an a2a server comes from the agent card"
	for name, c := range map[string]domain.Changes{
		"url":       {URL: domain.Some("https://evil.example.com/a2a")},
		"empty url": {URL: domain.Some("")},
		"kind":      {Kind: domain.Some(domain.KindMCP)},
		"agent":     {AgentID: domain.Some("0198f0a2-7b1c-7c3e-9a10-000000000000")},
		"no agent":  {AgentID: domain.Some("")},
	} {
		s := newA2A(t)
		_, err := s.Update(c, t2)
		wantMsg(t, err, domain.CodeInvalidServer, msg)
		if s.URL() != "https://agent.example.com/a2a" || len(s.PullEvents()) != 0 {
			t.Fatalf("%s: the server changed", name)
		}
	}
	// The whole server as read, sent back with an edit.
	s := newA2A(t)
	_, err := s.Update(domain.Changes{
		URL: domain.Some("https://agent.example.com/a2a"), Kind: domain.Some(domain.KindA2A), AgentID: domain.Some(agentID),
		Name: domain.Some("Reader"),
	}, t2)
	wantCode(t, err, "")
	if s.Name() != "Reader" || s.ProtocolVersion() == nil || *s.ProtocolVersion() != "1.0" {
		t.Fatal("the edit was not applied, or lost the protocol")
	}
	// Not synchronised yet: the empty address is the same address.
	unsynced, err := domain.NewServer(a2aParams())
	wantCode(t, err, "")
	_, err = unsynced.Update(domain.Changes{URL: domain.Some(""), Kind: domain.Some(domain.KindA2A), AgentID: domain.Some(agentID)}, t2)
	wantCode(t, err, "")
	// The rules of an a2a server hold on an edit too.
	_, err = s.Update(domain.Changes{Access: domain.Some(domain.Access{Kind: domain.AccessAll})}, t2)
	wantMsg(t, err, domain.CodeInvalidServer, "an a2a server is open to groups only")
}

func TestKindCannotBeChanged(t *testing.T) {
	s := newServer(t)
	_, err := s.Update(domain.Changes{Kind: domain.Some(domain.KindA2A)}, t2)
	wantMsg(t, err, domain.CodeInvalidServer, "the kind of a server cannot be changed")
	_, err = s.Update(domain.Changes{AgentID: domain.Some(agentID)}, t2)
	wantMsg(t, err, domain.CodeInvalidServer, "only an a2a server names an agent")
	// What the server is, sent back.
	_, err = s.Update(domain.Changes{Kind: domain.Some(domain.KindMCP), AgentID: domain.Some("")}, t2)
	wantCode(t, err, "")
}

func TestApplyAgentCardRecordsChangeOnce(t *testing.T) {
	apply := func(s *domain.Server, protocol string, at time.Time) {
		t.Helper()
		wantCode(t, s.ApplyAgentCard(endpoint, protocol, cardURL, kernel.AgentHosts{}, at), "")
	}
	s := unsynced(t)
	apply(s, "1.0", t1)
	if s.URL() != endpoint || *s.ProtocolVersion() != "1.0" || !s.UpdatedAt().Equal(t1) {
		t.Fatal("not applied")
	}
	if got := s.PullEvents(); !reflect.DeepEqual(got, []kernel.Event{serverChangedEvent("extractor")}) {
		t.Fatalf("%#v", got)
	}
	apply(s, "1.0", t2)
	if len(s.PullEvents()) != 0 || !s.UpdatedAt().Equal(t1) {
		t.Fatal("the same card is no change")
	}
	apply(s, "0.3", t2)
	if len(s.PullEvents()) != 1 || *s.ProtocolVersion() != "0.3" {
		t.Fatal("a new protocol is a change")
	}
	mcp := newServer(t)
	mcp.PullEvents()
	apply(mcp, "1.0", t2)
	if mcp.URL() != "https://mcp.example.com/gitea" || len(mcp.PullEvents()) != 0 {
		t.Fatal("an mcp server has no agent card")
	}
}

func TestA2AAdminIsJudgedAsMember(t *testing.T) {
	s := newA2A(t)
	for _, c := range []struct {
		actor domain.Actor
		want  bool
	}{
		{domain.Actor{Role: domain.RoleAdmin}, false},
		{domain.Actor{Role: domain.RoleAdmin, Groups: []string{"dev"}}, true},
		{domain.Actor{Role: domain.RoleMember, Groups: []string{"dev"}}, true},
		{domain.Actor{Role: domain.RoleMember}, false},
	} {
		if got := s.CanBeUsedBy(c.actor); got != c.want {
			t.Errorf("%+v: got %v", c.actor, got)
		}
		if domain.IsAdmin(s.ActorFor(c.actor)) {
			t.Errorf("%+v stays an admin", c.actor)
		}
	}
	admin := domain.Actor{Role: domain.RoleAdmin, UserID: "u"}
	if got := newServer(t).ActorFor(admin); !reflect.DeepEqual(got, admin) {
		t.Errorf("an mcp server changed the actor: %+v", got)
	}
}

func TestA2AClosedToEcosystemAgents(t *testing.T) {
	// Stored as open: a replica of the previous release knows nothing of the kind.
	s := domain.RehydrateServer(domain.ServerState{
		Slug: "extractor", Kind: domain.KindA2A, URL: "https://agent.example.com/a2a", Status: domain.StatusActive,
		Auth: domain.AuthMode{Kind: domain.AuthNone}, OpenToEcosystem: true,
		Access: domain.Access{Kind: domain.AccessGroups, Groups: []string{"dev"}},
	})
	for _, onBehalf := range []bool{false, true} {
		actor := domain.Actor{Role: domain.RoleMember, Groups: []string{"dev"}, Ecosystem: &domain.EcosystemScope{Sections: []string{"extractor"}, OnBehalf: onBehalf}}
		if s.CanBeUsedBy(actor) {
			t.Errorf("on behalf %v: an agent may use it", onBehalf)
		}
	}
}

func TestA2AStoredAsOpenToAllIsUsableByNobody(t *testing.T) {
	s := domain.RehydrateServer(domain.ServerState{
		Slug: "extractor", Kind: domain.KindA2A, URL: "https://agent.example.com/a2a", Status: domain.StatusActive,
		Access: domain.Access{Kind: domain.AccessAll},
	})
	if s.CanBeUsedBy(domain.Actor{Role: domain.RoleMember, Groups: []string{"dev"}}) {
		t.Fatal("an a2a server is open to groups only")
	}
}

func TestA2AUnsyncedIsNotUsable(t *testing.T) {
	s, err := domain.NewServer(a2aParams())
	wantCode(t, err, "")
	member := domain.Actor{Role: domain.RoleMember, Groups: []string{"dev"}}
	if s.CanBeUsedBy(member) {
		t.Fatal("usable without an address")
	}
	wantCode(t, s.ApplyAgentCard(endpoint, "1.0", cardURL, kernel.AgentHosts{}, t1), "")
	if !s.CanBeUsedBy(member) {
		t.Fatal("not usable after the sync")
	}
	s.SetStatus(domain.StatusDisabled, t2)
	if s.CanBeUsedBy(member) {
		t.Fatal("a disabled server")
	}
}

func parsedCard(t *testing.T, raw string) domain.AgentCard {
	t.Helper()
	c, err := domain.ParseAgentCard([]byte(raw))
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return c
}

func TestParseAgentCardV1(t *testing.T) {
	got := parsedCard(t, `{"name":"Extractor","supportedInterfaces":[
		{"url":"https://a.example.com/grpc","protocolBinding":"GRPC","protocolVersion":"1.0"},
		{"url":"https://a.example.com/old","protocolBinding":"JSONRPC","protocolVersion":"0.3"},
		{"url":"https://a.example.com/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],
		"skills":[{"id":"extract-content","name":"Extract","description":"Reads a page","tags":["x"]},{"id":"other"}]}`)
	want := domain.AgentCard{Name: "Extractor", URL: "https://a.example.com/a2a", Protocol: "1.0", Skills: []domain.AgentSkill{
		{ID: "extract-content", Name: "Extract", Description: "Reads a page"}, {ID: "other"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	only03 := parsedCard(t, `{"supportedInterfaces":[{"url":"https://a.example.com/old","protocolBinding":"JSONRPC","protocolVersion":"0.3"}]}`)
	if only03.Protocol != "0.3" || only03.URL != "https://a.example.com/old" {
		t.Fatalf("%+v", only03)
	}
}

func TestParseAgentCardV03(t *testing.T) {
	for raw, url := range map[string]string{
		`{"protocolVersion":"0.3","url":"https://a.example.com/","preferredTransport":"JSONRPC"}`:                                                                                     "https://a.example.com/",
		`{"protocolVersion":"0.3.0","url":"https://a.example.com/"}`:                                                                                                                  "https://a.example.com/", // JSONRPC is the default transport
		`{"protocolVersion":"0.3","url":"https://a.example.com/grpc","preferredTransport":"GRPC","additionalInterfaces":[{"url":"https://a.example.com/rpc","transport":"JSONRPC"}]}`: "https://a.example.com/rpc",
	} {
		if c := parsedCard(t, raw); c.Protocol != "0.3" || c.URL != url {
			t.Errorf("%s: %+v", raw, c)
		}
	}
}

func TestParseAgentCardWithoutJSONRPCRefused(t *testing.T) {
	const noInterface = "the agent card offers no JSON-RPC interface of A2A 1.0 or 0.3"
	const notACard = "the agent card is not valid"
	for raw, msg := range map[string]string{
		``: notACard, `[]`: notACard, `null`: notACard, `{"skills":{}}`: notACard,
		`{}`: noInterface,
		`{"supportedInterfaces":[{"url":"https://a.example.com","protocolBinding":"GRPC","protocolVersion":"1.0"}]}`:    noInterface,
		`{"supportedInterfaces":[{"url":"https://a.example.com","protocolBinding":"JSONRPC","protocolVersion":"2.0"}]}`: noInterface,
		`{"supportedInterfaces":[{"url":"file:///etc/passwd","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`:    noInterface,
		`{"protocolVersion":"1.0","url":"https://a.example.com","preferredTransport":"JSONRPC"}`:                        noInterface,
		`{"protocolVersion":"0.3","url":"https://a.example.com","preferredTransport":"GRPC"}`:                           noInterface,
		`{"protocolVersion":"0.3","url":"nope"}`: noInterface,
	} {
		_, err := domain.ParseAgentCard([]byte(raw))
		if code, got := errParts(err); code != domain.CodeInvalidServer || got != msg {
			t.Errorf("%q: %s %q", raw, code, got)
		}
	}
}

func TestToolsFromAgentCardSchemaAndSkips(t *testing.T) {
	const schema = `{"type":"object","properties":{"text":{"type":"string","minLength":1,"description":"The request to the agent, in plain language."},"data":{"type":"object","description":"Optional structured input, sent to the agent as a data part."}},"required":["text"],"additionalProperties":false}`
	long := strings.Repeat("a", 128)
	tools, skipped := domain.ToolsFromAgentCard(domain.AgentCard{Skills: []domain.AgentSkill{
		{ID: "extract-content", Name: "Extract", Description: "Reads a page"},
		{ID: "v1.read_all"},
		{ID: long},
		{ID: ""},
		{ID: "-x"},
		{ID: "a/b"},
		{ID: long + "a"},
	}})
	title := "Extract"
	want := []domain.ToolSnapshot{
		{Name: "extract-content", Title: &title, Description: "Reads a page", InputSchema: []byte(schema)},
		{Name: "v1.read_all", InputSchema: []byte(schema)},
		{Name: long, InputSchema: []byte(schema)},
	}
	if domain.A2AToolInputSchema != schema || !reflect.DeepEqual(tools, want) {
		t.Fatalf("%+v", tools)
	}
	if !reflect.DeepEqual(skipped, []string{"", "-x", "a/b", long + "a"}) {
		t.Fatalf("skipped %q", skipped)
	}
}

// A skill id becomes a scope of the token the registry issues: an id that is no OAuth scope token
// (printable ASCII without space, quote and backslash) never becomes a tool, so never a need.
func TestToolsFromAgentCardSkipsWhatIsNoScopeToken(t *testing.T) {
	bad := []string{"read all", "a\tb", "a\nb", `a"b`, `a\b`, "a\x00b", "a\x7fb", "café", "read "}
	var skills []domain.AgentSkill
	for _, id := range bad {
		skills = append(skills, domain.AgentSkill{ID: id})
	}
	tools, skipped := domain.ToolsFromAgentCard(domain.AgentCard{Skills: skills})
	if len(tools) != 0 || !reflect.DeepEqual(skipped, bad) {
		t.Fatalf("tools %+v skipped %q", tools, skipped)
	}
	// Every byte that can be in a tool name is a byte of a scope token.
	for b := 0; b < 256; b++ {
		tools, _ := domain.ToolsFromAgentCard(domain.AgentCard{Skills: []domain.AgentSkill{{ID: "a" + string([]byte{byte(b)})}}})
		scope := b == 0x21 || b >= 0x23 && b <= 0x5b || b >= 0x5d && b <= 0x7e
		if len(tools) == 1 && !scope {
			t.Errorf("byte %#x became a tool", b)
		}
	}
}
