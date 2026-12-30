package domain_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func needsEvent(server string) kernel.Event {
	return kernel.Event{Type: "catalog.bridge_needs_changed", Payload: map[string]any{"server": server}}
}

func hasNeedsEvent(events []kernel.Event) bool {
	return slices.ContainsFunc(events, func(e kernel.Event) bool { return e.Type == domain.EventBridgeNeedsChanged })
}

// What the bridge card says of a server: that it exists, its name and its agent.
func TestA2AServerTellsTheBridgeWhatItNeeds(t *testing.T) {
	s, err := domain.NewServer(a2aParams())
	if err != nil {
		t.Fatal(err)
	}
	if got := s.PullEvents(); !reflect.DeepEqual(got, []kernel.Event{serverChangedEvent("extractor"), needsEvent("extractor")}) {
		t.Fatalf("created: %#v", got)
	}
	if _, err := s.Update(domain.Changes{Name: domain.Some("Other")}, t1); err != nil {
		t.Fatal(err)
	}
	if !hasNeedsEvent(s.PullEvents()) {
		t.Fatal("a rename changes the reason of the need")
	}
	if _, err := s.Update(domain.Changes{Description: domain.Some("d")}, t1); err != nil {
		t.Fatal(err)
	}
	if hasNeedsEvent(s.PullEvents()) {
		t.Fatal("the description is not in the card")
	}
	mcp := newServer(t)
	if _, err := mcp.Update(domain.Changes{Name: domain.Some("Other")}, t1); err != nil {
		t.Fatal(err)
	}
	if hasNeedsEvent(mcp.PullEvents()) {
		t.Fatal("an mcp server is no need of the bridge")
	}
	if !slices.Contains(domain.EventTypes(), domain.EventBridgeNeedsChanged) {
		t.Fatal("not listed")
	}
}

func TestToolEventsOfAnA2AServerTellTheBridge(t *testing.T) {
	changed := []kernel.Event{domain.ToolsChangedEvent("x", []string{"x.a"})}
	if got := domain.WithBridgeNeeds(domain.KindA2A, "x", changed); !reflect.DeepEqual(got, append(slices.Clone(changed), needsEvent("x"))) {
		t.Fatalf("%#v", got)
	}
	if got := domain.WithBridgeNeeds(domain.KindA2A, "x", nil); len(got) != 0 {
		t.Fatalf("nothing changed: %#v", got)
	}
	for _, kind := range []domain.ServerKind{"", domain.KindMCP} {
		if got := domain.WithBridgeNeeds(kind, "x", changed); !reflect.DeepEqual(got, changed) {
			t.Fatalf("%q: %#v", kind, got)
		}
	}
}

// A replica of an older release can set the flag; the server is published nowhere all the same.
func TestA2AIsNeverOpenToTheEcosystem(t *testing.T) {
	s := domain.RehydrateServer(domain.ServerState{Slug: "x", Kind: domain.KindA2A, OpenToEcosystem: true})
	if s.OpenToEcosystem() {
		t.Fatal("open")
	}
	if !domain.RehydrateServer(domain.ServerState{Slug: "x", OpenToEcosystem: true}).OpenToEcosystem() {
		t.Fatal("an mcp server keeps its flag")
	}
}

// The repository writes protocol_version with an edit only when the card or an approval set it.
func TestProtocolSetOnlyByTheCardAndTheApproval(t *testing.T) {
	s := unsynced(t)
	if s.ProtocolSet() {
		t.Fatal("new")
	}
	wantCode(t, s.ApplyAgentCard(endpoint, "1.0", cardURL, kernel.AgentHosts{}, t1), "")
	if !s.ProtocolSet() {
		t.Fatal("first address")
	}
	st := domain.ServerState{Slug: "x", Kind: domain.KindA2A, URL: endpoint, ProtocolVersion: ptrTo("1.0")}
	s = domain.RehydrateServer(st)
	wantCode(t, s.ApplyAgentCard("https://elsewhere.example.org/a2a", "0.3", cardURL, kernel.AgentHosts{}, t1), "")
	if s.ProtocolSet() || *s.ProtocolVersion() != "1.0" {
		t.Fatal("a held card changes no protocol")
	}
	wantCode(t, s.ApproveAgentURL("https://elsewhere.example.org/a2a", t2), "")
	if !s.ProtocolSet() || *s.ProtocolVersion() != "0.3" {
		t.Fatal("approval")
	}
}

func ptrTo(s string) *string { return &s }

func TestAgentSyncProblemTexts(t *testing.T) {
	for f, want := range map[domain.SyncFailure]string{
		domain.FailureBridgeNotReady:     "the bridge is not ready in the agents registry",
		domain.FailureAgentCardUnread:    "the agent card cannot be read",
		domain.FailureAgentNoDelegation:  "the agent does not accept calls on behalf of a person",
		domain.FailureAgentAddressReview: "the agent's address waits for an administrator's approval",
	} {
		if got := domain.Problem(f).Text(); got != want {
			t.Errorf("%s: %q", f, got)
		}
	}
	// A refusal of the card keeps the domain's own text.
	_, err := domain.ParseAgentCard([]byte("{}"))
	p := domain.SyncProblemOfCard(err)
	if p.Failure != domain.FailureAgentCard || p.Text() != "the agent card offers no JSON-RPC interface of A2A 1.0 or 0.3" {
		t.Fatalf("%s %q", p.Failure, p.Text())
	}
}
