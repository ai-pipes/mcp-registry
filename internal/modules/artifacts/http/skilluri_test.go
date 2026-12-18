package http_test

import (
	"testing"

	arthttp "github.com/ai-pipes/mcp-registry/internal/modules/artifacts/http"
)

func TestSkillURIRoundTrip(t *testing.T) {
	uri := arthttp.SkillURI("general", "deploy", "scripts/my file.sh")
	if uri != "skill://general/deploy/scripts/my%20file.sh" {
		t.Fatalf("uri %s", uri)
	}
	folder, slug, path, ok := arthttp.ParseSkillURI(uri)
	if !ok || folder != "general" || slug != "deploy" || path != "scripts/my file.sh" {
		t.Fatalf("parsed %q %q %q %v", folder, slug, path, ok)
	}
	if got := arthttp.SkillURI("general", "deploy", "SKILL.md"); got != "skill://general/deploy/SKILL.md" {
		t.Fatalf("SKILL.md uri %s", got)
	}
	// Every segment is unescaped.
	if f, s, p, ok := arthttp.ParseSkillURI("skill://general/deploy/a%3Fb%23c.md"); !ok || f != "general" || s != "deploy" || p != "a?b#c.md" {
		t.Fatalf("escaped reserved: %q %q %q %v", f, s, p, ok)
	}

	for _, bad := range []string{
		"",
		"skill://a/b",
		"skill://a/b/",
		"http://a/b/SKILL.md",
		"skill:a/b/SKILL.md",
		"skill:///a/b/SKILL.md",
		"skill://a/b/SKILL.md?x",
		"skill://a/b/SKILL.md#x",
		"skill://a//b/SKILL.md",
		"skill://a/b//SKILL.md",
		"skill://a/b/%zz.md",
		"skill://a/b/scripts%2Frun.sh", // an escaped separator would make two segments of one
		"skill://a%2Fb/c/SKILL.md",
		// One file has one URI: only the form SkillURI writes is accepted.
		"skill://general/deploy/%53KILL.md",
		"SKILL://general/deploy/SKILL.md",
		"Skill://general/deploy/SKILL.md",
		"skill://general/deploy/my file.sh",
		"skill://general/deploy/%7Efile",
		"skill://gen%65ral/deploy/SKILL.md",
		"skill://general/dep%6Coy/SKILL.md",
		"skill://general/deploy/a%3fb.md",
	} {
		if f, s, p, ok := arthttp.ParseSkillURI(bad); ok {
			t.Errorf("%q parsed as %q %q %q", bad, f, s, p)
		}
	}
}
