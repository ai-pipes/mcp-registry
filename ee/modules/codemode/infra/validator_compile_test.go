// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// compilesIfAccepted fails when domain accepts the output schema but the library cannot compile
// it: such a contract would import cleanly and then fail every call.
func compilesIfAccepted(t *testing.T, name string, raw []byte) bool {
	t.Helper()
	if _, issues := domain.ParseSchema(raw, domain.ModeOutput); len(issues) > 0 {
		return false
	}
	if _, err := compileOutputSchema(raw); err != nil {
		t.Errorf("%s: accepted by ParseSchema but not compiled: %v\n%s", name, err, raw)
	}
	return true
}

// I2: every output schema of the fixtures (contract fixtures, stub fixtures and the shipped
// contracts) compiles.
func TestAcceptedFixtureSchemasCompile(t *testing.T) {
	ee := os.DirFS("../../..")
	read := func(pattern string) [][]byte {
		names, err := fs.Glob(ee, pattern)
		if err != nil || len(names) == 0 {
			t.Fatalf("%s: %v %v", pattern, names, err)
		}
		var out [][]byte
		for _, n := range names {
			raw, err := fs.ReadFile(ee, n)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, raw)
		}
		return out
	}
	packs := append(read("modules/codemode/domain/testdata/contracts/valid-*.json"), read("contracts/*.json")...)
	for _, raw := range read("modules/codemode/domain/typegen/testdata/*.json") {
		var f struct {
			Servers []struct {
				Pack json.RawMessage `json:"pack"`
			} `json:"servers"`
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		for _, s := range f.Servers {
			packs = append(packs, s.Pack)
		}
	}
	n := 0
	for i, raw := range packs {
		pack, issues := domain.ParsePack(raw)
		if len(issues) > 0 {
			t.Fatalf("pack %d: %v", i, issues)
		}
		for _, c := range pack.Tools {
			for j, v := range c.Variants {
				if compilesIfAccepted(t, c.Tool+"/"+strconv.Itoa(j), v.Output) {
					n++
				}
			}
		}
	}
	if n < 20 {
		t.Fatalf("only %d schemas", n)
	}
}

// I2: random schemas over the supported keywords, with well- and ill-formed values: whatever
// ParseSchema accepts in ModeOutput compiles.
func TestAcceptedGeneratedSchemasCompile(t *testing.T) {
	g := schemaGen{rng: new(xorshift)}
	*g.rng = 0x9e3779b97f4a7c15
	accepted := 0
	for i := range 20_000 {
		raw := []byte(g.root())
		if compilesIfAccepted(t, "case "+strconv.Itoa(i), raw) {
			accepted++
		}
		if t.Failed() {
			return
		}
	}
	if accepted < 2000 {
		t.Fatalf("only %d of the generated schemas were accepted", accepted)
	}
}

type schemaGen struct{ rng *xorshift }

// xorshift is a deterministic generator (xorshift64); gosec refuses math/rand.
type xorshift uint64

// IntN returns a number in [0, k) for a small positive k.
func (x *xorshift) IntN(k int) int {
	v := uint64(*x)
	v ^= v << 13
	v ^= v >> 7
	v ^= v << 17
	*x = xorshift(v)
	return int(v>>33) % k
}

func (g schemaGen) pick(vs ...string) string { return vs[g.rng.IntN(len(vs))] }

var (
	genNumbers = []string{"0", "3", "-1", "1.5", "1.0", "1e2", "-0", "9007199254740992", "9007199254740993", "1e300", `"1"`, "null"}
	genValues  = []string{`"a"`, "1", "-2", "true", "null", "1.5", "9007199254740993", "[]", "{}"}
	genTypes   = []string{`"string"`, `"integer"`, `"number"`, `"boolean"`, `"null"`, `"array"`, `"object"`, `"nonsense"`, `["string","null"]`, `["object","array"]`, `["integer","integer"]`, `[]`, `3`}
	genCounts  = []string{"minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties"}
	genBounds  = []string{"minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum"}
)

func (g schemaGen) root() string {
	s := g.schema(0)
	if g.rng.IntN(3) == 0 && strings.HasPrefix(s, "{") && s != "{}" {
		defs := `"$defs":{"a":` + g.schema(2) + `,"b":` + g.schema(2) + `}`
		s = "{" + defs + "," + s[1:]
	}
	return s
}

func (g schemaGen) schema(depth int) string {
	if depth > 2 || g.rng.IntN(8) == 0 {
		return g.pick(`{"type":"string"}`, `{"type":"integer"}`, "true", "{}", `{"$ref":"#/$defs/a"}`)
	}
	var kws []string
	add := func(k, v string) { kws = append(kws, `"`+k+`":`+v) }
	switch g.rng.IntN(7) {
	case 0:
		add("const", g.pick(genValues...))
	case 1:
		add("enum", "["+g.pick(genValues...)+","+g.pick(genValues...)+"]")
	case 2:
		add(g.pick("anyOf", "oneOf"), "["+g.schema(depth+1)+","+g.schema(depth+1)+"]")
	case 3:
		add("$ref", g.pick(`"#/$defs/a"`, `"#/$defs/b"`, `"#/$defs/c"`))
	default:
		if g.rng.IntN(4) > 0 {
			add("type", g.pick(genTypes...))
		}
		if g.rng.IntN(2) == 0 {
			add("properties", `{"x":`+g.schema(depth+1)+`,"y":`+g.schema(depth+1)+`}`)
		}
		if g.rng.IntN(3) == 0 {
			add("required", g.pick(`["x"]`, `["x","y"]`, `["x","x"]`, `[1]`, `"x"`, `[]`))
		}
		if g.rng.IntN(3) == 0 {
			add("additionalProperties", g.pick("true", "false", "1", g.schema(depth+1)))
		}
		if g.rng.IntN(3) == 0 {
			add("items", g.pick(g.schema(depth+1), "[]", "true"))
		}
	}
	for range g.rng.IntN(3) {
		if g.rng.IntN(2) == 0 {
			add(g.pick(genCounts...), g.pick(genNumbers...))
		} else {
			add(g.pick(genBounds...), g.pick(genNumbers...))
		}
	}
	if g.rng.IntN(5) == 0 {
		add(g.pick("pattern", "format", "description", "uniqueItems", "multipleOf"), g.pick(`"("`, "true", "0", "-1"))
	}
	return "{" + strings.Join(kws, ",") + "}"
}

// I1 probe: a const past 2^53 was stored as its float64 neighbour, so the stubs said
// Literal[9007199254740993] while the validator accepted only 9007199254740992. It is refused.
func TestUnsafeIntegerConstIsRefused(t *testing.T) {
	v := NewAnswerValidator()
	for _, s := range []string{
		`{"const":9007199254740993}`,
		`{"type":"object","properties":{"n":{"enum":[9007199254740993]}}}`,
		`{"type":"integer","maximum":9007199254740993}`,
	} {
		_, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`9007199254740992`), MaxAnswerBytes)
		var vi Violation
		if err == nil || errors.As(err, &vi) {
			t.Errorf("%s: want a schema error, got %v", s, err)
		}
	}
	if _, err := v.Decode("structured", []byte(`{"const":9007199254740992}`), nil, json.RawMessage(`9007199254740992`), MaxAnswerBytes); err != nil {
		t.Fatal(err)
	}
}

// I2: counts the metaschema refuses are refused by domain, before the library sees them.
func TestIllFormedCountsAreSchemaErrors(t *testing.T) {
	v := NewAnswerValidator()
	for _, s := range []string{`{"type":"string","minLength":-1}`, `{"type":"array","minItems":1.5}`, `{"type":"object","maxProperties":-3}`} {
		_, err := v.Decode("structured", []byte(s), nil, json.RawMessage(`"x"`), MaxAnswerBytes)
		var vi Violation
		if err == nil || errors.As(err, &vi) || !strings.Contains(err.Error(), "non-negative integer") {
			t.Errorf("%s: want a schema error from domain, got %v", s, err)
		}
	}
}

// I2: the compiled schema has a fixed absolute id, so a library error never names the server's
// working directory.
func TestCompileErrorsDoNotNameTheWorkingDirectory(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	_, err = compileDocument(map[string]any{"minLength": json.Number("-1")})
	if err == nil {
		t.Fatal("an ill-formed document compiled")
	}
	if strings.Contains(err.Error(), wd) || strings.Contains(err.Error(), "file://") || !strings.Contains(err.Error(), outputSchemaID) {
		t.Fatalf("error: %v", err)
	}
}

// I3: the library's parse is lax (the last of two duplicate keys, invalid UTF-8, lone surrogates),
// so an answer that only it accepts is refused as not JSON; the returned bytes stay exact.
func TestDecodeRefusesAmbiguousJSON(t *testing.T) {
	v := NewAnswerValidator()
	s := []byte(`{"type":"object","properties":{"a":{"type":"integer"}}}`)
	for name, answer := range map[string]string{
		"duplicate key":        `{"a":"str","a":1}`,
		"nested duplicate key": `{"b":[{"c":1,"c":2}],"a":1}`,
		"invalid UTF-8":        "{\"a\":1,\"b\":\"\xff\"}",
		"lone surrogate":       `{"a":1,"b":"\ud800"}`,
	} {
		_, err := v.Decode("structured", s, nil, json.RawMessage(answer), MaxAnswerBytes)
		wantViolation(t, err, "", "JSON")
		_, err = v.Decode("json-text", s, textContent(answer), nil, MaxAnswerBytes)
		if name == "invalid UTF-8" { // json.Marshal of the text block already replaced the byte
			continue
		}
		wantViolation(t, err, "", "JSON")
	}
	out, err := v.Decode("structured", s, nil, json.RawMessage(` {"b":1.50,"a":9007199254740993} `), MaxAnswerBytes)
	if err != nil || string(out) != `{"b":1.50,"a":9007199254740993}` {
		t.Fatalf("%s %v", out, err)
	}
}
