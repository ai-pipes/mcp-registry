package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

const (
	cardURL  = "https://agent.example.com/.well-known/agent-card.json"
	endpoint = "https://agent.example.com/a2a"
)

func hosts(t *testing.T, list string) kernel.AgentHosts {
	t.Helper()
	h, err := kernel.ParseAgentHosts(list)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func unsynced(t *testing.T) *domain.Server {
	t.Helper()
	s, err := domain.NewServer(a2aParams())
	if err != nil {
		t.Fatal(err)
	}
	s.PullEvents()
	return s
}

var insider = domain.Actor{Role: domain.RoleMember, Groups: []string{"dev"}}

// held asserts that the address waits for an administrator and that nothing is called meanwhile.
func held(t *testing.T, s *domain.Server, current, waiting string) {
	t.Helper()
	if s.URL() != current || s.ReviewURL() != waiting || !s.NeedsReview() || s.CanBeUsedBy(insider) {
		t.Fatalf("url %q waiting %q review %v usable %v", s.URL(), s.ReviewURL(), s.NeedsReview(), s.CanBeUsedBy(insider))
	}
}

func TestAgentAddressOnTheCardsOrigin(t *testing.T) {
	for _, address := range []string{endpoint, "https://AGENT.example.com:443/other"} {
		s := unsynced(t)
		wantCode(t, s.ApplyAgentCard(address, "1.0", cardURL, kernel.AgentHosts{}, t1), "")
		if s.URL() != address || s.NeedsReview() || !s.CanBeUsedBy(insider) {
			t.Fatalf("%s: url %q waiting %q", address, s.URL(), s.ReviewURL())
		}
	}
}

func TestAgentAddressElsewhereWaitsForReview(t *testing.T) {
	for name, c := range map[string]struct{ address, card string }{
		"another host":     {"https://evil.example.com/a2a", cardURL},
		"another port":     {"https://agent.example.com:8443/a2a", cardURL},
		"a sub domain":     {"https://a.agent.example.com/a2a", cardURL},
		"card over http":   {endpoint, "http://agent.example.com/card"},
		"no card address":  {endpoint, ""},
		"an inner address": {"https://169.254.169.254/a2a", cardURL},
	} {
		s := unsynced(t)
		wantCode(t, s.ApplyAgentCard(c.address, "1.0", c.card, kernel.AgentHosts{}, t1), "")
		t.Log(name)
		held(t, s, "", c.address)
		if got := s.PullEvents(); len(got) != 1 {
			t.Fatalf("%s: %#v", name, got)
		}
	}
}

func TestAgentAddressUserinfoRefused(t *testing.T) {
	for _, address := range []string{"https://user@agent.example.com/a2a", "https://user:pw@agent.example.com/a2a", "nope", "ftp://agent.example.com"} {
		s := newA2A(t)
		err := s.ApplyAgentCard(address, "1.0", cardURL, hosts(t, "agent.example.com"), t2)
		wantMsg(t, err, domain.CodeInvalidServer, "the agent card's address is not allowed")
		if s.URL() != endpoint || s.NeedsReview() || len(s.PullEvents()) != 0 {
			t.Fatalf("%s: the server changed", address)
		}
	}
}

func TestAgentAddressNeedsHTTPSUnlessAllowed(t *testing.T) {
	s := unsynced(t)
	err := s.ApplyAgentCard("http://agent.example.com/a2a", "1.0", "http://agent.example.com/card", kernel.AgentHosts{}, t1)
	wantMsg(t, err, domain.CodeInvalidServer, "the agent card's address must use https")
	if s.URL() != "" || s.NeedsReview() || len(s.PullEvents()) != 0 {
		t.Fatal("the server changed")
	}
	// The demo: an internal agent over http, whatever origin its card came from.
	wantCode(t, s.ApplyAgentCard("http://pilot-extractor:8000/a2a", "1.0", "https://registry.example.com/card", hosts(t, "pilot-extractor:8000"), t1), "")
	if s.URL() != "http://pilot-extractor:8000/a2a" || !s.CanBeUsedBy(insider) {
		t.Fatalf("url %q waiting %q", s.URL(), s.ReviewURL())
	}
}

func TestAgentAddressMoveWaitsForReview(t *testing.T) {
	// The card and the address moved together: still a new host.
	s := newA2A(t)
	moved := "https://new.example.com/a2a"
	wantCode(t, s.ApplyAgentCard(moved, "0.3", "https://new.example.com/card", kernel.AgentHosts{}, t2), "")
	held(t, s, endpoint, moved)
	if *s.ProtocolVersion() != "1.0" || len(s.PullEvents()) != 1 || !s.UpdatedAt().Equal(t2) {
		t.Fatal("the new card took effect, or the review was not recorded")
	}
	wantCode(t, s.ApplyAgentCard(moved, "0.3", "https://new.example.com/card", kernel.AgentHosts{}, t2), "")
	if len(s.PullEvents()) != 0 {
		t.Fatal("the same held card is no change")
	}
	// The card returns to the address in effect.
	wantCode(t, s.ApplyAgentCard(endpoint, "1.0", cardURL, kernel.AgentHosts{}, t2), "")
	if s.NeedsReview() || !s.CanBeUsedBy(insider) || len(s.PullEvents()) != 1 {
		t.Fatal("the review is not over")
	}
	// A new path on the host in effect is no move, wherever the card is now.
	wantCode(t, s.ApplyAgentCard("https://agent.example.com/v2", "1.0", "https://elsewhere.example.com/card", kernel.AgentHosts{}, t2), "")
	if s.URL() != "https://agent.example.com/v2" || s.NeedsReview() {
		t.Fatalf("url %q waiting %q", s.URL(), s.ReviewURL())
	}
	// A move to a host the administrator allows takes effect.
	wantCode(t, s.ApplyAgentCard(moved, "1.0", cardURL, hosts(t, "new.example.com"), t2), "")
	if s.URL() != moved || s.NeedsReview() {
		t.Fatalf("url %q waiting %q", s.URL(), s.ReviewURL())
	}
}

func TestApproveAgentURL(t *testing.T) {
	s := newA2A(t)
	moved := "https://new.example.com/a2a"
	wantCode(t, s.ApplyAgentCard(moved, "0.3", cardURL, kernel.AgentHosts{}, t1), "")
	s.PullEvents()
	for _, other := range []string{"", "https://evil.example.com/a2a", endpoint} {
		wantMsg(t, s.ApproveAgentURL(other, t2), domain.CodeInvalidServer, "this address does not wait for review")
	}
	wantCode(t, s.ApproveAgentURL(moved, t2), "")
	if s.URL() != moved || *s.ProtocolVersion() != "0.3" || s.NeedsReview() || !s.CanBeUsedBy(insider) || len(s.PullEvents()) != 1 {
		t.Fatal("not approved")
	}
	// The approved host stays, although the card is served elsewhere.
	wantCode(t, s.ApplyAgentCard(moved, "0.3", cardURL, kernel.AgentHosts{}, t2), "")
	if s.NeedsReview() {
		t.Fatal("approved once, held again")
	}
	wantMsg(t, newServer(t).ApproveAgentURL("", t2), domain.CodeInvalidServer, "this address does not wait for review")
}
