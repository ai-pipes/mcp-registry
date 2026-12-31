package domain

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// ServerKind is what stands behind a server.
type ServerKind string

// The kinds: an upstream MCP server, or an agent of the agents registry called over A2A.
const (
	KindMCP ServerKind = "mcp"
	KindA2A ServerKind = "a2a"
)

// A2AToolInputSchema is the input of every tool of an a2a server.
const A2AToolInputSchema = `{"type":"object","properties":{"text":{"type":"string","minLength":1,"description":"The request to the agent, in plain language."},"data":{"type":"object","description":"Optional structured input, sent to the agent as a data part."}},"required":["text"],"additionalProperties":false}`

// AgentSkill is a skill of an agent card.
type AgentSkill struct{ ID, Name, Description string }

// AgentCard is what the catalog reads of an agent's card.
type AgentCard struct {
	Name, URL, Protocol string // Protocol is "1.0" or "0.3"
	Skills              []AgentSkill
}

// Kind returns the server's kind.
func (s *Server) Kind() ServerKind { return kindOf(s.s.Kind) }

func kindOf(k ServerKind) ServerKind {
	if k == "" {
		return KindMCP
	}
	return k
}

// AgentID returns the agent of an a2a server.
func (s *Server) AgentID() string { return s.s.AgentID }

// ActorFor is the actor as this server judges them: an a2a server takes everyone as a member, so
// an administrator uses it only through its groups and people (owner decision).
func (s *Server) ActorFor(a Actor) Actor {
	if s.Kind() == KindA2A {
		a.Role = RoleMember
	}
	return a
}

// canBeUsedByA2A is CanBeUsedBy of an a2a server: people and service accounts its access names,
// never an agent of the agents registry, and only with an address no review is pending on. "Open to all" is
// refused when the server is stored, but a replica of an older release can still set it.
func (s *Server) canBeUsedByA2A(a Actor) bool {
	return s.s.URL != "" && !s.NeedsReview() && s.s.Access.Kind == AccessGroups && CanUse(s.s.Access, s.s.Status, s.ActorFor(a))
}

// agentIDPattern is a canonical UUID, lower case: the bridge card names the agent with these very
// bytes. The version and variant are checked as the web contract's z.uuid() checks them.
var agentIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// validateKind checks what only one kind of server may have. An a2a server has no address until
// its first synchronisation.
func validateKind(f editable) error {
	switch f.kind {
	case KindMCP:
		if f.agentID != "" {
			return invalidServer("only an a2a server names an agent")
		}
	case KindA2A:
		if !agentIDPattern.MatchString(f.agentID) {
			return invalidServer("agent id must be a UUID")
		}
	default:
		return invalidServer("server kind must be mcp or a2a")
	}
	return nil
}

// validateA2A is the part of an a2a server's rules that reads the parsed auth mode and access.
func validateA2A(f editable, auth AuthMode, access Access) error {
	switch {
	case f.kind != KindA2A:
		return nil
	case auth.Kind != AuthNone:
		return invalidServer("an a2a server takes no authentication settings")
	case f.openToEcosystem:
		return invalidServer("an a2a server cannot be open to the ecosystem")
	case access.Kind != AccessGroups:
		return invalidServer("an a2a server is open to groups only")
	}
	return nil
}

// ReviewURL returns the address that waits for an administrator.
func (s *Server) ReviewURL() string { return s.s.ReviewURL }

// ReviewProtocol returns the protocol of the waiting address.
func (s *Server) ReviewProtocol() string { return s.s.ReviewProtocol }

// NeedsReview reports whether an address of the agent's card waits for an administrator.
func (s *Server) NeedsReview() bool { return s.s.ReviewURL != "" }

// ApplyAgentCard takes the address and the protocol of the agent's card, the only source of an
// a2a server's address. cardURL is where the agents registry read the card from. The address gets a
// person's token, and whoever writes the card chooses it, so it is trusted less than one an
// administrator enters:
//   - it has no userinfo, and it is https unless its host is in allowed: otherwise it is refused
//     and nothing changes;
//   - it takes effect when its host is in allowed, is the host already in effect, or, for the first
//     address, is the origin of cardURL;
//   - otherwise it waits for an administrator (ReviewURL): the address in effect stays and the
//     server is not usable until the card returns to it or the address is approved.
//
// It does nothing on a server of another kind.
func (s *Server) ApplyAgentCard(url, protocol, cardURL string, allowed kernel.AgentHosts, now time.Time) error {
	if s.Kind() != KindA2A {
		return nil
	}
	to, ok := kernel.ParseAgentEndpoint(url)
	if !ok {
		return invalidServer("the agent card's address is not allowed")
	}
	listed := allowed.Allows(to)
	if !to.TLS && !listed {
		return invalidServer("the agent card's address must use https")
	}
	inEffect, hasAddress := kernel.ParseAgentEndpoint(s.s.URL)
	origin, hasOrigin := kernel.ParseAgentEndpoint(cardURL)
	switch {
	case listed, hasAddress && inEffect.Host == to.Host, s.s.URL == "" && hasOrigin && origin == to:
		s.takeAddress(url, protocol, now)
	case s.s.ReviewURL != url || s.s.ReviewProtocol != protocol:
		s.s.ReviewURL, s.s.ReviewProtocol, s.s.UpdatedAt = url, protocol, now
		s.markChanged()
	}
	return nil
}

// ApproveAgentURL puts the waiting address into effect: the administrator names the address they
// saw, so a card that changed meanwhile is not approved by it.
func (s *Server) ApproveAgentURL(url string, now time.Time) error {
	if s.Kind() != KindA2A || !s.NeedsReview() || url != s.s.ReviewURL {
		return invalidServer("this address does not wait for review")
	}
	s.takeAddress(url, s.s.ReviewProtocol, now)
	return nil
}

// takeAddress records server_changed when the address or the protocol changed or a review ended.
func (s *Server) takeAddress(url, protocol string, now time.Time) {
	same := s.s.URL == url && s.s.ProtocolVersion != nil && *s.s.ProtocolVersion == protocol
	if same && !s.NeedsReview() {
		return
	}
	s.s.URL, s.s.ProtocolVersion, s.s.UpdatedAt = url, &protocol, now
	s.s.ReviewURL, s.s.ReviewProtocol = "", ""
	s.protocolSet = true
	s.markChanged()
}

// The refusals of ParseAgentCard. The texts are stored as sync errors and quote nothing of the card.
const (
	msgBadCard     = "the agent card is not valid"
	msgNoInterface = "the agent card offers no JSON-RPC interface of A2A 1.0 or 0.3"
)

const (
	a2aProtocol1 = "1.0"
	a2aProtocol0 = "0.3"
	jsonRPC      = "JSONRPC"
)

type rawCard struct {
	Name                string `json:"name"`
	SupportedInterfaces []struct {
		URL             string `json:"url"`
		ProtocolBinding string `json:"protocolBinding"`
		ProtocolVersion string `json:"protocolVersion"`
	} `json:"supportedInterfaces"`
	ProtocolVersion      string `json:"protocolVersion"`
	URL                  string `json:"url"`
	PreferredTransport   string `json:"preferredTransport"`
	AdditionalInterfaces []struct {
		URL       string `json:"url"`
		Transport string `json:"transport"`
	} `json:"additionalInterfaces"`
	Skills []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"skills"`
}

// ParseAgentCard reads an agent's card.
func ParseAgentCard(raw []byte) (AgentCard, error) {
	var c *rawCard
	if json.Unmarshal(raw, &c) != nil || c == nil {
		return AgentCard{}, invalidServer(msgBadCard)
	}
	url, protocol := c.jsonRPCInterface()
	if url == "" {
		return AgentCard{}, invalidServer(msgNoInterface)
	}
	card := AgentCard{Name: c.Name, URL: url, Protocol: protocol}
	for _, sk := range c.Skills {
		card.Skills = append(card.Skills, AgentSkill{ID: sk.ID, Name: sk.Name, Description: sk.Description})
	}
	return card, nil
}

// jsonRPCInterface is where and in which protocol the agent is called: a 1.0 interface of
// supportedInterfaces, else a 0.3 one (of that list or of a 0.3 card's own fields); "" when none.
func (c *rawCard) jsonRPCInterface() (url, protocol string) {
	for _, want := range []string{a2aProtocol1, a2aProtocol0} {
		for _, i := range c.SupportedInterfaces {
			if i.ProtocolBinding == jsonRPC && isVersion(i.ProtocolVersion, want) && ValidHTTPURL(i.URL) {
				return i.URL, want
			}
		}
	}
	if !isVersion(c.ProtocolVersion, a2aProtocol0) {
		return "", ""
	}
	// JSONRPC is the default transport of a 0.3 card.
	if (c.PreferredTransport == "" || c.PreferredTransport == jsonRPC) && ValidHTTPURL(c.URL) {
		return c.URL, a2aProtocol0
	}
	for _, i := range c.AdditionalInterfaces {
		if i.Transport == jsonRPC && ValidHTTPURL(i.URL) {
			return i.URL, a2aProtocol0
		}
	}
	return "", ""
}

// isVersion: v is major.minor, with or without a patch number.
func isVersion(v, majorMinor string) bool {
	return v == majorMinor || strings.HasPrefix(v, majorMinor+".")
}

// skillIDPattern is a skill id that can name a tool. It is also within the registry's scope tokens
// (printable ASCII without space, quote and backslash) and its 128 bytes of a skill id: the id
// becomes a scope of the token of a call and a need of the bridge card.
var skillIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ToolsFromAgentCard makes a tool of each skill; skipped are the ids that cannot name one.
func ToolsFromAgentCard(c AgentCard) (tools []ToolSnapshot, skipped []string) {
	for _, sk := range c.Skills {
		if !skillIDPattern.MatchString(sk.ID) {
			skipped = append(skipped, sk.ID)
			continue
		}
		snap := ToolSnapshot{Name: sk.ID, Description: sk.Description, InputSchema: json.RawMessage(A2AToolInputSchema)}
		if sk.Name != "" {
			snap.Title = &sk.Name
		}
		tools = append(tools, snap)
	}
	return tools, skipped
}

// AllowsToolRule reports whether a tool's rule lets the actor through on this server: the rule
// judges the actor as the server does (ActorFor), so on an a2a server an administrator passes no
// rule by being one. Like ToolRuleAllows it judges the rule alone.
func (s *Server) AllowsToolRule(rule *Access, a Actor) bool {
	return ToolRuleAllows(rule, s.ActorFor(a))
}

// CanUseTool is the one rule of using a tool: the server is the tool's and open to the actor, the
// tool is visible and its rule lets the actor through, as the server judges them. Callers pass the
// actor as it is.
func (s *Server) CanUseTool(t *Tool, a Actor) bool {
	return t.Server() == s.Slug() && s.CanBeUsedBy(a) && t.CanBeUsedBy(s.ActorFor(a))
}
