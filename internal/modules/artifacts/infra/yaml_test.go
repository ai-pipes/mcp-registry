package infra_test

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
)

func TestYAMLDecoder(t *testing.T) {
	cases := []struct {
		name, in string
		want     map[string]any
	}{
		{"flat", "name: x\ntools: [Read, Grep]", map[string]any{"name": "x", "tools": []any{"Read", "Grep"}}},
		{"timestamp stays text", "date: 2026-01-02", map[string]any{"date": "2026-01-02"}},
		{"nested", "meta:\n  a: 1\n  b: true", map[string]any{"meta": map[string]any{"a": 1, "b": true}}},
		{"scalars", "n: null\nf: 1.5\ni: 7\ns: 'x'", map[string]any{"n": nil, "f": 1.5, "i": 7, "s": "x"}},
		{"alias", "a: &x [1, 2]\nb: *x", map[string]any{"a": []any{1, 2}, "b": []any{1, 2}}},
		{"empty", "", nil},
		{"comment only", "# c", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := infra.YAMLDecoder{}.Decode(tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestYAMLDecoderErrors(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"non-string key", "1: x", "line 1: keys must be strings"},
		{"not a mapping", "- a", "line 1: frontmatter must be a mapping"},
		{"duplicate key", "name: a\nname: b", "line 2: duplicate key"},
		{"syntax", "a: [x", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := infra.YAMLDecoder{}.Decode(tc.in)
			if err == nil {
				t.Fatal("expected an error")
			}
			if tc.want != "" && err.Error() != tc.want {
				t.Fatalf("got %q, want %q", err.Error(), tc.want)
			}
		})
	}
}

func TestYAMLDecoderErrorsCarryNoContent(t *testing.T) {
	shape := regexp.MustCompile(`^(line \d+(: [a-z ]+)?|syntax error)$`)
	for _, in := range []string{"name: secret-a\nname: secret-b", "secret: [unclosed", "- secret-item", "secret-key: 1\n? [secret]\n: 2"} {
		_, err := infra.YAMLDecoder{}.Decode(in)
		if err == nil {
			t.Fatalf("%q: expected an error", in)
		}
		if !shape.MatchString(err.Error()) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: error %q leaks content or has the wrong shape", in, err.Error())
		}
	}
}

func TestYAMLDecoderStopsAnAliasBomb(t *testing.T) {
	// Nine levels, each a list of nine references to the level below: 9^9 nodes once expanded.
	doc := "a0: &a0 [x, x, x, x, x, x, x, x, x]\n"
	for i := 1; i <= 9; i++ {
		prev := "*a" + strconv.Itoa(i-1)
		doc += "a" + strconv.Itoa(i) + ": &a" + strconv.Itoa(i) + " [" + strings.TrimSuffix(strings.Repeat(prev+", ", 9), ", ") + "]\n"
	}
	start := time.Now()
	_, err := infra.YAMLDecoder{}.Decode(doc)
	if err == nil || !regexp.MustCompile(`^line \d+: too many nodes$`).MatchString(err.Error()) {
		t.Fatalf("got %v, want line N: too many nodes", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
}

func TestYAMLDecoderRefusesALargeDocumentWithoutAliases(t *testing.T) {
	// The node budget counts every node, not only aliases followed.
	doc := "items: [" + strings.TrimSuffix(strings.Repeat("x, ", 10_001), ", ") + "]\n"
	_, err := infra.YAMLDecoder{}.Decode(doc)
	if err == nil || err.Error() != "line 1: too many nodes" {
		t.Fatalf("got %v, want line 1: too many nodes", err)
	}
}

// TestNonFiniteFrontmatterNumbersAreRefused: YAML's .inf and .nan decode to floats JSON cannot
// hold, so BuildContent refuses them before anything is stored.
func TestNonFiniteFrontmatterNumbersAreRefused(t *testing.T) {
	spec, err := domain.SpecFor(domain.KindSkill)
	if err != nil {
		t.Fatal(err)
	}
	deps := app.Deps{Hasher: infra.SHA256Hasher{}, Decoder: infra.YAMLDecoder{}}
	for _, v := range []string{".inf", "-.Inf", ".nan", `"a\0b"`} {
		md := "---\nname: demo\ndescription: d\nx: " + v + "\n---\n"
		_, _, err := app.BuildContent(deps, spec, []app.FileInput{{Path: "SKILL.md", Bytes: []byte(md)}}, "u", nil)
		de, ok := kernel.AsDomainError(err)
		if !ok || de.Code != domain.CodeInvalidFrontmatter {
			t.Fatalf("x: %s: err = %v, want invalid_frontmatter", v, err)
		}
	}
}

// TestAClaudeCodeAgentFileParses: Claude Code writes tools (and skills) as one comma-separated
// string. Through the real YAML decoder such a SUBAGENT.md parses to the same lists as the YAML
// list form, and its bytes are kept as written.
func TestAClaudeCodeAgentFileParses(t *testing.T) {
	spec, err := domain.SpecFor(domain.KindSubagent)
	if err != nil {
		t.Fatal(err)
	}
	deps := app.Deps{Hasher: infra.SHA256Hasher{}, Decoder: infra.YAMLDecoder{}}
	build := func(md string) (domain.Content, map[string][]byte) {
		t.Helper()
		c, blobs, err := app.BuildContent(deps, spec, []app.FileInput{{Path: "SUBAGENT.md", Bytes: []byte(md)}}, "u", nil)
		if err != nil {
			t.Fatalf("%q: %v", md, err)
		}
		return c, blobs
	}
	comma := "---\nname: reviewer\ndescription: Reviews\ntools: Read, Grep, mcp__srv__tool\nskills: deploy, lint\n---\nbody"
	list := "---\nname: reviewer\ndescription: Reviews\ntools: [Read, Grep, mcp__srv__tool]\nskills: [deploy, lint]\n---\nbody"
	got, blobs := build(comma)
	want, _ := build(list)
	if !reflect.DeepEqual(got.Parsed, want.Parsed) {
		t.Fatalf("parsed %#v, want %#v", got.Parsed, want.Parsed)
	}
	if !reflect.DeepEqual(got.Parsed.Fields["tools"], []string{"Read", "Grep", "mcp__srv__tool"}) {
		t.Fatalf("tools = %#v", got.Parsed.Fields["tools"])
	}
	e, ok := got.Manifest.Get("SUBAGENT.md")
	if !ok || string(blobs[e.SHA256]) != comma {
		t.Fatalf("stored SUBAGENT.md = %q, want the file as written", blobs[e.SHA256])
	}
}

// TestYAMLDecoderStopsALongStringRepeatedByAliases: few nodes, but gigabytes once every alias is
// written out, which is what storing and checking the frontmatter would do.
func TestYAMLDecoderStopsALongStringRepeatedByAliases(t *testing.T) {
	long := strings.Repeat("x", 900_000)
	for name, doc := range map[string]string{
		"values":          "a: &a " + long + "\nb: [" + strings.TrimSuffix(strings.Repeat("*a, ", 5000), ", ") + "]\n",
		"keys":            "a: &a {? " + long + " : 1}\nb: [" + strings.TrimSuffix(strings.Repeat("*a, ", 4000), ", ") + "]\n",
		"aliases as keys": "a: &a " + long + "\nb: [" + strings.TrimSuffix(strings.Repeat("{*a : 1}, ", 3000), ", ") + "]\n",
	} {
		_, err := infra.YAMLDecoder{}.Decode(doc)
		if err == nil || err.Error() != "line 1: too much text" {
			t.Errorf("%s: got %v, want line 1: too much text", name, err)
		}
	}
	if _, err := (infra.YAMLDecoder{}).Decode("a: &a " + long + "\nb: *a\n"); err != nil {
		t.Errorf("a long value used twice: %v", err)
	}
}
