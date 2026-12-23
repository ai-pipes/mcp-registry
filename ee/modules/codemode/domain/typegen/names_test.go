// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package typegen

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// identifier is the pattern the runner checks function names against (protocol.schema.json).
var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// testHash stands in for the SHA-256 the app passes (crypto lives in infra; infra's tests check
// the real one): any deterministic lower-case hex will do here.
func testHash(b []byte) string {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return fmt.Sprintf("%016x", h.Sum64())
}

func capped(full string) string { return full[:119] + "_" + testHash([]byte(full))[:8] }

// The runner refuses a start that names a function over 128 bytes, so the gateway caps them.
// Names are ASCII identifiers (identifierChars), so a byte is a character and a cut never splits a
// rune.
func TestFunctionNameCap(t *testing.T) {
	at128 := strings.Repeat("t", 128-len("git_"))
	at129 := at128 + "u"
	long := strings.Repeat("x", 200)
	// "é" is two bytes and one rune, so it becomes one "_": 63 of them are 126 bytes of input but
	// only 63 bytes of name, which is far from the cap.
	multi := strings.Repeat("é", 63)
	// 120 bytes of name, then a multi-byte rune right at the cut: the name is ASCII, so the cut
	// can never split a rune.
	boundary := strings.Repeat("a", 119-len("git_")) + "é" + strings.Repeat("b", 20)

	for _, c := range []struct {
		name, server, tool, want string
	}{
		{"exactly 128 bytes stays", "git", at128, "git_" + at128},
		{"129 bytes is capped", "git", at129, capped("git_" + at129)},
		{"200 bytes is capped", "git", long, capped("git_" + long)},
		{"multi-byte input under the cap", "git", multi, "git_" + strings.Repeat("_", 63)},
		{"multi-byte rune at the cut", "git", boundary, capped(identifierChars("git_" + boundary))},
		{"a leading digit counts", "1git", strings.Repeat("y", 124), capped("_1git_" + strings.Repeat("y", 124))},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := FunctionName(testHash, c.server, c.tool)
			if got != c.want {
				t.Fatalf("FunctionName = %q (%d bytes), want %q", got, len(got), c.want)
			}
			if len(got) > 128 || !identifier.MatchString(got) {
				t.Fatalf("%q (%d bytes) is not a runner function name", got, len(got))
			}
			if again := FunctionName(testHash, c.server, c.tool); again != got {
				t.Fatalf("not deterministic: %q then %q", got, again)
			}
		})
	}
	if got := FunctionName(testHash, "git", at129); len(got) != 128 {
		t.Fatalf("a capped name has %d bytes, want exactly 128", len(got))
	}
	// Two names that share their first 119 bytes still differ by their hash.
	if a, b := FunctionName(testHash, "git", long+"1"), FunctionName(testHash, "git", long+"2"); a == b {
		t.Fatalf("both capped to %q", a)
	}
}

func TestAllFunctionNameCap(t *testing.T) {
	if got := AllFunctionName(testHash, "git_list"); got != "git_list_all" {
		t.Fatalf("AllFunctionName = %q", got)
	}
	fn := FunctionName(testHash, "git", strings.Repeat("l", 200))
	all := AllFunctionName(testHash, fn)
	if all != capped(fn+"_all") || len(all) != 128 || all == fn {
		t.Fatalf("AllFunctionName(%q) = %q", fn, all)
	}
}

// End to end through the generator: a paged tool with a 200-byte name gets both functions, each
// within 128 bytes, defined in the stubs and mapped back to the tool.
func TestGenerateLongToolName(t *testing.T) {
	in := `{"type":"object","properties":{"page":{"type":"integer"}}}`
	pg := &domain.Paging{Kind: "page", PageParam: "page", MaxSize: 10}
	name := strings.Repeat("n", 200)
	out, collisions := Generate([]Tool{tool(t, "git", name, in, `{"type":"array"}`, pg)}, testDigest, testHash)
	if len(collisions) > 0 {
		t.Fatal(collisions)
	}
	if len(out.Functions) != 2 {
		t.Fatalf("functions %v", functionNames(out.Functions))
	}
	for _, f := range out.Functions {
		if len(f.Name) > 128 || !identifier.MatchString(f.Name) {
			t.Fatalf("function %q (%d bytes)", f.Name, len(f.Name))
		}
		if f.Server != "git" || f.Tool != name {
			t.Fatalf("function %q maps to %s.%s", f.Name, f.Server, f.Tool)
		}
		if !strings.Contains(out.Stubs, "def "+f.Name+"(") {
			t.Fatalf("the stubs do not define %s:\n%s", f.Name, out.Stubs)
		}
	}
}

// Two tools whose long names are the same identifier still collide after the cap.
func TestLongNamesCollide(t *testing.T) {
	in, outSchema := `{"type":"object"}`, `{"type":"object"}`
	long := strings.Repeat("c", 200)
	_, collisions := Generate([]Tool{
		tool(t, "my-git", long, in, outSchema, nil),
		tool(t, "my_git", long, in, outSchema, nil),
	}, testDigest, testHash)
	if len(collisions) != 1 || collisions[0].Name != FunctionName(testHash, "my_git", long) {
		t.Fatalf("collisions %+v", collisions)
	}
}
