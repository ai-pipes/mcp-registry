package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

func TestBridgeTexts(t *testing.T) {
	const link = "https://mcp.example.com/delegate/extractor"
	cases := []struct{ name, got, want string }{
		{"needsDelegation", domain.TextNeedsDelegation("Extractor", link), "needs_delegation: to use Extractor, allow mcp-registry to act on your behalf: open " + link + ", sign in and allow it in the agents registry, then call the tool again."},
		{"needsConfirmation", domain.TextNeedsConfirmation("Extractor", link), "needs_confirmation: Extractor needs your confirmation for this call: open " + link + " and approve it, then call the tool again."},
		{"consentDenied", domain.TextConsentDenied("Extractor", link), "You refused to let mcp-registry use Extractor on your behalf. To allow it, open " + link + "."},
		{"cardPending", domain.TextBridgeCardPending("Extractor"), "Extractor is waiting for the agents registry to approve mcp-registry's agent card."},
		{"noRegistryAccess", domain.TextNoRegistryAccess("Extractor"), "You have no access to the agents registry, which Extractor needs. Ask your administrator."},
		{"temporarilyUnavailable", domain.TextTemporarilyUnavailable("Extractor"), "Extractor is temporarily unavailable. Try again later."},
		{"asksInput", domain.TextAgentAsksInput("Extractor"), "Extractor asked for more input, which this gateway cannot pass on."},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, c.got, c.want)
		}
	}
}

func TestTextAgentRefused(t *testing.T) {
	if got, want := domain.TextAgentRefused("Extractor", 403), "Extractor refused the call (HTTP 403)."; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}
