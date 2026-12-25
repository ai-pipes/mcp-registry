package domain_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestJudgeLinkAnswer(t *testing.T) {
	const id, issuer, thumb = "0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01", "https://reg.example", "tp"
	good := domain.LinkAnswer{ResourceID: id, Name: "mcp", Audience: "urn:uuid:" + id, Issuer: issuer, CredentialThumbprint: thumb}
	for _, c := range []struct {
		name   string
		change func(*domain.LinkAnswer)
		want   string
	}{
		{"good", func(*domain.LinkAnswer) {}, ""},
		{"no thumbprint", func(a *domain.LinkAnswer) { a.CredentialThumbprint = "" }, ""},
		{"upper-case id", func(a *domain.LinkAnswer) {
			a.ResourceID = strings.ToUpper(id)
			a.Audience = "urn:uuid:" + a.ResourceID
		}, "resource_id"},
		{"not a uuid", func(a *domain.LinkAnswer) { a.ResourceID, a.Audience = "x", "urn:uuid:x" }, "resource_id"},
		{"another audience", func(a *domain.LinkAnswer) { a.Audience = "urn:uuid:11111111-1111-4111-8111-111111111111" }, "audience_mismatch"},
		{"another issuer", func(a *domain.LinkAnswer) { a.Issuer = issuer + "/" }, "issuer_mismatch"},
		{"another key", func(a *domain.LinkAnswer) { a.CredentialThumbprint = "other" }, "thumbprint_mismatch"},
		{"empty name", func(a *domain.LinkAnswer) { a.Name = "" }, "resource_name"},
		{"NUL in the name", func(a *domain.LinkAnswer) { a.Name = "m\x00p" }, "resource_name"},
	} {
		a := good
		c.change(&a)
		if got := domain.JudgeLinkAnswer(a, issuer, thumb); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestEcosystemLinkFacts(t *testing.T) {
	long := strings.Repeat("é", 2000)
	f := domain.EcosystemLinkedFact("https://"+long, "rid", long)
	if f.Action != "ecosystem.linked" || f.Meta["resourceId"] != "rid" {
		t.Fatalf("%+v", f)
	}
	for _, k := range []string{"issuer", "resourceName"} {
		if v, _ := f.Meta[k].(string); v == "" || len(v) > 512 || !strings.HasPrefix("https://"+long, v) && !strings.HasPrefix(long, v) {
			t.Errorf("%s is not cut: %d bytes", k, len(v))
		}
	}
	for told, want := range map[bool]string{true: "done", false: "failed"} {
		u := domain.EcosystemUnlinkedFact("https://reg.example", "rid", told)
		if u.Action != "ecosystem.unlinked" || u.Meta["remote"] != want || u.Meta["issuer"] != "https://reg.example" || u.Meta["resourceId"] != "rid" {
			t.Errorf("%+v", u)
		}
	}
	e := domain.EcosystemLinkedEvent("rid")
	if e.Type != "identity.ecosystem_linked" || e.Payload["resourceId"] != "rid" {
		t.Errorf("%+v", e)
	}
}
