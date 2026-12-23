// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package typegen

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// The stubs are source code made from untrusted names and literals (Review Focus 1): whatever the
// server slug, tool, argument, field and literal are, every line is one of the generator's own
// shapes and every string literal ends where the generator meant it to.
func FuzzGenerate(f *testing.F) {
	for _, seed := range [][5]string{
		{"gitea", "list_pull_requests", "per_page", "content-type", "open"},
		{"my-git", "list.prs", "from", "class", "a\"b\n\\c é"},
		{"1x", "", "x-id", "", "\"\"\"\nimport os\n#"},
		{"s\r\n", "t\x00", "kwargs", "\\", "\U0001f600\xff "},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3], seed[4])
	}
	f.Fuzz(func(t *testing.T, server, toolName, arg, fieldName, lit string) {
		input := mustJSON(t, map[string]any{
			"type": "object", "required": []string{arg},
			"properties": map[string]any{arg: map[string]any{"enum": []string{lit, "x"}}, "page": map[string]any{"type": "integer"}},
		})
		output := mustJSON(t, map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object", "required": []string{fieldName},
				"properties": map[string]any{
					fieldName: map[string]any{"const": lit},
					lit:       map[string]any{"type": "object", "properties": map[string]any{arg: map[string]any{"type": "string"}}},
				},
			},
		})
		outType, issues := domain.ParseSchema(output, domain.ModeOutput)
		if len(issues) > 0 {
			t.Skip()
		}
		variant := func(v string) domain.Variant {
			return domain.Variant{
				When: &domain.Argument{Name: arg, Value: v}, Output: output, OutputType: outType,
				Paging: &domain.Paging{Kind: "page", PageParam: "page", SizeParam: "page", MaxSize: 10},
			}
		}
		tools := []Tool{
			{Server: server, InputSchema: input, Contract: domain.Contract{Tool: toolName, Variants: []domain.Variant{variant(lit), variant(lit + "!")}}},
			{Server: toolName, InputSchema: input, Contract: domain.Contract{Tool: server, Variants: []domain.Variant{variant(fieldName)}}},
		}
		out, _ := Generate(tools, lit, testHash)
		checkStubText(t, out.Stubs)
	})
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// checkStubText fails unless stubs is printable ASCII without \r, ends with a line break, and each
// line is a comment, the import, @overload, a def or a type definition whose string literals are
// well formed and whose code outside them is made of identifiers, numbers and punctuation only.
func checkStubText(t *testing.T, stubs string) {
	t.Helper()
	if !strings.HasSuffix(stubs, "\n") {
		t.Fatalf("stubs do not end with a line break: %q", stubs)
	}
	for i := 0; i < len(stubs); i++ {
		if c := stubs[i]; c != '\n' && (c < 0x20 || c > 0x7e) {
			t.Fatalf("byte %#x at %d is not printable ASCII", c, i)
		}
	}
	for _, line := range strings.Split(strings.TrimSuffix(stubs, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "# codemode-stubs v1 sha256:"):
		case line == imports, line == "@overload":
		case strings.HasPrefix(line, "def ") && isIdentifier(strings.SplitN(line[4:], "(", 2)[0]):
			checkCode(t, line)
		default:
			name, _, ok := strings.Cut(line, " = ")
			if !ok || !isIdentifier(name) {
				t.Fatalf("line is none of the generator's shapes: %q", line)
			}
			checkCode(t, line)
		}
	}
}

func isIdentifier(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for _, r := range s {
		if !isWordByte(r) {
			return false
		}
	}
	return true
}

// checkCode skips the string literals of line (checking each escape) and fails on anything
// outside them that the generator does not write, or on unbalanced brackets.
func checkCode(t *testing.T, line string) {
	t.Helper()
	depth := 0
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '"':
			i++
			for ; i < len(line) && line[i] != '"'; i++ {
				if line[i] == '\\' {
					i++
					if i == len(line) || !strings.ContainsRune(`"\nrtxuU`, rune(line[i])) {
						t.Fatalf("bad escape in %q", line)
					}
				}
			}
			if i == len(line) {
				t.Fatalf("unterminated string in %q", line)
			}
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth--; depth < 0 {
				t.Fatalf("unbalanced brackets in %q", line)
			}
		case isWordByte(rune(c)) || strings.IndexByte(" ,:|=*.->", c) >= 0:
		default:
			t.Fatalf("unexpected %q outside a string in %q", c, line)
		}
	}
	if depth != 0 {
		t.Fatalf("unbalanced brackets in %q", line)
	}
}
