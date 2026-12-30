package kernel_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestParseAgentEndpoint(t *testing.T) {
	for raw, want := range map[string]kernel.AgentEndpoint{
		"https://Agent.Example.com/a2a":      {Host: "agent.example.com:443", TLS: true},
		"https://agent.example.com:8443/a2a": {Host: "agent.example.com:8443", TLS: true},
		"http://pilot-extractor:8000/a2a":    {Host: "pilot-extractor:8000"},
		"http://agent_1.internal":            {Host: "agent_1.internal:80"},
		"HTTPS://[FD00::1]/a2a":              {Host: "[fd00::1]:443", TLS: true},
	} {
		if got, ok := kernel.ParseAgentEndpoint(raw); !ok || got != want {
			t.Errorf("%s: %+v %v", raw, got, ok)
		}
	}
	for _, raw := range []string{
		"", "agent.example.com", "ftp://agent.example.com", "file:///etc/passwd", "https:agent.example.com", "https://",
		"https://:443/a2a", "https://user@agent.example.com", "https://user:pw@agent.example.com", "https://@agent.example.com",
		"https://agent%2eexample.com", "https://агент.example.com", "https://agent.example.com:0x50",
		"https://agent.example.com:", "https://agent.example.com:70000", "https://agent.example.com:0",
		"https://[fe80::1%25en0]/", "https://[agent.example.com]/", " https://agent.example.com", "https://a b.example.com",
		`https://agent.example.com\@evil.example.com`,
	} {
		if got, ok := kernel.ParseAgentEndpoint(raw); ok {
			t.Errorf("%q parsed as %+v", raw, got)
		}
	}
}

func TestAgentHosts(t *testing.T) {
	hosts, err := kernel.ParseAgentHosts(" pilot-extractor:8000, Agents.Internal ,[fd00::1]:9000,, fd00::2 ")
	if err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]bool{
		"http://pilot-extractor:8000/a2a": true,
		"http://PILOT-extractor:8000":     true,
		"http://pilot-extractor:8001":     false,
		"http://pilot-extractor":          false,
		"https://agents.internal":         true,
		"http://agents.internal":          true,
		"https://agents.internal:8443":    false, // a name without a port is the default port only
		"https://sub.agents.internal":     false,
		"http://[fd00::1]:9000":           true,
		"https://[fd00::2]":               true,
		"https://other.example.com":       false,
	} {
		e, ok := kernel.ParseAgentEndpoint(raw)
		if !ok {
			t.Fatalf("%s did not parse", raw)
		}
		if got := hosts.Allows(e); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
	none, err := kernel.ParseAgentHosts("")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []kernel.AgentHosts{none, {}} {
		if h.Allows(kernel.AgentEndpoint{Host: "pilot-extractor:8000"}) {
			t.Error("the empty list allows nothing")
		}
	}
}

func TestAgentHostsRefusesWhatIsNoHost(t *testing.T) {
	for _, bad := range []string{"http://agent", "agent/path", "*.example.com", "user@agent", "agent:port", "agent:0", "a b"} {
		if _, err := kernel.ParseAgentHosts("ok.example.com," + bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
