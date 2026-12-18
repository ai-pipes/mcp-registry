// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package typegen

import (
	"embed"
	"encoding/json"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

//go:embed testdata
var testdata embed.FS

// fixtureFile is a golden case: per server, the installed input schemas and the contract file.
type fixtureFile struct {
	Servers []struct {
		Slug         string                     `json:"slug"`
		InputSchemas map[string]json.RawMessage `json:"inputSchemas"`
		Pack         json.RawMessage            `json:"pack"`
	} `json:"servers"`
}

// loadTools reads testdata/<name>.json as the tools Generate takes, in a stable order.
func loadTools(t testing.TB, name string) []Tool {
	t.Helper()
	raw, err := testdata.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixtureFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	var tools []Tool
	for _, s := range f.Servers {
		pack, issues := domain.ParsePack(s.Pack)
		if len(issues) > 0 {
			t.Fatalf("%s: pack %s: %v", name, s.Slug, issues)
		}
		for _, c := range pack.Tools {
			in, ok := s.InputSchemas[c.Tool]
			if !ok {
				t.Fatalf("%s: no input schema for %s", name, c.Tool)
			}
			tools = append(tools, Tool{Server: s.Slug, InputSchema: in, Contract: c})
		}
	}
	return tools
}

// schemaType parses an output schema for a hand-made contract.
func schemaType(t testing.TB, raw string) *domain.Type {
	t.Helper()
	typ, issues := domain.ParseSchema([]byte(raw), domain.ModeOutput)
	if len(issues) > 0 {
		t.Fatalf("schema %s: %v", raw, issues)
	}
	return typ
}

// tool is a hand-made tool with one variant, always returned.
func tool(t testing.TB, server, name, input, output string, paging *domain.Paging) Tool {
	t.Helper()
	return Tool{Server: server, InputSchema: json.RawMessage(input), Contract: domain.Contract{
		Tool: name, Decode: domain.DecodeStructured,
		Variants: []domain.Variant{{Output: json.RawMessage(output), OutputType: schemaType(t, output), Paging: paging}},
	}}
}

func functionNames(fs []Function) []string {
	names := make([]string, len(fs))
	for i, f := range fs {
		names[i] = f.Name
	}
	return names
}

// noise is a deterministic shuffler (xorshift64; math/rand is refused by gosec everywhere).
type noise uint64

func (n *noise) intn(k int) int {
	x := uint64(*n)
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	*n = noise(x)
	return int(x % uint64(k)) //nolint:gosec // G115: k is a small positive length
}

// shuffle permutes count items in place by Fisher-Yates.
func (n *noise) shuffle(count int, swap func(i, j int)) {
	for i := count - 1; i > 0; i-- {
		swap(i, n.intn(i+1))
	}
}
