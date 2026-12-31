package domain_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

var linkCode = "rlc_" + strings.Repeat("aB3_-", 8) + "xyz"

const wellKnown = "/.well-known/oauth-authorization-server"

func TestParseLinkString(t *testing.T) {
	// a host that makes the whole link string exactly n bytes long
	sized := func(n int) string {
		fixed := len("https://" + wellKnown + "#" + linkCode)
		return "https://" + strings.Repeat("a", n-fixed)
	}
	for name, tc := range map[string]struct{ raw, base string }{
		"https":           {"https://ar.test" + wellKnown + "#" + linkCode, "https://ar.test"},
		"loopback v4":     {"http://127.0.0.1:8080" + wellKnown + "#" + linkCode, "http://127.0.0.1:8080"},
		"loopback v6":     {"http://[::1]:8080" + wellKnown + "#" + linkCode, "http://[::1]:8080"},
		"localhost":       {"http://localhost" + wellKnown + "#" + linkCode, "http://localhost"},
		"outer spaces":    {" \t\u00a0https://ar.test" + wellKnown + "#" + linkCode + "\r\n", "https://ar.test"},
		"512 bytes":       {sized(512) + wellKnown + "#" + linkCode, sized(512)},
		"trimmed to size": {"  " + sized(512) + wellKnown + "#" + linkCode + "\n", sized(512)},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := domain.ParseLinkString(tc.raw)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if got.Base != tc.base || got.DiscoveryURL != tc.base+wellKnown || got.Code.Reveal() != linkCode {
				t.Fatalf("Base %q, DiscoveryURL %q, code ok %v", got.Base, got.DiscoveryURL, got.Code.Reveal() == linkCode)
			}
		})
	}

	ok := "https://ar.test" + wellKnown
	for name, raw := range map[string]string{
		"empty":                "",
		"http not loopback":    "http://ar.test" + wellKnown + "#" + linkCode,
		"other scheme":         "ftp://ar.test" + wellKnown + "#" + linkCode,
		"no scheme":            "ar.test" + wellKnown + "#" + linkCode,
		"no host":              "https://" + wellKnown + "#" + linkCode,
		"port without host":    "https://:443" + wellKnown + "#" + linkCode,
		"empty port":           "https://ar.test:" + wellKnown + "#" + linkCode,
		"other path":           "https://ar.test/.well-known/openid-configuration#" + linkCode,
		"path prefix":          "https://ar.test/x" + wellKnown + "#" + linkCode,
		"trailing slash":       ok + "/#" + linkCode,
		"escaped path":         "https://ar.test/.well-known/oauth%2Dauthorization-server#" + linkCode,
		"query":                ok + "?a=1#" + linkCode,
		"empty query":          ok + "?#" + linkCode,
		"userinfo":             "https://user@ar.test" + wellKnown + "#" + linkCode,
		"empty userinfo":       "https://@ar.test" + wellKnown + "#" + linkCode,
		"no fragment":          ok,
		"empty fragment":       ok + "#",
		"short code":           ok + "#" + linkCode[:len(linkCode)-1],
		"long code":            ok + "#" + linkCode + "a",
		"plus in code":         ok + "#" + linkCode[:len(linkCode)-1] + "+",
		"escaped code":         ok + "#rlc%5F" + linkCode[4:],
		"other prefix":         ok + "#sk__" + linkCode[4:],
		"two fragments":        ok + "#" + linkCode + "#x",
		"newline inside":       ok + "#" + linkCode[:10] + "\n" + linkCode[10:],
		"space inside":         "https://ar.test" + wellKnown + " #" + linkCode,
		"newline in host":      "https://ar.\ntest" + wellKnown + "#" + linkCode,
		"non-ASCII host":       "https://аr.test" + wellKnown + "#" + linkCode,
		"over 512 bytes":       sized(513) + wellKnown + "#" + linkCode,
		"not a URL":            "://#" + linkCode,
		"loopback lookalike":   "http://127.0.0.1.evil.test" + wellKnown + "#" + linkCode,
		"localhost as a label": "http://localhost.evil.test" + wellKnown + "#" + linkCode,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := domain.ParseLinkString(raw)
			if err == nil {
				t.Fatalf("accepted as %q", got.Base)
			}
			if err.Code != domain.CodeInvalidInput || err.Message != "link: must be the link string from the agents registry" {
				t.Fatalf("code %q, message %q", err.Code, err.Message)
			}
			if got.Base != "" || got.DiscoveryURL != "" || got.Code.IsSet() {
				t.Fatalf("a refusal returned %+v", got)
			}
		})
	}
}

// s1Document is the discovery document of contract S1.
const s1Document = `{
  "issuer": "https://ar.example",
  "token_endpoint": "https://ar.example/oauth/token",
  "jwks_uri": "https://ar.example/.well-known/jwks.json",
  "response_types_supported": [],
  "ecosystem": {
    "contract_version": "1",
    "resource_link_endpoint": "https://ar.example/api/v1/resource-links",
    "resource_sections_endpoint": "https://ar.example/api/v1/resource/sections",
    "resource_events_endpoint": "https://ar.example/api/v1/resource/events",
    "resource_link_self_endpoint": "https://ar.example/api/v1/resource/link",
    "agent_assertion_profiles": ["private_key_jwt"],
    "call_token_ttl_seconds": 60
  }
}`

func s1Metadata(t *testing.T) domain.RegistryMetadata {
	t.Helper()
	var m domain.RegistryMetadata
	if err := json.Unmarshal([]byte(s1Document), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEcosystemEndpointsOf(t *testing.T) {
	const base = "https://ar.internal:8443"
	got, err := domain.EcosystemEndpointsOf(s1Metadata(t), base)
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	want := domain.RegistryEndpoints{
		Issuer:   "https://ar.example",
		Token:    base + "/oauth/token",
		JWKS:     base + "/.well-known/jwks.json",
		Link:     base + "/api/v1/resource-links",
		Sections: base + "/api/v1/resource/sections",
		Events:   base + "/api/v1/resource/events",
		Self:     base + "/api/v1/resource/link",
	}
	if got != want {
		t.Fatalf("endpoints:\n got %+v\nwant %+v", got, want)
	}
	if domain.EcosystemContractVersion != "1" {
		t.Fatalf("contract version %q", domain.EcosystemContractVersion)
	}
}

func TestEcosystemEndpointsOfLoopbackIssuer(t *testing.T) {
	var m domain.RegistryMetadata
	doc := strings.ReplaceAll(s1Document, "https://ar.example", "http://localhost:8080")
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatal(err)
	}
	got, err := domain.EcosystemEndpointsOf(m, "http://127.0.0.1:8080")
	if err != nil || got.Issuer != "http://localhost:8080" || got.Token != "http://127.0.0.1:8080/oauth/token" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestEcosystemEndpointsOfRefusals(t *testing.T) {
	const marker = "evil-marker"
	issuer := func(v string) func(*domain.RegistryMetadata) {
		// every address moves with the issuer, so only the issuer's own rule can refuse
		return func(m *domain.RegistryMetadata) {
			for _, p := range []*string{
				&m.TokenEndpoint, &m.JWKSURI, &m.Ecosystem.LinkEndpoint,
				&m.Ecosystem.SectionsEndpoint, &m.Ecosystem.EventsEndpoint, &m.Ecosystem.SelfEndpoint,
			} {
				*p = strings.TrimSuffix(v, "/") + strings.TrimPrefix(*p, m.Issuer)
			}
			m.Issuer = v
		}
	}
	cases := map[string]func(*domain.RegistryMetadata){
		"no ecosystem":           func(m *domain.RegistryMetadata) { m.Ecosystem = nil },
		"contract version 2":     func(m *domain.RegistryMetadata) { m.Ecosystem.ContractVersion = "2" + marker },
		"no contract version":    func(m *domain.RegistryMetadata) { m.Ecosystem.ContractVersion = "" },
		"empty issuer":           func(m *domain.RegistryMetadata) { m.Issuer = "" },
		"issuer trailing slash":  issuer("https://" + marker + ".test/"),
		"issuer http":            issuer("http://" + marker + ".test"),
		"issuer with query":      issuer("https://" + marker + ".test?a=1"),
		"issuer with fragment":   issuer("https://" + marker + ".test#a"),
		"issuer with userinfo":   issuer("https://" + marker + "@ar.example"),
		"issuer too long":        issuer("https://" + marker + strings.Repeat("a", 2048)),
		"issuer with a newline":  issuer("https://ar.example/" + marker + "\n"),
		"empty jwks_uri":         func(m *domain.RegistryMetadata) { m.JWKSURI = "" },
		"empty token_endpoint":   func(m *domain.RegistryMetadata) { m.TokenEndpoint = "" },
		"empty link endpoint":    func(m *domain.RegistryMetadata) { m.Ecosystem.LinkEndpoint = "" },
		"empty self endpoint":    func(m *domain.RegistryMetadata) { m.Ecosystem.SelfEndpoint = "" },
		"endpoint without path":  func(m *domain.RegistryMetadata) { m.TokenEndpoint = "https://ar.example" },
		"endpoint with query":    func(m *domain.RegistryMetadata) { m.JWKSURI += "?k=" + marker },
		"endpoint with fragment": func(m *domain.RegistryMetadata) { m.JWKSURI += "#" + marker },
		"endpoint with userinfo": func(m *domain.RegistryMetadata) { m.JWKSURI = "https://" + marker + "@ar.example/jwks" },
		"other scheme":           func(m *domain.RegistryMetadata) { m.JWKSURI = "http://ar.example/" + marker },
		"other port":             func(m *domain.RegistryMetadata) { m.JWKSURI = "https://ar.example:8443/" + marker },
		"relative endpoint":      func(m *domain.RegistryMetadata) { m.JWKSURI = "/" + marker },
	}
	for name, set := range map[string]func(*domain.RegistryMetadata) *string{
		"token":    func(m *domain.RegistryMetadata) *string { return &m.TokenEndpoint },
		"jwks":     func(m *domain.RegistryMetadata) *string { return &m.JWKSURI },
		"link":     func(m *domain.RegistryMetadata) *string { return &m.Ecosystem.LinkEndpoint },
		"sections": func(m *domain.RegistryMetadata) *string { return &m.Ecosystem.SectionsEndpoint },
		"events":   func(m *domain.RegistryMetadata) *string { return &m.Ecosystem.EventsEndpoint },
		"self":     func(m *domain.RegistryMetadata) *string { return &m.Ecosystem.SelfEndpoint },
	} {
		cases["other origin: "+name] = func(m *domain.RegistryMetadata) {
			*set(m) = "https://" + marker + ".test/api/v1/resource-links"
		}
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := s1Metadata(t)
			mutate(&m)
			got, err := domain.EcosystemEndpointsOf(m, "https://ar.internal")
			if err == nil {
				t.Fatalf("accepted: %+v", got)
			}
			if err.Code != domain.CodeInvalidInput || !strings.HasPrefix(err.Message, "link: ") {
				t.Fatalf("code %q, message %q", err.Code, err.Message)
			}
			if strings.Contains(err.Message, marker) || strings.Contains(err.Message, "ar.example") {
				t.Fatalf("the message repeats a value of the document: %q", err.Message)
			}
			if got != (domain.RegistryEndpoints{}) {
				t.Fatalf("a refusal returned %+v", got)
			}
		})
	}
}
